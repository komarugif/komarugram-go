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
	"komarugram/pkg/middlewares/readonly"
)

func TestGroupManageAccess(t *testing.T) {
	calls := 0
	s, id := managedStore(t, &tg.Channel{ID: 20}, func(ctx context.Context, in bin.Encoder, out bin.Decoder) error {
		calls++
		switch in.(type) {
		case *tg.ChannelsEditTitleRequest, *tg.MessagesEditChatAboutRequest:
			return tgerr.New(400, "CHAT_NOT_MODIFIED")
		default:
			t.Fatalf("unexpected request %T", in)
		}
		return nil
	})

	for _, tc := range []struct {
		name       string
		chat       tg.Channel
		admin      tg.ChatAdminRights
		open, info bool
	}{
		{"creator", tg.Channel{Creator: true, Megagroup: true}, tg.ChatAdminRights{}, true, true},
		{"member", tg.Channel{Megagroup: true}, tg.ChatAdminRights{}, true, true},
		{"public", tg.Channel{Megagroup: true, Username: "group"}, tg.ChatAdminRights{}, false, false},
		{"location", tg.Channel{Megagroup: true, HasGeo: true}, tg.ChatAdminRights{}, false, false},
		{"private", tg.Channel{Megagroup: true, Usernames: []tg.Username{{Username: "inactive"}}}, tg.ChatAdminRights{}, true, true},
		{"default", tg.Channel{Megagroup: true, DefaultBannedRights: tg.ChatBannedRights{ChangeInfo: true}}, tg.ChatAdminRights{}, false, false},
		{"restricted", tg.Channel{Megagroup: true, BannedRights: tg.ChatBannedRights{ChangeInfo: true}}, tg.ChatAdminRights{}, false, false},
		{"removed", tg.Channel{Megagroup: true, BannedRights: tg.ChatBannedRights{ViewMessages: true}}, tg.ChatAdminRights{}, false, false},
		{"left", tg.Channel{Megagroup: true, Left: true, Creator: true}, tg.ChatAdminRights{}, false, false},
		{"direct", tg.Channel{Megagroup: true, Monoforum: true, Creator: true}, tg.ChatAdminRights{}, false, false},
		{"forum", tg.Channel{Megagroup: true, Forum: true, Username: "public"}, tg.ChatAdminRights{ChangeInfo: true}, true, true},
		{"gigagroup", tg.Channel{Megagroup: true, Gigagroup: true, Username: "public"}, tg.ChatAdminRights{BanUsers: true}, true, false},
		{"invites", tg.Channel{Megagroup: true, HasLink: true, DefaultBannedRights: tg.ChatBannedRights{ChangeInfo: true}}, tg.ChatAdminRights{InviteUsers: true}, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ch := tc.chat
			ch.ID = 20
			if tc.admin != (tg.ChatAdminRights{}) {
				ch.SetAdminRights(tc.admin)
			}
			calls = 0
			s.rememberPeers(nil, []tg.ChatClass{&ch})
			if s.CanManage(id) != tc.open {
				t.Errorf("CanManage = %v, want %v", s.CanManage(id), tc.open)
			}
			for _, edit := range []model.ChannelEdit{model.ChannelTitle, model.ChannelAbout} {
				err := s.SaveChannel(t.Context(), id, edit, model.ChannelManage{Title: "changed", About: "new"})
				if (err == nil) != tc.info {
					t.Errorf("edit %v: %v", edit, err)
				}
			}
			if !tc.info && calls != 0 {
				t.Fatal("unauthorized edit reached Telegram")
			}
		})
	}
}

func TestGroupManageAdminAccess(t *testing.T) {
	s, id := managedStore(t, &tg.Channel{ID: 20}, func(ctx context.Context, in bin.Encoder, out bin.Decoder) error {
		t.Fatalf("unexpected request %T", in)
		return nil
	})
	for right := model.AdminInfo; right <= model.AdminOther; right <<= 1 {
		ch := &tg.Channel{ID: 20, Megagroup: true, Username: "public"}
		ch.SetAdminRights(telegramAdmin(right))
		s.rememberPeers(nil, []tg.ChatClass{ch})
		if !s.CanManage(id) || s.canEditChannel(id, model.AdminInfo) != (right == model.AdminInfo) ||
			s.canEditChannel(id, model.AdminAdd) != (right == model.AdminAdd) || s.canEditChannel(id, 0) {
			t.Errorf("incorrect access with admin right %v", right)
		}
	}
}

