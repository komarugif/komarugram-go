// SPDX-License-Identifier: Unlicense OR MIT

package wallet

import (
	"context"
	"encoding/json"
	"fmt"
)

// TON Connect is how a dApp a page of the Mini Apps browser asks for
// (fragment.com, gram.org) connects the wallet: the link the page opens
// names the dApp and what it wants of the wallet, Telegram's server carries
// the session and fetches the dApp's manifest, and the whole crypto — the
// session key derived from the wallet's signing key, the server's challenge
// opened, the connect event sealed to the dApp — is the engine's, through
// the module's ton_connect exports. The connect flow that uses these
// methods lives in the store (internal/messenger/tgstore).

// TonConnectAccount is the wallet's account material as a connect event
// tells the dApp: the address, the network, the wallet contract's StateInit
// and the public key.
type TonConnectAccount struct {
	Address         string `json:"address"`
	Network         string `json:"network"`
	WalletStateInit string `json:"walletStateInit"`
	PublicKey       []byte `json:"-"`
}

// TonConnectProof is a signed ownership proof of a connect: what the dApp
// asked to prove, and the signature of the key that signs now.
type TonConnectProof struct {
	Timestamp uint64
	Domain    string
	Payload   string
	Signature []byte
	// PublicKey is the key that signed; the account advertises it in place
	// of the anchor key.
	PublicKey []byte
}

// TonConnectDevice is what the wallet tells the dApp of itself in a connect
// event. Platform is one of the module's: iphone, ipad, android, windows,
// mac, linux, browser.
type TonConnectDevice struct {
	Platform   string
	AppName    string
	AppVersion string
}

// The connect's refusal, as the dApp hears it. The codes are the protocol's.
const (
	TonConnectUserDeclined    = "userDeclined"
	TonConnectManifestMissing = "manifestNotFound"
	TonConnectManifestInvalid = "manifestContent"
)

// tonBytes is a byte slice as the module's JSON carries it: an array of
// numbers, not the base64 string of encoding/json.
type tonBytes []byte

func (b *tonBytes) UnmarshalJSON(data []byte) error {
	var numbers []int
	if err := json.Unmarshal(data, &numbers); err != nil {
		return err
	}
	*b = make(tonBytes, len(numbers))
	for i, n := range numbers {
		if n < 0 || n > 255 {
			return fmt.Errorf("wallet: a byte array has %d in it", n)
		}
		(*b)[i] = byte(n)
	}
	return nil
}

func (b tonBytes) MarshalJSON() ([]byte, error) {
	numbers := make([]int, len(b))
	for i, v := range b {
		numbers[i] = int(v)
	}
	return json.Marshal(numbers)
}

// tonConnectAccountWire is the account as the module's answer carries it.
type tonConnectAccountWire struct {
	Address         string   `json:"address"`
	Network         string   `json:"network"`
	WalletStateInit string   `json:"walletStateInit"`
	PublicKey       tonBytes `json:"publicKey"`
}

func (a tonConnectAccountWire) account() TonConnectAccount {
	return TonConnectAccount{
		Address:         a.Address,
		Network:         a.Network,
		WalletStateInit: a.WalletStateInit,
		PublicKey:       a.PublicKey,
	}
}

// TonConnectAccount answers the account material of the wallet's kept
// descriptor, reading no secret: the connect window shows the address
// before the user is asked for anything.
func (e *Engine) TonConnectAccount(ctx context.Context, kept []byte) (TonConnectAccount, error) {
	if err := e.initLifecycle(ctx); err != nil {
		return TonConnectAccount{}, err
	}
	ptr, length, err := e.writeInput(kept)
	if err != nil {
		return TonConnectAccount{}, err
	}
	code, err := e.call(ctx, "shim_ton_connect_account", ptr, length)
	if err != nil {
		return TonConnectAccount{}, err
	}
	if code != 0 {
		return TonConnectAccount{}, fmt.Errorf("wallet: ton connect account: %s", e.diagnostic())
	}
	var wire tonConnectAccountWire
	if err := json.Unmarshal(e.result(), &wire); err != nil {
		return TonConnectAccount{}, err
	}
	return wire.account(), nil
}

// TonConnectDeriveSession derives the session key pair of one dApp session
// from the wallet's signing key — the protected secret is read through the
// host — and holds the session in the engine. It answers the session's
// public key, the wallet's client id in the connect, and the signing public
// key it was derived from, which the account must advertise.
func (e *Engine) TonConnectDeriveSession(ctx context.Context, kept []byte, dappClientID string, nonce []byte) (clientID string, signingKey []byte, err error) {
	if err := e.initLifecycle(ctx); err != nil {
		return "", nil, err
	}
	descriptor := json.RawMessage(kept)
	input, err := json.Marshal(struct {
		Descriptor   json.RawMessage `json:"descriptor"`
		DappClientID string          `json:"dappClientId"`
		Nonce        tonBytes        `json:"nonce"`
	}{descriptor, dappClientID, tonBytes(nonce)})
	if err != nil {
		return "", nil, err
	}
	var answer struct {
		ClientID   string   `json:"clientId"`
		SigningKey tonBytes `json:"signingPublicKey"`
	}
	if err := e.callJSON(ctx, "shim_ton_connect_derive_session", input, &answer); err != nil {
		return "", nil, err
	}
	return answer.ClientID, answer.SigningKey, nil
}

