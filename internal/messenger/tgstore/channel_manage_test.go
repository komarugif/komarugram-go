// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"github.com/gotd/td/bin"
	"github.com/gotd/td/telegram"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"
	"komarugram/internal/messenger/model"
	"komarugram/pkg/middlewares/readonly"
	"testing"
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
	if err != nil || m.Members != 30 || !m.Can(model.AdminAdd) || m.Can(model.AdminInfo) {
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
