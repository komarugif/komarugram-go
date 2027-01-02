// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"

	"komarugram/internal/messenger/model"
	"komarugram/pkg/middlewares/readonly"
)

func TestBasicGroupAccess(t *testing.T) {
	s := testStore(t)
	for _, tc := range []struct {
		rights                       tg.ChatAdminRights
		creator, blocked, left, open bool
	}{
		{creator: true, blocked: true, open: true}, {open: true}, {blocked: true}, {left: true, creator: true},
		{rights: tg.ChatAdminRights{ChangeInfo: true}, blocked: true, open: true},
		{rights: tg.ChatAdminRights{BanUsers: true}, blocked: true, open: true},
		{rights: tg.ChatAdminRights{InviteUsers: true}, blocked: true},
	} {
		ch := &tg.Chat{ID: 33, Creator: tc.creator, Left: tc.left, DefaultBannedRights: tg.ChatBannedRights{ChangeInfo: tc.blocked}}
		if tc.rights != (tg.ChatAdminRights{}) {
			ch.SetAdminRights(tc.rights)
		}
		s.rememberPeers(nil, []tg.ChatClass{ch})
		if s.CanManage(basicChat(33)) != tc.open {
			t.Fatal(tc)
		}
	}
}

func TestBasicGroupManagement(t *testing.T) {
	ch := &tg.Chat{ID: 33, Creator: true, Title: "club", ParticipantsCount: 3, DefaultBannedRights: tg.ChatBannedRights{ManageTopics: true, UntilDate: 77}}
	f := &tg.ChatFull{ID: 33, About: "about", AvailableReactions: &tg.ChatReactionsAll{}, Participants: &tg.ChatParticipants{ChatID: 33, Participants: []tg.ChatParticipantClass{
		&tg.ChatParticipantCreator{UserID: 1}, &tg.ChatParticipantAdmin{UserID: 2, Rank: "staff"}, &tg.ChatParticipant{UserID: 3, Rank: "reader"}}}}
	calls := 0
	var writes []string
	promoteAttempts := 0
	s, _ := managedStore(t, &tg.Channel{ID: 50}, func(_ context.Context, in bin.Encoder, out bin.Decoder) error {
		calls++
		name := in.(interface{ TypeName() string }).TypeName()
		if !readonly.Reads(name) {
			writes = append(writes, name)
		}
		switch r := in.(type) {
		case *tg.MessagesGetFullChatRequest:
			if r.ChatID != 33 {
				t.Fatal(r)
			}
			*out.(*tg.MessagesChatFull) = tg.MessagesChatFull{Chats: []tg.ChatClass{ch}, Users: []tg.UserClass{&tg.User{ID: 1, Self: true}, &tg.User{ID: 2, FirstName: "Tim"}, &tg.User{ID: 3, FirstName: "Ann"}, &tg.User{ID: 4, FirstName: "Pat"}}, FullChat: f}
		case *tg.MessagesGetAdminsWithInvitesRequest, *tg.MessagesGetExportedChatInvitesRequest:
		case *tg.MessagesGetAvailableReactionsRequest:
			out.(*tg.MessagesAvailableReactionsBox).AvailableReactions = &tg.MessagesAvailableReactions{}
		case *tg.ChannelsCheckUsernameRequest:
			if _, ok := r.Channel.(*tg.InputChannelEmpty); !ok {
				t.Fatal(r)
			}
		case *tg.MessagesEditChatTitleRequest:
			if r.ChatID != 33 || r.Title != "renamed" {
				t.Fatal(r)
			}
		case *tg.MessagesEditChatAboutRequest:
			if r.Peer.(*tg.InputPeerChat).ChatID != 33 {
				t.Fatal(r)
			}
		case *tg.MessagesEditChatDefaultBannedRightsRequest:
			if r.Peer.(*tg.InputPeerChat).ChatID != 33 || !r.BannedRights.SendPhotos || !r.BannedRights.ManageTopics || r.BannedRights.UntilDate != 77 {
				t.Fatal(r)
			}
		case *tg.MessagesToggleNoForwardsRequest:
			if r.Peer.(*tg.InputPeerChat).ChatID != 33 || !r.Enabled {
				t.Fatal(r)
			}
		case *tg.MessagesSetChatAvailableReactionsRequest:
			if r.Peer.(*tg.InputPeerChat).ChatID != 33 {
				t.Fatal(r)
			}
		case *tg.MessagesExportChatInviteRequest:
			if r.Peer.(*tg.InputPeerChat).ChatID != 33 {
				t.Fatal(r)
			}
			out.(*tg.ExportedChatInviteBox).ExportedChatInvite = &tg.ChatInviteExported{Link: "link"}
		case *tg.MessagesEditChatAdminRequest:
			if r.ChatID != 33 {
				t.Fatal(r)
			}
			if r.IsAdmin {
				promoteAttempts++
				if promoteAttempts == 1 {
					return tgerr.New(400, "USER_NOT_PARTICIPANT")
				}
			}
		case *tg.MessagesAddChatUserRequest:
			if r.ChatID != 33 || r.UserID.(*tg.InputUser).UserID != 4 {
				t.Fatal(r)
			}
			out.(*tg.MessagesInvitedUsers).Updates = &tg.Updates{}
		case *tg.MessagesDeleteChatUserRequest:
			if r.ChatID != 33 || r.UserID.(*tg.InputUser).UserID != 3 || r.RevokeHistory {
				t.Fatal(r)
			}
		default:
			t.Fatalf("unexpected %T", in)
		}
		switch b := out.(type) {
		case *tg.UpdatesBox:
			b.Updates = &tg.Updates{}
		case *tg.BoolBox:
			b.Bool = &tg.BoolTrue{}
		}
		return nil
	})
	s.rememberPeers(nil, []tg.ChatClass{ch})
	id, ctx := basicChat(33), t.Context()
	m, err := s.ChannelManage(ctx, id)
	if err != nil || m.Kind != model.BasicGroup || !m.HiddenHistory || m.Title != "club" || m.About != "about" || !m.CanViewMembers || m.Admins != 2 || m.Members != 3 || !m.Reactions.All {
		t.Fatal(m, err)
	}
	before := calls
	people, err := s.People(ctx, id, model.Subscribers, "aNN", 0)
	if err != nil || people.More || len(people.People) != 1 || people.People[0].Rank != "reader" {
		t.Fatal(people, err)
	}
	member := people.People[0]
	admins, err := s.People(ctx, id, model.Administrators, "", 0)
	if err != nil || len(admins.People) != 2 || admins.People[1].Rank != "staff" || admins.People[1].Rights != model.BasicAdminRights || calls != before {
		t.Fatal(admins, calls, err)
	}
	if a, e := s.AllowedReactions(ctx, id); e != nil || !a.All {
		t.Fatal(a, e)
	}
	if _, e := s.Invites(ctx, id, 0, false, model.ChannelInvite{}); e != nil {
		t.Fatal(e)
	}
	if e := s.CheckChannelName(ctx, id, "newgroup"); e != nil {
		t.Fatal(e)
	}
	for _, k := range []model.ChannelEdit{model.ChannelUsername, model.ChannelSlowMode, model.ChannelBoosts, model.ChannelForum, model.ChannelHistory, model.ChannelJoin, model.ChannelMigrate} {
		if e := s.SaveChannel(ctx, id, k, m); !errors.Is(e, model.ErrChatInaccessible) {
			t.Fatal(k, e)
		}
	}
	if e := s.ChangePerson(ctx, id, member, model.GrantAdmin, model.AdminInfo); !errors.Is(e, model.ErrChatInaccessible) {
		t.Fatal(e)
	}
	if e := s.SetMemberRestrictions(ctx, id, member, model.GroupRestrictions{Flags: model.RestrictText}); !errors.Is(e, model.ErrChatInaccessible) {
		t.Fatal(e)
	}
	if len(writes) != 0 {
		t.Fatal(writes)
	}
	m.Title = "renamed"
	m.NoForwards = true
	m.Restrictions.Flags |= model.RestrictPhotos
	for _, k := range []model.ChannelEdit{model.ChannelTitle, model.ChannelAbout, model.ChannelPermissions, model.ChannelProtect} {
		if err := s.SaveChannel(ctx, id, k, m); err != nil {
			t.Fatal(k, err)
		}
	}
	if err := s.SetAllowedReactions(ctx, id, m.Reactions); err != nil {
		t.Fatal(err)
	}
	if _, err := s.EditInvite(ctx, id, model.CreateInvite, model.ChannelInvite{}); err != nil {
		t.Fatal(err)
	}
	if err := s.ChangePerson(ctx, id, admins.People[1], model.RemoveAdmin, 0); err != nil {
		t.Fatal(err)
	}
	if err := s.ChangePerson(ctx, id, member, model.BanSubscriber, 0); err != nil {
		t.Fatal(err)
	}
	if err := s.ChangePerson(ctx, id, model.ChannelPerson{Chat: s.personChat(4)}, model.GrantAdmin, model.BasicAdminRights); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(writes, []string{"messages.editChatTitle", "messages.editChatAbout", "messages.editChatDefaultBannedRights", "messages.toggleNoForwards", "messages.setChatAvailableReactions", "messages.exportChatInvite", "messages.editChatAdmin", "messages.deleteChatUser", "messages.editChatAdmin", "messages.addChatUser", "messages.editChatAdmin"}) {
		t.Fatal(writes)
	}
	f.Participants = &tg.ChatParticipantsForbidden{ChatID: 33}
	if b, err := s.ChannelManage(ctx, id); err != nil || b.CanList(model.Administrators) || b.CanList(model.Subscribers) {
		t.Fatal(b, err)
	}
}

