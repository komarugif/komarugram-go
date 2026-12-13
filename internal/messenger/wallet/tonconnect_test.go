// SPDX-License-Identifier: Unlicense OR MIT

package wallet

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"komarugram/internal/messenger/model"

	"golang.org/x/crypto/nacl/box"
)

// TestTonConnectRoundTrip runs the TON Connect bindings against the module
// build the environment names (KOMARUGRAM_WALLET_WASM), the same build the
// client fetches: the account of the kept descriptor, the session derived
// from the wallet's signing key, the server's challenge — sealed to the
// session's public key right here, a NaCl box like the engine's — opened
// back, the ownership proof signed, the connect event sealed, and the
// refusal sealed after the session is dropped... refused.
func TestTonConnectRoundTrip(t *testing.T) {
	if testing.Short() {
		t.Skip("needs the wallet engine module")
	}
	if _, err := os.Stat(os.Getenv("KOMARUGRAM_WALLET_WASM")); err != nil {
		t.Skip("set KOMARUGRAM_WALLET_WASM to the module build")
	}
	host := Host{
		Provider: &fixtureProvider{},
		Secrets:  &mapSecrets{values: map[string][]byte{}},
		Journal:  &mapJournal{values: map[string]JournalRecord{}},
	}
	ctx := context.Background()
	engine, err := NewEngine(ctx, host)
	if err != nil {
		t.Fatal(err)
	}
	defer engine.Close(ctx)
	kept, _, err := engine.CreateWallet(ctx, "ton-connect-record")
	if err != nil {
		t.Fatal(err)
	}
	var descriptor struct {
		Address string `json:"address"`
	}
	if err := json.Unmarshal(kept, &descriptor); err != nil {
		t.Fatal(err)
	}

	// The account material asks for no secret. The account names the
	// address raw, the descriptor friendly.
	account, err := engine.TonConnectAccount(ctx, kept)
	if err != nil {
		t.Fatal(err)
	}
	_, raw := model.WalletAddressForms(descriptor.Address)
	if account.Address != raw || account.Network == "" ||
		account.WalletStateInit == "" || len(account.PublicKey) != 32 {
		t.Fatalf("account: %+v", account)
	}
	if reads := host.Secrets.(*mapSecrets).reads; len(reads) != 0 {
		t.Fatalf("the account read the secret: %v", reads)
	}

	// The session key pair, derived from the wallet's signing key. A wallet
	// that never rotated signs with the anchor key the account names.
	dappClientID := strings.Repeat("1b", 32)
	clientID, signingKey, err := engine.TonConnectDeriveSession(ctx, kept, dappClientID, []byte("the server's nonce"))
	if err != nil {
		t.Fatal(err)
	}
	if len(clientID) != 64 {
		t.Fatalf("client id: %q", clientID)
	}
	if !bytes.Equal(signingKey, account.PublicKey) {
		t.Fatalf("signing key %x is not the account's %x", signingKey, account.PublicKey)
	}
	if reason := host.Secrets.(*mapSecrets).reads; len(reason) != 1 || reason[0] != ReasonDeriveTonConnectSessionKey {
		t.Fatalf("the derive read the secret for %v", reason)
	}

	// The server's challenge: 32 bytes sealed to the session's public key
	// under an ephemeral key, as the server makes it. The engine opens it.
	session, err := hex.DecodeString(clientID)
	if err != nil || len(session) != 32 {
		t.Fatalf("client id: %q", clientID)
	}
	var peer [32]byte
	copy(peer[:], session)
	ephemeral, ephemeralPrivate, err := box.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	var boxNonce [24]byte
	if _, err := rand.Read(boxNonce[:]); err != nil {
		t.Fatal(err)
	}
	var secret [32]byte
	if _, err := rand.Read(secret[:]); err != nil {
		t.Fatal(err)
	}
	sealed := box.Seal(nil, secret[:], &boxNonce, &peer, ephemeralPrivate)
	challenge := make([]byte, 0, 32+len(sealed))
	challenge = append(challenge, ephemeral[:]...)
	challenge = append(challenge, boxNonce[:]...)
	challenge = append(challenge, sealed...)
	answer, err := engine.TonConnectChallenge(ctx, challenge)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(answer, secret[:]) {
		t.Fatalf("challenge answer: %x, want %x", answer, secret[:])
	}

	// The ownership proof of the dApp's challenge, signed by the same key.
	proof, err := engine.TonConnectSignProof(ctx, kept, "fragment.com", uint64(time.Now().Unix()), "tc-login:1:2:3")
	if err != nil {
		t.Fatal(err)
	}
	if len(proof.Signature) != 64 || !bytes.Equal(proof.PublicKey, signingKey) {
		t.Fatalf("proof: %+v", proof)
	}

	// The connect event, sealed to the dApp.
	body, err := engine.TonConnectSeal(ctx, 42, account, &proof, TonConnectDevice{
		Platform: "windows", AppName: "KomaruGram", AppVersion: "test",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(body) < 100 {
		t.Fatalf("connect event: %d bytes", len(body))
	}

	// The refusal of another connect, sealed just the same.
	refusal, err := engine.TonConnectSealError(ctx, 43, TonConnectUserDeclined, "User declined the request")
	if err != nil {
		t.Fatal(err)
	}
	if len(refusal) < 50 {
		t.Fatalf("refusal: %d bytes", len(refusal))
	}

	// The session dropped, its key material gone with it.
	if err := engine.TonConnectDropSession(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := engine.TonConnectChallenge(ctx, challenge); err == nil {
		t.Fatal("the dropped session still answers challenges")
	}
}

// TestTonConnectRequestRoundTrip runs the request direction against the
// module build the environment names: the session derived at the connect,
// its key kept by the host, the session restored from that key with no
// secret read, a sendTransaction and a signData request — sealed here, a
// NaCl box like the dApp's — decrypted and validated, the signData signed
// through the host's protected secret, and every answer sealed back and
// opened here as the dApp opens it.
func TestTonConnectRequestRoundTrip(t *testing.T) {
	if testing.Short() {
		t.Skip("needs the wallet engine module")
	}
	if _, err := os.Stat(os.Getenv("KOMARUGRAM_WALLET_WASM")); err != nil {
		t.Skip("set KOMARUGRAM_WALLET_WASM to the module build")
	}
	host := Host{
		Provider: &fixtureProvider{},
		Secrets:  &mapSecrets{values: map[string][]byte{}},
		Journal:  &mapJournal{values: map[string]JournalRecord{}},
	}
	ctx := context.Background()
	engine, err := NewEngine(ctx, host)
	if err != nil {
		t.Fatal(err)
	}
	defer engine.Close(ctx)
	kept, _, err := engine.CreateWallet(ctx, "ton-connect-request-record")
	if err != nil {
		t.Fatal(err)
	}
	account, err := engine.TonConnectAccount(ctx, kept)
	if err != nil {
		t.Fatal(err)
	}

	// The dApp's own key pair: the requests are sealed with it, and the
	// session's peer is its public key.
	dappPublic, dappPrivate, err := box.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	dappClientID := hex.EncodeToString(dappPublic[:])
	nonce := []byte("the request direction's nonce")
	clientID, signingKey, err := engine.TonConnectDeriveSession(ctx, kept, dappClientID, nonce)
	if err != nil {
		t.Fatal(err)
	}
	sessionPublic := make([]byte, 32)
	if decoded, err := hex.DecodeString(clientID); err != nil || len(decoded) != 32 {
		t.Fatalf("client id: %q", clientID)
	} else {
		copy(sessionPublic, decoded)
	}
	// The key the host keeps, and the session restored from it, reading no
	// protected secret: only the wallet's derivation may ask for one.
	persisted, err := engine.TonConnectExportSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := engine.TonConnectDropSession(ctx); err != nil {
		t.Fatal(err)
	}
	reads := len(host.Secrets.(*mapSecrets).reads)
	if err := engine.TonConnectRestoreSession(ctx, TonConnectSessionKey{
		Persisted: persisted, DappClientID: dappClientID,
		SigningPublicKey: signingKey, Address: account.Address, Network: account.Network,
	}); err != nil {
		t.Fatal(err)
	}
	if reads = len(host.Secrets.(*mapSecrets).reads); reads != 1 {
		t.Fatalf("the restore read the secret %d times", reads)
	}

	// seal seals one request the way the dApp does: a NaCl box to the
	// session's public key, nonce first.
	seal := func(request string) []byte {
		t.Helper()
		var boxNonce [24]byte
		if _, err := rand.Read(boxNonce[:]); err != nil {
			t.Fatal(err)
		}
		var session [32]byte
		copy(session[:], sessionPublic)
		return append(boxNonce[:], box.Seal(nil, []byte(request), &boxNonce, &session, dappPrivate)...)
	}
	open := func(body []byte) string {
		t.Helper()
		if len(body) < 24 {
			t.Fatalf("sealed answer too short: %d", len(body))
		}
		var boxNonce [24]byte
		copy(boxNonce[:], body[:24])
		var session [32]byte
		copy(session[:], sessionPublic)
		opened, ok := box.Open(nil, body[24:], &boxNonce, &session, dappPrivate)
		if !ok {
			t.Fatal("the dApp cannot open the answer")
		}
		return string(opened)
	}
	now := uint64(time.Now().Unix())

	// A sendTransaction the dApp asks: one message, the wallet's own
	// address and network, valid for an hour. The message addresses are
	// TEP-2 friendly ones, as a dApp sends them.
	friendly, _ := model.WalletAddressForms(account.Address)
	params, err := json.Marshal(map[string]any{
		"valid_until": now + 3600, "network": account.Network, "from": friendly,
		"messages": []map[string]string{{"address": friendly, "amount": "1000000"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	envelope, err := json.Marshal(map[string]any{
		"method": "sendTransaction", "params": []string{string(params)}, "id": "7",
	})
	if err != nil {
		t.Fatal(err)
	}
	decrypted, err := engine.TonConnectDecryptRequest(ctx, seal(string(envelope)), now)
	if err != nil {
		t.Fatal(err)
	}
	if decrypted.Kind != TonConnectSendTransaction || decrypted.ID != "7" ||
		decrypted.Method != "sendTransaction" || decrypted.RequestID == nil || *decrypted.RequestID != 7 {
		t.Fatalf("send transaction: %+v", decrypted)
	}
	var send struct {
		OperationID string `json:"operationId"`
		Intent      struct {
			Messages []map[string]any `json:"messages"`
		} `json:"intent"`
	}
	if err := json.Unmarshal(decrypted.Send, &send); err != nil {
		t.Fatal(err)
	}
	if send.OperationID != "ton-connect:"+clientID+":7" || len(send.Intent.Messages) != 1 ||
		send.Intent.Messages[0]["destination"] != friendly {
		t.Fatalf("send request: %s", decrypted.Send)
	}

	// The answer of an accepted sendTransaction, opened by the dApp.
	body, err := engine.TonConnectSealSendSuccess(ctx, "7", "te6ccgEBAQEAAgAAAA==")
	if err != nil {
		t.Fatal(err)
	}
	if answer := open(body); !strings.Contains(answer, `"result":"te6ccgEBAQEAAgAAAA=="`) || !strings.Contains(answer, `"id":"7"`) {
		t.Fatalf("send answer: %s", answer)
	}

	// A signData the dApp asks, decrypted to its payload.
	signDataParams, err := json.Marshal(map[string]any{
		"type": "text", "text": "Sign this, said the dApp", "network": account.Network, "from": account.Address,
	})
	if err != nil {
		t.Fatal(err)
	}
	envelope, err = json.Marshal(map[string]any{
		"method": "signData", "params": []string{string(signDataParams)}, "id": "21",
	})
	if err != nil {
		t.Fatal(err)
	}
	decrypted, err = engine.TonConnectDecryptRequest(ctx, seal(string(envelope)), now)
	if err != nil {
		t.Fatal(err)
	}
	if decrypted.Kind != TonConnectSignDataKind || decrypted.ID != "21" || decrypted.SignData == nil {
		t.Fatalf("sign data: %+v", decrypted)
	}
	if decrypted.SignData.Payload.Kind != "text" || decrypted.SignData.Payload.Text != "Sign this, said the dApp" ||
		decrypted.SignData.Network != account.Network || decrypted.SignData.From != account.Address {
		t.Fatalf("sign data payload: %+v", decrypted.SignData)
	}
	// The signature, through the host's protected secret.
	signed, err := engine.TonConnectSignDataRequest(ctx, kept, *decrypted.SignData, "dapp.example", now)
	if err != nil {
		t.Fatal(err)
	}
	if len(signed.Signature) != 64 || !bytes.Equal(signed.PublicKey, signingKey) || signed.Domain != "dapp.example" {
		t.Fatalf("signed data: %+v", signed)
	}
	if reason := host.Secrets.(*mapSecrets).reads; len(reason) != 2 || reason[1] != ReasonSignTonConnectData {
		t.Fatalf("the sign read the secret for %v", reason)
	}
	body, err = engine.TonConnectSealSignDataSuccess(ctx, "21", signed)
	if err != nil {
		t.Fatal(err)
	}
	answer := open(body)
	for _, part := range []string{`"id":"21"`, `"signature"`, `"timestamp"`, `"domain":"dapp.example"`} {
		if !strings.Contains(answer, part) {
			t.Fatalf("sign data answer misses %s: %s", part, answer)
		}
	}

	// A disconnect the dApp asked, answered with an empty result.
	body, err = engine.TonConnectSealDisconnectSuccess(ctx, "22")
	if err != nil {
		t.Fatal(err)
	}
	if answer = open(body); !strings.Contains(answer, `"id":"22"`) || strings.Contains(answer, `"error"`) {
		t.Fatalf("disconnect answer: %s", answer)
	}

	// A refusal, sealed and opened as the protocol's error.
	body, err = engine.TonConnectSealRequestError(ctx, "7", TonConnectErrorUserDeclined, "User declined the transaction")
	if err != nil {
		t.Fatal(err)
	}
	if answer = open(body); !strings.Contains(answer, `"id":"7"`) ||
		!strings.Contains(answer, `"code":300`) ||
		!strings.Contains(answer, "User declined the transaction") {
		t.Fatalf("refusal: %s", answer)
	}
}
