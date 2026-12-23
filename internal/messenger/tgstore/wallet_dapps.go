// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"runtime"
	"strconv"
	"strings"
	"time"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/wallet"

	"github.com/gotd/td/tg"
)

// A connected dApp's requests, served. They arrive on Telegram's server
// (tonConnectGetPending); the wallet claims one with a challenge answer
// that proves the session key, decodes the envelope the engine decrypted
// and validated, and answers it (tonConnectSubmitResponse) — the flow of
// tdesktop's TonConnectRequests on the engine's request direction. The
// session key is kept in the account's encrypted database when the user
// chose to keep it at the connect: with it a request opens with no
// password, and the signature a request asks for keeps the password, as
// every transfer does (GRAM_WALLET.md §2.5).

// walletDappPollTimeout bounds one poll of the connected dApps and their
// requests; the answer of one runs on the transfers' own bounds.
const walletDappPollTimeout = 20 * time.Second

// walletDappKeyPrefix is where the kept session keys live in the
// account's cache: a protected entry, never in a plaintext database.
const walletDappKeyPrefix = "wallet-ton-connect/"

// walletDappRequest is the store's half of one request waiting for the
// user: the envelope the server relayed, the session it came of, and what
// answering it needs.
type walletDappRequest struct {
	model.WalletDappRequest
	body         []byte
	traceID      string
	dappClientID string
	nonce        []byte
}

// walletDappAskState is what one decoded ask keeps between the open and
// the answer: the engine that holds the session, the wallet's kept
// descriptor, the secret store the engine reads the phrase through — the
// phrase the password unlocked, held for the answer and no longer — and
// the request the answer serves.
type walletDappAskState struct {
	request   walletDappRequest
	engine    *wallet.Engine
	kept      []byte
	clientID  string
	secret    *walletDappSecret
	decrypted wallet.TonConnectRequest
}

// close ends the ask's engine and clears what it held: the phrase above
// all, which is nobody's once the ask is answered.
func (a *walletDappAskState) close() {
	if a.engine != nil {
		_ = a.engine.TonConnectDropSession(context.Background())
		_ = a.engine.Close(context.Background())
		a.engine = nil
	}
	a.secret.wipe()
}

// walletDappSecret answers the engine's reads of the wallet's phrase for
// the reasons the request direction asks it, under the reference the kept
// descriptor binds. The phrase is filled by whoever unlocked it, and
// wiped when the ask is answered.
type walletDappSecret struct {
	phrase []byte
	ref    string
}

func (s *walletDappSecret) Read(reason wallet.Reason, _, ref string) ([]byte, error) {
	if reason != wallet.ReasonDeriveTonConnectSessionKey &&
		reason != wallet.ReasonSignTransfer && reason != wallet.ReasonSignTonConnectData ||
		ref != s.ref || len(s.phrase) == 0 {
		return nil, wallet.ErrNoSecret
	}
	return s.phrase, nil
}
func (*walletDappSecret) Store(string, []byte, bool) error { return wallet.ErrNoSecret }
func (*walletDappSecret) Delete(string) error              { return wallet.ErrNoSecret }

func (s *walletDappSecret) wipe() {
	clear(s.phrase)
	s.phrase = nil
}

// walletDappKeptDescriptor is the wallet as the engine names it, the
// transfers' own form of the kept descriptor: the record id the engine
// takes, the mainnet address, the signing public key and the reference
// its phrase is read by.
func walletDappKeptDescriptor(address string, publicKey []byte) ([]byte, error) {
	keyArray := make([]int, len(publicKey))
	for i, b := range publicKey {
		keyArray[i] = int(b)
	}
	return json.Marshal(map[string]any{
		"recordId": address, "address": address, "network": "mainnet", "publicKey": keyArray,
		"secretRef": map[string]string{"value": "wallet:" + address + ":mnemonic"},
	})
}

