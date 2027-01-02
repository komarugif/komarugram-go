// SPDX-License-Identifier: Unlicense OR MIT

package mockstore

import "komarugram/internal/messenger/model"

var (
	_ model.PeerColorSource = (*Store)(nil)
	_ model.ContactSource   = (*Store)(nil)
)

// demoColors are the colors the demo's people chose: one of the seven with
// a pattern, one with none, and one of Telegram's of three colors
// (help.getPeerColors), striped.
var demoColors = map[int64]model.PeerColor{
	2:  {Index: 5, Pattern: 1},
	9:  {Index: 3, Pattern: 2},
	12: {Index: 0},
	42: {Index: 8, Colors: []uint32{0x3391d4, 0x7ed3ff, 0xffd291}, DarkColors: []uint32{0x52bfff, 0x0b5494, 0x9e6b12}, Pattern: 3},
}

// PeerColor implements model.PeerColorSource.
func (s *Store) PeerColor(peer int64) (model.PeerColor, bool) {
	if peer == 8 {
		s.mu.Lock()
		defer s.mu.Unlock()
		if state := s.managed[peer]; state != nil {
			b := state.Style.Reply
			for _, o := range demoChannelPalette().Reply {
				if o.Color.Index == b.Index {
					c := o.Color
					c.Pattern = b.Pattern
					return c, true
				}
			}
		}
	}
	c, ok := demoColors[peer]
	return c, ok
}

// IsContact implements model.ContactSource: the demo's people with chats
// of their own are contacts, but Dmitry, whom a shared contact offers to
// add.
func (s *Store) IsContact(user int64) bool {
	if user == 9 {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, c := range s.chats {
		if c.ID == user {
			return c.Kind == model.KindUser
		}
	}
	return false
}
