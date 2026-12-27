// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"testing"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/telegram"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"

	"komarugram/internal/messenger/model"
	"komarugram/pkg/middlewares/readonly"
)

func managedStore(t *testing.T, channel *tg.Channel, invoke telegram.InvokeFunc) (*Store, int64) {
	t.Helper()
	s := testStore(t)
	s.rememberPeers(nil, []tg.ChatClass{channel})
	s.history.mu.Lock()
	s.history.api = tg.NewClient(invoke)
	s.history.mu.Unlock()
	return s, peerID(&tg.PeerChannel{ChannelID: channel.ID})
}

func TestChannelManage(t *testing.T) {
	ch := &tg.Channel{ID: 20, Broadcast: true, Title: "A", AccessHash: 50}
	ch.SetAdminRights(tg.ChatAdminRights{InviteUsers: true})
	s, id := managedStore(t, ch, func(ctx context.Context, in bin.Encoder, out bin.Decoder) error {
		// Only the owner is told of the links of every admin.
		if r, ok := in.(*tg.MessagesGetExportedChatInvitesRequest); ok && readonly.Reads("messages.getExportedChatInvites") {
			if _, self := r.AdminID.(*tg.InputUserSelf); !self || r.Revoked {
				t.Fatal(r)
			}
			out.(*tg.MessagesExportedChatInvites).Count = 4
			return nil
		}
		if _, ok := in.(*tg.ChannelsGetFullChannelRequest); !ok || !readonly.Reads("channels.getFullChannel") {
			t.Fatal(in)
		}
		*out.(*tg.MessagesChatFull) = tg.MessagesChatFull{FullChat: &tg.ChannelFull{ID: 20, ParticipantsCount: 30}, Chats: []tg.ChatClass{ch}}
		return nil
	})
	s.rememberPeers(nil, []tg.ChatClass{&tg.Channel{ID: 20, Min: true, Broadcast: true}})
	if !s.CanManage(id) {
		t.Fatal("lost rights after min")
	}
	m, err := s.ChannelManage(context.Background(), id)
	if err != nil || m.Members != 30 || m.Links != 4 || !m.Can(model.AdminAdd) || m.Can(model.AdminInfo) {
		t.Fatal(m, err)
	}
	for _, v := range []*tg.Channel{{ID: 20, Broadcast: true}, {ID: 20, Creator: true, Megagroup: true}, {ID: 20, Broadcast: true, Creator: true, Monoforum: true}} {
		s.rememberPeers(nil, []tg.ChatClass{v})
		if s.CanManage(id) {
			t.Fatal("unexpected access")
		}
	}
}

func TestChannelSave(t *testing.T) {
	var calls int
	ch := &tg.Channel{ID: 20, Creator: true, Broadcast: true}
	s, id := managedStore(t, ch, func(ctx context.Context, in bin.Encoder, out bin.Decoder) error {
		calls++
		switch r := in.(type) {
		case *tg.ChannelsEditTitleRequest:
			if r.Title != "new" {
				t.Fatal(r)
			}
			return tgerr.New(400, "CHAT_TITLE_NOT_MODIFIED")
		case *tg.MessagesEditChatAboutRequest:
			if r.About != "text" {
				t.Fatal(r)
			}
			return tgerr.New(400, "CHAT_ABOUT_NOT_MODIFIED")
		case *tg.PremiumGetBoostsStatusRequest:
			out.(*tg.PremiumBoostsStatus).Level = 3
			return nil
		case *tg.ChannelsToggleAutotranslationRequest:
			if !r.Enabled {
				t.Fatal(r)
			}
		case *tg.ChannelsToggleSignaturesRequest:
			if !r.SignaturesEnabled || !r.ProfilesEnabled {
				t.Fatal(r)
			}
		default:
			t.Fatal(in)
		}
		return tgerr.New(400, "CHAT_NOT_MODIFIED")
	})
	b := model.ChannelManage{Title: "new", About: "text", AutoTranslation: true, Signatures: true, SignatureProfiles: true}
	for _, k := range []model.ChannelEdit{model.ChannelTitle, model.ChannelAbout, model.ChannelTranslation, model.ChannelSignatures} {
		if err := s.SaveChannel(t.Context(), id, k, b); err != nil {
			t.Fatal(err)
		}
	}
	ch.Creator = false
	ch.SetAdminRights(tg.ChatAdminRights{InviteUsers: true})
	s.rememberPeers(nil, []tg.ChatClass{ch})
	if s.SaveChannel(t.Context(), id, model.ChannelTitle, b) == nil || calls != 5 {
		t.Fatal(calls)
	}
}

