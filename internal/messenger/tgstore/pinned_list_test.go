// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/tg"

	"komarugram/internal/messenger/model"
)

// pinnedForum is a forum, channel 30, whose server keeps what is pinned in
// it: the messages by id, with the topic of each.
type pinnedForum struct {
	s       *Store
	chat    int64
	pinned  map[int]int
	unpins  []tg.MessagesUnpinAllMessagesRequest
	queries []string
}

func newPinnedForum(t *testing.T, pinned map[int]int) *pinnedForum {
	s := testStore(t)
	s.rememberPeers(nil, []tg.ChatClass{&tg.Channel{ID: 30, AccessHash: 31, Megagroup: true, Forum: true, Title: "Team"}})
	f := &pinnedForum{s: s, chat: peerID(&tg.PeerChannel{ChannelID: 30}), pinned: pinned}
	s.history.api = composerAPI(func(in bin.Encoder) (bin.Encoder, error) {
		switch r := in.(type) {
		case *tg.MessagesSearchRequest:
			if _, ok := r.Filter.(*tg.InputMessagesFilterPinned); !ok {
				return nil, fmt.Errorf("filter %T", r.Filter)
			}
			if r.Q != "" {
				f.queries = append(f.queries, r.Q)
			}
			return f.page(r), nil
		case *tg.MessagesGetRepliesRequest:
			return &tg.MessagesChannelMessages{}, nil
		case *tg.ChannelsGetMessagesRequest:
			id := r.ID[0].(*tg.InputMessageID).ID
			return &tg.MessagesChannelMessages{Messages: []tg.MessageClass{topicMessage(id, 7, false, fmt.Sprint("message ", id))}}, nil
		case *tg.MessagesUpdatePinnedMessageRequest:
			return &tg.Updates{}, nil
		case *tg.MessagesUnpinAllMessagesRequest:
			f.unpins = append(f.unpins, *r)
			return &tg.MessagesAffectedHistory{}, nil
		}
		return nil, fmt.Errorf("unexpected %T", in)
	})
	return f
}

