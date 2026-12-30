// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"

	"komarugram/internal/messenger/model"
	"komarugram/pkg/middlewares/readonly"
)

func TestGroupPermissionsRPC(t *testing.T) {
	ch := &tg.Channel{ID: 56, Megagroup: true, Creator: true}
	ch.SetDefaultBannedRights(tg.ChatBannedRights{SendMedia: true, ManageLinkedPeers: true, ManageTopics: true, Flags: 1 << 31, UntilDate: 777})
	var calls []string
	s, id := managedStore(t, ch, func(ctx context.Context, in bin.Encoder, out bin.Decoder) error {
		name := in.(interface{ TypeName() string }).TypeName()
		if !readonly.Reads(name) {
			calls = append(calls, name)
		}
		switch r := in.(type) {
		case *tg.ChannelsGetFullChannelRequest:
			*out.(*tg.MessagesChatFull) = tg.MessagesChatFull{Chats: []tg.ChatClass{ch}, FullChat: &tg.ChannelFull{ID: ch.ID, CanViewParticipants: true, SlowmodeSeconds: 47, BoostsUnrestrict: 2}}
			return nil
		case *tg.MessagesGetAdminsWithInvitesRequest:
			return nil
		case *tg.MessagesEditChatDefaultBannedRightsRequest:
			b := r.BannedRights
			if b.SendMedia || b.SendPhotos || !b.SendDocs || !b.SendRoundvideos || !b.ManageLinkedPeers || !b.ManageTopics || b.Flags&(1<<31) == 0 || b.UntilDate != 777 || r.Peer.(*tg.InputPeerChannel).ChannelID != ch.ID {
				t.Fatal("lost restrictions", r)
			}
		case *tg.ChannelsToggleSlowModeRequest:
			if r.Seconds != 30 || r.Channel.(*tg.InputChannel).ChannelID != ch.ID {
				t.Fatal(r)
			}
		case *tg.ChannelsSetBoostsToUnblockRestrictionsRequest:
			if r.Boosts != 4 {
				t.Fatal(r)
			}
		default:
			t.Fatalf("unexpected %T", in)
		}
		return tgerr.New(400, "CHAT_NOT_MODIFIED")
	})
	ctx := t.Context()
	m, err := s.ChannelManage(ctx, id)
	if err != nil || len(calls) != 0 || m.SlowMode != 47 || m.BoostsToLift != 2 {
		t.Fatal(m, err, calls)
	}
	b := m
	b.SetPermission(&b.Restrictions, model.RestrictPhotos, true, false)
	for _, step := range []model.ChannelEdit{model.ChannelPermissions, model.ChannelSlowMode, model.ChannelBoosts} {
		if step == model.ChannelSlowMode {
			b.SlowMode = 30
		}
		if step == model.ChannelBoosts {
			b.BoostsToLift = 4
		}
		if m.NextEdit(b) != step {
			t.Fatal("unexpected step", m.NextEdit(b))
		}
		if err := s.SaveChannel(ctx, id, step, b); err != nil {
			t.Fatal(err)
		}
		m.Accept(step, b)
		if m.NextEdit(b) != model.ChannelClean {
			t.Fatal("repeated write")
		}
	}
	b.SlowMode, b.BoostsToLift = 31, 6
	for _, step := range []model.ChannelEdit{model.ChannelSlowMode, model.ChannelBoosts} {
		if !errors.Is(s.SaveChannel(ctx, id, step, b), model.ErrChatInaccessible) {
			t.Fatal("invalid setting", step)
		}
	}
	ch.Creator = false
	ch.SetAdminRights(tg.ChatAdminRights{BanUsers: true})
	s.rememberPeers(nil, []tg.ChatClass{ch})
	b.Restrictions.Flags |= model.RestrictPin
	if !errors.Is(s.SaveChannel(ctx, id, model.ChannelPermissions, b), model.ErrChatInaccessible) {
		t.Fatal("changed a locked right")
	}
	ch.SetAdminRights(tg.ChatAdminRights{InviteUsers: true})
	s.rememberPeers(nil, []tg.ChatClass{ch})
	for _, k := range []model.ChannelEdit{model.ChannelPermissions, model.ChannelSlowMode, model.ChannelBoosts} {
		if !errors.Is(s.SaveChannel(ctx, id, k, m), model.ErrChatInaccessible) {
			t.Fatal("stale rights", k)
		}
	}
	if len(calls) != 3 {
		t.Fatal(calls)
	}
}