func TestChannelType(t *testing.T) {
	ch := &tg.Channel{ID: 5, Creator: true, Broadcast: true}
	s, id := managedStore(t, ch, func(ctx context.Context, in bin.Encoder, out bin.Decoder) error {
		switch r := in.(type) {
		case *tg.ChannelsCheckUsernameRequest:
			return tgerr.New(400, r.Username)
		case *tg.ChannelsUpdateUsernameRequest:
			if r.Username != "" {
				t.Fatal(r)
			}
			return tgerr.New(400, "USERNAME_NOT_MODIFIED")
		case *tg.ChannelsToggleJoinRequestRequest:
			if !r.ApplyToInvites || r.GuardBot != nil || !r.Enabled {
				t.Fatal(r)
			}
		case *tg.MessagesToggleNoForwardsRequest:
			if !r.Enabled {
				t.Fatal(r)
			}
		case *tg.ChannelsDeactivateAllUsernamesRequest:
		default:
			t.Fatal(in)
		}
		return tgerr.New(400, "CHAT_NOT_MODIFIED")
	})
	for key, want := range map[string]error{"CHANNELS_ADMIN_PUBLIC_TOO_MUCH": model.ErrPublicLimit, "CHANNEL_PUBLIC_GROUP_NA": model.ErrPublicDisabled, "USERNAME_PURCHASE_AVAILABLE": model.ErrNameForSale, "USERNAME_OCCUPIED": model.ErrUsernameTaken, "USERNAME_INVALID": model.ErrUsernameInvalid} {
		if got := s.CheckChannelName(t.Context(), id, key); got != want {
			t.Fatal(key, got)
		}
	}
	for _, k := range []model.ChannelEdit{model.ChannelDeactivate, model.ChannelUsername, model.ChannelProtect, model.ChannelJoin} {
		if err := s.SaveChannel(t.Context(), id, k, model.ChannelManage{NoForwards: true, JoinRequest: true, ApplyToInvites: true}); err != nil {
			t.Fatal(err)
		}
	}
}

func TestChannelDirect(t *testing.T) {
	ch := &tg.Channel{ID: 30, Creator: true, Broadcast: true, BroadcastMessagesAllowed: true, LinkedMonoforumID: 31, SendPaidMessagesStars: 50}
	var price []int64
	s, id := managedStore(t, ch, func(ctx context.Context, in bin.Encoder, out bin.Decoder) error {
		switch r := in.(type) {
		case *tg.MessagesGetAdminsWithInvitesRequest:
			return nil
		case *tg.ChannelsGetFullChannelRequest:
			*out.(*tg.MessagesChatFull) = tg.MessagesChatFull{FullChat: &tg.ChannelFull{ID: 30}, Chats: []tg.ChatClass{ch, &tg.Channel{ID: 31, Monoforum: true, SendPaidMessagesStars: 17}}}
			return nil
		case *tg.ChannelsUpdatePaidMessagesPriceRequest:
			if r.BroadcastMessagesAllowed != (r.SendPaidMessagesStars >= 0) || r.Channel.(*tg.InputChannel).ChannelID != 30 {
				t.Fatal(r)
			}
			price = append(price, r.SendPaidMessagesStars)
		default:
			t.Fatal(in)
		}
		return tgerr.New(400, "CHAT_NOT_MODIFIED")
	})
	b, err := s.ChannelManage(t.Context(), id)
	if err != nil || !b.Direct.Enabled || b.Direct.Price != 17 {
		t.Fatal(b, err)
	}
	for _, d := range []model.ChannelMessages{{}, {Enabled: true}, {Enabled: true, Price: 6}} {
		b.Direct = d
		if err := s.SaveChannel(t.Context(), id, model.ChannelDirect, b); err != nil {
			t.Fatal(err)
		}
	}
	if len(price) != 3 || price[0] != -1 || price[1] != 0 || price[2] != 6 {
		t.Fatal(price)
	}
}

