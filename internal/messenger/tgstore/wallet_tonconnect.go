// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"runtime"
	"strconv"
	"strings"
	"time"

	"komarugram/internal/messenger/account"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/wallet"

	"github.com/gotd/td/tg"
)

// A dApp's TON Connect ask a page of the Mini Apps browser makes: the
// session lives on Telegram's server, which fetches the dApp's manifest,
// and the crypto — the session key derived from the wallet's phrase, the
// server's challenge opened, the connect event sealed — is the wallet
// engine's (internal/messenger/wallet). The flow is what tdesktop's
// wallet_ton_connect.cpp, Android's GramWalletTonConnect and WebK's
// tonConnect.ts do; the phrase is exported from the cloud backup with the
// account's password, as the transfers' own path does.

// The connect's own time: the manifest comes with the server's fetch of
// it, and the whole ask waits as long as a login's does.
const (
	walletConnectManifestWait = 20 * time.Second
	walletConnectPollEvery    = 500 * time.Millisecond
)

// walletConnectState is the store's half of a prompt: the session the
// server holds, the link's ask, and the wallet it would share.
type walletConnectState struct {
	link         model.WalletConnectLink
	sessionID    int64
	dappClientID string
	nonce        []byte
	domain       string
	address      string
	publicKey    []byte
	api          *tg.Client
}

// WalletConnectSession starts the dApp's connect: the session is created
// on the server, which fetches the dApp's manifest, and once it stands the
// prompt tells the user what they are asked to confirm. The manifest must
// be the one the link points at, as the official clients insist.
func (s *Store) WalletConnectSession(ctx context.Context, link model.WalletConnectLink) (model.WalletConnectPrompt, error) {
	prompt := model.WalletConnectPrompt{Dapp: link.ManifestURL}
	api, address, publicKey, err := s.walletConnectWallet(ctx)
	if err != nil {
		return prompt, err
	}
	created, err := api.WalletTonConnectCreateSession(ctx, &tg.WalletTonConnectCreateSessionRequest{
		DappClientID: link.DappClientID,
		ManifestURL:  link.ManifestURL,
	})
	if err != nil {
		return prompt, err
	}
	// The session is the store's until the prompt reaches the user: a
	// failure to bring it there closes it, the dApp not left waiting for
	// a wallet that is gone. Once the prompt is answered for, closing is
	// the caller's — the decline, or nothing, as the connect succeeded.
	abandon := func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, _ = api.WalletTonConnectCloseSession(ctx, &tg.WalletTonConnectCloseSessionRequest{
			SessionID: created.ID,
		})
	}
	session, err := s.walletConnectManifest(ctx, api, *created)
	if err != nil {
		abandon()
		return prompt, err
	}
	if !strings.EqualFold(session.DappClientID, link.DappClientID) {
		abandon()
		return prompt, errors.New("wallet: the server opened another dApp's session")
	}
	domain, err := walletConnectManifestDomain(link.ManifestURL, session)
	if err != nil {
		abandon()
		return prompt, err
	}
	if link.ProofPayload != "" && strings.TrimSuffix(strings.ToLower(domain), ".") == "telegram.org" {
		// The telegram.org proof domain is reserved for the wallet's own
		// import, as every client refuses it.
		abandon()
		return prompt, errors.New("wallet: the dApp asks for a proof this wallet never signs")
	}
	dapp := strings.TrimSpace(session.Manifest.Name)
	if dapp == "" {
		dapp = domain
	}
	friendly, _ := model.WalletAddressForms(address)
	keepAvailable := false
	if cache := s.historyCache(); cache != nil {
		keepAvailable = cache.Encrypted()
	}
	return model.WalletConnectPrompt{
		Dapp:    dapp,
		Domain:  domain,
		Address: friendly,
		Proof:   link.ProofPayload != "",
		KeepAvailable: keepAvailable,
		State: &walletConnectState{
			link: link, sessionID: session.ID, dappClientID: session.DappClientID,
			nonce: session.Nonce, domain: domain, address: address, publicKey: publicKey, api: api,
		},
	}, nil
}

