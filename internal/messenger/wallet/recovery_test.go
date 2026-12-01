// SPDX-License-Identifier: Unlicense OR MIT

package wallet

import (
	"bytes"
	"crypto/ecdh"
	"crypto/sha512"
	"encoding/base64"
	"encoding/hex"
	"os"
	"testing"
)

const recoveryVector = "abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon about"

func TestWalletRecoveryTdE2EVector(t *testing.T) {
	// The "simple_message" vector in TDLib 51743df,
	// tde2e/test/EncryptionTestVectors.h.
	secret, err := hex.DecodeString("f9fb473b9887e50ea38eef7380c82361432cd4b22c5f9b3700809990d8ed344c")
	if err != nil {
		t.Fatal(err)
	}
	encrypted, err := hex.DecodeString("967f5245b03e07ab7be6044174306a4af811e96708ae3ad2ab427aa5495508b1c319ca0353531c0a2921e307f2455856")
	if err != nil {
		t.Fatal(err)
	}
	plain := make([]byte, len(encrypted)-16+4)
	if err := openRecoveryMessage(plain, encrypted, secret); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(plain[plain[0]:len(plain)-4], []byte("Hello, World!")) {
		t.Fatal("the TDLib message was not decrypted")
	}
}

func TestWalletRecoveryTemporaryKeyPair(t *testing.T) {
	shares, err := NewRecoveryShares()
	if err != nil {
		t.Fatal(err)
	}
	defer shares.Clear()
	published, err := recoveryPeerKey(shares.PublicKey())
	if err != nil {
		t.Fatal(err)
	}
	if !published.Equal(shares.key.PublicKey()) {
		t.Fatal("the published Ed25519 key does not match the recipient's X25519 private key")
	}
}

func TestWalletRecoveryShares(t *testing.T) {
	// Python cryptography fixtures using the TdE2E domain-separated shared secret.
	const part1 = "Kay64UG8yvCyLhqU000LxzYeUm0L/hLIl5S8kyKWbddC9U9cHFRNq/xzTdp03NsqYe3QkN++vyssmEvYBr39PMB+Lyk+LCu7Fnr1z/ez60B8T05gz/0Q5iWiTucXqEYMJkICHKjcamReSGVs3k6NAX5IVMmGS9nROtsVqfhFayshiUwEJ3t0T94TOgKGLByrhwTbgbVuFXeC7tS5EFqpOwVBK603ZCgccEWTlrVwWPau21E4BjHP7dxdtGTO388g0aUG/ltk1iEctiKLtFKzOAmXVU3cM6VevdNbr4RfrvfD6FCrstd1BPKu0tfFNQDvBmqchZWMqzPPjfTJPSKCwCNkwJvbNzuA1yAGXXnqeMbXe1jI0nKziZ+hhMk/hHad"
	const part2 = "JUO5L/EJVRFHatyDadtt3JM2ZaEZeN2hQE7hBmypVZ1VvZMHT2nHJQs0JhB6ezRUzSi1aPe5HlnBcrYM87xdHg2CiQAYaA8mGcWLxMVOYmspmJ6NuM4IqjUTCd922DlzgNOShor60V5o/4bSJOm4h/40vfIxgcl71urKDr5aDEhMB/BTp6zGy45ddrj8LB1wSo7o74KLo2sDH0h+xDpqGqgA5ad+fguSzO3RyAb0z4MdLknpDN0XkFKqCYrUSYSokRM+ywcOzyV8yPDqznC4T5IUVnXjwBIpDpe3356+sZdByn/wyBc2EdUBNP1kyYC3qL+sIWDBavGFHkKHMdBUT8JS2mjbK28O8RP6ExBV9DlBFwYqjwSIbejpgULSG7qE"
	const shortPart = "Kay64UG8yvCyLhqU000LxzYeUm0L/hLIl5S8kyKWbdckV/nAJmZH4QuEHPve9HtJHjnFaA8xtWW4LlVtpJPc0zQV2YK2TLIfM/Tjj4A8X4yR4BwcQDRDGMqGO8v3NG9BBTMkoJtNjlATFEsdIpodqlqCn3kHnF4/aYiP6fWuMe29Ztig2COZSEGaW7E6Jlcn5XCxNKZeAynkw8tVw0A+dSo5BI1qyz3+1iAX/S98C01fjjtxvg1iU2DJLjfijUH1JxbWk+C5Lo9rkba7dVOAqw=="
	var seed [32]byte
	for i := range seed {
		seed[i] = byte(i)
	}
	hash := sha512.Sum512(seed[:])
	key, err := ecdh.X25519().NewPrivateKey(hash[:32])
	if err != nil {
		t.Fatal(err)
	}
	s := &RecoveryShares{key: key}
	defer s.Clear()
	for _, sample := range []string{part1, part2} {
		envelope, err := base64.StdEncoding.DecodeString(sample)
		if err != nil {
			t.Fatal(err)
		}
		envelope[32] ^= 1
		if s.Add(envelope) == nil {
			t.Fatal("accepted a modified message id")
		}
		envelope[32] ^= 1
		if err := s.Add(envelope); err != nil {
			t.Fatal(err)
		}
	}
	phrase, err := s.Phrase()
	if err != nil || !bytes.Equal(phrase, []byte(recoveryVector)) {
		t.Fatal("the two authenticated shares did not recover the fixture")
	}
	part, err := base64.StdEncoding.DecodeString(shortPart)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Add(part); err != RecoveryShareLength {
		t.Fatalf("mixed share lengths returned %v", err)
	}
	short := &RecoveryShares{key: key}
	defer short.Clear()
	if err := short.Add(part); err != nil {
		t.Fatal(err)
	}
	phrase, err = short.Phrase()
	if err != nil || !bytes.Equal(phrase, []byte(recoveryVector)) {
		t.Fatal("the shorter share with extra message padding did not recover the fixture")
	}
}

func TestWalletRecoveryIdentity(t *testing.T) {
	if testing.Short() {
		t.Skip("needs the wallet engine module")
	}
	if _, err := os.Stat(os.Getenv("KOMARUGRAM_WALLET_WASM")); err != nil {
		t.Skip("set KOMARUGRAM_WALLET_WASM to the pinned module fixture")
	}
	host := recoveryHost{}
	engine, err := NewEngine(t.Context(), Host{Provider: host, Secrets: host, Journal: host})
	if err != nil {
		t.Fatal(err)
	}
	defer engine.Close(t.Context())
	// The engine's public rotation vectors. Both phrases must derive the
	// same address with distinct active signing keys.
	base, signing, err := engine.recoveryIdentity(t.Context(), []byte(recoveryVector), false)
	if err != nil || hex.EncodeToString(signing) != "7952e94118f34607c75e23258dd9220d66ccac5a3ee074125c25068e8107bfbf" {
		t.Fatal("unrotated recovery identity could not be verified")
	}
	rotated := recoveryVector + " zoo zoo zoo zoo zoo zoo zoo zoo zoo zoo zoo wrong"
	address, signing, err := engine.recoveryIdentity(t.Context(), []byte(rotated), false)
	if err != nil || address == "" || address != base || hex.EncodeToString(signing) != "5d6320a0546c2df0908f0477e1ade79226faf854d041548f846b58872de5213e" {
		t.Fatal("rotated recovery identity could not be verified")
	}
}
