// SPDX-License-Identifier: Unlicense OR MIT

package secretchat

import (
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
	"math/big"
	"strings"

	mt "github.com/gotd/td/crypto"
	"github.com/gotd/td/tg"
)

var ErrExchange = errors.New("secret chat: invalid key exchange")

// Only the initiator needs to retain an exponent while the peer decides.
type offer struct {
	G                      int
	Prime, Private, Public []byte
}

func makeOffer(config tg.MessagesDhConfigClass) (offer, error) {
	c, ok := config.(*tg.MessagesDhConfig)
	if !ok || c == nil || len(c.P) != 256 || len(c.Random) != 256 {
		return offer{}, ErrExchange
	}
	p := new(big.Int).SetBytes(c.P)
	if mt.CheckDH(c.G, p) != nil {
		return offer{}, ErrExchange
	}
	g := big.NewInt(int64(c.G))
	private := make([]byte, 256)
	rand.Read(private)
	for j := range private {
		private[j] ^= c.Random[j]
	}
	public := new(big.Int).Exp(g, new(big.Int).SetBytes(private), p)
	if mt.CheckDHParams(p, g, public, public) != nil {
		clear(private)
		return offer{}, ErrExchange
	}
	return offer{G: c.G, Prime: c.P, Private: private, Public: public.Bytes()}, nil
}

func (o offer) shared(peer []byte) (mt.Key, error) {
	var key mt.Key
	if len(o.Private) != 256 || len(o.Prime) != 256 || len(o.Public) > 256 || len(peer) > 256 {
		return key, ErrExchange
	}
	p, g := new(big.Int).SetBytes(o.Prime), big.NewInt(int64(o.G))
	y := new(big.Int).SetBytes(peer)
	if mt.CheckDH(o.G, p) != nil || mt.CheckDHParams(p, g, new(big.Int).SetBytes(o.Public), y) != nil {
		return key, ErrExchange
	}
	new(big.Int).Exp(y, new(big.Int).SetBytes(o.Private), p).FillBytes(key[:])
	return key, nil
}

func fingerprint(k mt.Key) int64 {
	id := k.ID()
	return int64(binary.LittleEndian.Uint64(id[:]))
}

// Verification is the immutable visualization of the initial key for
// modern chats. It can leave the protocol layer. The key itself cannot.
type Verification [36]byte

func verification(key mt.Key) (v Verification) {
	a, b := sha1.Sum(key[:]), sha256.Sum256(key[:])
	copy(v[:16], a[:16])
	copy(v[16:], b[:20])
	return v
}

// Code follows Android's IdenticonActivity: the first 32 bytes, in four
// rows. The last four bytes are also represented in the image.
func (v Verification) Code() string {
	var s strings.Builder
	for i, b := range v[:32] {
		if i > 0 {
			switch {
			case i%8 == 0:
				s.WriteByte('\n')
			case i%4 == 0:
				s.WriteString("  ")
			default:
				s.WriteByte(' ')
			}
		}
		fmt.Fprintf(&s, "%02X", b)
	}
	return s.String()
}

func (v Verification) Image() *image.Paletted {
	palette := color.Palette{color.White, color.RGBA{0xd5, 0xe6, 0xf3, 255}, color.RGBA{0x2d, 0x57, 0x75, 255}, color.RGBA{0x2f, 0x99, 0xc9, 255}}
	img := image.NewPaletted(image.Rect(0, 0, 12, 12), palette)
	for n := range img.Pix {
		img.Pix[n] = (v[n/4] >> (2 * (n % 4))) & 3
	}
	return img
}