func TestChannelDiscussion(t *testing.T) {
	ch := &tg.Channel{ID: 30, Creator: true, Broadcast: true}
	group := &tg.Channel{ID: 42, Creator: true, Megagroup: true, AccessHash: 51}
	s, id := managedStore(t, ch, func(ctx context.Context, in bin.Encoder, out bin.Decoder) error {
		switch r := in.(type) {
		case *tg.ChannelsGetGroupsForDiscussionRequest:
			if !readonly.Reads("channels.getGroupsForDiscussion") {
				t.Fatal(in)
			}
			out.(*tg.MessagesChatsBox).Chats = &tg.MessagesChats{Chats: []tg.ChatClass{group}}
			return nil
		case *tg.ChannelsGetFullChannelRequest:
			*out.(*tg.MessagesChatFull) = tg.MessagesChatFull{FullChat: &tg.ChannelFull{ID: 42, HiddenPrehistory: true}, Chats: []tg.ChatClass{group}}
			return nil
		case *tg.ChannelsTogglePreHistoryHiddenRequest:
			if r.Enabled || r.Channel.(*tg.InputChannel).ChannelID != 42 {
				t.Fatal(r)
			}
		case *tg.ChannelsSetDiscussionGroupRequest:
			if r.Group.(*tg.InputChannel).AccessHash != 51 {
				t.Fatal(r)
			}
		default:
			t.Fatal(in)
		}
		return tgerr.New(400, "CHAT_NOT_MODIFIED")
	})
	list, err := s.DiscussionGroups(t.Context(), id)
	if err != nil || len(list) != 1 {
		t.Fatal(err)
	}
	g, err := s.DiscussionDetails(t.Context(), id, list[0])
	if err != nil || !g.Hidden {
		t.Fatal(g, err)
	}
	g, err = s.PrepareDiscussion(t.Context(), id, g)
	if err != nil || g.Hidden {
		t.Fatal(g, err)
	}
	if err = s.SaveChannel(t.Context(), id, model.ChannelLink, model.ChannelManage{Discussion: g}); err != nil {
		t.Fatal(err)
	}
}

