// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"fmt"
	"testing"
	"time"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/tg"
)

// The color a peer chose is kept with it: one of the seven, a pattern
// alone (its id's color), Telegram's of index 7 and up once they are
// asked for, a collectible's; and whether a user is a contact.
func TestPeerColorsKept(t *testing.T) {
	s := testStore(t)
	s.history.api = composerAPI(func(in bin.Encoder) (bin.Encoder, error) {
		if _, ok := in.(*tg.HelpGetPeerColorsRequest); ok {
			return &tg.HelpPeerColors{Colors: []tg.HelpPeerColorOption{{ColorID: 8, Colors: &tg.HelpPeerColorSet{Colors: []int{0x3391d4, 0x7ed3ff}}, DarkColors: &tg.HelpPeerColorSet{Colors: []int{0x52bfff, 0x0b5494}}}}}, nil
		}
		return nil, fmt.Errorf("unexpected %T", in)
	})
	color := func(index int, pattern int64) *tg.PeerColor {
		c := &tg.PeerColor{}
		if index >= 0 {
			c.SetColor(index)
		}
		if pattern != 0 {
			c.SetBackgroundEmojiID(pattern)
		}
		return c
	}
	basic := &tg.User{ID: 1, Contact: true}
	basic.SetColor(color(5, 77))
	patternOnly := &tg.User{ID: 3}
	patternOnly.SetColor(color(-1, 78))
	striped := &tg.User{ID: 4}
	striped.SetColor(color(8, 0))
	collectible := &tg.User{ID: 6}
	collectible.SetColor(&tg.PeerColorCollectible{AccentColor: 0x112233, Colors: []int{0x445566}, BackgroundEmojiID: 79})
	s.rememberPeers([]tg.UserClass{basic, patternOnly, striped, collectible, &tg.User{ID: 9}}, nil)

	if c, ok := s.PeerColor(1); !ok || c.Index != 5 || c.Pattern != 77 {
		t.Fatalf("basic %+v %v", c, ok)
	}
	if c, ok := s.PeerColor(3); !ok || c.Index != 3 || c.Pattern != 78 {
		t.Fatalf("a pattern alone %+v %v", c, ok)
	}
	if _, ok := s.PeerColor(9); ok {
		t.Fatal("a user of no color has one")
	}
	if c, ok := s.PeerColor(6); !ok || len(c.Colors) != 2 || c.Colors[0] != 0x112233 || c.Pattern != 79 {
		t.Fatalf("collectible %+v %v", c, ok)
	}
	// Index 8 is Telegram's: its id's color until its colors come.
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
		if c, _ := s.PeerColor(4); len(c.Colors) == 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("Telegram's colors never came")
		}
	}
	if c, _ := s.PeerColor(4); c.Index != 8 || c.Colors[1] != 0x7ed3ff || c.DarkColors[0] != 0x52bfff {
		t.Fatalf("striped %+v", c)
	}
	if !s.IsContact(1) || s.IsContact(4) {
		t.Fatal("contacts mixed up")
	}
}