func TestGroupManageLeftRestriction(t *testing.T) {
	s := testStore(t)
	p := s.participant(&tg.ChannelParticipantBanned{Peer: &tg.PeerUser{UserID: 1}, Left: true, BannedRights: tg.ChatBannedRights{SendPhotos: true}})
	if p.Banned || p.Member {
		t.Fatalf("left with restrictions: removed=%v, member=%v", p.Banned, p.Member)
	}
}

func TestGroupManageBasicRights(t *testing.T) {
	ch := &tg.Chat{ID: 33}
	ch.SetAdminRights(tg.ChatAdminRights{InviteUsers: true})
	if groupRights(ch).Management != model.AdminAdd {
		t.Fatal("lost basic group's admin rights")
	}
}

func TestGroupManageChannelOnlyEdits(t *testing.T) {
	s, id := managedStore(t, &tg.Channel{ID: 30, Megagroup: true, Creator: true}, func(ctx context.Context, in bin.Encoder, out bin.Decoder) error {
		t.Fatalf("unexpected group request %T", in)
		return nil
	})
	for _, k := range []model.ChannelEdit{model.ChannelClean, model.ChannelLink, model.ChannelDirect, model.ChannelSignatures, model.ChannelTranslation, 999} {
		if err := s.SaveChannel(t.Context(), id, k, model.ChannelManage{Creator: true}); !errors.Is(err, model.ErrChatInaccessible) {
			t.Fatalf("edit %v: %v", k, err)
		}
	}
}

func TestGroupManageReadOnly(t *testing.T) {
	ch := &tg.Channel{ID: 123, Megagroup: true, Creator: true, Forum: true, Title: "Group", DefaultBannedRights: tg.ChatBannedRights{PinMessages: true}}
	s, id := managedStore(t, ch, func(ctx context.Context, in bin.Encoder, out bin.Decoder) error {
		name := in.(interface{ TypeName() string }).TypeName()
		if !readonly.Reads(name) {
			t.Fatalf("opening a page sent %s", name)
		}
		switch box := out.(type) {
		case *tg.MessagesChatFull:
			box.Chats = []tg.ChatClass{ch}
			box.FullChat = &tg.ChannelFull{ID: ch.ID, CanViewParticipants: true, ParticipantsHidden: true, ParticipantsCount: 30, BannedCount: 3, RequestsPending: 2, LinkedChatID: 321, AvailableReactions: &tg.ChatReactionsAll{AllowCustom: true}}
		case *tg.MessagesAvailableReactionsBox:
			box.AvailableReactions = &tg.MessagesAvailableReactions{Reactions: []tg.AvailableReaction{{Reaction: "👍"}}}
		case *tg.MessagesChatsBox:
			box.Chats = &tg.MessagesChats{}
		case *tg.BoolBox:
			box.Bool = &tg.BoolTrue{}
		case *tg.MessagesChatAdminsWithInvites, *tg.MessagesExportedChatInvites, *tg.MessagesChatInviteImporters:
		default:
			t.Fatalf("unexpected %T (%s)", out, name)
		}
		return nil
	})
	ctx := t.Context()
	m, err := s.ChannelManage(ctx, id)
	if err != nil || m.Kind != model.Supergroup || !m.Forum || !m.CanViewMembers || m.Members != 30 || m.Restricted != 3 || m.Requests != 2 || m.Discussion.Chat.Kind != model.KindChannel || m.Restrictions.Flags != model.RestrictPin {
		t.Fatal(m, err)
	}
	if a, err := s.AllowedReactions(ctx, id); err != nil || !a.All || a.Paid || len(a.Standard) != 1 {
		t.Fatal(a, err)
	}
	current, ok := s.managePeer(id).management()
	if !ok || current.CanEdit(model.ChannelJoin) || m.CanApprove(false) || m.CanApprove(true) || s.managePeer(id).Rights.DiscussionID != m.Discussion.Chat.ID {
		t.Fatal("linked group accepts messages without joining")
	}
	if err = s.CheckChannelName(ctx, id, ".bad."); err != nil {
		t.Fatal(err)
	}
	if _, err = s.PublicChannels(ctx, id); err != nil {
		t.Fatal(err)
	}
	if _, err = s.HasChannelInvites(ctx, id); err != nil {
		t.Fatal(err)
	}
	for _, flag := range []bool{false, true} {
		if _, err = s.Invites(ctx, id, 0, flag, model.ChannelInvite{}); err != nil {
			t.Fatal(err)
		}
		if _, err = s.Importers(ctx, id, "", flag, "", model.ChannelPerson{}); err != nil {
			t.Fatal(err)
		}
	}
	ch.Creator = false
	s.rememberPeers(nil, []tg.ChatClass{ch})
	if m, err = s.ChannelManage(ctx, id); err != nil || m.CanViewMembers || m.Admin || !m.CanEditInfo() {
		t.Fatal(m, err)
	}
}