func TestChannelPeople(t *testing.T) {
	ch := &tg.Channel{ID: 40, Broadcast: true}
	ch.SetAdminRights(tg.ChatAdminRights{AddAdmins: true, BanUsers: true, ManageRanks: true, PostMessages: true})
	var edited []model.AdminRights
	var ban []bool
	s, id := managedStore(t, ch, func(ctx context.Context, in bin.Encoder, out bin.Decoder) error {
		switch r := in.(type) {
		case *tg.ChannelsGetParticipantsRequest:
			if !readonly.Reads("channels.getParticipants") || r.Limit != 16 {
				t.Fatal(r)
			}
			out.(*tg.ChannelsChannelParticipantsBox).ChannelParticipants = &tg.ChannelsChannelParticipants{Users: []tg.UserClass{&tg.User{ID: 334, AccessHash: 77, FirstName: "Tim"}}, Participants: []tg.ChannelParticipantClass{&tg.ChannelParticipantAdmin{UserID: 334, CanEdit: true, AdminRights: tg.ChatAdminRights{Anonymous: true, ManageRanks: true}}}}
			return nil
		case *tg.ChannelsEditAdminRequest:
			if r.UserID.(*tg.InputUser).AccessHash != 77 || r.Rank != "" {
				t.Fatal(r)
			}
			edited = append(edited, adminRights(r.AdminRights))
		case *tg.ChannelsEditBannedRequest:
			ban = append(ban, r.BannedRights.ViewMessages)
		default:
			t.Fatal(in)
		}
		return tgerr.New(400, "CHAT_NOT_MODIFIED")
	})
	page, err := s.People(t.Context(), id, model.Administrators, "", 0)
	if err != nil || len(page.People) != 1 {
		t.Fatal(page, err)
	}
	p := page.People[0]
	for _, a := range []model.PersonAction{model.GrantAdmin, model.RemoveAdmin} {
		if err = s.ChangePerson(t.Context(), id, p, a, model.AdminVisible); err != nil {
			t.Fatal(err)
		}
	}
	p.CanEdit = false
	if err = s.ChangePerson(t.Context(), id, p, model.RemoveAdmin, 0); err == nil {
		t.Fatal("read-only")
	}
	p.Admin = false
	for _, a := range []model.PersonAction{model.BanSubscriber, model.UnbanSubscriber} {
		if err = s.ChangePerson(t.Context(), id, p, a, 0); err != nil {
			t.Fatal(err)
		}
		p.Banned = true
	}
	if len(edited) != 2 || edited[0] != model.AdminGrant|model.AdminBlock|model.AdminRanks|model.AdminPost|model.AdminOther || edited[1] != 0 || len(ban) != 2 || !ban[0] || ban[1] {
		t.Fatal(edited, ban)
	}
	for bit := model.AdminInfo; bit <= model.AdminOther; bit <<= 1 {
		if adminRights(telegramAdmin(bit)) != bit {
			t.Fatal(bit)
		}
	}
}

func TestChannelInvite(t *testing.T) {
	ch := &tg.Channel{ID: 40, Broadcast: true, Creator: true}
	s, id := managedStore(t, ch, func(ctx context.Context, in bin.Encoder, out bin.Decoder) error {
		switch r := in.(type) {
		case *tg.MessagesEditExportedChatInviteRequest:
			if !r.Revoked || r.Link != "old" {
				t.Fatal("missing revoke")
			}
			out.(*tg.MessagesExportedChatInviteBox).ExportedChatInvite = &tg.MessagesExportedChatInviteReplaced{NewInvite: &tg.ChatInviteExported{Permanent: true, Link: "new"}}
		case *tg.MessagesGetExportedChatInvitesRequest:
			if !readonly.Reads("messages.getExportedChatInvites") || r.OffsetDate != 123 || r.OffsetLink != "last" || r.Limit != 50 {
				t.Fatal("wrong invite cursor")
			}
		case *tg.MessagesGetChatInviteImportersRequest:
			if !readonly.Reads("messages.getChatInviteImporters") || !r.Requested || r.Limit != 16 || r.Q != "name" {
				t.Fatal("wrong importer cursor")
			}
		case *tg.MessagesExportChatInviteRequest:
			if r.SubscriptionPricing.Amount != 23 || r.SubscriptionPricing.Period != 2592000 || r.RequestNeeded {
				t.Fatal("bad subscription")
			}
			out.(*tg.ExportedChatInviteBox).ExportedChatInvite = &tg.ChatInviteExported{Link: "new"}
		default:
			t.Fatal("unexpected method")
		}
		return nil
	})
	for _, test := range []model.ChannelInvite{{Limit: 10}, {Approval: true}, {}, {Price: 20}} {
		r := editInviteRequest(&tg.InputPeerSelf{}, test)
		r.SetFlags()
		_, usage := r.GetUsageLimit()
		approval, flag := r.GetRequestNeeded()
		if usage != (!test.Approval && test.Price == 0) || flag != (test.Price == 0 && (test.Approval || test.Limit == 0)) || approval != test.Approval {
			t.Fatal("wrong optional flags", test)
		}
	}
	link, err := s.EditInvite(t.Context(), id, model.RevokeInvite, model.ChannelInvite{URL: "old", Permanent: true})
	if err != nil || link.URL != "new" {
		t.Fatal("no replacement", err)
	}
	if _, err = s.EditInvite(t.Context(), id, model.CreateInvite, model.ChannelInvite{Price: 23}); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Invites(t.Context(), id, 0, true, model.ChannelInvite{URL: "last", Date: 123}); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Importers(t.Context(), id, "", true, "name", model.ChannelPerson{}); err != nil {
		t.Fatal(err)
	}
}