// WalletConnectDecline closes the session behind a prompt the user refused
// or never answered. Nothing of the wallet is signed — the refusal has no
// password to sign with — but the dApp is not left waiting either: the
// session it polls is closed. A session already closed by the dApp or taken
// by another window is not an error worth telling.
func (s *Store) WalletConnectDecline(_ context.Context, prompt model.WalletConnectPrompt) error {
	state, _ := prompt.State.(*walletConnectState)
	if state == nil {
		return errors.New("wallet: the connect is gone")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_, err := state.api.WalletTonConnectCloseSession(ctx, &tg.WalletTonConnectCloseSessionRequest{
		SessionID: state.sessionID,
	})
	return err
}

// WalletConnectAnswer completes the prompt's connect: the wallet's phrase
// exported from the cloud backup with the password, the session key
// derived from it and proven to the server, and the connect event sealed
// to the dApp. An empty password refuses the connect: nothing is sent.
// KeepKey stores the session key in the account's encrypted database,
// for the requests the dApp then makes.
func (s *Store) WalletConnectAnswer(ctx context.Context, prompt model.WalletConnectPrompt, password []byte, keepKey bool) error {
	state, _ := prompt.State.(*walletConnectState)
	if state == nil {
		return errors.New("wallet: the connect is gone")
	}
	if len(password) == 0 {
		return nil
	}
	if !s.walletChatMu.TryLock() {
		return model.ErrWalletChatPending
	}
	defer s.walletChatMu.Unlock()

	// The answer is one wallet operation, as a transfer is: bound on the
	// wallet's session (a reconnect ends it) and held over by the store's
	// own lifetime (Close waits for it), the engine's first download
	// notwithstanding — the transfers' own operation, in wallet_chat.go.
	c := s.history
	c.mu.Lock()
	w := &s.money
	if c.closing || w.api == nil || w.session.Err() != nil {
		c.mu.Unlock()
		return model.ErrWalletChatUnavailable
	}
	c.wg.Add(1)
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	stop := context.AfterFunc(w.session, cancel)
	c.mu.Unlock()
	defer func() { stop(); cancel(); c.wg.Done() }()

	phrase, err := s.chatWalletPhrase(ctx, state.api, state.address, state.publicKey, password)
	if err != nil {
		return err
	}
	defer clear(phrase)
	cache := s.historyCache()
	if cache == nil {
		return errors.New("wallet: account journal is unavailable")
	}
	secret := &walletConnectSecret{phrase: phrase, ref: "wallet:" + state.address + ":mnemonic"}
	engine, err := wallet.NewEngine(ctx, wallet.Host{
		// The connect asks nothing of the provider and writes nothing
		// to the journal, but the engine's host is complete all the
		// same: the engine decides what it needs per operation, not
		// the client.
		Provider: wallet.MainnetReadProvider{Telegram: wallet.ToncenterProvider{API: state.api}},
		Secrets:  secret, Journal: chatWalletJournal{ctx: ctx, cache: cache},
	})
	if err != nil {
		return err
	}
	defer func() {
		_ = engine.TonConnectDropSession(ctx)
		_ = engine.Close(context.Background())
	}()

	// The engine's kept form of the wallet, the transfers' own. The
	// record id is the address — of the characters the engine takes —
	// and the secret reference is the one the engine binds to it: it
	// reads the phrase from the host under it.
	keyArray := make([]int, len(state.publicKey))
	for i, b := range state.publicKey {
		keyArray[i] = int(b)
	}
	kept, err := json.Marshal(map[string]any{
		"recordId": state.address, "address": state.address, "network": "mainnet", "publicKey": keyArray,
		"secretRef": map[string]string{"value": "wallet:" + state.address + ":mnemonic"},
	})
	if err != nil {
		return err
	}

	clientID, signingKey, err := engine.TonConnectDeriveSession(ctx, kept, state.dappClientID, state.nonce)
	if err != nil {
		return err
	}
	// A key that is not the wallet's own is not the wallet to connect: the
	// phrase exported was of another wallet, or the wallet's key changed.
	if !bytes.Equal(signingKey, state.publicKey) {
		return errors.New("wallet: the wallet's key changed since the connect was asked")
	}
	challenge, err := state.api.WalletTonConnectRegisterKey(ctx, &tg.WalletTonConnectRegisterKeyRequest{
		SessionID: state.sessionID,
		ClientID:  clientID,
	})
	if err != nil {
		return err
	}
	answer, err := engine.TonConnectChallenge(ctx, challenge.Challenge)
	if err != nil {
		return err
	}
	var proof *wallet.TonConnectProof
	if state.link.ProofPayload != "" {
		signed, err := engine.TonConnectSignProof(ctx, kept, state.domain, uint64(time.Now().Unix()), state.link.ProofPayload)
		if err != nil {
			return err
		}
		proof = &signed
	}
	acct, err := engine.TonConnectAccount(ctx, kept)
	if err != nil {
		return err
	}
	body, err := engine.TonConnectSeal(ctx, challenge.EventID, acct, proof, wallet.TonConnectDevice{
		Platform: walletConnectPlatform(),
		// The wallet tells the dApp of the client it lives in, as the
		// official Wallet does: Telegram's own name and version, the
		// client's platform.
		AppName:    "telegram",
		AppVersion: account.TDesktopVersion,
	})
	if err != nil {
		return err
	}
	accepted, err := state.api.WalletTonConnectSubmitConnectResult(ctx, &tg.WalletTonConnectSubmitConnectResultRequest{
		SessionID: state.sessionID, ChallengeAnswer: answer, Body: body, TraceID: state.link.TraceID,
	})
	if err != nil {
		return err
	}
	if !accepted {
		return errors.New("wallet: Telegram refused the connect's result")
	}
	// The session key the user chose to keep: the requests the dApp makes
	// are opened with it and no password. It lives in the account's
	// encrypted database, the one place a secret at rest belongs.
	if keepKey {
		persisted, err := engine.TonConnectExportSession(ctx)
		if err != nil {
			return err
		}
		cache := s.historyCache()
		if cache == nil {
			return errors.New("wallet: account journal is unavailable")
		}
		if err := cache.PutProtected(ctx, walletDappKeyPrefix+strconv.FormatInt(state.sessionID, 10), wallet.TonConnectSessionKey{
			Persisted:        persisted,
			DappClientID:     state.dappClientID,
			SigningPublicKey: state.publicKey,
			Address:          acct.Address,
			Network:          acct.Network,
		}); err != nil {
			return err
		}
	}
	// The dApp is connected: its requests, if any wait already, are read.
	s.pollWalletDapps()
	return nil
}

// walletConnectManifest waits for the server's fetch of the dApp's
// manifest: the session it answers stands ready for the user, or the
// manifest failed, or the session closed while it waited.
func (s *Store) walletConnectManifest(ctx context.Context, api *tg.Client, session tg.TonConnectSession) (tg.TonConnectSession, error) {
	deadline := time.Now().Add(walletConnectManifestWait)
	for {
		if session.Closed || session.Closing {
			return session, errors.New("wallet: the dApp's connect expired")
		}
		if code, ok := session.GetManifestError(); ok && code != 0 {
			if code == 3 {
				return session, errors.New("wallet: the dApp's manifest is invalid")
			}
			return session, errors.New("wallet: the dApp's manifest could not be fetched")
		}
		if manifest, ok := session.GetManifest(); ok && manifest.URL != "" {
			if session.ClientID != "" && !session.Pending {
				return session, errors.New("wallet: the dApp is connected already, on another device")
			}
			return session, nil
		}
		wait := walletConnectPollEvery
		if remaining := time.Until(deadline); remaining < wait {
			wait = remaining
		}
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return session, errors.New("wallet: the connect is gone")
		case <-timer.C:
		}
		if time.Now().After(deadline) {
			return session, errors.New("wallet: the dApp's manifest did not arrive")
		}
		request := &tg.WalletTonConnectGetPendingRequest{}
		request.SetSessionID(session.ID)
		pending, err := api.WalletTonConnectGetPending(ctx, request)
		if err != nil {
			return session, err
		}
		session = pending.Session
	}
}