func TestGroupExceptionsRPC(t *testing.T) {
	ch := &tg.Channel{ID: 67, Megagroup: true}
	ch.SetAdminRights(tg.ChatAdminRights{BanUsers: true})
	ch.SetDefaultBannedRights(tg.ChatBannedRights{SendPolls: true})
	until := int(time.Now().Add(48 * time.Hour).Unix())
	user := &tg.User{ID: 65, FirstName: "Tim", AccessHash: 77}
	other := &tg.Channel{ID: 98, AccessHash: 321, Broadcast: true, Title: "Other"}
	calls := 0
	s, id := managedStore(t, ch, func(ctx context.Context, in bin.Encoder, out bin.Decoder) error {
		switch r := in.(type) {
		case *tg.ChannelsGetFullChannelRequest:
			*out.(*tg.MessagesChatFull) = tg.MessagesChatFull{Chats: []tg.ChatClass{ch}, FullChat: &tg.ChannelFull{ID: ch.ID, CanViewParticipants: true, BannedCount: 2, KickedCount: 1}}
		case *tg.ChannelsGetParticipantsRequest:
			page := &tg.ChannelsChannelParticipants{Users: []tg.UserClass{user}, Chats: []tg.ChatClass{other}}
			switch f := r.Filter.(type) {
			case *tg.ChannelParticipantsBanned:
				if f.Q != "query" {
					t.Fatal(f)
				}
				page.Participants = []tg.ChannelParticipantClass{
					&tg.ChannelParticipantBanned{Peer: &tg.PeerUser{UserID: user.ID}, Rank: "assistant", BannedRights: tg.ChatBannedRights{SendPhotos: true, UntilDate: until, Flags: 1 << 31, ManageTopics: true}},
					&tg.ChannelParticipantBanned{Peer: &tg.PeerChannel{ChannelID: other.ID}, Left: true, BannedRights: tg.ChatBannedRights{SendVideos: true}},
				}
			case *tg.ChannelParticipantsKicked:
				page.Participants = []tg.ChannelParticipantClass{&tg.ChannelParticipantBanned{Peer: &tg.PeerChannel{ChannelID: other.ID}, BannedRights: tg.ChatBannedRights{ViewMessages: true}}}
			case *tg.ChannelParticipantsRecent:
				page.Participants = []tg.ChannelParticipantClass{&tg.ChannelParticipant{UserID: user.ID}}
			default:
				t.Fatalf("wrong filter %T", f)
			}
			out.(*tg.ChannelsChannelParticipantsBox).ChannelParticipants = page
		case *tg.ChannelsEditBannedRequest:
			calls++
			rights := r.BannedRights
			switch calls {
			case 1:
				if !rights.SendPlain || !rights.EmbedLinks || rights.SendPolls || !rights.ManageTopics || rights.UntilDate != until || rights.Flags&(1<<31) == 0 || r.Participant.(*tg.InputPeerUser).UserID != user.ID {
					t.Fatal(r)
				}
			case 2:
				if rights.Flags != 0 || rights.UntilDate != 0 || r.Participant.(*tg.InputPeerChannel).ChannelID != other.ID {
					t.Fatal(r)
				}
			case 3:
				if rights.Flags != 0 || rights.UntilDate != 0 {
					t.Fatal("did not lift all restrictions", r)
				}
			default:
				t.Fatal("unexpected write", r)
			}
			return tgerr.New(400, "CHAT_NOT_MODIFIED")
		default:
			t.Fatalf("unexpected request %T", in)
		}
		if !readonly.Reads(in.(interface{ TypeName() string }).TypeName()) {
			t.Fatal("unexpected write")
		}
		return nil
	})
	ctx := t.Context()
	m, err := s.ChannelManage(ctx, id)
	if err != nil || m.Restricted != 2 || m.Kicked != 1 {
		t.Fatal(err)
	}
	exceptions, err := s.People(ctx, id, model.Exceptions, "query", 0)
	if err != nil || len(exceptions.People) != 2 || !exceptions.People[1].Restricted || exceptions.People[1].Member {
		t.Fatal(err, exceptions)
	}
	for _, k := range []model.PeopleKind{model.Blacklist, model.RestrictionPicker} {
		page, err := s.People(ctx, id, k, "", 0)
		if err != nil || len(page.People) != 1 || page.People[0].Banned != (k == model.Blacklist) {
			t.Fatal(page, err)
		}
	}
	if calls != 0 {
		t.Fatal("opening lists wrote to Telegram")
	}
	a := exceptions.People[0]
	r := model.GroupRestrictions{Flags: model.RestrictText, Until: until}
	if err := s.SetMemberRestrictions(ctx, id, a, r); err != nil {
		t.Fatal(err)
	}
	if err := s.ChangePerson(ctx, id, exceptions.People[1], model.ClearException, 0); err != nil {
		t.Fatal(err)
	}
	if err := s.ChangePerson(ctx, id, a, model.ClearException, 0); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []model.GroupRestrictions{{Flags: model.RestrictView}, {Flags: model.RestrictPolls}, {Flags: model.RestrictVoice, Until: int(time.Now().Unix()) + 5}} {
		if !errors.Is(s.SetMemberRestrictions(ctx, id, a, bad), model.ErrChatInaccessible) {
			t.Fatal("unauthorized edit", bad)
		}
	}
	a.Admin = true
	if !errors.Is(s.SetMemberRestrictions(ctx, id, a, r), model.ErrChatInaccessible) {
		t.Fatal("restricted admin")
	}
	a.Admin = false
	ch.SetAdminRights(tg.ChatAdminRights{InviteUsers: true})
	s.rememberPeers(nil, []tg.ChatClass{ch})
	if !errors.Is(s.SetMemberRestrictions(ctx, id, a, r), model.ErrChatInaccessible) || calls != 3 {
		t.Fatal("stale rights", calls)
	}
}