func TestChannelReaction(t *testing.T) {
	ch := &tg.Channel{ID: 40, Broadcast: true, Creator: true}
	var calls int
	s, id := managedStore(t, ch, func(ctx context.Context, in bin.Encoder, out bin.Decoder) error {
		r := in.(*tg.MessagesSetChatAvailableReactionsRequest)
		calls++
		_, paid := r.GetPaidEnabled()
		if r.ReactionsLimit != 5 || !paid {
			t.Fatal(r)
		}
		switch a := r.AvailableReactions.(type) {
		case *tg.ChatReactionsNone:
			if calls != 1 || r.PaidEnabled {
				t.Fatal(r)
			}
		case *tg.ChatReactionsAll:
			if a.AllowCustom || calls != 2 {
				t.Fatal(a)
			}
		case *tg.ChatReactionsSome:
			if _, ok := a.Reactions[len(a.Reactions)-1].(*tg.ReactionPaid); !ok || !r.PaidEnabled || calls != 3 {
				t.Fatal(a)
			}
		default:
			t.Fatal(r)
		}
		return tgerr.New(400, "CHAT_NOT_MODIFIED")
	})
	a := model.AllowedReactions{Limit: 5, Selected: []model.Reaction{{Emoji: "👍"}}}
	a.Standard = a.Selected
	for i := range 3 {
		a.Enabled = i != 0
		a.Paid = i == 2
		if err := s.SetAllowedReactions(t.Context(), id, a); err != nil {
			t.Fatal(err)
		}
	}
	if calls != 3 {
		t.Fatal(calls)
	}
	b := managedReactions(&tg.ChannelFull{AvailableReactions: &tg.ChatReactionsSome{Reactions: []tg.ReactionClass{&tg.ReactionPaid{}, &tg.ReactionCustomEmoji{DocumentID: 3}}}}, 11)
	if b.CustomCount() != 1 || !b.Paid || b.Limit != 11 {
		t.Fatal(b)
	}
}

func TestChannelLook(t *testing.T) {
	ch := &tg.Channel{ID: 40, Creator: true, Broadcast: true}
	var boosts, colors, papers int
	s, id := managedStore(t, ch, func(ctx context.Context, in bin.Encoder, out bin.Decoder) error {
		switch r := in.(type) {
		case *tg.PremiumGetBoostsStatusRequest:
			boosts++
			out.(*tg.PremiumBoostsStatus).Level = 10
			return nil
		case *tg.ChannelsUpdateColorRequest:
			colors++
			r.SetFlags()
			icon, ok := r.GetBackgroundEmojiID()
			_, color := r.GetColor()
			if !ok || icon != 0 || color != (colors == 1) || r.ForProfile != (colors == 2) {
				t.Fatal(r)
			}
		case *tg.MessagesSetChatWallPaperRequest:
			papers++
			switch papers {
			case 1:
				if r.Settings.Emoticon != "🌸" {
					t.Fatal(r)
				}
			case 2:
				if r.Wallpaper.(*tg.InputWallPaper).AccessHash != 23 {
					t.Fatal(r)
				}
			case 3:
				if r.Wallpaper != nil {
					t.Fatal(r)
				}
			}
		default:
			t.Fatal(in)
		}
		return tgerr.New(400, "CHAT_NOT_MODIFIED")
	})
	if err := s.SetChannelStyle(t.Context(), id, model.ReplyStyle, model.ChannelStyle{}, 1); err != nil {
		t.Fatal(err)
	}
	if err := s.SetChannelStyle(t.Context(), id, model.ProfileStyle, model.ChannelStyle{Profile: model.ChannelColor{Index: -1}}, 0); err != nil {
		t.Fatal(err)
	}
	for _, w := range []model.WallpaperChoice{{Theme: "🌸"}, {Paper: &model.ChatWallpaper{ID: 9, AccessHash: 23}}, {}} {
		if err := s.SetChannelWallpaper(t.Context(), id, w); err != nil {
			t.Fatal(err)
		}
	}
	if colors != 2 || papers != 3 || boosts != 3 {
		t.Fatal(colors, papers, boosts)
	}
	pal := palette(&tg.HelpPeerColors{Colors: []tg.HelpPeerColorOption{{Hidden: true, ColorID: 4}, {Hidden: true, ColorID: 7}, {ColorID: 5}}}, 7, false)
	if len(pal) != 2 || pal[0].Color.Index != 7 {
		t.Fatal(pal)
	}
}

