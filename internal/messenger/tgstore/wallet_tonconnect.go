// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"runtime"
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
	api, address, publicKey, err := s.walletConnectWallet()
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
	session, err := s.walletConnectManifest(ctx, api, *created)
	if err != nil {
		return prompt, err
	}
	if !strings.EqualFold(session.DappClientID, link.DappClientID) {
		return prompt, errors.New("wallet: the server opened another dApp's session")
	}
	domain, err := walletConnectManifestDomain(link.ManifestURL, session)
	if err != nil {
		return prompt, err
	}
	if link.ProofPayload != "" && strings.TrimSuffix(strings.ToLower(domain), ".") == "telegram.org" {
		// The telegram.org proof domain is reserved for the wallet's own
		// import, as every client refuses it.
		return prompt, errors.New("wallet: the dApp asks for a proof this wallet never signs")
	}
	dapp := strings.TrimSpace(session.Manifest.Name)
	if dapp == "" {
		dapp = domain
	}
	friendly, _ := model.WalletAddressForms(address)
	return model.WalletConnectPrompt{
		Dapp:    dapp,
		Domain:  domain,
		Address: friendly,
		Proof:   link.ProofPayload != "",
		State: &walletConnectState{
			link: link, sessionID: session.ID, dappClientID: session.DappClientID,
			nonce: session.Nonce, domain: domain, address: address, publicKey: publicKey, api: api,
		},
	}, nil
}

// WalletConnectAnswer completes the prompt's connect: the wallet's phrase
// exported from the cloud backup with the password, the session key
// derived from it and proven to the server, and the connect event sealed
// to the dApp. An empty password refuses the connect: nothing is sent.
func (s *Store) WalletConnectAnswer(ctx context.Context, prompt model.WalletConnectPrompt, password []byte) error {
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
		if time.Now().After(deadline) {
			return session, errors.New("wallet: the dApp's manifest did not arrive")
		}
		time.Sleep(walletConnectPollEvery)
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
func (s *Store) walletConnectWallet() (*tg.Client, string, []byte, error) {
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
		if !loading || time.Now().After(deadline) {
			return nil, "", nil, errors.New("wallet: the wallet is not ready")
		}
		time.Sleep(walletConnectPollEvery)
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
