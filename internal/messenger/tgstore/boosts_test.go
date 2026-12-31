// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"errors"
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"

	"komarugram/internal/messenger/model"
	"komarugram/pkg/middlewares/readonly"
)

func TestBoostsReadOnly(t *testing.T) {
	for _, req := range []interface{ TypeName() string }{&tg.PremiumGetBoostsStatusRequest{}, &tg.PremiumGetBoostsListRequest{}, &tg.PremiumGetMyBoostsRequest{}} {
		if !readonly.Reads(req.TypeName()) {
			t.Error("refused", req.TypeName())
		}
	}
	if readonly.Reads((&tg.PremiumApplyBoostRequest{}).TypeName()) {
		t.Error("a boost given by a client that only reads")
	}
}

func TestBoostRights(t *testing.T) {
	stories := &tg.Channel{ID: 20, Broadcast: true}
	stories.SetAdminRights(tg.ChatAdminRights{PostStories: true})
	links := &tg.Channel{ID: 20, Broadcast: true}
	links.SetAdminRights(tg.ChatAdminRights{InviteUsers: true})
	for name, c := range map[string]struct {
		ch             *tg.Channel
		offered, admin bool
	}{
		"subscriber":      {&tg.Channel{ID: 20, Broadcast: true}, true, false},
		"not in it":       {&tg.Channel{ID: 20, Broadcast: true, Left: true}, true, false},
		"group's owner":   {&tg.Channel{ID: 20, Megagroup: true, Creator: true}, true, true},
		"stories' admin":  {stories, true, true},
		"links' admin":    {links, true, false},
		"direct messages": {&tg.Channel{ID: 20, Megagroup: true, Monoforum: true, Creator: true}, false, false},
	} {
		s, id := managedStore(t, c.ch, nil)
		if s.BoostOffered(id) != c.offered || s.BoostsAvailable(id) != c.admin {
			t.Errorf("%s: offered %v, page %v", name, s.BoostOffered(id), s.BoostsAvailable(id))
		}
	}
}

func TestMyBoosts(t *testing.T) {
	now := int(time.Now().Unix())
	slot := func(id int, channel int64, cooldown int) tg.MyBoost {
		b := tg.MyBoost{Slot: id, Expires: now + 1000}
		if channel != 0 {
			b.SetPeer(&tg.PeerChannel{ChannelID: channel})
		}
		if cooldown != 0 {
			b.SetCooldownUntilDate(cooldown)
		}
		return b
	}
	s, id := managedStore(t, &tg.Channel{ID: 20, Broadcast: true}, func(_ context.Context, in bin.Encoder, out bin.Decoder) error {
		*out.(*tg.PremiumMyBoosts) = tg.PremiumMyBoosts{
			MyBoosts: []tg.MyBoost{slot(1, 20, 0), slot(2, 0, 0), slot(3, 0, now-5), slot(4, 0, now+500), slot(5, 30, now+500), slot(6, 30, 0)},
			Chats:    []tg.ChatClass{&tg.Channel{ID: 30, Megagroup: true, Title: "Other"}},
		}
		return nil
	})
	got, err := s.MyBoosts(t.Context(), id)
	if err != nil || !slices.Equal(got.Here, []int{1}) || !slices.Equal(got.Free, []int{2, 3}) || len(got.Other) != 3 {
		t.Fatalf("%+v, %v", got, err)
	}
	if o := got.Other[1]; o.ID != 5 || o.Chat.Title != "Other" || o.Chat.Kind != model.KindGroup || o.Wait(time.Now()) == 0 {
		t.Fatalf("%+v", o)
	}
}

func TestApplyBoosts(t *testing.T) {
	var fail error
	var applied []int
	refreshed := 0
	s, id := managedStore(t, &tg.Channel{ID: 20, Megagroup: true}, func(_ context.Context, in bin.Encoder, out bin.Decoder) error {
		switch r := in.(type) {
		case *tg.PremiumApplyBoostRequest:
			applied, _ = r.GetSlots()
			return fail
		case *tg.ChannelsGetFullChannelRequest:
			refreshed++
			out.(*tg.MessagesChatFull).FullChat = &tg.ChannelFull{ID: 20, BoostsApplied: 2, BoostsUnrestrict: 2}
			return nil
		}
		t.Fatalf("%T", in)
		return nil
	})
	if err := s.ApplyBoosts(t.Context(), id, []int{4, 7}); err != nil || !slices.Equal(applied, []int{4, 7}) {
		t.Fatal(applied, err)
	}
	s.history.mu.Lock()
	lifted := s.history.peers[id].Rights.Unrestricted
	s.history.mu.Unlock()
	if refreshed != 1 || !lifted {
		t.Fatal("the group's restrictions were not read again", refreshed, lifted)
	}
	fail = tgerr.New(420, "FLOOD_WAIT_90")
	var wait model.StatsWait
	if err := s.ApplyBoosts(t.Context(), id, []int{4}); !errors.As(err, &wait) || wait.Delay != 90*time.Second {
		t.Fatal(err)
	}
}