func TestGroupManageWrites(t *testing.T) {
	ch := &tg.Channel{ID: 24, Megagroup: true, Creator: true}
	var reactions int
	var writes int
	s, id := managedStore(t, ch, func(ctx context.Context, in bin.Encoder, out bin.Decoder) error {
		writes++
		switch r := in.(type) {
		case *tg.MessagesSetChatAvailableReactionsRequest:
			r.SetFlags()
			if _, ok := r.GetPaidEnabled(); ok {
				t.Fatal("group sent paid_enabled")
			}
			if _, ok := r.GetReactionsLimit(); ok {
				t.Fatal("overwrote the group's reaction limit")
			}
			reactions++
			switch a := r.AvailableReactions.(type) {
			case *tg.ChatReactionsAll:
				if !a.AllowCustom || reactions != 1 {
					t.Fatal(a)
				}
			case *tg.ChatReactionsSome:
				if len(a.Reactions) != 1 || reactions != 2 {
					t.Fatal(a)
				}
			case *tg.ChatReactionsNone:
				if reactions != 3 {
					t.Fatal(a)
				}
			default:
				t.Fatal(a)
			}
		case *tg.ChannelsToggleJoinRequestRequest:
			if !r.Enabled || !r.ApplyToInvites {
				t.Fatal(r)
			}
		case *tg.MessagesToggleNoForwardsRequest:
			if !r.Enabled {
				t.Fatal(r)
			}
		case *tg.ChannelsUpdateUsernameRequest:
			if r.Username != "groupname" {
				t.Fatal(r)
			}
		case *tg.MessagesHideChatJoinRequestRequest:
			if !r.Approved {
				t.Fatal(r)
			}
		case *tg.MessagesExportChatInviteRequest:
			if !r.RequestNeeded {
				t.Fatal(r)
			}
			out.(*tg.ExportedChatInviteBox).ExportedChatInvite = &tg.ChatInviteExported{Link: "new"}
			return nil
		default:
			t.Fatalf("unexpected write %T", in)
		}
		return tgerr.New(400, "CHAT_NOT_MODIFIED")
	})
	ctx := t.Context()
	s.rememberPeers([]tg.UserClass{&tg.User{ID: 33, AccessHash: 77}}, nil)
	b := model.ChannelManage{Creator: true, JoinRequest: true, ApplyToInvites: true, NoForwards: true, Username: "groupname"}
	for _, k := range []model.ChannelEdit{model.ChannelUsername, model.ChannelProtect, model.ChannelJoin} {
		if err := s.SaveChannel(ctx, id, k, b); err != nil {
			t.Fatal(err)
		}
	}
	opts := []model.Reaction{{Emoji: "👍"}}
	for _, a := range []model.AllowedReactions{{All: true, Enabled: true}, {Enabled: true, Selected: opts, Standard: opts}, {}} {
		if err := s.SetAllowedReactions(ctx, id, a); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.SetAllowedReactions(ctx, id, model.AllowedReactions{Paid: true, Enabled: true}); err == nil {
		t.Fatal("paid reactions")
	}
	if _, err := s.EditInvite(ctx, id, model.CreateInvite, model.ChannelInvite{Price: 10}); err == nil {
		t.Fatal("paid invite")
	}
	if _, err := s.EditInvite(ctx, id, model.CreateInvite, model.ChannelInvite{Approval: true}); err != nil {
		t.Fatal(err)
	}
	if err := s.JoinRequest(ctx, id, 33, true); err != nil {
		t.Fatal(err)
	}
	ch.HasLink = true
	s.rememberPeers(nil, []tg.ChatClass{ch})
	if s.SaveChannel(ctx, id, model.ChannelJoin, b) == nil {
		t.Fatal("changed approval despite the linked channel")
	}
	// The open page still holds a creator's draft. Now only member edits remain.
	ch.Creator = false
	s.rememberPeers(nil, []tg.ChatClass{ch})
	if s.SaveChannel(ctx, id, model.ChannelJoin, b) == nil || s.SetAllowedReactions(ctx, id, model.AllowedReactions{}) == nil || s.JoinRequest(ctx, id, 33, true) == nil {
		t.Fatal("stale rights")
	}
	if _, err := s.EditInvite(ctx, id, model.CreateInvite, model.ChannelInvite{}); err == nil {
		t.Fatal("stale invite rights")
	}
	if reactions != 3 || writes != 8 {
		t.Fatal(reactions, writes)
	}
}

func TestGroupManageRestrictions(t *testing.T) {
	for i := range 32 {
		r := model.GroupRestrictions{Flags: 1 << i, Until: 123456}
		b := telegramRestrictions(r)
		if groupRestrictions(b) != r {
			t.Fatal("lost flag or term", i)
		}
		// Recover every known flag from the typed fields alone.
		if i <= 8 || i == 10 || i == 15 || i >= 17 && i <= 28 {
			b.Flags = 0
			if groupRestrictions(b) != r {
				t.Fatal("wrong field", i)
			}
		}
	}
	s := testStore(t)
	for _, left := range []bool{false, true} {
		for _, removed := range []bool{false, true} {
			p := s.participant(&tg.ChannelParticipantBanned{Peer: &tg.PeerChannel{ChannelID: 10}, Left: left, Rank: "staff", BannedRights: tg.ChatBannedRights{ViewMessages: removed, SendPhotos: true, UntilDate: 123, Flags: 1 << 31}})
			if p.Banned != removed || p.Restricted == removed || p.Member != (!removed && !left) || p.Rank != "staff" || p.Restrictions.Until != 123 || p.Restrictions.Flags&(1<<31) == 0 {
				t.Fatal(p)
			}
		}
	}
}

func TestGroupManageAdmin(t *testing.T) {
	ch := &tg.Channel{ID: 9, Creator: true, Megagroup: true, Forum: true, DefaultBannedRights: tg.ChatBannedRights{ChangeInfo: true}}
	visible := model.AdminPinPosts | model.AdminAnonymous | model.AdminTopics | model.AdminRanks
	hidden := model.AdminPost | model.AdminEditPosts | model.AdminDirect | model.AdminLinked
	calls := 0
	s, id := managedStore(t, ch, func(ctx context.Context, in bin.Encoder, out bin.Decoder) error {
		r := in.(*tg.ChannelsEditAdminRequest)
		r.SetFlags()
		calls++
		rank, given := r.GetRank()
		if calls == 1 && (given || adminRights(r.AdminRights) != visible|hidden|model.AdminOther) {
			t.Fatal("changed rank or lost rights", r)
		}
		if calls == 2 && (rank != "" || !given || adminRights(r.AdminRights) != 0) {
			t.Fatal("dismissed with a rank", r)
		}
		return tgerr.New(400, "CHAT_NOT_MODIFIED")
	})
	s.rememberPeers([]tg.UserClass{&tg.User{ID: 514, AccessHash: 122}}, nil)
	p := s.participant(&tg.ChannelParticipantAdmin{UserID: 514, CanEdit: true, Rank: "team", AdminRights: telegramAdmin(hidden)})
	if p.Rank != "team" {
		t.Fatal(p)
	}
	for _, action := range []model.PersonAction{model.GrantAdmin, model.RemoveAdmin} {
		if err := s.ChangePerson(t.Context(), id, p, action, visible); err != nil {
			t.Fatal(err)
		}
	}
	if calls != 2 {
		t.Fatal(calls)
	}
}

func TestGroupManageUpdates(t *testing.T) {
	s := testStore(t)
	s.rememberPeers(nil, []tg.ChatClass{&tg.Channel{ID: 20, Megagroup: true}, &tg.Chat{ID: 21, Creator: true}})
	group := &tg.PeerChannel{ChannelID: 20}
	id, basic := peerID(group), peerID(&tg.PeerChat{ChatID: 21})
	if !s.CanManage(basic) || !s.CanManage(id) {
		t.Fatal("wrong entry points")
	}
	update := func(u tg.UpdateClass) {
		if err := s.Handle(t.Context(), &tg.UpdateShort{Update: u}); err != nil {
			t.Fatal(err)
		}
	}
	update(&tg.UpdateChatDefaultBannedRights{Peer: group, DefaultBannedRights: tg.ChatBannedRights{ChangeInfo: true}})
	if s.CanManage(id) || s.ManageRevision(id) != 1 {
		t.Fatal("member still allowed to edit")
	}
	update(&tg.UpdateChatParticipants{Participants: &tg.ChatParticipantsForbidden{ChatID: 21}})
	if s.ManageRevision(basic) != 1 {
		t.Fatal("participants did not refresh the group")
	}
	update(&tg.UpdateChatParticipantAdd{ChatID: 21})
	update(&tg.UpdateChatParticipantAdmin{ChatID: 21})
	update(&tg.UpdateChatParticipantDelete{ChatID: 21})
	if s.ManageRevision(basic) != 4 {
		t.Fatal("individual participant updates did not refresh the group")
	}
}

func TestGroupManagePeopleRPC(t *testing.T) {
	ch := &tg.Channel{ID: 36, Megagroup: true}
	ch.SetAdminRights(tg.ChatAdminRights{BanUsers: true, DeleteMessages: true, AddAdmins: true})
	user := &tg.User{ID: 201, AccessHash: 456, FirstName: "Max"}
	reads, writes := 0, 0
	s, id := managedStore(t, ch, func(ctx context.Context, in bin.Encoder, out bin.Decoder) error {
		name := in.(interface{ TypeName() string }).TypeName()
		if readonly.Reads(name) {
			reads++
		} else {
			writes++
		}
		switch r := in.(type) {
		case *tg.ChannelsGetFullChannelRequest:
			*out.(*tg.MessagesChatFull) = tg.MessagesChatFull{Chats: []tg.ChatClass{ch}, FullChat: &tg.ChannelFull{
				ID: ch.ID, ParticipantsCount: 245, CanViewParticipants: true, ParticipantsHidden: true, Antispam: true,
			}}
		case *tg.HelpGetConfigRequest:
			*out.(*tg.Config) = tg.Config{ChatSizeMax: 200, MegagroupSizeMax: 100000}
		case *tg.ChannelsGetParticipantsRequest:
			var participant tg.ChannelParticipantClass = &tg.ChannelParticipant{UserID: user.ID, Rank: "guest"}
			switch v := r.Filter.(type) {
			case *tg.ChannelParticipantsAdmins:
				participant = &tg.ChannelParticipantAdmin{UserID: user.ID, Rank: "team", CanEdit: true}
			case *tg.ChannelParticipantsRecent:
			case *tg.ChannelParticipantsSearch:
				if v.Q != "Ma" {
					t.Fatal(v.Q)
				}
			default:
				t.Fatalf("unexpected filter %T", v)
			}
			out.(*tg.ChannelsChannelParticipantsBox).ChannelParticipants = &tg.ChannelsChannelParticipants{
				Participants: []tg.ChannelParticipantClass{participant}, Users: []tg.UserClass{user},
			}
		case *tg.ChannelsGetParticipantRequest:
			return tgerr.New(400, "USER_NOT_PARTICIPANT")
		case *tg.ChannelsToggleParticipantsHiddenRequest:
			if r.Channel.(*tg.InputChannel).ChannelID != ch.ID || r.Enabled {
				t.Fatal(r)
			}
			return tgerr.New(400, "CHAT_NOT_MODIFIED")
		case *tg.ChannelsToggleAntiSpamRequest:
			if r.Channel.(*tg.InputChannel).ChannelID != ch.ID || r.Enabled {
				t.Fatal(r)
			}
			return tgerr.New(400, "CHAT_NOT_MODIFIED")
		case *tg.ChannelsInviteToChannelRequest:
			if len(r.Users) != 1 || r.Users[0].(*tg.InputUser).UserID != user.ID {
				t.Fatal(r)
			}
			out.(*tg.MessagesInvitedUsers).Updates = &tg.Updates{}
		case *tg.ChannelsEditBannedRequest:
			if !r.BannedRights.ViewMessages || !r.BannedRights.SendPhotos || r.BannedRights.Flags&(1<<31) == 0 {
				t.Fatal(r)
			}
			return tgerr.New(400, "CHAT_NOT_MODIFIED")
		default:
			t.Fatalf("unexpected %T", in)
		}
		return nil
	})
	ctx := t.Context()
	m, err := s.ChannelManage(ctx, id)
	if err != nil || !m.MembersHidden || !m.AntiSpam || !m.CanViewMembers {
		t.Fatal(m, err)
	}
	for _, k := range []model.PeopleKind{model.Subscribers, model.Administrators, model.Promote, model.Invite} {
		page, err := s.People(ctx, id, k, "", 0)
		if err != nil {
			t.Fatal(err)
		}
		if k == model.Invite {
			continue
		}
		if len(page.People) != 1 || page.People[0].Rank == "" || (k == model.Administrators) != page.People[0].Admin ||
			k == model.Subscribers && page.Max != 100000 {
			t.Fatal(k, page)
		}
	}
	if _, err := s.People(ctx, id, model.Subscribers, "Ma", 0); err != nil {
		t.Fatal(err)
	}
	person, err := s.ChannelPerson(ctx, id, model.Chat{ID: user.ID, Kind: model.KindUser})
	if err != nil || person.Member || writes != 0 || reads == 0 {
		t.Fatal("opening a list caused a write", err, writes)
	}
	for _, k := range []model.GroupOption{model.HideMembers, model.AggressiveAntiSpam} {
		if err := s.SetGroupOption(ctx, id, k, false); err != nil {
			t.Fatal(k, err)
		}
	}
	if err := s.ChangePerson(ctx, id, person, model.InviteSubscriber, 0); err != nil {
		t.Fatal(err)
	}
	person.Member = true
	person.Restricted = true
	person.Restrictions.Flags = model.RestrictPhotos | 1<<31
	if err := s.ChangePerson(ctx, id, person, model.BanSubscriber, 0); err != nil {
		t.Fatal(err)
	}
	if writes != 4 {
		t.Fatal("missing writes", writes)
	}
	// Rights may change while the editor is open.
	ch.SetAdminRights(tg.ChatAdminRights{ChangeInfo: true})
	ch.DefaultBannedRights.InviteUsers = true
	s.rememberPeers(nil, []tg.ChatClass{ch})
	for _, k := range []model.GroupOption{model.HideMembers, model.AggressiveAntiSpam, 99} {
		if !errors.Is(s.SetGroupOption(ctx, id, k, true), model.ErrChatInaccessible) {
			t.Fatal("stale setting", k)
		}
	}
	for _, action := range []model.PersonAction{model.BanSubscriber, model.GrantAdmin, model.InviteSubscriber} {
		person.Member = action != model.InviteSubscriber
		if !errors.Is(s.ChangePerson(ctx, id, person, action, 0), model.ErrChatInaccessible) {
			t.Fatal("stale action", action)
		}
	}
	if writes != 4 {
		t.Fatal("stale edit reached Telegram")
	}
}

func TestGroupManageOptionLimits(t *testing.T) {
	config := map[string]any{"hidden_members_group_size_min": 45.0, "telegram_antispam_group_size_min": 80.0, "forum_upgrade_participants_min": 300.0}
	l := channelLimits(config)
	if l.AntiSpamMin != 80 || l.HideMembersMin != 45 || l.ForumMin != 300 {
		t.Fatal(l)
	}
	for key := range config {
		for _, invalid := range []any{-1.0, 1.25, 1e16, "100"} {
			if channelLimits(map[string]any{key: invalid}) != model.DefaultChannelLimits() {
				t.Fatal(key, invalid)
			}
		}
	}
	ch := &tg.Channel{ID: 42, Megagroup: true, Creator: true}
	ch.SetParticipantsCount(44)
	s, id := managedStore(t, ch, func(context.Context, bin.Encoder, bin.Decoder) error { t.Fatal("unexpected write"); return nil })
	s.channelLimits = &l
	s.history.rememberMemberAccess(id, model.ChannelManage{Kind: model.Supergroup, CanViewMembers: true, Members: 44})
	for _, k := range []model.GroupOption{model.HideMembers, model.AggressiveAntiSpam} {
		if !errors.Is(s.SetGroupOption(t.Context(), id, k, true), model.ErrChatInaccessible) {
			t.Fatal(k)
		}
	}
}

func TestGroupDiscussionRPC(t *testing.T) {
	ch := &tg.Channel{ID: 24, AccessHash: 93, Megagroup: true, Creator: true, ForumTabs: true, ForumSidebar: true}
	full := &tg.ChannelFull{ID: ch.ID, ParticipantsCount: 200, LinkedChatID: 25}
	linked := &tg.Channel{ID: 25, Broadcast: true, Title: "News"}
	var writes []string
	s, id := managedStore(t, ch, func(ctx context.Context, in bin.Encoder, out bin.Decoder) error {
		name := in.(interface{ TypeName() string }).TypeName()
		if !readonly.Reads(name) {
			writes = append(writes, name)
		}
		switch r := in.(type) {
		case *tg.ChannelsGetFullChannelRequest:
			*out.(*tg.MessagesChatFull) = tg.MessagesChatFull{Chats: []tg.ChatClass{ch, linked}, FullChat: full}
			return nil
		case *tg.MessagesGetAdminsWithInvitesRequest:
			return nil
		case *tg.ChannelsToggleJoinToSendRequest:
			if !r.Enabled || r.Channel.(*tg.InputChannel).ChannelID != ch.ID {
				t.Fatal(r)
			}
		case *tg.ChannelsToggleJoinRequestRequest:
			if !r.Enabled || !r.ApplyToInvites {
				t.Fatal(r)
			}
		case *tg.ChannelsSetDiscussionGroupRequest:
			g := r.Group.(*tg.InputChannel)
			if _, empty := r.Broadcast.(*tg.InputChannelEmpty); !empty || g.ChannelID != ch.ID || g.AccessHash != ch.AccessHash {
				t.Fatal(r)
			}
			out.(*tg.BoolBox).Bool = &tg.BoolTrue{}
			return nil
		case *tg.ChannelsTogglePreHistoryHiddenRequest:
			if r.Enabled != (len(writes) == 4) || r.Channel.(*tg.InputChannel).ChannelID != ch.ID {
				t.Fatal(r)
			}
		case *tg.ChannelsToggleForumRequest:
			if !r.Enabled || r.Tabs != ch.ForumTabs || r.Sidebar != ch.ForumSidebar || r.Channel.(*tg.InputChannel).ChannelID != ch.ID {
				t.Fatal(r)
			}
		default:
			t.Fatalf("unexpected %T", in)
		}
		// Telegram need not return the changed channel.
		out.(*tg.UpdatesBox).Updates = &tg.Updates{}
		return nil
	})
	ctx := t.Context()
	b, err := s.ChannelManage(ctx, id)
	if err != nil || len(writes) != 0 || !b.Linked || b.Discussion.Chat.Title != "News" || !b.ForumTabs || !b.ForumSidebar {
		t.Fatal(b, writes, err)
	}
	write := func(k model.ChannelEdit, allowed bool) {
		t.Helper()
		before := len(writes)
		err := s.SaveChannel(ctx, id, k, b)
		if allowed && (err != nil || len(writes) != before+1) || !allowed && (!errors.Is(err, model.ErrChatInaccessible) || len(writes) != before) {
			t.Fatalf("edit %v allowed %t: %v, %v", k, allowed, err, writes)
		}
	}
	write(model.ChannelLink, false) // An attempt to choose a channel.
	write(model.ChannelHistory, false)
	write(model.ChannelForum, false)
	b.JoinToSend, b.JoinRequest, b.ApplyToInvites = true, true, true
	write(model.ChannelJoin, false)
	write(model.ChannelJoinToSend, true)
	write(model.ChannelJoin, true)
	b.Discussion, b.Linked = model.DiscussionGroup{}, false
	write(model.ChannelLink, true)
	write(model.ChannelJoinToSend, false)
	b.HiddenHistory = true
	write(model.ChannelHistory, true)
	if !s.managePeer(id).Rights.HiddenHistory || s.managePeer(id).Rights.HasDiscussion {
		t.Fatal("lost acknowledged changes")
	}
	b.Forum, b.ForumTabs, b.ForumSidebar = true, false, false
	write(model.ChannelHistory, true)
	write(model.ChannelForum, true)
	write(model.ChannelHistory, false)
	if p := s.managePeer(id); !p.Metadata.Forum || !p.Rights.Forum || p.Rights.HiddenHistory {
		t.Fatal("forum state", p)
	}
	ch.Creator, ch.HasLink = false, true
	ch.SetAdminRights(tg.ChatAdminRights{PinMessages: true})
	full.HiddenPrehistory = true
	if _, err := s.ChannelManage(ctx, id); err != nil {
		t.Fatal(err)
	}
	write(model.ChannelLink, false)
	write(model.ChannelJoinToSend, false)
	write(model.ChannelForum, false)
	ch.SetAdminRights(tg.ChatAdminRights{PinMessages: true, BanUsers: true})
	s.rememberPeers(nil, []tg.ChatClass{ch})
	write(model.ChannelLink, true)
}

func TestGroupHistoryAfterNameChange(t *testing.T) {
	ch := &tg.Channel{ID: 24, AccessHash: 93, Megagroup: true, Creator: true, Username: "original"}
	s, id := managedStore(t, ch, func(ctx context.Context, in bin.Encoder, out bin.Decoder) error {
		switch in.(type) {
		case *tg.ChannelsDeactivateAllUsernamesRequest, *tg.ChannelsUpdateUsernameRequest:
			out.(*tg.BoolBox).Bool = &tg.BoolTrue{}
		default:
			t.Fatalf("unexpected %T", in)
		}
		return nil
	})
	b := model.ChannelManage{Names: []model.Username{{Name: "original"}, {Name: "other", Collectible: true}}}
	if err := s.SaveChannel(t.Context(), id, model.ChannelDeactivate, b); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveChannel(t.Context(), id, model.ChannelHistory, b); !errors.Is(err, model.ErrChatInaccessible) {
		t.Fatal("still public", err)
	}
	if err := s.SaveChannel(t.Context(), id, model.ChannelUsername, b); err != nil {
		t.Fatal(err)
	}
	if m, ok := s.managePeer(id).management(); !ok || !m.CanEdit(model.ChannelHistory) {
		t.Fatal("no history choice after removing the last name")
	}
}

func TestGroupMemberTagRPC(t *testing.T) {
	ch := &tg.Channel{ID: 36, Megagroup: true, AccessHash: 77}
	ch.SetAdminRights(tg.ChatAdminRights{ManageRanks: true})
	ch.SetDefaultBannedRights(tg.ChatBannedRights{InviteUsers: true})
	u := &tg.User{ID: 202, AccessHash: 123, FirstName: "Tim"}
	var writes []string
	var target tg.ChannelParticipantClass = &tg.ChannelParticipant{UserID: u.ID}
	s, id := managedStore(t, ch, func(ctx context.Context, in bin.Encoder, out bin.Decoder) error {
		switch r := in.(type) {
		case *tg.ChannelsGetParticipantRequest:
			*out.(*tg.ChannelsChannelParticipant) = tg.ChannelsChannelParticipant{Participant: target, Users: []tg.UserClass{u}}
		case *tg.MessagesEditChatParticipantRankRequest:
			if readonly.Reads("messages.editChatParticipantRank") || r.Peer.(*tg.InputPeerChannel).ChannelID != ch.ID || r.Participant.(*tg.InputPeerUser).AccessHash != 123 {
				t.Fatal(r)
			}
			writes = append(writes, r.Rank)
			out.(*tg.UpdatesBox).Updates = &tg.Updates{}
		default:
			t.Fatalf("unexpected %T", in)
		}
		return nil
	})
	s.rememberPeers([]tg.UserClass{u}, nil)
	a := s.participant(target)
	for _, tag := range []string{"Team", ""} {
		if err := s.SetMemberTag(t.Context(), id, a, tag); err != nil {
			t.Fatal(err)
		}
	}
	target = &tg.ChannelParticipantAdmin{UserID: u.ID}
	if err := s.SetMemberTag(t.Context(), id, a, "late"); !errors.Is(err, model.ErrChatInaccessible) {
		t.Fatal(err)
	}
	target = &tg.ChannelParticipant{UserID: u.ID}
	ch.SetAdminRights(tg.ChatAdminRights{BanUsers: true})
	s.rememberPeers(nil, []tg.ChatClass{ch})
	if err := s.SetMemberTag(t.Context(), id, a, "late"); !errors.Is(err, model.ErrChatInaccessible) {
		t.Fatal(err)
	}
	if len(writes) != 2 || writes[0] != "Team" || writes[1] != "" {
		t.Fatal(writes)
	}
}

func TestBasicGroupMemberTagRPC(t *testing.T) {
	ch := &tg.Chat{ID: 33, Creator: true}
	user := &tg.User{ID: 202, FirstName: "Tim"}
	rank := "Guest"
	s, _ := managedStore(t, &tg.Channel{ID: 36}, func(ctx context.Context, in bin.Encoder, out bin.Decoder) error {
		switch r := in.(type) {
		case *tg.MessagesGetFullChatRequest:
			*out.(*tg.MessagesChatFull) = tg.MessagesChatFull{Chats: []tg.ChatClass{ch}, Users: []tg.UserClass{user}, FullChat: &tg.ChatFull{ID: 33, Participants: &tg.ChatParticipants{ChatID: 33, Participants: []tg.ChatParticipantClass{&tg.ChatParticipant{UserID: user.ID, Rank: rank}}}}}
		case *tg.MessagesGetAdminsWithInvitesRequest, *tg.MessagesGetExportedChatInvitesRequest:
		case *tg.MessagesEditChatParticipantRankRequest:
			if r.Peer.(*tg.InputPeerChat).ChatID != 33 || r.Participant.(*tg.InputPeerUser).UserID != user.ID {
				t.Fatal(r)
			}
			rank = r.Rank
			out.(*tg.UpdatesBox).Updates = &tg.Updates{}
		default:
			t.Fatalf("unexpected %T", in)
		}
		return nil
	})
	s.rememberPeers(nil, []tg.ChatClass{ch})
	id := basicChat(33)
	list := func() model.ChannelPerson {
		page, err := s.basicPeople(t.Context(), id, model.Subscribers, "", 0)
		if err != nil || len(page.People) != 1 {
			t.Fatal(page, err)
		}
		return page.People[0]
	}
	if err := s.SetMemberTag(t.Context(), id, list(), "Artist"); err != nil {
		t.Fatal(err)
	}
	if list().Rank != "Artist" {
		t.Fatal("old tag cached")
	}
	rank = "Remote"
	if err := s.Handle(t.Context(), &tg.UpdateShort{Update: &tg.UpdateChatParticipantRank{ChatID: 33, UserID: user.ID, Rank: rank}}); err != nil {
		t.Fatal(err)
	}
	if list().Rank != rank {
		t.Fatal("external update ignored")
	}
}
