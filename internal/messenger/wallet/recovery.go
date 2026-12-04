// SPDX-License-Identifier: Unlicense OR MIT

package wallet

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/binary"
	"encoding/json"
	"errors"
	"math/big"
	"slices"

	"komarugram/internal/messenger/wasmmodule"
)

const (
	recoveryPartSize = 215
	recoveryPartType = 0x8b90dd08
)

var errRecovery = errors.New("wallet: recovery data could not be verified")

// RecoveryProblem identifies a local verification failure without retaining
// any bytes from the envelope or phrase.
type RecoveryProblem string

const (
	RecoveryEnvelope    RecoveryProblem = "ENVELOPE_SIZE"
	RecoveryPeer        RecoveryProblem = "HOLDER_KEY"
	RecoveryAuth        RecoveryProblem = "ENVELOPE_AUTH"
	RecoveryShare       RecoveryProblem = "SHARE_FORMAT"
	RecoveryShareLength RecoveryProblem = "SHARE_LENGTH_MISMATCH"
	RecoveryWords       RecoveryProblem = "MNEMONIC_FORMAT"
	RecoveryEngine      RecoveryProblem = "ENGINE_UNAVAILABLE"
	RecoveryDerivation  RecoveryProblem = "MNEMONIC_VERIFICATION"
)

func (p RecoveryProblem) Error() string { return string(p) }

// RecoveryShares opens the parts Telegram sends to a one-use key from the
// backup holders. Only the combined phrase leaves this object.
type RecoveryShares struct {
	key  *ecdh.PrivateKey
	pub  [ed25519.PublicKeySize]byte
	data [recoveryPartSize]byte
	size int
}

func NewRecoveryShares() (*RecoveryShares, error) {
	var seed [ed25519.SeedSize]byte
	defer clear(seed[:])
	if _, err := rand.Read(seed[:]); err != nil {
		return nil, err
	}
	private := ed25519.NewKeyFromSeed(seed[:])
	defer clear(private)
	hash := sha512.Sum512(seed[:])
	defer clear(hash[:])
	key, err := ecdh.X25519().NewPrivateKey(hash[:32])
	if err != nil {
		return nil, err
	}
	return &RecoveryShares{key: key, pub: [32]byte(private[ed25519.SeedSize:])}, nil
}

func (s *RecoveryShares) PublicKey() []byte { return s.pub[:] }

// Add opens a TdE2E encrypt_message_for_one envelope and combines its
// authenticated TL share with the shares received so far.
func (s *RecoveryShares) Add(envelope []byte) error {
	const headerSize = ed25519.PublicKeySize + aes.BlockSize
	const maxPlainSize = 4 + ((1 + recoveryPartSize + 3) &^ 3) + 255
	size := len(envelope) - headerSize
	if size <= 0 || size > maxPlainSize || size%aes.BlockSize != 0 || s.key == nil {
		return RecoveryEnvelope
	}
	peer, err := recoveryPeerKey(envelope[:len(s.pub)])
	if err != nil {
		return RecoveryPeer
	}
	raw, err := s.key.ECDH(peer)
	if err != nil {
		return RecoveryPeer
	}
	// TdE2E PrivateKey::compute_shared_secret (Keys.cpp) applies this
	// domain before the message encryption code derives its keys.
	secret := recoveryHMAC([]byte("tde2e_shared_secret"), raw)
	clear(raw)
	defer clear(secret)
	plain := make([]byte, size+4)
	defer clear(plain)
	if err := openRecoveryMessage(plain, envelope[len(s.pub):], secret[:32]); err != nil {
		return err
	}
	padding := int(plain[0])
	if padding < aes.BlockSize || padding > size-5 {
		return RecoveryShare
	}
	part := plain[padding:size]
	length := int(part[4])
	// TL uses a one-byte length for these shares and rounds the field
	// up to four bytes. Holders may return shorter, unpadded mnemonics.
	if binary.LittleEndian.Uint32(part) != recoveryPartType || length == 0 || length > recoveryPartSize ||
		len(part) != 4+((1+length+3)&^3) {
		return RecoveryShare
	}
	if s.size != 0 && s.size != length {
		return RecoveryShareLength
	}
	s.size = length
	for i, b := range part[5 : 5+length] {
		s.data[i] ^= b
	}
	return nil
}

// openRecoveryMessage verifies and opens a TdE2E message without additional
// data. Plain has four extra bytes for the authenticated zero length field.
func openRecoveryMessage(plain, encrypted, secret []byte) error {
	msgID, ciphertext := encrypted[:aes.BlockSize], encrypted[aes.BlockSize:]
	large := recoveryHMAC(secret, []byte("tde2e_encrypt_data"))
	defer clear(large)
	key := recoveryHMAC(large[:32], msgID)
	defer clear(key)
	block, err := aes.NewCipher(key[:32])
	if err != nil {
		return RecoveryAuth
	}
	cipher.NewCBCDecrypter(block, key[32:48]).CryptBlocks(plain[:len(ciphertext)], ciphertext)
	clear(plain[len(ciphertext):])
	mac := hmac.New(sha256.New, large[32:])
	mac.Write(plain)
	expected := mac.Sum(nil)
	defer clear(expected)
	if !hmac.Equal(msgID, expected[:aes.BlockSize]) {
		return RecoveryAuth
	}
	return nil
}

// Phrase returns a caller-owned copy of the recovered words. The caller
// clears it after use. Authentication of the wallet identity is separate.
func (s *RecoveryShares) Phrase() ([]byte, error) {
	words := bytes.Fields(s.data[:s.size])
	if len(words) != 12 && len(words) != 24 {
		return nil, RecoveryWords
	}
	return bytes.Join(words, []byte{' '}), nil
}

