// SPDX-License-Identifier: Unlicense OR MIT

package tgcall

import (
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"math/big"

	"github.com/gotd/td/crypto"
)

// Exchange is one side of the Diffie-Hellman exchange that makes a call's key.
type Exchange struct {
	prime, secret *big.Int
	// Public is the value the other side is told.
	Public []byte
}

var errDH = errors.New("the call's key exchange is not safe")

// NewExchange chooses a secret in the group the server gave, whose random
// bytes are mixed into it.
func NewExchange(g int, prime, random []byte) (*Exchange, error) {
	p := new(big.Int).SetBytes(prime)
	if err := crypto.CheckDH(g, p); err != nil {
		return nil, errors.Join(errDH, err)
	}
	for {
		secret := make([]byte, KeySize)
		rand.Read(secret)
		for i := range min(len(secret), len(random)) {
			secret[i] ^= random[i]
		}
		s := new(big.Int).SetBytes(secret)
		public := new(big.Int).Exp(big.NewInt(int64(g)), s, p)
		if safe(public, p) {
			return &Exchange{prime: p, secret: s, Public: public.FillBytes(make([]byte, KeySize))}, nil
		}
	}
}

// Key is the key of the call, and its fingerprint, from what the other side
// told.
func (e *Exchange) Key(public []byte) (key []byte, fingerprint int64, err error) {
	p := new(big.Int).SetBytes(public)
	if len(public) > KeySize || !safe(p, e.prime) {
		return nil, 0, errDH
	}
	key = p.Exp(p, e.secret, e.prime).FillBytes(make([]byte, KeySize))
	sum := sha1.Sum(key)
	return key, int64(binary.LittleEndian.Uint64(sum[12:])), nil
}

// Commitment is what the caller tells of its public value before it knows the
// other's: with it, neither can choose a value to make the emoji match.
func Commitment(public []byte) []byte {
	sum := sha256.Sum256(public)
	return sum[:]
}

// safe reports whether a public value is as far from the ends of the group as
// Telegram asks for: 2^(2048-64).
func safe(v, prime *big.Int) bool {
	margin := new(big.Int).Lsh(big.NewInt(1), KeySize*8-64)
	return v.Cmp(margin) > 0 && v.Cmp(new(big.Int).Sub(prime, margin)) < 0
}