// walletConnectManifestDomain checks the manifest the server fetched
// against the link: the same host, or the connect is not what it asked.
func walletConnectManifestDomain(manifestURL string, session tg.TonConnectSession) (string, error) {
	asked := walletConnectHost(manifestURL)
	if asked == "" {
		return "", errors.New("wallet: the connect link names no manifest host")
	}
	manifest, ok := session.GetManifest()
	if !ok {
		return "", errors.New("wallet: the dApp's manifest is missing")
	}
	if served := walletConnectHost(manifest.URL); served == "" || !strings.EqualFold(served, asked) {
		return "", errors.New("wallet: the dApp's manifest is not the one the link points at")
	}
	return asked, nil
}

// walletConnectHost is the https URL's host, lowercased; empty when the
// URL is not one a manifest lives at.
func walletConnectHost(raw string) string {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" || parsed.User != nil {
		return ""
	}
	return strings.ToLower(strings.TrimSuffix(parsed.Host, "."))
}

// walletConnectWallet answers the account's wallet: the API client to ask
// Telegram with, and the wallet's address and public key. The wallet's
// state is read when the user opens Money; a connect may come first, and
// the state is read for it then, and waited for.
func (s *Store) walletConnectWallet(ctx context.Context) (*tg.Client, string, []byte, error) {
	c := s.history
	asked := false
	deadline := time.Now().Add(walletReadTimeout)
	for {
		c.mu.Lock()
		w := &s.money
		if c.closing || w.api == nil || w.session.Err() != nil {
			c.mu.Unlock()
			return nil, "", nil, errors.New("wallet: the wallet is not open")
		}
		if w.account.Account == model.WalletReady && w.account.Address != "" {
			if w.recoveryKey == ([32]byte{}) {
				c.mu.Unlock()
				return nil, "", nil, errors.New("wallet: the wallet's key is not known")
			}
			publicKey := make([]byte, 32)
			copy(publicKey, w.recoveryKey[:])
			api, address := w.api, w.account.Address
			c.mu.Unlock()
			return api, address, publicKey, nil
		}
		if !asked && w.account.Account != model.WalletReady && !w.loading {
			asked = true
			w.requested = true
			s.readWalletStateLocked()
			c.mu.Unlock()
			continue
		}
		loading := w.loading
		c.mu.Unlock()
		if !loading {
			return nil, "", nil, errors.New("wallet: the wallet is not ready")
		}
		wait := walletConnectPollEvery
		if remaining := time.Until(deadline); remaining < wait {
			wait = remaining
		}
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, "", nil, errors.New("wallet: the connect is gone")
		case <-timer.C:
		}
		if time.Now().After(deadline) {
			return nil, "", nil, errors.New("wallet: the wallet is not ready")
		}
	}
}

// walletConnectPlatform is what the wallet tells the dApp of itself.
func walletConnectPlatform() string {
	switch runtime.GOOS {
	case "windows":
		return "windows"
	case "darwin":
		return "mac"
	case "linux":
		return "linux"
	}
	return "browser"
}

// walletConnectSecret is the wallet's phrase for the connect's engine: the
// phrase exported from the cloud backup, held for the length of the
// connect and no longer, given under the reference the engine reads it by.
type walletConnectSecret struct {
	phrase []byte
	ref    string
}

func (s *walletConnectSecret) Read(reason wallet.Reason, _, ref string) ([]byte, error) {
	if reason != wallet.ReasonDeriveTonConnectSessionKey && reason != wallet.ReasonSignTonConnectProof ||
		ref != s.ref || len(s.phrase) == 0 {
		return nil, wallet.ErrNoSecret
	}
	return s.phrase, nil
}
func (*walletConnectSecret) Store(string, []byte, bool) error { return wallet.ErrNoSecret }
func (*walletConnectSecret) Delete(string) error              { return wallet.ErrNoSecret }
