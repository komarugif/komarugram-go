// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"errors"
	"testing"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/tg"

	"komarugram/internal/messenger/model"
)

func TestGroupStickerRequests(t *testing.T) {
	ch := &tg.Channel{ID: 33, AccessHash: 77, Megagroup: true}
	ch.SetAdminRights(tg.ChatAdminRights{ChangeInfo: true})
	full := &tg.ChannelFull{ID: 33, CanSetStickers: true, Stickerset: tg.StickerSet{ID: 11, AccessHash: 22, ShortName: "Old", Title: "Original", Count: 10}}
	writes := 0
	s, id := managedStore(t, ch, func(ctx context.Context, in bin.Encoder, out bin.Decoder) error {
		switch req := in.(type) {
		case *tg.ChannelsGetFullChannelRequest:
			*out.(*tg.MessagesChatFull) = tg.MessagesChatFull{FullChat: full, Chats: []tg.ChatClass{ch}}
		case *tg.ChannelsSetStickersRequest:
			source := req.Channel.(*tg.InputChannel)
			if source.ChannelID != 33 || source.AccessHash != 77 {
				t.Fatal(source)
			}
			writes++
			if writes == 1 {
				value := req.Stickerset.(*tg.InputStickerSetID)
				if value.ID != 12 || value.AccessHash != 23 {
					t.Fatal(value)
				}
			} else if _, ok := req.Stickerset.(*tg.InputStickerSetEmpty); !ok {
				t.Fatal(req)
			}
			out.(*tg.BoolBox).Bool = &tg.BoolTrue{}
		default:
			t.Fatalf("unexpected request %T", in)
		}
		return nil
	})
	ctx := t.Context()
	m, err := s.ChannelManage(ctx, id)
	if err != nil || !m.CanSetStickers || m.Stickers.Ref.ID != 11 || m.Stickers.Count != 10 {
		t.Fatal(m.Stickers, err)
	}
	set := model.GroupStickerSet{Title: "New", Ref: model.StickerSetRef{Type: "id", ID: 12, AccessHash: 23}}
	if err := s.SetGroupStickers(ctx, id, set); err != nil {
		t.Fatal(err)
	}
	s.rememberPeers(nil, []tg.ChatClass{ch})
	if got, can := s.GroupStickers(id); got != set || !can {
		t.Fatal(got, can)
	}
	if err := s.SetGroupStickers(ctx, id, model.GroupStickerSet{}); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.GroupStickers(id); got.Ref.ID != 0 {
		t.Fatal(got)
	}
	full.CanSetStickers = false
	m, err = s.ChannelManage(ctx, id)
	if err != nil || m.CanSetStickers {
		t.Fatal(err)
	}
	if err := s.SetGroupStickers(ctx, id, set); !errors.Is(err, model.ErrChatInaccessible) || writes != 2 {
		t.Fatal("write without permission", err, writes)
	}
	ch.SetAdminRights(tg.ChatAdminRights{})
	s.rememberPeers(nil, []tg.ChatClass{&tg.Channel{ID: 33, AccessHash: 77, Megagroup: true}})
	if got, can := s.GroupStickers(id); can || got.Ref.ID != 11 {
		t.Fatal("member lost the pack", can, got)
	}
}
