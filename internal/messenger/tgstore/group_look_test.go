// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"errors"
	"testing"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"

	"komarugram/internal/messenger/model"
)

func TestGroupLook(t *testing.T) {
	ctx := t.Context()
	ch := &tg.Channel{ID: 33, AccessHash: 77, Megagroup: true, Level: 6, EmojiStatus: &tg.EmojiStatus{DocumentID: 41}}
	ch.SetAdminRights(tg.ChatAdminRights{ChangeInfo: true})
	color := &tg.PeerColor{}
	color.SetColor(4)
	color.SetBackgroundEmojiID(51)
	ch.SetProfileColor(color)
	full := &tg.ChannelFull{ID: 33, Stickerset: tg.StickerSet{ID: 11}, Emojiset: tg.StickerSet{ID: 12, Emojis: true, Title: "Shared"}}
	level := 6
	var styles, statuses, papers, packs int
	s, id := managedStore(t, ch, func(ctx context.Context, in bin.Encoder, out bin.Decoder) error {
		switch r := in.(type) {
		case *tg.ChannelsGetFullChannelRequest:
			*out.(*tg.MessagesChatFull) = tg.MessagesChatFull{FullChat: full, Chats: []tg.ChatClass{ch}}
		case *tg.HelpGetPeerProfileColorsRequest:
			out.(*tg.HelpPeerColorsBox).PeerColors = &tg.HelpPeerColors{Colors: []tg.HelpPeerColorOption{
				{ColorID: 4, Hidden: true, GroupMinLevel: 3, ChannelMinLevel: 9}, {ColorID: 5, Hidden: true}, {ColorID: 6, GroupMinLevel: 6, ChannelMinLevel: 1},
			}}
		case *tg.AccountGetDefaultBackgroundEmojisRequest, *tg.AccountGetChannelRestrictedStatusEmojisRequest:
			out.(*tg.EmojiListBox).EmojiList = &tg.EmojiList{DocumentID: []int64{51}}
		case *tg.AccountGetChannelDefaultEmojiStatusesRequest:
			out.(*tg.AccountEmojiStatusesBox).EmojiStatuses = &tg.AccountEmojiStatuses{Statuses: []tg.EmojiStatusClass{&tg.EmojiStatus{DocumentID: 41}}}
		case *tg.PremiumGetBoostsStatusRequest:
			out.(*tg.PremiumBoostsStatus).Level = level
		case *tg.ChannelsUpdateColorRequest:
			styles++
			if !r.ForProfile || r.Color != 6 || r.BackgroundEmojiID != 52 {
				t.Fatal(r)
			}
			return tgerr.New(400, "CHAT_NOT_MODIFIED")
		case *tg.ChannelsUpdateEmojiStatusRequest:
			statuses++
			if r.EmojiStatus.(*tg.EmojiStatus).DocumentID != 42 {
				t.Fatal(r)
			}
			return tgerr.New(400, "CHAT_NOT_MODIFIED")
		case *tg.MessagesSetChatWallPaperRequest:
			papers++
			if r.Settings.Emoticon != "🌷" {
				t.Fatal(r)
			}
			return tgerr.New(400, "CHAT_NOT_MODIFIED")
		case *tg.ChannelsSetEmojiStickersRequest:
			packs++
			if packs == 1 {
				if set := r.Stickerset.(*tg.InputStickerSetID); set.ID != 14 || set.AccessHash != 99 {
					t.Fatal(set)
				}
			} else if _, ok := r.Stickerset.(*tg.InputStickerSetEmpty); !ok {
				t.Fatal(r)
			}
			out.(*tg.BoolBox).Bool = &tg.BoolTrue{}
		default:
			t.Fatalf("unexpected group request %T", in)
		}
		return nil
	})
	s.boosts = boostConfigFrom(map[string]any{"group_emoji_stickers_level_min": 6.0, "group_emoji_status_level_min": 6.0, "group_profile_bg_icon_level_min": 2.0, "group_wallpaper_level_min": 6.0, "group_custom_wallpaper_level_min": 7.0})
	m, err := s.ChannelManage(ctx, id)
	if err != nil || !m.CanEditLook() || m.Level != 6 || m.Style.Status != 41 || m.Style.Profile != (model.ChannelColor{Index: 4, Pattern: 51}) || m.Limits.Pattern != 2 || m.Limits.EmojiPack != 6 || m.Limits.Status != 6 || m.Limits.CustomWallpaper != 7 || m.Limits.Wallpaper != 6 || m.EmojiSet.Ref.ID != 12 || m.CanSetStickers {
		t.Fatal(m, err)
	}
	pal, err := s.ChannelPalette(ctx, id)
	if err != nil || len(pal.Reply) != 0 || len(pal.Profile) != 2 || pal.Profile[0].Level != 3 || pal.Profile[1].Level != 6 {
		t.Fatal(pal, err)
	}
	style := model.ChannelStyle{Profile: model.ChannelColor{Index: 6, Pattern: 52}, Status: 42}
	if !errors.Is(s.SetChannelStyle(ctx, id, model.ReplyStyle, style, 0), model.ErrChatInaccessible) {
		t.Fatal("group accepted a reply style")
	}
	if err = s.SetChannelStyle(ctx, id, model.ProfileStyle, style, 6); err != nil {
		t.Fatal(err)
	}
	if err = s.SetChannelStyle(ctx, id, model.StatusStyle, style, 6); err != nil {
		t.Fatal(err)
	}
	if err = s.SetChannelWallpaper(ctx, id, model.WallpaperChoice{Theme: "🌷"}); err != nil {
		t.Fatal(err)
	}
	if err = s.SetChannelWallpaper(ctx, id, model.WallpaperChoice{Paper: &model.ChatWallpaper{ID: 1}}); err == nil {
		t.Fatal("allowed custom wallpaper below level")
	}
	set := model.GroupStickerSet{Title: "New", Ref: model.StickerSetRef{Type: "id", ID: 14, AccessHash: 99}}
	shared := func() model.GroupStickerSet {
		pack, edit := s.GroupEmoji(id)
		if !edit {
			t.Fatal("cannot edit emoji without can_set_stickers")
		}
		return pack
	}
	level = 5
	if err = s.SetGroupEmoji(ctx, id, set); err == nil || shared().Ref.ID != 12 {
		t.Fatal("lost set after boost level dropped", err)
	}
	level = 6
	if err = s.SetGroupEmoji(ctx, id, set); err != nil {
		t.Fatal(err)
	}
	s.rememberPeers(nil, []tg.ChatClass{ch})
	if got, _ := s.GroupStickers(id); got.Ref.ID != 11 || shared() != set {
		t.Fatal(got, shared())
	}
	msg := model.Message{Media: &model.MessageMedia{StickerSet: &set.Ref, PremiumKnown: true, Premium: true}}
	if err = s.Cache().Put(ctx, emojiKey(123), msg); err != nil {
		t.Fatal(err)
	}
	entities := []model.Entity{{Kind: model.EntityEmoji, DocumentID: 123}}
	if s.HidesCustomEmoji(id, 123) || !s.HidesCustomEmoji(5, 123) || s.localEmojiKinds(ctx, id, entities)[123] || !s.localEmojiKinds(ctx, 5, entities)[123] {
		t.Fatal("shared emoji availability leaked across chats")
	}
	level = 0
	if err = s.SetGroupEmoji(ctx, id, model.GroupStickerSet{}); err != nil || !s.HidesCustomEmoji(id, 123) {
		t.Fatal("removal", err)
	}
	if styles != 1 || statuses != 1 || papers != 1 || packs != 2 {
		t.Fatal(styles, statuses, papers, packs)
	}
	ch.SetAdminRights(tg.ChatAdminRights{InviteUsers: true})
	s.rememberPeers(nil, []tg.ChatClass{ch})
	if _, err = s.ChannelPalette(ctx, id); !errors.Is(err, model.ErrChatInaccessible) {
		t.Fatal(err)
	}
	for _, err := range []error{s.SetChannelStyle(ctx, id, model.ProfileStyle, style, 0), s.SetChannelWallpaper(ctx, id, model.WallpaperChoice{}), s.SetGroupEmoji(ctx, id, model.GroupStickerSet{})} {
		if !errors.Is(err, model.ErrChatInaccessible) {
			t.Fatal("rights revoked", err)
		}
	}
}