// page answers as Telegram: newest first, from the message before the offset,
// moved by AddOffset.
func (f *pinnedForum) page(r *tg.MessagesSearchRequest) *tg.MessagesChannelMessages {
	var ids []int
	for id, topic := range f.pinned {
		if r.TopMsgID == 0 || r.TopMsgID == topic {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	slices.Reverse(ids)
	from := 0
	if r.OffsetID != 0 {
		for from < len(ids) && ids[from] >= r.OffsetID {
			from++
		}
	}
	from = max(from+r.AddOffset, 0)
	out := &tg.MessagesChannelMessages{Count: len(ids)}
	for _, id := range ids[min(from, len(ids)):min(from+r.Limit, len(ids))] {
		out.Messages = append(out.Messages, topicMessage(id, f.pinned[id], false, fmt.Sprint("message ", id)))
	}
	return out
}

func (f *pinnedForum) update(t *testing.T, pin bool, ids ...int) {
	t.Helper()
	if err := f.s.Handle(t.Context(), &tg.UpdateShort{Update: &tg.UpdatePinnedChannelMessages{Pinned: pin, ChannelID: 30, Messages: ids}}); err != nil {
		t.Fatal(err)
	}
}

// waitList waits for a list to have the messages and the count.
func waitList(t *testing.T, s *Store, list int64, count int, want ...model.MessageID) model.History {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		h := s.History(list)
		var ids []model.MessageID
		for _, m := range h.Messages {
			ids = append(ids, m.Key.MessageID)
		}
		if slices.Equal(ids, want) && !h.LoadingOlder && h.Count == count {
			return h
		}
		if time.Now().After(deadline) {
			t.Fatalf("the list has %v of %d, want %v of %d; %v", ids, h.Count, want, count, h.Err)
		}
		time.Sleep(time.Millisecond)
	}
}

// A topic has the pinned messages that are in it, and the forum all of them:
// each follows what is pinned and unpinned, of a topic not named too.
func TestPinnedOfTopic(t *testing.T) {
	f := newPinnedForum(t, map[int]int{20: 7, 21: 9, 30: 7})
	s := f.s
	topic := s.OpenTopic(f.chat, model.Topic{ID: 7, Title: "Release"}).ID
	other := s.OpenTopic(f.chat, model.Topic{ID: 9, Title: "Chat"}).ID
	if got := waitPinned(t, s, topic, 2); !slices.Equal(got, []model.MessageID{20, 30}) {
		t.Fatal("the topic has", got)
	}
	waitPinned(t, s, other, 1)
	waitPinned(t, s, f.chat, 3)
	if !s.CanPin(topic, 21) || s.CanPin(topic, 20) || !s.CanUnpin(topic, 20) || s.CanUnpin(topic, 21) {
		t.Fatal("the topic takes another's pinned message for its own")
	}
	// Nothing is known of message 35 but that it is pinned.
	f.pinned[35] = 7
	f.update(t, true, 35)
	waitPinned(t, s, topic, 3)
	if got := waitPinned(t, s, other, 1); got[0] != 21 {
		t.Fatal("the other topic has", got)
	}
	waitPinned(t, s, f.chat, 4)

	// All of one topic: the other, and its place in the forum, stay.
	release := s.WithholdPinned(topic, nil)
	if len(s.PinnedMessages(topic)) != 0 || len(s.PinnedMessages(other)) != 1 || len(s.PinnedMessages(f.chat)) != 1 {
		t.Fatal("withheld:", s.PinnedMessages(topic), s.PinnedMessages(other), s.PinnedMessages(f.chat))
	}
	if err := s.UnpinMessages(t.Context(), topic, nil); err != nil {
		t.Fatal(err)
	}
	release()
	if len(f.unpins) != 1 || f.unpins[0].TopMsgID != 7 {
		t.Fatalf("asked %+v", f.unpins)
	}
	if len(s.PinnedMessages(topic)) != 0 || len(s.PinnedMessages(other)) != 1 || !slices.Equal(s.PinnedMessages(f.chat), []model.MessageID{21}) {
		t.Fatal("unpinned:", s.PinnedMessages(topic), s.PinnedMessages(other), s.PinnedMessages(f.chat))
	}
	// A message deleted is not pinned, in the topic neither.
	if err := s.Handle(t.Context(), &tg.UpdateShort{Update: &tg.UpdateDeleteChannelMessages{ChannelID: 30, Messages: []int{21}}}); err != nil {
		t.Fatal(err)
	}
	if len(s.PinnedMessages(other)) != 0 || len(s.PinnedMessages(f.chat)) != 0 {
		t.Fatal("a deleted message is pinned")
	}
}

// The list pages through all that is pinned, and follows what changes.
func TestPinnedList(t *testing.T) {
	pinned := map[int]int{}
	for id := 101; id <= 180; id++ {
		pinned[id] = 7
	}
	pinned[90] = 9
	f := newPinnedForum(t, pinned)
	s := f.s
	ids := func(from, to model.MessageID) (out []model.MessageID) {
		for id := from; id <= to; id++ {
			out = append(out, id)
		}
		return out
	}
	topic := s.OpenTopic(f.chat, model.Topic{ID: 7, Title: "Release"}).ID
	waitPinned(t, s, topic, 80)
	list := s.OpenPinnedList(topic, 0)
	if !isThread(list) || s.OpenPinnedList(f.chat, 0) == list {
		t.Fatal("the topic's list is the forum's")
	}
	h := waitList(t, s, list, 80, ids(131, 180)...)
	if !h.HasOlder || h.HasNewer || h.ThreadRoot != 7 {
		t.Fatalf("the newest page: %t %t %d", h.HasOlder, h.HasNewer, h.ThreadRoot)
	}
	s.LoadOlder(list)
	if h = waitList(t, s, list, 80, ids(101, 180)...); h.HasOlder {
		t.Fatal("there is more before the oldest")
	}
	// What the list shows is what is pinned, whatever chat it is asked of.
	if !slices.Equal(s.PinnedMessages(list), s.PinnedMessages(topic)) || !s.CanUnpin(list, 110) || s.CanPin(list, 110) {
		t.Fatal("the list's messages are not pinned")
	}
	if m, state := s.LookupMessage(list, 110); state != model.LookupFound || m.Key.ChatID != f.chat {
		t.Fatal("a message of the list is not found", state)
	}

	release := s.WithholdPinned(list, []model.MessageID{110})
	h = s.History(list)
	if same, fresh := s.HistorySince(list, h.Revision); h.Count != 79 || len(h.Messages) != 79 || fresh || same.Count != 79 {
		t.Fatal("withheld, the list counts", h.Count, len(h.Messages), same.Count, fresh)
	}
	release()
	f.update(t, false, 110)
	waitList(t, s, list, 79, append(ids(101, 109), ids(111, 180)...)...)
	// Pinned again, and a new one, which is not at hand: it is looked up.
	pinned[200] = 7
	f.update(t, true, 110, 200)
	waitList(t, s, list, 81, append(ids(101, 180), 200)...)
	// A comment on another message, or an edit, pins nothing.
	if err := s.Handle(t.Context(), &tg.UpdateShort{Update: &tg.UpdateNewChannelMessage{Message: topicMessage(201, 7, false, "new"), Pts: 1, PtsCount: 1}}); err != nil {
		t.Fatal(err)
	}
	waitList(t, s, list, 81, append(ids(101, 180), 200)...)

	// Opened at a message, it has those around it.
	s.OpenPinnedList(topic, 110)
	deadline := time.Now().Add(5 * time.Second)
	for h = s.History(list); h.LoadingOlder; h = s.History(list) {
		if time.Now().After(deadline) {
			t.Fatal("it does not load")
		}
		time.Sleep(time.Millisecond)
	}
	if v, ok := s.Viewport(list); !ok || v.AnchorMessageID != 110 || h.HasOlder || !h.HasNewer {
		t.Fatalf("opened at a message: %+v %t %t", v, h.HasOlder, h.HasNewer)
	}
	if _, err := s.SearchChat(t.Context(), list, "ship", "", 20); err != nil || !slices.Equal(f.queries, []string{"ship"}) {
		t.Fatal("search in the list", err, f.queries)
	}
}

// Without a connection the list has what the cache does of the messages.
func TestPinnedListOffline(t *testing.T) {
	f := newPinnedForum(t, map[int]int{20: 7, 30: 7})
	s := f.s
	waitPinned(t, s, f.chat, 2)
	if _, err := s.findMessage(t.Context(), f.chat, 20); err != nil {
		t.Fatal(err)
	}
	s.history.mu.Lock()
	s.history.api = nil
	s.history.mu.Unlock()
	h := waitList(t, s, s.OpenPinnedList(f.chat, 0), 2, 20)
	if !h.Offline || h.HasOlder {
		t.Fatalf("offline %t older %t", h.Offline, h.HasOlder)
	}
}

// Updates missed have the pinned messages, and the list, asked for again.
func TestPinnedAfterGap(t *testing.T) {
	f := newPinnedForum(t, map[int]int{20: 7, 30: 7})
	s := f.s
	waitPinned(t, s, f.chat, 2)
	list := s.OpenPinnedList(f.chat, 0)
	waitList(t, s, list, 2, 20, 30)
	delete(f.pinned, 20)
	f.pinned[25], f.pinned[40] = 7, 9
	s.resync(f.chat)
	waitPinned(t, s, f.chat, 3)
	waitList(t, s, list, 3, 25, 30, 40)
}
