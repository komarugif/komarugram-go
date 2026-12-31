// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"fmt"
	"testing"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"

	"komarugram/internal/messenger/model"
)

func TestCommunityOwnerLifecycle(t *testing.T) {
	for _, group := range []bool{false, true} {
		t.Run(fmt.Sprint("megagroup=", group), func(t *testing.T) {
			ctx := t.Context()
			s := testStore(t)
			ch := &tg.Channel{ID: 40, Creator: true, Broadcast: !group, Megagroup: group, Title: "Chat", AccessHash: 51, Photo: &tg.ChatPhotoEmpty{}}
			s.rememberPeers(nil, []tg.ChatClass{ch})
			chat := peerID(&tg.PeerChannel{ChannelID: 40})
			id := peerID(&tg.PeerChannel{ChannelID: 75})
			s.chats = []model.Chat{{ID: chat, Title: "Chat", Last: model.Preview{Text: "history"}}}
			old := s.chats
			d := &tg.Community{ID: 75, Creator: true, Title: "Club", CollapsedInDialogs: true, Photo: &tg.ChatPhotoEmpty{}}
			d.SetAccessHash(52)
			d.SetDefaultBannedRights(tg.ChatBannedRights{ManageLinkedPeers: true, SendMessages: true})
			var calls int
			s.history.api = composerAPI(func(in bin.Encoder) (bin.Encoder, error) {
				switch r := in.(type) {
				case *tg.ChannelsGetFullChannelRequest:
					return &tg.MessagesChatFull{FullChat: &tg.CommunityFull{ID: 75, ChatPhoto: &tg.PhotoEmpty{}}}, nil
				case *tg.CommunitiesCreateRequest:
					if !r.Hidden || r.Title != "Club" || r.Peer.(*tg.InputPeerChannel).ChannelID != 40 {
						return nil, fmt.Errorf("wrong create %v", r)
					}
					return &tg.UpdatesCombined{Chats: []tg.ChatClass{d}}, nil
				case *tg.CommunitiesTogglePeerLinkRequest:
					calls++
					if r.Community.(*tg.InputChannel).AccessHash != 52 || r.Peer.(*tg.InputPeerChannel).AccessHash != 51 || r.Deleted != (calls == 1) || r.Visible != (calls == 2) || r.Hidden {
						return nil, fmt.Errorf("wrong toggle %v", r)
					}
					return &tg.BoolTrue{}, nil
				case *tg.ChannelsEditTitleRequest:
					if r.Title != "New" {
						return nil, fmt.Errorf("wrong name")
					}
					renamed := *d
					renamed.Title = r.Title
					return &tg.Updates{Chats: []tg.ChatClass{&renamed}}, nil
				case *tg.MessagesEditChatDefaultBannedRightsRequest:
					if r.BannedRights.ManageLinkedPeers || !r.BannedRights.SendMessages || r.BannedRights.Flags.Has(28) {
						return nil, fmt.Errorf("wrong restrictions %v", r.BannedRights)
					}
					renamed := *d
					renamed.Title = "New"
					renamed.SetDefaultBannedRights(r.BannedRights)
					return &tg.Updates{Chats: []tg.ChatClass{&renamed}}, nil
				case *tg.ChannelsDeleteChannelRequest:
					if r.Channel.(*tg.InputChannel).ChannelID != 75 {
						return nil, fmt.Errorf("deleted chat instead of community")
					}
					return &tg.Updates{}, nil
				}
				return nil, fmt.Errorf("unexpected %T", in)
			})
			created, err := s.CreateCommunity(ctx, chat, "  Club ", true)
			if err != nil || created != id || s.LinkedCommunity(chat) != id || old[0].Community != 0 || s.Chats()[0].Community != id || !s.Community(id).OnlyAdmins || !s.CanSetProfilePhoto(id) {
				t.Fatal(created, err, s.Community(id))
			}
			if err = s.UnlinkCommunity(ctx, id, chat); err != nil || s.LinkedCommunity(chat) != 0 || s.Chats()[0].Community != 0 {
				t.Fatal(err)
			}
			if pending, err := s.LinkCommunity(ctx, id, chat, false); err != nil || pending || s.LinkedCommunity(chat) != id {
				t.Fatal(err)
			}
			if err = s.SaveCommunity(ctx, id, "New", false); err != nil || s.Community(id).OnlyAdmins || s.Chats()[1].Title != "New" {
				t.Fatal(err, s.Community(id))
			}
			if err = s.DeleteCommunity(ctx, id); err != nil || s.LinkedCommunity(chat) != 0 || len(s.Chats()) != 1 || s.Chats()[0].Last.Text != "history" || s.Chats()[0].Community != 0 || calls != 2 {
				t.Fatal(s.Chats(), err)
			}
		})
	}
}