func TestBasicGroupRecoverConversion(t *testing.T) {
	for _, refuse := range []bool{false, true} {
		t.Run(fmt.Sprint(refuse), func(t *testing.T) {
			ch := &tg.Chat{ID: 33, Creator: true}
			target := &tg.Channel{ID: 45, AccessHash: 77, Megagroup: true, Creator: true}
			calls, edits := 0, 0
			s, _ := managedStore(t, &tg.Channel{ID: 50}, func(ctx context.Context, in bin.Encoder, out bin.Decoder) error {
				switch r := in.(type) {
				case *tg.MessagesGetFullChatRequest:
					*out.(*tg.MessagesChatFull) = tg.MessagesChatFull{Chats: []tg.ChatClass{ch}, FullChat: &tg.ChatFull{ID: 33}}
				case *tg.MessagesMigrateChatRequest:
					calls++
					if refuse {
						return tgerr.New(400, "CHAT_ADMIN_REQUIRED")
					}
					ch.Deactivated = true
					ch.SetMigratedTo(&tg.InputChannel{ChannelID: 45, AccessHash: 77})
					return errors.New("lost reply")
				case *tg.ChannelsGetFullChannelRequest:
					if q := r.Channel.(*tg.InputChannel); q.ChannelID != 45 || q.AccessHash != 77 {
						t.Fatal(q)
					}
					*out.(*tg.MessagesChatFull) = tg.MessagesChatFull{Chats: []tg.ChatClass{target}, FullChat: &tg.ChannelFull{ID: 45, HiddenPrehistory: true}}
				case *tg.MessagesGetAdminsWithInvitesRequest:
				case *tg.ChannelsTogglePreHistoryHiddenRequest:
					if r.Channel.(*tg.InputChannel).ChannelID != 45 || r.Enabled {
						t.Fatal(r)
					}
					edits++
					if edits == 1 {
						return errors.New("offline")
					}
					out.(*tg.UpdatesBox).Updates = &tg.Updates{}
				default:
					t.Fatal(in)
				}
				return nil
			})
			s.rememberPeers(nil, []tg.ChatClass{ch})
			id, err := s.MigrateGroup(t.Context(), basicChat(33))
			if refuse {
				if err == nil || id != 0 || calls != 1 || s.MigratedGroup(basicChat(33)) != 0 {
					t.Fatal(id, err, calls)
				}
				return
			}
			if err != nil || id != superChat(45) || calls != 1 {
				t.Fatal(id, err, calls)
			}
			if m, e := s.ChannelManage(t.Context(), id); e != nil || m.Kind != model.Supergroup || !m.Creator || !m.HiddenHistory {
				t.Fatal(m, e)
			}
			if e := s.SaveChannel(t.Context(), id, model.ChannelHistory, model.ChannelManage{Kind: model.Supergroup}); e == nil {
				t.Fatal("missing error")
			}
			if e := s.SaveChannel(t.Context(), id, model.ChannelHistory, model.ChannelManage{Kind: model.Supergroup}); e != nil || edits != 2 {
				t.Fatal(edits, e)
			}
			if next, e := s.MigrateGroup(t.Context(), basicChat(33)); e != nil || id != next || calls != 1 {
				t.Fatal(next, e, calls)
			}
		})
	}
}