func (s *RecoveryShares) Clear() {
	clear(s.data[:])
	s.size = 0
	s.key = nil
}

func recoveryHMAC(key, input []byte) []byte {
	mac := hmac.New(sha512.New, key)
	mac.Write(input)
	return mac.Sum(nil)
}

// recoveryPeerKey converts the holder's compressed Ed25519 public key
// to an X25519 key. Only the public input goes through math/big.
func recoveryPeerKey(public []byte) (*ecdh.PublicKey, error) {
	p := new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), 255), big.NewInt(19))
	encoded := slices.Clone(public)
	sign := encoded[31] >> 7
	encoded[31] &= 0x7f
	slices.Reverse(encoded)
	y := new(big.Int).SetBytes(encoded)
	if y.Cmp(p) >= 0 {
		return nil, errRecovery
	}
	one := big.NewInt(1)
	y2 := new(big.Int).Mul(y, y)
	// x² = (y²-1) / (1+d*y²), with d = -121665/121666.
	denominator := new(big.Int).Mul(big.NewInt(121665), y2)
	denominator.Sub(big.NewInt(121666), denominator)
	if denominator.ModInverse(denominator, p) == nil {
		return nil, errRecovery
	}
	x2 := new(big.Int).Sub(y2, one)
	x2.Mul(x2, big.NewInt(121666)).Mul(x2, denominator).Mod(x2, p)
	if new(big.Int).ModSqrt(x2, p) == nil || x2.Sign() == 0 && sign != 0 {
		return nil, errRecovery
	}
	v := new(big.Int).Sub(one, y)
	if v.ModInverse(v, p) == nil {
		return nil, errRecovery
	}
	u := new(big.Int).Add(one, y)
	u.Mul(u, v).Mod(u, p).FillBytes(encoded)
	slices.Reverse(encoded)
	return ecdh.X25519().NewPublicKey(encoded)
}

// RecoveryIdentity uses the digest-pinned wallet engine to verify mnemonic
// checksums and derive public material. Nothing is written to a key store.
func RecoveryIdentity(ctx context.Context, phrase []byte, testnet bool) (address string, signing []byte, err error) {
	module := wasmmodule.GramWallet
	module.Env = "" // Use the same verified build even with a development override.
	host := recoveryHost{}
	engine, err := newEngine(ctx, Host{Provider: host, Secrets: host, Journal: host}, module)
	if err != nil {
		return "", nil, RecoveryEngine
	}
	defer engine.Close(context.Background())
	return engine.recoveryIdentity(ctx, phrase, testnet)
}

func (e *Engine) recoveryIdentity(ctx context.Context, phrase []byte, testnet bool) (string, []byte, error) {
	words := bytes.Fields(phrase)
	if len(words) != 12 && len(words) != 24 {
		return "", nil, RecoveryWords
	}
	if err := e.initLifecycle(ctx); err != nil {
		return "", nil, RecoveryEngine
	}
	network := "mainnet"
	if testnet {
		network = "testnet"
	}
	address, anchor, err := e.importRecovery(ctx, words, network)
	if err != nil || len(words) == 12 {
		return address, anchor, err
	}
	// The engine's descriptor carries the anchor key. For a rotated
	// mnemonic its second half derives the active signing key.
	_, signing, err := e.importRecovery(ctx, words[12:], network)
	return address, signing, err
}

func (e *Engine) importRecovery(ctx context.Context, words [][]byte, network string) (string, []byte, error) {
	// The engine accepts lowercase English words. Build its argument in
	// a byte buffer so the host can discard it immediately after the call.
	input := make([]byte, 0, recoveryPartSize+3*len(words)+128)
	input = append(input, `{"recordId":"reveal","network":"`...)
	input = append(input, network...)
	input = append(input, `","recoveryWords":[`...)
	defer func() { clear(input) }()
	for i, word := range words {
		if i != 0 {
			input = append(input, ',')
		}
		for _, ch := range word {
			if ch < 'a' || ch > 'z' {
				return "", nil, RecoveryWords
			}
		}
		input = append(input, '"')
		input = append(input, word...)
		input = append(input, '"')
	}
	input = append(input, ']', '}')
	var result struct {
		Address   string
		PublicKey []byte
	}
	ptr, length, err := e.writeInput(input)
	if err != nil {
		return "", nil, RecoveryEngine
	}
	defer func() {
		if memory, ok := e.module.Memory().Read(uint32(ptr), uint32(length)); ok {
			clear(memory)
		}
	}()
	status, err := e.call(ctx, "shim_import_wallet", ptr, length)
	if err != nil || status != 0 || json.Unmarshal(e.result(), &result) != nil || len(result.PublicKey) != ed25519.PublicKeySize {
		return "", nil, RecoveryDerivation
	}
	return result.Address, result.PublicKey, nil
}

type recoveryHost struct{}

func (recoveryHost) Perform(context.Context, Request) ([]byte, error) { return nil, errRecovery }
func (recoveryHost) Read(Reason, string, string) ([]byte, error)      { return nil, ErrNoSecret }
func (recoveryHost) Store(string, []byte, bool) error                 { return nil }
func (recoveryHost) Delete(string) error                              { return nil }
func (recoveryHost) Load(string, string) (JournalRecord, bool, error) {
	return JournalRecord{}, false, errRecovery
}
func (recoveryHost) CompareExchange(JournalMutation) (JournalResult, error) {
	return JournalResult{}, errRecovery
}