func TestCommunityRequestAndPermissions(t *testing.T) {
	s := testStore(t)
	ch := &tg.Channel{ID: 41, Title: "News", Creator: true, Broadcast: true}
	d := &tg.Community{ID: 42, Title: "Club", Photo: &tg.ChatPhotoEmpty{}}
	d.SetDefaultBannedRights(tg.ChatBannedRights{ManageLinkedPeers: true})
	d.SetAccessHash(55)
	chat := peerID(&tg.PeerChannel{ChannelID: 41})
	id := peerID(&tg.PeerChannel{ChannelID: 42})
	s.rememberPeers(nil, []tg.ChatClass{ch})
	s.history.api = composerAPI(func(in bin.Encoder) (bin.Encoder, error) {
		switch r := in.(type) {
		case *tg.CommunitiesGetJoinedCommunitiesRequest:
			return &tg.MessagesChats{Chats: []tg.ChatClass{d, &tg.CommunityForbidden{ID: 99, Title: "Forbidden"}}}, nil
		case *tg.CommunitiesTogglePeerLinkRequest:
			if r.Deleted || r.Visible || !r.Hidden {
				return nil, fmt.Errorf("wrong hidden flag")
			}
			return nil, tgerr.New(400, "COMMUNITY_REQUEST_CREATED")
		case *tg.ChannelsGetFullChannelRequest:
			return &tg.MessagesChatFull{FullChat: &tg.CommunityFull{ID: 42, ChatPhoto: &tg.PhotoEmpty{}}}, nil
		}
		return nil, fmt.Errorf("unexpected %T", in)
	})
	ctx := t.Context()
	list, err := s.JoinedCommunities(ctx, chat)
	if err != nil || len(list) != 1 || !list[0].NeedsApproval() {
		t.Fatal(list, err)
	}
	if pending, err := s.LinkCommunity(ctx, id, chat, true); err != nil || !pending || s.LinkedCommunity(chat) != 0 {
		t.Fatal(pending, err)
	}
	if s.SaveCommunity(ctx, id, "Renamed", false) != model.ErrChatInaccessible || s.DeleteCommunity(ctx, id) != model.ErrChatInaccessible {
		t.Fatal("non-admin edited community")
	}
	ch.Creator = false
	ch.SetAdminRights(tg.ChatAdminRights{ChangeInfo: true})
	s.rememberPeers(nil, []tg.ChatClass{ch})
	if _, err := s.CreateCommunity(ctx, chat, "Denied", false); err != model.ErrChatInaccessible {
		t.Fatal(err)
	}
	if _, err := s.LinkCommunity(ctx, id, chat, true); err != model.ErrChatInaccessible {
		t.Fatal(err)
	}
}