// walletDappOperation takes what one ask's work runs on: bound on the
// wallet's session (a reconnect ends it) and held over by the store's own
// lifetime, the transfers' own operation.
func (s *Store) walletDappOperation(ctx context.Context) (context.Context, context.CancelFunc, func()) {
	c := s.history
	c.mu.Lock()
	w := &s.money
	if c.closing || w.api == nil || w.session.Err() != nil {
		c.mu.Unlock()
		return nil, nil, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	stop := context.AfterFunc(w.session, cancel)
	c.wg.Add(1)
	c.mu.Unlock()
	return ctx, func() { stop(); cancel() }, c.wg.Done
}

// walletDappWallet answers the account's wallet: the API client to ask
// Telegram with, and the wallet's address and public key.
func (s *Store) walletDappWallet() (*tg.Client, string, []byte, bool) {
	c := s.history
	c.mu.Lock()
	defer c.mu.Unlock()
	w := &s.money
	if c.closing || w.api == nil || w.session.Err() != nil ||
		w.account.Account != model.WalletReady || w.account.Address == "" || w.recoveryKey == ([32]byte{}) {
		return nil, "", nil, false
	}
	key := make([]byte, 32)
	copy(key, w.recoveryKey[:])
	return w.api, w.account.Address, key, true
}

// applyWalletTonConnectSession is the server's own word of a session: the
// dApps are reread, with whatever the session changed — a request of its
// own among it.
func (s *Store) applyWalletTonConnectSession() {
	if !s.Wallet().Available {
		return
	}
	s.pollWalletDapps()
}

// walletDappSessionKey reads the session key the user kept for the
// session, when they did.
func (s *Store) walletDappSessionKey(ctx context.Context, sessionID int64) (wallet.TonConnectSessionKey, bool, error) {
	cache := s.historyCache()
	if cache == nil {
		return wallet.TonConnectSessionKey{}, false, errors.New("wallet: account journal is unavailable")
	}
	var key wallet.TonConnectSessionKey
	found, err := cache.Get(ctx, walletDappKeyPrefix+strconv.FormatInt(sessionID, 10), &key)
	return key, found, err
}

// walletDappStoreKey keeps the session key for the requests of the
// session it answers, in the account's encrypted database: the one place
// a secret at rest belongs.
func (s *Store) walletDappStoreKey(ctx context.Context, sessionID int64, key wallet.TonConnectSessionKey) error {
	cache := s.historyCache()
	if cache == nil {
		return errors.New("wallet: account journal is unavailable")
	}
	return cache.PutProtected(ctx, walletDappKeyPrefix+strconv.FormatInt(sessionID, 10), key)
}

// walletDappForgetKey drops the session key of a session that is gone.
func (s *Store) walletDappForgetKey(ctx context.Context, sessionID int64) {
	if cache := s.historyCache(); cache != nil {
		_ = cache.DeleteKey(ctx, walletDappKeyPrefix+strconv.FormatInt(sessionID, 10))
	}
}

// walletDappClientID answers the session's public key W out of the key
// pair the engine persisted: the client id the claim registers.
func walletDappClientID(key wallet.TonConnectSessionKey) (string, error) {
	var pair struct {
		PublicKey string `json:"publicKey"`
	}
	if err := json.Unmarshal([]byte(key.Persisted), &pair); err != nil || len(pair.PublicKey) != 64 {
		return "", errors.New("wallet: the kept session key has no client id")
	}
	return strings.ToLower(pair.PublicKey), nil
}

func (s *Store) WalletDapps() []model.WalletDapp {
	s.history.mu.Lock()
	defer s.history.mu.Unlock()
	return append([]model.WalletDapp(nil), s.money.dapps...)
}

func (s *Store) WalletDappRequests() []model.WalletDappRequest {
	s.history.mu.Lock()
	defer s.history.mu.Unlock()
	now := time.Now().Unix()
	var requests []model.WalletDappRequest
	for _, r := range s.money.dappRequests {
		if int64(r.Expires) > now {
			requests = append(requests, r.WalletDappRequest)
		}
	}
	return requests
}

// WalletDappOpen decodes one request for the user to answer. A kept
// session key opens it with no password; without one the account's
// password unlocks the wallet's phrase, and the ask holds it until it is
// answered — one password per request, as the connect itself.
func (s *Store) WalletDappOpen(ctx context.Context, request model.WalletDappRequest, password []byte) (model.WalletDappAsk, error) {
	ask := model.WalletDappAsk{Request: request}
	api, address, publicKey, ok := s.walletDappWallet()
	if !ok {
		return ask, errors.New("wallet: the wallet is not ready")
	}
	cache := s.historyCache()
	if cache == nil {
		return ask, errors.New("wallet: account journal is unavailable")
	}
	s.history.mu.Lock()
	var state *walletDappRequest
	for _, r := range s.money.dappRequests {
		if r.SessionID == request.SessionID && r.MsgID == request.MsgID {
			state = r
			break
		}
	}
	s.history.mu.Unlock()
	if state == nil {
		return ask, errors.New("wallet: the dApp's request is gone")
	}
	ctx, cancel, done := s.walletDappOperation(ctx)
	if cancel == nil {
		return ask, model.ErrWalletChatUnavailable
	}
	defer func() { cancel(); done() }()

	keptDescriptor, err := walletDappKeptDescriptor(address, publicKey)
	if err != nil {
		return ask, err
	}
	key, hasKey, err := s.walletDappSessionKey(ctx, request.SessionID)
	if err != nil {
		return ask, err
	}
	askState := &walletDappAskState{request: *state, kept: keptDescriptor,
		secret: &walletDappSecret{ref: "wallet:" + address + ":mnemonic"}}
	held := false
	defer func() {
		if !held {
			askState.close()
		}
	}()
	askState.engine, err = wallet.NewEngine(ctx, wallet.Host{
		// The ask's engine is complete all the same: the engine decides
		// what it needs per operation, not the client. A kept session
		// key asks nothing of the provider or the secrets until a
		// signature is made.
		Provider: wallet.MainnetReadProvider{Telegram: wallet.ToncenterProvider{API: api}},
		Secrets:  askState.secret, Journal: chatWalletJournal{ctx: ctx, cache: cache},
	})
	if err != nil {
		return ask, err
	}
	if hasKey {
		if err := askState.engine.TonConnectRestoreSession(ctx, key); err != nil {
			return ask, err
		}
		if askState.clientID, err = walletDappClientID(key); err != nil {
			return ask, err
		}
	} else {
		if len(password) == 0 {
			return ask, model.ErrWalletDappKeyNeeded
		}
		phrase, err := s.chatWalletPhrase(ctx, api, address, publicKey, password)
		if err != nil {
			return ask, err
		}
		askState.secret.phrase = phrase
		clientID, signingKey, err := askState.engine.TonConnectDeriveSession(ctx, keptDescriptor, state.dappClientID, state.nonce)
		if err != nil {
			return ask, err
		}
		if len(clientID) != 64 || len(signingKey) != 32 {
			return ask, errors.New("wallet: the session key could not be derived")
		}
		askState.clientID = clientID
	}
	decrypted, err := askState.engine.TonConnectDecryptRequest(ctx, state.body, uint64(time.Now().Unix()))
	if err != nil {
		return ask, err
	}
	if decrypted.RequestID == nil {
		return ask, errors.New("wallet: the dApp's request has no id to answer")
	}
	askState.decrypted = decrypted
	ask, err = s.walletDappAskOf(ctx, askState, decrypted, hasKey)
	if err != nil {
		return ask, err
	}
	held = true
	ask.State = askState
	return ask, nil
}

// walletDappAskOf tells the user what the decoded request asks. The
// password a confirm needs is the signature's own: a phrase the open
// unlocked is held for it, a kept session key leaves it to the confirm.
func (s *Store) walletDappAskOf(ctx context.Context, state *walletDappAskState, decrypted wallet.TonConnectRequest, keyKept bool) (model.WalletDappAsk, error) {
	ask := model.WalletDappAsk{Request: state.request.WalletDappRequest, Kind: decrypted.Kind}
	if decrypted.Kind == wallet.TonConnectSendTransaction {
		var send struct {
			Intent struct {
				Expiration struct {
					Unix uint64 `json:"unixTimestamp"`
				} `json:"expiration"`
				Messages []struct {
					Destination string `json:"destination"`
					Amount      struct {
						Nanograms string `json:"nanograms"`
					} `json:"amount"`
					Body struct {
						Kind    string `json:"kind"`
						Comment string `json:"comment"`
					} `json:"body"`
				} `json:"messages"`
			} `json:"intent"`
		}
		if err := json.Unmarshal(decrypted.Send, &send); err != nil {
			return ask, err
		}
		ask.Messages = make([]model.WalletDappMessage, len(send.Intent.Messages))
		for i, message := range send.Intent.Messages {
			amount, err := strconv.ParseUint(message.Amount.Nanograms, 10, 64)
			if err != nil || amount == 0 {
				return ask, errors.New("wallet: the dApp's transfer has no amount")
			}
			friendly, _ := model.WalletAddressForms(message.Destination)
			ask.Messages[i] = model.WalletDappMessage{Destination: friendly, Amount: amount, Comment: message.Body.Comment}
		}
		ask.ValidUntil = int64(send.Intent.Expiration.Unix)
		if err := state.engine.OpenClient(ctx, state.kept); err != nil {
			return ask, err
		}
		estimate, err := state.engine.EstimateTonConnectSend(ctx, decrypted.Send)
		if err != nil {
			return ask, err
		}
		ask.Estimate = estimate
	}
	if decrypted.Kind == wallet.TonConnectSignDataKind && decrypted.SignData != nil {
		switch decrypted.SignData.Payload.Kind {
		case "text":
			ask.Text = decrypted.SignData.Payload.Text
		case "binary":
			ask.Text = decrypted.SignData.Payload.Bytes
		default:
			ask.Text = decrypted.SignData.Payload.Cell
		}
	}
	if decrypted.Kind == wallet.TonConnectUnsupported {
		ask.ErrorCode, ask.ErrorText = decrypted.ErrorCode, decrypted.ErrorMessage
	}
	ask.Password = (decrypted.Kind == wallet.TonConnectSendTransaction ||
		decrypted.Kind == wallet.TonConnectSignDataKind) && !keyKept
	return ask, nil
}

// WalletDappConfirm answers the ask as asked: it claims the request with
// the session key proven to the server, signs and sends what the dApp
// asked — the account's password when the ask says it is needed — and
// tells the dApp it is done.
func (s *Store) WalletDappConfirm(ctx context.Context, ask model.WalletDappAsk, password []byte) error {
	state, _ := ask.State.(*walletDappAskState)
	if state == nil {
		return errors.New("wallet: the dApp's ask is gone")
	}
	// An ask answered for is closed however it ends; a request the answer
	// failed on stays for the user to answer again.
	defer state.close()
	api, address, publicKey, ok := s.walletDappWallet()
	if !ok {
		return model.ErrWalletChatUnavailable
	}
	ctx, cancel, done := s.walletDappOperation(ctx)
	if cancel == nil {
		return model.ErrWalletChatUnavailable
	}
	defer func() { cancel(); done() }()

	// The signature's phrase: the one the open unlocked, or the password's.
	if len(state.secret.phrase) == 0 && ask.Password {
		if len(password) == 0 {
			return model.ErrWalletDappKeyNeeded
		}
		phrase, err := s.chatWalletPhrase(ctx, api, address, publicKey, password)
		if err != nil {
			return err
		}
		state.secret.phrase = phrase
		defer clear(phrase)
	}
	if !s.walletChatMu.TryLock() {
		return model.ErrWalletChatPending
	}
	defer s.walletChatMu.Unlock()

	// The request is claimed with the session key proven to the server, as
	// the connect's own challenge is: a claim another device took is not
	// ours to answer, and the server says so.
	challenge, err := api.WalletTonConnectRegisterKey(ctx, &tg.WalletTonConnectRegisterKeyRequest{
		SessionID: state.request.SessionID, ClientID: state.clientID,
	})
	if err != nil {
		return err
	}
	answer, err := state.engine.TonConnectChallenge(ctx, challenge.Challenge)
	if err != nil {
		return err
	}
	request := &tg.WalletTonConnectClaimRequestRequest{
		SessionID: state.request.SessionID, MsgID: state.request.MsgID,
		AppRequestID: state.decrypted.ID,
	}
	request.SetChallengeAnswer(answer)
	claimed, err := api.WalletTonConnectClaimRequest(ctx, request)
	if err != nil {
		return err
	}
	if !claimed {
		return errors.New("wallet: Telegram did not give the dApp's request to this device")
	}

	var body []byte
	switch ask.Kind {
	case wallet.TonConnectSendTransaction:
		result, boc, err := state.engine.SendTonConnectRequest(ctx, state.decrypted.Send, func(ctx context.Context, normal []byte) error {
			hash := sha256.Sum256(normal)
			randomID := int64(binary.LittleEndian.Uint64(hash[:8]))
			if randomID == 0 {
				randomID = 1
			}
			updates, err := api.WalletSendTransfer(ctx, &tg.WalletSendTransferRequest{DataNormal: normal, UserID: &tg.InputUserEmpty{}, RandomID: randomID})
			if err != nil {
				return err
			}
			_ = s.Handle(ctx, updates)
			var receipt string
			for _, update := range walletTransferUpdates(updates) {
				if sent, ok := update.(*tg.UpdateSentWalletTransaction); ok {
					next := model.WalletTransactionHash(sent.MsgHash)
					if sent.Gasless || next == "" || receipt != "" && receipt != next {
						return errors.New("wallet: invalid Telegram transfer receipt")
					}
					receipt = next
				}
			}
			if receipt == "" {
				return errors.New("wallet: Telegram did not return a transfer receipt")
			}
			return nil
		})
		if err != nil {
			return err
		}
		if result.Phase != "submitted" && result.Phase != "submissionUnknown" {
			return errors.New("wallet: the dApp's transfer did not settle")
		}
		body, err = state.engine.TonConnectSealSendSuccess(ctx, state.decrypted.ID, boc)
		if err != nil {
			return err
		}
		s.WalletRefresh()
	case wallet.TonConnectSignDataKind:
		if state.decrypted.SignData == nil {
			return errors.New("wallet: the dApp's ask is gone")
		}
		signed, err := state.engine.TonConnectSignDataRequest(ctx, state.kept, *state.decrypted.SignData, state.request.Domain, uint64(time.Now().Unix()))
		if err != nil {
			return err
		}
		body, err = state.engine.TonConnectSealSignDataSuccess(ctx, state.decrypted.ID, signed)
		if err != nil {
			return err
		}
	case wallet.TonConnectDisconnectKind:
		body, err = state.engine.TonConnectSealDisconnectSuccess(ctx, state.decrypted.ID)
		if err != nil {
			return err
		}
		s.walletDappForgetKey(ctx, state.request.SessionID)
	case wallet.TonConnectUnsupported:
		body, err = state.engine.TonConnectSealRequestError(ctx, state.decrypted.ID, state.decrypted.ErrorCode, state.decrypted.ErrorMessage)
		if err != nil {
			return err
		}
	default:
		return errors.New("wallet: the dApp's ask is of no kind this wallet answers")
	}
	if err := s.walletDappSubmit(ctx, api, state, body); err != nil {
		return err
	}
	s.walletDappAnswered(state.request.SessionID, state.request.MsgID)
	return nil
}

// WalletDappDecline refuses the ask: the dApp is answered with the
// protocol's own refusal, and the ask is done.
func (s *Store) WalletDappDecline(ctx context.Context, ask model.WalletDappAsk) error {
	state, _ := ask.State.(*walletDappAskState)
	if state == nil {
		return errors.New("wallet: the dApp's ask is gone")
	}
	defer state.close()
	api, _, _, ok := s.walletDappWallet()
	if !ok {
		return model.ErrWalletChatUnavailable
	}
	ctx, cancel, done := s.walletDappOperation(ctx)
	if cancel == nil {
		return model.ErrWalletChatUnavailable
	}
	defer func() { cancel(); done() }()

	// The refusal is sealed before the claim, as the refusal of a connect
	// is: it needs nothing but the session, and the claim — declined — is
	// what tells the server the request is answered.
	body, err := state.engine.TonConnectSealRequestError(ctx, state.decrypted.ID, wallet.TonConnectErrorUserDeclined, "User declined the request")
	if err != nil {
		return err
	}
	challenge, err := api.WalletTonConnectRegisterKey(ctx, &tg.WalletTonConnectRegisterKeyRequest{
		SessionID: state.request.SessionID, ClientID: state.clientID,
	})
	if err != nil {
		return err
	}
	answer, err := state.engine.TonConnectChallenge(ctx, challenge.Challenge)
	if err != nil {
		return err
	}
	request := &tg.WalletTonConnectClaimRequestRequest{
		SessionID: state.request.SessionID, MsgID: state.request.MsgID,
		AppRequestID: state.decrypted.ID,
	}
	request.SetChallengeAnswer(answer)
	request.SetDeclined(true)
	claimed, err := api.WalletTonConnectClaimRequest(ctx, request)
	if err != nil {
		return err
	}
	if !claimed {
		return errors.New("wallet: Telegram did not give the dApp's request to this device")
	}
	if err := s.walletDappSubmit(ctx, api, state, body); err != nil {
		return err
	}
	s.walletDappAnswered(state.request.SessionID, state.request.MsgID)
	return nil
}

// walletDappSubmit hands the sealed answer to the server, which relays it
// to the dApp.
func (s *Store) walletDappSubmit(ctx context.Context, api *tg.Client, state *walletDappAskState, body []byte) error {
	submitted, err := api.WalletTonConnectSubmitResponse(ctx, &tg.WalletTonConnectSubmitResponseRequest{
		SessionID: state.request.SessionID, MsgID: state.request.MsgID, Body: body, TraceID: state.request.traceID,
	})
	if err != nil {
		return err
	}
	if !submitted {
		return errors.New("wallet: Telegram refused the dApp's answer")
	}
	return nil
}

// walletDappAnswered drops the request from the list the user is shown,
// and rereads what waits after it.
func (s *Store) walletDappAnswered(sessionID int64, msgID int) {
	changed := false
	s.history.mu.Lock()
	requests := s.money.dappRequests[:0]
	for _, r := range s.money.dappRequests {
		if r.SessionID != sessionID || r.MsgID != msgID {
			requests = append(requests, r)
			changed = true
		}
	}
	s.money.dappRequests = requests
	s.history.mu.Unlock()
	if changed {
		s.changed()
	}
	s.pollWalletDapps()
}

// WalletDisconnectDapp ends the connection with the dApp: the dApp is
// told so with the session's own key, and the key the user kept for it
// goes with the connection. A session key not kept asks for the account's
// password.
func (s *Store) WalletDisconnectDapp(ctx context.Context, sessionID int64, password []byte) error {
	api, address, publicKey, ok := s.walletDappWallet()
	if !ok {
		return model.ErrWalletChatUnavailable
	}
	cache := s.historyCache()
	if cache == nil {
		return errors.New("wallet: account journal is unavailable")
	}
	ctx, cancel, done := s.walletDappOperation(ctx)
	if cancel == nil {
		return model.ErrWalletChatUnavailable
	}
	defer func() { cancel(); done() }()

	sessions, err := api.WalletTonConnectGetSessions(ctx)
	if err != nil {
		return err
	}
	var session *tg.TonConnectSession
	for i := range sessions.Sessions {
		if sessions.Sessions[i].ID == sessionID {
			session = &sessions.Sessions[i]
			break
		}
	}
	if session == nil || session.Closed {
		s.walletDappForgetKey(ctx, sessionID)
		s.pollWalletDapps()
		return nil
	}
	key, hasKey, err := s.walletDappSessionKey(ctx, sessionID)
	if err != nil {
		return err
	}
	var phrase []byte
	if !hasKey {
		if len(password) == 0 {
			return model.ErrWalletDappKeyNeeded
		}
		if phrase, err = s.chatWalletPhrase(ctx, api, address, publicKey, password); err != nil {
			return err
		}
		defer clear(phrase)
	}
	secret := &walletDappSecret{phrase: phrase, ref: "wallet:" + address + ":mnemonic"}
	defer secret.wipe()
	engine, err := wallet.NewEngine(ctx, wallet.Host{
		Provider: wallet.MainnetReadProvider{Telegram: wallet.ToncenterProvider{API: api}},
		Secrets:  secret, Journal: chatWalletJournal{ctx: ctx, cache: cache},
	})
	if err != nil {
		return err
	}
	defer func() {
		_ = engine.TonConnectDropSession(context.Background())
		_ = engine.Close(context.Background())
	}()
	if hasKey {
		if err := engine.TonConnectRestoreSession(ctx, key); err != nil {
			return err
		}
	} else {
		kept, err := walletDappKeptDescriptor(address, publicKey)
		if err != nil {
			return err
		}
		if _, _, err := engine.TonConnectDeriveSession(ctx, kept, session.DappClientID, session.Nonce); err != nil {
			return err
		}
	}
	// The disconnect event is sealed to the dApp under the event id the
	// server names for it, and the session is closed with it: the dApp
	// learns the wallet went, not that it stopped answering.
	next, err := api.WalletTonConnectNextEventID(ctx, sessionID)
	if err != nil {
		return err
	}
	body, err := engine.TonConnectSealDisconnectEvent(ctx, next.EventID)
	if err != nil {
		return err
	}
	closeRequest := &tg.WalletTonConnectCloseSessionRequest{SessionID: sessionID}
	closeRequest.SetBody(body)
	closed, err := api.WalletTonConnectCloseSession(ctx, closeRequest)
	if err != nil {
		return err
	}
	if !closed {
		return errors.New("wallet: Telegram refused to close the dApp's session")
	}
	s.walletDappForgetKey(ctx, sessionID)
	s.history.mu.Lock()
	var requests []*walletDappRequest
	for _, r := range s.money.dappRequests {
		if r.SessionID != sessionID {
			requests = append(requests, r)
		}
	}
	s.money.dappRequests = requests
	s.history.mu.Unlock()
	s.changed()
	s.pollWalletDapps()
	return nil
}

// WalletDappAbandon drops the ask without answering it.
func (s *Store) WalletDappAbandon(ask model.WalletDappAsk) {
	if state, ok := ask.State.(*walletDappAskState); ok {
		state.close()
	}
}

// pollWalletDapps rereads the connected dApps and the requests of theirs
// that wait: once the wallet stands ready, after a connect, on the
// server's own word of a session, and after a request is answered.
func (s *Store) pollWalletDapps() {
	if runtime.GOOS == "js" {
		// A page has no TON Connect yet (docs/BUILD_WEB.md, "The wallet"):
		// a request is left for the user's other clients to answer.
		return
	}
	c := s.history
	c.mu.Lock()
	w := &s.money
	// A wallet that is not ready has no dApps to ask of, and no requests:
	// the poll goes with the standing wallet, not with every refresh.
	if c.closing || w.api == nil || w.session.Err() != nil || !w.requested || w.dappPolling ||
		w.account.Account != model.WalletReady || w.account.Address == "" {
		c.mu.Unlock()
		return
	}
	w.dappPolling = true
	api, session := w.api, w.session
	c.mu.Unlock()
	s.history.wg.Go(func() {
		defer crash.Recover("wallet dApps", func(*crash.Panic) {
			// A dead poll is not a dead wallet: the next one — a refresh,
			// an update, an answer — tells the user whatever changed.
		})
		defer func() {
			s.history.mu.Lock()
			s.money.dappPolling = false
			s.history.mu.Unlock()
		}()
		ctx, cancel := context.WithTimeout(session, walletDappPollTimeout)
		defer cancel()
		sessions, err := api.WalletTonConnectGetSessions(ctx)
		if err != nil {
			return
		}
		known := map[string]*walletDappRequest{}
		s.history.mu.Lock()
		for _, r := range s.money.dappRequests {
			known[strconv.FormatInt(r.SessionID, 10)+"/"+strconv.Itoa(r.MsgID)] = r
		}
		s.history.mu.Unlock()
		var dapps []model.WalletDapp
		var requests []*walletDappRequest
		for i := range sessions.Sessions {
			session := &sessions.Sessions[i]
			if session.Closed || session.Closing || session.Pending || session.ClientID == "" {
				continue
			}
			manifest, _ := session.GetManifest()
			domain := walletConnectHost(manifest.URL)
			dapp := strings.TrimSpace(manifest.Name)
			if dapp == "" {
				dapp = domain
			}
			dapps = append(dapps, model.WalletDapp{
				SessionID: session.ID, Dapp: dapp, Domain: domain, Date: session.Date,
			})
			pending, err := api.WalletTonConnectGetPending(ctx, &tg.WalletTonConnectGetPendingRequest{})
			if err != nil {
				continue
			}
			now := time.Now().Unix()
			for i := range pending.Requests {
				request := &pending.Requests[i]
				key := strconv.FormatInt(session.ID, 10) + "/" + strconv.Itoa(request.MsgID)
				if r := known[key]; r != nil {
					requests = append(requests, r)
					continue
				}
				if int64(request.Expires) <= now {
					continue
				}
				topic, _ := request.GetTopic()
				trace, _ := request.GetTraceID()
				requests = append(requests, &walletDappRequest{
					WalletDappRequest: model.WalletDappRequest{
						SessionID: session.ID, MsgID: request.MsgID, Topic: topic,
						Dapp: dapp, Domain: domain, Expires: request.Expires,
					},
					body: request.Body, traceID: trace,
					dappClientID: session.DappClientID, nonce: session.Nonce,
				})
			}
		}
		s.history.mu.Lock()
		s.money.dapps = dapps
		s.money.dappRequests = requests
		s.history.mu.Unlock()
		s.changed()
	})
}