func TestChannelManageReadOnly(t *testing.T) {
	ch := &tg.Channel{ID: 40, Creator: true, Broadcast: true}
	s, id := managedStore(t, ch, func(ctx context.Context, in bin.Encoder, out bin.Decoder) error {
		name := in.(interface{ TypeName() string }).TypeName()
		if !readonly.Reads(name) {
			t.Fatalf("opening a page sent %s", name)
		}
		switch box := out.(type) {
		case *tg.MessagesChatFull:
			box.Chats = []tg.ChatClass{ch}
			box.FullChat = &tg.ChannelFull{ID: ch.ID, AvailableReactions: &tg.ChatReactionsAll{}}
		case *tg.HelpPeerColorsBox:
			box.PeerColors = &tg.HelpPeerColors{Colors: []tg.HelpPeerColorOption{{ColorID: 1}}}
		case *tg.EmojiListBox:
			box.EmojiList = &tg.EmojiList{DocumentID: []int64{123}}
		case *tg.AccountEmojiStatusesBox:
			box.EmojiStatuses = &tg.AccountEmojiStatuses{Statuses: []tg.EmojiStatusClass{&tg.EmojiStatus{DocumentID: 90}}}
		case *tg.MessagesAvailableReactionsBox:
			box.AvailableReactions = &tg.MessagesAvailableReactions{Reactions: []tg.AvailableReaction{{Reaction: "❤️"}}}
		case *tg.AccountThemesBox:
			box.Themes = &tg.AccountThemes{}
		case *tg.AccountWallPapersBox:
			box.WallPapers = &tg.AccountWallPapers{}
		default:
			t.Fatalf("unexpected method %s", name)
		}
		return nil
	})
	p, err := s.ChannelPalette(t.Context(), id)
	if err != nil || len(p.Profile) != 1 || len(p.Reply) != 1 || len(p.Statuses) != 1 || len(p.Restricted) != 1 || len(p.Backgrounds) != 1 {
		t.Fatal(p, err)
	}
	a, err := s.AllowedReactions(t.Context(), id)
	if err != nil || len(a.Selected) != 1 {
		t.Fatal(a, err)
	}
	if _, err = s.ChatThemes(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err = s.ChatWallpapers(t.Context()); err != nil {
		t.Fatal(err)
	}
}

// In lists of people the account itself is under its name, not Saved Messages.
func TestPersonChatSelf(t *testing.T) {
	s := testStore(t)
	s.rememberPeers([]tg.UserClass{&tg.User{ID: 5, Self: true, FirstName: "Ann", LastName: "Lee"}}, nil)
	if c := s.personChat(5); c.Kind != model.KindUser || c.Title != "Ann Lee" || c.ID != 5 {
		t.Fatalf("%+v", c)
	}
}