func TestCommunityModeration(t *testing.T) {
	s := testStore(t)
	ctx := t.Context()
	id := peerID(&tg.PeerChannel{ChannelID: 22})
	chat := peerID(&tg.PeerChannel{ChannelID: 23})
	d := &tg.Community{ID: 22, Title: "Club"}
	d.SetAdminRights(tg.ChatAdminRights{ManageLinkedPeers: true, BanUsers: true, AddAdmins: true})
	s.rememberPeers(nil, []tg.ChatClass{d})
	var approved, rejected, edited, banned bool
	s.history.api = composerAPI(func(in bin.Encoder) (bin.Encoder, error) {
		switch r := in.(type) {
		case *tg.ChannelsGetFullChannelRequest:
			return &tg.MessagesChatFull{FullChat: &tg.CommunityFull{ID: 22, ChatPhoto: &tg.PhotoEmpty{}}}, nil
		case *tg.CommunitiesGetPeerLinkRequestsRequest:
			if r.Offset != "cursor" {
				return nil, fmt.Errorf("offset %q", r.Offset)
			}
			return &tg.CommunitiesPeerLinkRequests{TotalCount: 1,
				Requests: []tg.CommunityPeerRequest{{Peer: &tg.PeerChannel{ChannelID: 23}, RequestedBy: 3}},
				Users:    []tg.UserClass{&tg.User{ID: 3, FirstName: "Tim", AccessHash: 77}},
				Chats:    []tg.ChatClass{&tg.Channel{ID: 23, Title: "Dev", Megagroup: true, Photo: &tg.ChatPhotoEmpty{}}}}, nil
		case *tg.CommunitiesTogglePeerLinkRequestApprovalRequest:
			approved = !r.Reject && r.Peer.(*tg.InputPeerChannel).ChannelID == 23
		case *tg.CommunitiesToggleAllPeerLinkRequestApprovalRequest:
			rejected = r.Reject
		case *tg.ChannelsEditAdminRequest:
			edited = r.AdminRights.ManageLinkedPeers && !r.AdminRights.ChangeInfo && !r.AdminRights.PostMessages
		case *tg.CommunitiesGetParticipantJoinedChatsRequest:
			return &tg.CommunitiesParticipantJoinedChats{JoinedChatIDs: []int64{23, 24}, CreatorChatIDs: []int64{23}}, nil
		case *tg.CommunitiesToggleParticipantBannedRequest:
			banned = !r.Unban && r.Participant.(*tg.InputPeerUser).UserID == 3
		default:
			return nil, fmt.Errorf("unexpected %T", in)
		}
		if _, ok := in.(*tg.ChannelsEditAdminRequest); ok {
			return &tg.Updates{}, nil
		}
		return &tg.BoolTrue{}, nil
	})
	page, err := s.CommunityRequests(ctx, id, "cursor")
	if err != nil || len(page.Requests) != 1 || page.Requests[0].By != "Tim" || !page.Requests[0].Hidden || page.Requests[0].Chat.ID != chat {
		t.Fatal(page, err)
	}
	if err = s.DecideCommunityRequest(ctx, id, chat, false); err != nil || !approved || s.LinkedCommunity(chat) != id {
		t.Fatal(err)
	}
	if err = s.DecideCommunityRequest(ctx, id, 0, true); err != nil || !rejected {
		t.Fatal(err)
	}
	person := model.ChannelPerson{Chat: s.personChat(3)}
	if err = s.SetCommunityAdmin(ctx, id, person, model.AdminLinked|model.AdminInfo|model.AdminPost); err != nil || !edited {
		t.Fatal(err)
	}
	impact, err := s.CommunityBanImpact(ctx, id, 3)
	if err != nil || impact.Joined != 2 || impact.Owned != 1 {
		t.Fatal(impact, err)
	}
	if err = s.SetCommunityBan(ctx, id, 3, true); err != nil || !banned {
		t.Fatal(err)
	}
	d.SetAdminRights(tg.ChatAdminRights{ChangeInfo: true})
	s.rememberPeers(nil, []tg.ChatClass{d})
	if err = s.DecideCommunityRequest(ctx, id, chat, true); err != model.ErrChatInaccessible {
		t.Fatal("rights revoked", err)
	}
}

// An update that brings the bot anew does not make it someone else's.
func TestCommunityOwnedBot(t *testing.T) {
	s := testStore(t)
	d := &tg.Community{ID: 42, Title: "Club", Photo: &tg.ChatPhotoEmpty{}}
	d.SetAccessHash(55)
	s.rememberPeers(nil, []tg.ChatClass{d})
	id := peerID(&tg.PeerChannel{ChannelID: 42})
	bot := &tg.User{ID: 7, Bot: true, FirstName: "Helper", AccessHash: 70}
	var linked bool
	s.history.api = composerAPI(func(in bin.Encoder) (bin.Encoder, error) {
		switch r := in.(type) {
		case *tg.ChannelsGetAdminedPublicChannelsRequest:
			return &tg.MessagesChats{}, nil
		case *tg.BotsGetAdminedBotsRequest:
			return &tg.UserClassVector{Elems: []tg.UserClass{bot}}, nil
		case *tg.CommunitiesTogglePeerLinkRequest:
			linked = r.Peer.(*tg.InputPeerUser).UserID == 7
			return &tg.BoolTrue{}, nil
		case *tg.ChannelsGetFullChannelRequest:
			return &tg.MessagesChatFull{FullChat: &tg.CommunityFull{ID: 42, ChatPhoto: &tg.PhotoEmpty{}}}, nil
		}
		return nil, fmt.Errorf("unexpected %T", in)
	})
	list, err := s.CommunityCandidates(t.Context(), id)
	if err != nil || len(list) != 1 || list[0].ID != 7 {
		t.Fatal(list, err)
	}
	s.rememberPeers([]tg.UserClass{bot}, nil)
	if _, err := s.LinkCommunity(t.Context(), id, 7, false); err != nil || !linked {
		t.Fatal(err, linked)
	}
}