func TestBoosters(t *testing.T) {
	s, id := managedStore(t, &tg.Channel{ID: 20, Broadcast: true, Creator: true}, func(_ context.Context, in bin.Encoder, out bin.Decoder) error {
		r := in.(*tg.PremiumGetBoostsListRequest)
		if !r.Gifts || r.Offset != "next" || r.Limit != boostersMore {
			t.Fatal(r)
		}
		gifted, pending := tg.Boost{ID: "a", Gift: true, Expires: 90}, tg.Boost{ID: "b", Giveaway: true}
		gifted.SetUserID(5)
		gifted.SetMultiplier(3)
		pending.SetStars(500)
		page := out.(*tg.PremiumBoostsList)
		*page = tg.PremiumBoostsList{Count: 60, Boosts: []tg.Boost{gifted, pending}, Users: []tg.UserClass{&tg.User{ID: 5, FirstName: "Ann"}}}
		page.SetNextOffset("more")
		return nil
	})
	got, err := s.Boosters(t.Context(), id, true, "next")
	if err != nil || got.Total != 60 || got.Next != "more" || len(got.Boosts) != 2 {
		t.Fatalf("%+v, %v", got, err)
	}
	if b := got.Boosts[0]; b.User.Title != "Ann" || b.Multiplier != 3 || !b.Gift || b.Expires.Unix() != 90 {
		t.Errorf("%+v", b)
	}
	if b := got.Boosts[1]; b.User.ID != 0 || b.Multiplier != 1 || b.Stars != 500 {
		t.Errorf("%+v", b)
	}
}

func TestBoostColorLevels(t *testing.T) {
	color := func(channel, group int, colors ...int) tg.HelpPeerColorOption {
		c := tg.HelpPeerColorOption{}
		if channel >= 0 {
			c.SetChannelMinLevel(channel)
		}
		if group >= 0 {
			c.SetGroupMinLevel(group)
		}
		if len(colors) > 0 {
			c.SetColors(&tg.HelpPeerColorSet{Colors: colors})
		}
		return c
	}
	raw := &tg.HelpPeerColors{Colors: []tg.HelpPeerColorOption{color(1, -1), color(1, 2, 5), color(2, 2, 5, 6), color(-1, -1)}}
	names, links := colorLevels(raw, false)
	if !maps.Equal(names, map[int]int{1: 2}) || !maps.Equal(links, map[int]int{1: 2, 2: 1}) {
		t.Error("channel", names, links)
	}
	if _, links = colorLevels(raw, true); !maps.Equal(links, map[int]int{2: 2}) {
		t.Error("group", links)
	}
	// A color of no level comes with the first level that adds one.
	if got := profileLevels(&tg.HelpPeerColors{Colors: []tg.HelpPeerColorOption{color(0, 0), color(5, 3), color(7, 3)}}, false); !maps.Equal(got, map[int]int{5: 2, 7: 1}) {
		t.Error("profile", got)
	}
}

func TestBoostRules(t *testing.T) {
	group := &tg.Channel{ID: 20, Megagroup: true}
	group.SetAdminRights(tg.ChatAdminRights{BanUsers: true})
	group.SetDefaultBannedRights(tg.ChatBannedRights{SendPhotos: true})
	set := -1
	var fail error
	s, id := managedStore(t, group, func(_ context.Context, in bin.Encoder, out bin.Decoder) error {
		switch r := in.(type) {
		case *tg.ChannelsGetFullChannelRequest:
			*out.(*tg.MessagesChatFull) = tg.MessagesChatFull{FullChat: &tg.ChannelFull{ID: 20, BoostsUnrestrict: 3}, Chats: []tg.ChatClass{group}}
		case *tg.ChannelsSetBoostsToUnblockRestrictionsRequest:
			set = r.Boosts
			if fail == nil {
				out.(*tg.UpdatesBox).Updates = &tg.Updates{}
			}
			return fail
		default:
			t.Fatalf("%T", in)
		}
		return nil
	})
	rules, err := s.BoostRules(t.Context(), id)
	if err != nil || rules != (model.BoostRules{Can: true, Limited: true, ToLift: 3}) {
		t.Fatal(rules, err)
	}
	if err := s.SetBoostsToLift(t.Context(), id, 0); err != nil || set != 0 {
		t.Fatal(set, err)
	}
	fail = tgerr.New(400, "CHAT_NOT_MODIFIED")
	if err := s.SetBoostsToLift(t.Context(), id, 2); err != nil || set != 2 {
		t.Fatal(set, err)
	}
	if err := s.SetBoostsToLift(t.Context(), id, model.MaxBoostsToLift+1); err == nil || set != 2 {
		t.Fatal("asked for more boosts than a group may")
	}
}

// Who may not write in a group is told how many boosts more would let them,
// and not one that is restricted alone.
func TestBoostsToLift(t *testing.T) {
	group := &tg.Channel{ID: 20, Megagroup: true}
	group.SetDefaultBannedRights(tg.ChatBannedRights{SendMessages: true})
	applied := 1
	s, id := managedStore(t, group, func(_ context.Context, in bin.Encoder, out bin.Decoder) error {
		*out.(*tg.MessagesChatFull) = tg.MessagesChatFull{FullChat: &tg.ChannelFull{ID: 20, BoostsUnrestrict: 3, BoostsApplied: applied}, Chats: []tg.ChatClass{group}}
		return nil
	})
	read := func() model.SendPermissions {
		t.Helper()
		if err := s.refreshPermissions(t.Context(), id, true); err != nil {
			t.Fatal(err)
		}
		// What comes of the group with a message does not tell.
		s.rememberPeers(nil, []tg.ChatClass{group})
		return s.SendPermissions(id)
	}
	if p := read(); p.BoostsToLift != 2 || !p.LiftedByBoosts(model.SendText) {
		t.Fatalf("%+v", p)
	}
	group.SetBannedRights(tg.ChatBannedRights{SendMessages: true, UntilDate: 1<<31 - 1})
	if p := read(); p.LiftedByBoosts(model.SendText) {
		t.Fatal("boosts lift no restriction of one's own")
	}
	group.SetBannedRights(tg.ChatBannedRights{})
	applied = 3
	if p := read(); p.BoostsToLift != 0 || !p.Allows(model.SendText) {
		t.Fatalf("%+v", p)
	}
}
