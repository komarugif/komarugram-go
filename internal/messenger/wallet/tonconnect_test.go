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
