// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"errors"
	"slices"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"

	"komarugram/internal/messenger/model"
	"komarugram/pkg/middlewares/readonly"
)

func callPeople(ids ...int64) (out []tg.GroupCallParticipant) {
	for _, id := range ids {
		out = append(out, tg.GroupCallParticipant{Peer: &tg.PeerUser{UserID: id}, Source: int(-id), Date: int(id)})
	}
	return out
}

// callServer is Telegram with one call in the channel 20.
type callServer struct {
	call    tg.GroupCall
	members []tg.GroupCallParticipant
	err     error
	reads   atomic.Int32
	// before runs as the call is read, before its answer.
	before func()
}

func (c *callServer) invoke(_ context.Context, in bin.Encoder, out bin.Decoder) error {
	if c.err != nil {
		return c.err
	}
	switch r := in.(type) {
	case *tg.ChannelsGetFullChannelRequest:
		full := &tg.ChannelFull{ID: 20}
		if c.call.ID != 0 {
			full.SetCall(&tg.InputGroupCall{ID: c.call.ID, AccessHash: c.call.AccessHash})
		}
		*out.(*tg.MessagesChatFull) = tg.MessagesChatFull{FullChat: full}
	case *tg.PhoneGetGroupCallRequest:
		c.reads.Add(1)
		answer := tg.PhoneGroupCall{Call: new(c.call)}
		answer.Participants = slices.Clone(c.members[:min(r.Limit, len(c.members))])
		if len(answer.Participants) < len(c.members) {
			answer.ParticipantsNextOffset = "more"
		}
		if c.before != nil {
			c.before()
		}
		*out.(*tg.PhoneGroupCall) = answer
	case *tg.PhoneGetGroupParticipantsRequest:
		*out.(*tg.PhoneGroupParticipants) = tg.PhoneGroupParticipants{Count: len(c.members), Participants: slices.Clone(c.members)}
	default:
		return errors.New("not asked for in this test")
	}
	return nil
}

func callStore(t *testing.T, server *callServer) (*Store, int64) {
	s, id := managedStore(t, &tg.Channel{ID: 20, Megagroup: true, CallActive: true, CallNotEmpty: true}, server.invoke)
	if err := s.LoadGroupCall(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	return s, id
}

func tell(t *testing.T, s *Store, u ...tg.UpdateClass) {
	t.Helper()
	if err := s.Handle(t.Context(), &tg.Updates{Updates: u}); err != nil {
		t.Fatal(err)
	}
}

func membersUpdate(version int, versioned bool, members ...tg.GroupCallParticipant) *tg.UpdateGroupCallParticipants {
	for i := range members {
		members[i].Versioned = versioned
	}
	return &tg.UpdateGroupCallParticipants{Call: &tg.InputGroupCall{ID: 7}, Version: version, Participants: members}
}

func memberIDs(c *model.GroupCall) (ids []int64) {
	for _, m := range c.Members {
		ids = append(ids, m.Chat.ID)
	}
	slices.Sort(ids)
	return ids
}

func joined(id int64) tg.GroupCallParticipant {
	p := callPeople(id)[0]
	p.JustJoined = true
	return p
}

func gone(id int64) tg.GroupCallParticipant {
	p := callPeople(id)[0]
	p.Left = true
	return p
}

func TestCallVersions(t *testing.T) {
	first := func() *callServer {
		return &callServer{call: tg.GroupCall{ID: 7, Version: 5, ParticipantsCount: 2}, members: callPeople(1, 2)}
	}
	for name, c := range map[string]struct {
		updates []tg.UpdateClass
		want    []int64
	}{
		"in turn":           {[]tg.UpdateClass{membersUpdate(6, true, joined(3)), membersUpdate(7, true, joined(4))}, []int64{1, 2, 3, 4}},
		"the later first":   {[]tg.UpdateClass{membersUpdate(7, true, gone(3)), membersUpdate(6, true, joined(3))}, []int64{1, 2}},
		"not versioned":     {[]tg.UpdateClass{membersUpdate(5, false, joined(3))}, []int64{1, 2, 3}},
		"told twice":        {[]tg.UpdateClass{membersUpdate(6, true, gone(1)), membersUpdate(6, true, gone(1))}, []int64{2}},
		"of the past":       {[]tg.UpdateClass{membersUpdate(4, true, gone(1)), membersUpdate(5, true, gone(2))}, []int64{1, 2}},
		"one that is ahead": {[]tg.UpdateClass{membersUpdate(8, true, joined(3))}, []int64{1, 2}},
	} {
		t.Run(name, func(t *testing.T) {
			s, id := callStore(t, first())
			tell(t, s, c.updates...)
			got := s.GroupCall(id)
			want := make([]int64, len(c.want))
			for i, u := range c.want {
				want[i] = peerID(&tg.PeerUser{UserID: u})
			}
			if ids := memberIDs(got); !slices.Equal(ids, want) || got.Count != len(want) {
				t.Errorf("%v, %d of them; want %v", ids, got.Count, want)
			}
		})
	}
}

func TestCallGapIsReadAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		server := &callServer{call: tg.GroupCall{ID: 7, Version: 5, ParticipantsCount: 1}, members: callPeople(1)}
		s, id := callStore(t, server)
		tell(t, s, membersUpdate(8, true, joined(4)))
		// Telegram has gone on to the version before the one that waits.
		server.call.Version, server.members = 7, callPeople(1, 2, 3)
		server.call.ParticipantsCount = 3
		time.Sleep(callGap - time.Millisecond)
		synctest.Wait()
		if n := server.reads.Load(); n != 1 {
			t.Fatal("read again before its time:", n)
		}
		time.Sleep(time.Second)
		synctest.Wait()
		if got := s.GroupCall(id); len(got.Members) != 4 || server.reads.Load() != 2 {
			t.Fatalf("%d members after %d reads", len(got.Members), server.reads.Load())
		}
	})
}

