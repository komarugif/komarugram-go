// SPDX-License-Identifier: Unlicense OR MIT

package mockstore

import "komarugram/internal/messenger/model"

var _ model.PeerColorSource = (*Store)(nil)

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
	c, ok := demoColors[peer]
	return c, ok
}