// TonConnectChallenge opens the server's challenge to the session key —
// the 104 bytes it sealed to the session under an ephemeral key — and
// answers the 32-byte proof of it.
func (e *Engine) TonConnectChallenge(ctx context.Context, challenge []byte) ([]byte, error) {
	input, err := json.Marshal(struct {
		Challenge tonBytes `json:"challenge"`
	}{tonBytes(challenge)})
	if err != nil {
		return nil, err
	}
	var answer struct {
		Answer tonBytes `json:"answer"`
	}
	if err := e.callJSON(ctx, "shim_ton_connect_challenge", input, &answer); err != nil {
		return nil, err
	}
	return answer.Answer, nil
}

// TonConnectSignProof signs the dApp's ownership proof challenge with the
// key that signs now, after the host's authentication.
func (e *Engine) TonConnectSignProof(ctx context.Context, kept []byte, domain string, timestamp uint64, payload string) (TonConnectProof, error) {
	if err := e.initLifecycle(ctx); err != nil {
		return TonConnectProof{}, err
	}
	descriptor := json.RawMessage(kept)
	input, err := json.Marshal(struct {
		Descriptor json.RawMessage `json:"descriptor"`
		Domain     string          `json:"domain"`
		Timestamp  uint64          `json:"timestamp"`
		Payload    string          `json:"payload"`
	}{descriptor, domain, timestamp, payload})
	if err != nil {
		return TonConnectProof{}, err
	}
	var signed struct {
		Signature tonBytes `json:"signature"`
		PublicKey tonBytes `json:"publicKey"`
	}
	if err := e.callJSON(ctx, "shim_ton_connect_sign_proof", input, &signed); err != nil {
		return TonConnectProof{}, err
	}
	return TonConnectProof{
		Timestamp: timestamp,
		Domain:    domain,
		Payload:   payload,
		Signature: signed.Signature,
		PublicKey: signed.PublicKey,
	}, nil
}

// TonConnectSeal seals the connect event to the dApp: the account — with
// the proof's public key when a proof was signed — the proof itself, and
// the device the wallet advertises.
func (e *Engine) TonConnectSeal(ctx context.Context, eventID int64, account TonConnectAccount, proof *TonConnectProof, device TonConnectDevice) ([]byte, error) {
	type proofWire struct {
		Timestamp uint64   `json:"timestamp"`
		Domain    string   `json:"domain"`
		Payload   string   `json:"payload"`
		Signature tonBytes `json:"signature"`
	}
	input := struct {
		EventID          int64                 `json:"eventId"`
		Account          tonConnectAccountWire `json:"account"`
		Proof            *proofWire            `json:"proof"`
		DevicePlatform   string                `json:"devicePlatform"`
		DeviceAppName    string                `json:"deviceAppName"`
		DeviceAppVersion string                `json:"deviceAppVersion"`
	}{
		EventID: eventID,
		Account: tonConnectAccountWire{
			Address:         account.Address,
			Network:         account.Network,
			WalletStateInit: account.WalletStateInit,
			PublicKey:       tonBytes(account.PublicKey),
		},
		DevicePlatform:   device.Platform,
		DeviceAppName:    device.AppName,
		DeviceAppVersion: device.AppVersion,
	}
	if proof != nil {
		input.Proof = &proofWire{
			Timestamp: proof.Timestamp,
			Domain:    proof.Domain,
			Payload:   proof.Payload,
			Signature: tonBytes(proof.Signature),
		}
		// The dApp verifies the proof with the key that signed it, and
		// the session signs with its current signing key, never with the
		// anchor key.
		input.Account.PublicKey = tonBytes(proof.PublicKey)
	}
	data, err := json.Marshal(input)
	if err != nil {
		return nil, err
	}
	var sealed struct {
		Body tonBytes `json:"body"`
	}
	if err := e.callJSON(ctx, "shim_ton_connect_seal", data, &sealed); err != nil {
		return nil, err
	}
	return sealed.Body, nil
}

// TonConnectSealError seals the refusal of the connect: the user's own, or
// the manifest's failure. The key is registered before it, so the refusal
// reaches the dApp.
func (e *Engine) TonConnectSealError(ctx context.Context, eventID int64, code, message string) ([]byte, error) {
	input, err := json.Marshal(struct {
		EventID int64  `json:"eventId"`
		Code    string `json:"code"`
		Message string `json:"message"`
	}{eventID, code, message})
	if err != nil {
		return nil, err
	}
	var sealed struct {
		Body tonBytes `json:"body"`
	}
	if err := e.callJSON(ctx, "shim_ton_connect_seal_error", input, &sealed); err != nil {
		return nil, err
	}
	return sealed.Body, nil
}

// TonConnectDropSession drops the derived session the engine holds; the
// key material is gone with it.
func (e *Engine) TonConnectDropSession(ctx context.Context) error {
	return e.callJSON(ctx, "shim_ton_connect_drop_session", nil, nil)
}
