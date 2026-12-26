// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"testing"

	"github.com/gotd/td/tg"
)

// peersStore is a store that knows a user (5), a bot (6), a basic group (7), and
// supergroups and channels of the kinds whose menus differ.
func peersStore(t *testing.T) *Store {
	t.Helper()
	s := testStore(t)
	s.rememberPeers([]tg.UserClass{
		&tg.User{ID: 1, Self: true, FirstName: "Me"}, &tg.User{ID: 5, AccessHash: 55, FirstName: "Ann"},
		&tg.User{ID: 6, AccessHash: 66, FirstName: "Bot", Bot: true}, &tg.User{ID: 9, AccessHash: 99, Deleted: true},
	}, []tg.ChatClass{
		&tg.Chat{ID: 7, Title: "Basic", Creator: true, Photo: &tg.ChatPhotoEmpty{}},
		&tg.Chat{ID: 8, Title: "Left", Left: true, Photo: &tg.ChatPhotoEmpty{}},
		&tg.Channel{ID: 10, AccessHash: 1, Title: "Private group", Megagroup: true, Photo: &tg.ChatPhotoEmpty{}},
		&tg.Channel{ID: 11, AccessHash: 1, Title: "Public group", Megagroup: true, Username: "public", Photo: &tg.ChatPhotoEmpty{}},
		&tg.Channel{ID: 12, AccessHash: 1, Title: "Forum", Megagroup: true, Forum: true, Photo: &tg.ChatPhotoEmpty{}},
		&tg.Channel{ID: 13, AccessHash: 1, Title: "Channel", Broadcast: true, Photo: &tg.ChatPhotoEmpty{}},
		&tg.Channel{ID: 14, AccessHash: 1, Title: "Own channel", Broadcast: true, Creator: true, Photo: &tg.ChatPhotoEmpty{}},
		&tg.Channel{ID: 15, AccessHash: 1, Title: "Not in it", Megagroup: true, Left: true, Photo: &tg.ChatPhotoEmpty{}},
	})
	return s
}

func superChat(id int64) int64 { return peerID(&tg.PeerChannel{ChannelID: id}) }
func basicChat(id int64) int64 { return peerID(&tg.PeerChat{ChatID: id}) }