// An update that comes as the call is read is not lost with what was known
// before.
func TestCallUpdateWhileRead(t *testing.T) {
	server := &callServer{call: tg.GroupCall{ID: 7, Version: 5, ParticipantsCount: 1}, members: callPeople(1)}
	s, id := callStore(t, server)
	server.before = func() { tell(t, s, membersUpdate(7, true, joined(3))) }
	server.call.Version, server.members = 6, callPeople(1, 2)
	server.call.ParticipantsCount = 2
	if err := s.LoadGroupCall(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	if got := s.GroupCall(id); len(got.Members) != 3 || got.Count != 3 {
		t.Fatalf("%d members, count %d", len(got.Members), got.Count)
	}
}

func TestCallMinMember(t *testing.T) {
	full := callPeople(1)[0]
	full.MutedByYou = true
	full.SetVolume(4000)
	s, id := callStore(t, &callServer{call: tg.GroupCall{ID: 7, Version: 5, ParticipantsCount: 1}, members: []tg.GroupCallParticipant{full}})
	min := callPeople(1)[0]
	min.Min, min.Muted = true, true
	min.SetVolume(10000)
	tell(t, s, membersUpdate(6, true, min))
	if m := s.GroupCall(id).Members[0]; !m.MutedHere || m.Volume != 4000 || !m.Muted || m.Source != uint32(1<<32-1) {
		t.Fatalf("%+v", m)
	}
}

func TestCallPages(t *testing.T) {
	var ids []int64
	for i := range int64(40) {
		ids = append(ids, i+1)
	}
	s, id := callStore(t, &callServer{call: tg.GroupCall{ID: 7, Version: 5, ParticipantsCount: 40}, members: callPeople(ids...)})
	if c := s.GroupCall(id); len(c.Members) != callBarMembers || c.Count != 40 || c.All {
		t.Fatalf("%d of %d", len(c.Members), c.Count)
	}
	stop := s.WatchGroupCall(id, func() {})
	if err := s.MoreCallMembers(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	if c := s.GroupCall(id); len(c.Members) != 40 || !c.All {
		t.Fatalf("%d of %d", len(c.Members), c.Count)
	}
	stop()
	if c := s.GroupCall(id); len(c.Members) != callKept || c.Count != 40 || c.All {
		t.Fatalf("a room closed keeps %d of %d", len(c.Members), c.Count)
	}
}

func TestCallComesAndGoes(t *testing.T) {
	server := &callServer{}
	s, id := managedStore(t, &tg.Channel{ID: 20, Megagroup: true}, server.invoke)
	if s.CallMark(id) != model.CallNone || !errors.Is(s.LoadGroupCall(t.Context(), id), model.ErrNoCall) {
		t.Fatal("a call where there is none")
	}
	began := &tg.UpdateGroupCall{Call: &tg.GroupCall{ID: 7, Version: 1, ParticipantsCount: 1, Title: "Talk"}}
	began.SetPeer(&tg.PeerChannel{ChannelID: 20})
	tell(t, s, began)
	if c := s.GroupCall(id); c == nil || c.Title != "Talk" || s.CallMark(id) != model.CallActive {
		t.Fatalf("%+v", c)
	}
	tell(t, s, &tg.UpdateGroupCall{Call: &tg.GroupCallDiscarded{ID: 7}})
	if s.GroupCall(id) != nil || s.CallMark(id) != model.CallNone {
		t.Fatal("a call that is over")
	}
	tell(t, s, began)
	server.err = &tgerr.Error{Code: 403, Type: "GROUPCALL_FORBIDDEN"}
	if err := s.LoadGroupCall(t.Context(), id); !errors.Is(err, model.ErrNoCall) || s.GroupCall(id) != nil {
		t.Fatal(err)
	}
}

func TestCallsReadOnly(t *testing.T) {
	for req, reads := range map[interface{ TypeName() string }]bool{
		&tg.PhoneGetGroupCallRequest{}: true, &tg.PhoneGetGroupParticipantsRequest{}: true,
		&tg.PhoneJoinGroupCallRequest{}: false, &tg.PhoneEditGroupCallParticipantRequest{}: false, &tg.PhoneDiscardGroupCallRequest{}: false,
	} {
		if readonly.Reads(req.TypeName()) != reads {
			t.Error(req.TypeName(), "reads:", !reads)
		}
	}
}
