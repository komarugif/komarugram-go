// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/telegram"
	"github.com/gotd/td/telegram/updates"
	"github.com/gotd/td/tg"

	"komarugram/internal/messenger/model"
)

// hintServer is Telegram for an account of channels 10, 11 and 12, each with
// the messages 1..5 as the client last ran and 1..last now, of a pts each.
type hintServer struct {
	mu   sync.Mutex
	last map[int64]int
	// long is what the common difference tells of them.
	long []tg.UpdateClass
	// held keeps the channels' differences back until it is closed.
	held chan struct{}
	// tooLong makes the differences too long.
	tooLong bool
	// gone are messages deleted since.
	gone   map[int64][]int
	dialog int
}

func hintMessage(channel int64, id int) *tg.Message {
	m := &tg.Message{ID: id, PeerID: &tg.PeerChannel{ChannelID: channel}, FromID: &tg.PeerUser{UserID: 5}, Message: fmt.Sprintf("%d/%d", channel, id), Date: 1000 + 10*id + int(channel)}
	m.SetFlags()
	return m
}

func hintChats() (out []tg.ChatClass) {
	for id := int64(10); id < 13; id++ {
		c := &tg.Channel{ID: id, Megagroup: true, Title: fmt.Sprint("Group ", id)}
		c.SetAccessHash(id)
		out = append(out, c)
	}
	return out
}

func hintUsers() []tg.UserClass {
	u := &tg.User{ID: 5, FirstName: "Анна"}
	u.SetAccessHash(1)
	return []tg.UserClass{u}
}

func (v *hintServer) dialogOf(channel int64, last int) *tg.Dialog {
	d := &tg.Dialog{Peer: &tg.PeerChannel{ChannelID: channel}, TopMessage: last, ReadInboxMaxID: 5, UnreadCount: last - 5}
	d.SetPts(last)
	return d
}

func (v *hintServer) invoke(ctx context.Context, in bin.Encoder, out bin.Decoder) error {
	if _, ok := in.(*tg.UpdatesGetChannelDifferenceRequest); ok && v.held != nil {
		select {
		case <-v.held:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	switch r := in.(type) {
	case *tg.MessagesGetDialogFiltersRequest:
		*out.(*tg.MessagesDialogFilters) = tg.MessagesDialogFilters{}
	case *tg.MessagesGetPinnedDialogsRequest:
		*out.(*tg.MessagesPeerDialogs) = tg.MessagesPeerDialogs{}
	case *tg.MessagesGetDialogsRequest:
		// As the client read them when it last ran.
		page := &tg.MessagesDialogs{}
		if r.FolderID == 0 {
			page.Chats, page.Users = hintChats(), hintUsers()
			for id := int64(12); id > 9; id-- {
				page.Dialogs, page.Messages = append(page.Dialogs, v.dialogOf(id, 5)), append(page.Messages, hintMessage(id, 5))
			}
		}
		out.(*tg.MessagesDialogsBox).Dialogs = page
	case *tg.MessagesGetPeerDialogsRequest:
		v.dialog++
		res := tg.MessagesPeerDialogs{Chats: hintChats(), Users: hintUsers()}
		for _, p := range r.Peers {
			id := p.(*tg.InputDialogPeer).Peer.(*tg.InputPeerChannel).ChannelID
			top := v.last[id]
			for slices.Contains(v.gone[id], top) {
				top--
			}
			res.Dialogs, res.Messages = append(res.Dialogs, v.dialogOf(id, top)), append(res.Messages, hintMessage(id, top))
		}
		*out.(*tg.MessagesPeerDialogs) = res
	case *tg.UpdatesGetStateRequest:
		*out.(*tg.UpdatesState) = tg.UpdatesState{Pts: 10, Date: 1, Seq: 1}
	case *tg.UpdatesGetDifferenceRequest:
		out.(*tg.UpdatesDifferenceBox).Difference = &tg.UpdatesDifference{Chats: hintChats(), Users: hintUsers(), State: tg.UpdatesState{Pts: 10, Date: 1, Seq: 1}, OtherUpdates: v.long}
		v.long = nil
	case *tg.UpdatesGetChannelDifferenceRequest:
		id := r.Channel.(*tg.InputChannel).ChannelID
		box := out.(*tg.UpdatesChannelDifferenceBox)
		if v.tooLong && r.Pts < v.last[id] {
			box.ChannelDifference = &tg.UpdatesChannelDifferenceTooLong{Final: true, Dialog: v.dialogOf(id, v.last[id]), Messages: []tg.MessageClass{hintMessage(id, v.last[id])}, Chats: hintChats(), Users: hintUsers()}
			return nil
		}
		d := &tg.UpdatesChannelDifference{Final: true, Pts: v.last[id], Chats: hintChats(), Users: hintUsers()}
		for m := r.Pts + 1; m <= v.last[id]; m++ {
			if !slices.Contains(v.gone[id], m) {
				d.NewMessages = append(d.NewMessages, hintMessage(id, m))
			}
		}
		if ids := v.gone[id]; len(ids) > 0 {
			d.OtherUpdates = append(d.OtherUpdates, &tg.UpdateDeleteChannelMessages{ChannelID: id, Messages: ids, Pts: v.last[id], PtsCount: 0})
		}
		box.ChannelDifference = d
	default:
		return fmt.Errorf("unexpected request %T", in)
	}
	return nil
}

// hintOf is the update that tells of channel gone on to last.
func hintOf(channel int64, last int, message bool) *tg.UpdateChannelTooLong {
	u := &tg.UpdateChannelTooLong{ChannelID: channel}
	u.SetPts(last)
	m := hintMessage(channel, last)
	u.SetLastMsgID(last)
	u.SetLastMsgDate(m.Date)
	if message {
		u.SetLastMessage(m)
	}
	return u
}

// away is a store that has the dialogs of before, connected again to v.
func (v *hintServer) away(t *testing.T) *Store {
	t.Helper()
	s := testStore(t)
	ctx := context.Background()
	if err := s.Cache().SetState(ctx, 1, updates.State{Pts: 10, Date: 1, Seq: 1}); err != nil {
		t.Fatal(err)
	}
	for id := int64(10); id < 13; id++ {
		if err := s.Cache().SetChannelPts(ctx, 1, id, 5); err != nil {
			t.Fatal(err)
		}
	}
	s.publish(func() { s.me.ID = 1 })
	api := tg.NewClient(s.Middleware().Handle(telegram.InvokeFunc(v.invoke)))
	s.history.mu.Lock()
	s.history.api = api
	s.history.mu.Unlock()
	if err := s.loadDialogs(ctx, api, 1); err != nil {
		t.Fatal(err)
	}
	m := s.Updates()
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = m.Run(ctx, api, 1, updates.AuthOptions{})
	}()
	t.Cleanup(func() { cancel(); <-done })
	return s
}

// rows is the list as it is read: each chat's text, sender and unread count.
func rows(s *Store) string {
	out := ""
	for _, c := range s.Chats() {
		out += fmt.Sprintf("%s %s +%d; ", c.Last.Sender, c.Last.Text, c.Unread)
	}
	return out
}

func waitRows(t *testing.T, s *Store, what, want string) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(2 * time.Millisecond) {
		got := rows(s)
		if got == want {
			return
		}
		if time.Now().After(end) {
			t.Fatalf("%s:\n got %s\nwant %s", what, got, want)
		}
	}
}

// The channels that went on while the client was away have their place in the
// list and their last message at once, before the difference of any came, which
// then counts their messages as if nothing was told; the history has none of
// what was only told.
func TestTooLongShowsTheLastMessageAtOnce(t *testing.T) {
	v := &hintServer{last: map[int64]int{10: 9, 11: 7, 12: 5}, held: make(chan struct{}),
		long: []tg.UpdateClass{hintOf(10, 9, true), hintOf(11, 7, true)}}
	s := v.away(t)
	waitRows(t, s, "before the differences", "Анна 10/9 +0; Анна 11/7 +0; Анна 12/5 +0; ")
	chat := peerID(&tg.PeerChannel{ChannelID: 10})
	if _, kept, err := s.Cache().Message(t.Context(), chat, 9); kept || err != nil {
		t.Fatalf("the message told of is in the history: %v", err)
	}
	close(v.held)
	waitRows(t, s, "after them", "Анна 10/9 +4; Анна 11/7 +2; Анна 12/5 +0; ")
	if _, kept, err := s.Cache().Message(t.Context(), chat, 9); !kept || err != nil {
		t.Fatalf("the difference did not bring the message: %v", err)
	}
	if v.dialog != 0 || len(s.topHints) != 0 {
		t.Fatalf("%d requests for dialogs, %d hints left", v.dialog, len(s.topHints))
	}
}

// A server that tells where the channels are and not what they show is asked
// for the messages of all of them at once.
func TestTooLongAsksForTheMessages(t *testing.T) {
	v := &hintServer{last: map[int64]int{10: 9, 11: 8, 12: 5}, held: make(chan struct{}), gone: map[int64][]int{11: {8}},
		long: []tg.UpdateClass{hintOf(10, 9, false), hintOf(11, 8, false)}}
	s := v.away(t)
	waitRows(t, s, "before the messages", "Анна 10/5 +0; Анна 11/5 +0; Анна 12/5 +0; ")
	// 11/8 was deleted meanwhile: the one before it is the last.
	waitRows(t, s, "with them", "Анна 10/9 +0; Анна 11/7 +0; Анна 12/5 +0; ")
	if v.dialog != 1 {
		t.Fatalf("asked %d times", v.dialog)
	}
	close(v.held)
	waitRows(t, s, "after the differences", "Анна 10/9 +4; Анна 11/7 +2; Анна 12/5 +0; ")
}

// What was read on another device is told too: the chat has nothing unread,
// before the difference and while it comes.
func TestTooLongTellsWhatWasRead(t *testing.T) {
	read := hintOf(10, 9, true)
	read.SetReadInboxMaxID(9)
	read.SetReadOutboxMaxID(8)
	half := hintOf(11, 9, true)
	half.SetReadInboxMaxID(7)
	half.SetReadOutboxMaxID(0)
	v := &hintServer{last: map[int64]int{10: 9, 11: 9, 12: 5}, held: make(chan struct{}), long: []tg.UpdateClass{read, half}}
	s := v.away(t)
	waitRows(t, s, "before the differences", "Анна 11/9 +0; Анна 10/9 +0; Анна 12/5 +0; ")
	close(v.held)
	waitRows(t, s, "after them", "Анна 11/9 +2; Анна 10/9 +0; Анна 12/5 +0; ")
	for _, c := range s.Chats() {
		if c.ID == peerID(&tg.PeerChannel{ChannelID: 10}) && (c.ReadInbox != 9 || c.ReadOutbox != 8) {
			t.Fatalf("read up to %d, and by the others up to %d", c.ReadInbox, c.ReadOutbox)
		}
	}
}

// A message told of and deleted before the difference came leaves the chat as
// its other messages have it.
func TestTooLongMessageDeleted(t *testing.T) {
	v := &hintServer{last: map[int64]int{10: 9, 11: 5, 12: 5}, held: make(chan struct{}), long: []tg.UpdateClass{hintOf(10, 9, true)}}
	s := v.away(t)
	waitRows(t, s, "before the difference", "Анна 10/9 +0; Анна 12/5 +0; Анна 11/5 +0; ")
	v.mu.Lock()
	v.gone = map[int64][]int{10: {9}}
	v.mu.Unlock()
	close(v.held)
	waitRows(t, s, "after it", "Анна 10/8 +3; Анна 12/5 +0; Анна 11/5 +0; ")
}

// Where the difference is too long no message of it comes: the list has the
// last one and the count of the unread from the chat's dialog, and a message
// after it is counted once.
func TestTooLongDifferenceRenewsTheChat(t *testing.T) {
	v := &hintServer{last: map[int64]int{10: 905, 11: 5, 12: 5}, tooLong: true, long: []tg.UpdateClass{&tg.UpdateChannelTooLong{ChannelID: 10}}}
	s := v.away(t)
	waitRows(t, s, "after the difference", "Анна 10/905 +900; Анна 12/5 +0; Анна 11/5 +0; ")
	next := hintMessage(10, 906)
	if err := s.Handle(t.Context(), &tg.Updates{Chats: hintChats(), Users: hintUsers(), Updates: []tg.UpdateClass{&tg.UpdateNewChannelMessage{Message: hintMessage(10, 905), Pts: 905, PtsCount: 1}, &tg.UpdateNewChannelMessage{Message: next, Pts: 906, PtsCount: 1}}}); err != nil {
		t.Fatal(err)
	}
	waitRows(t, s, "after another message", "Анна 10/906 +901; Анна 12/5 +0; Анна 11/5 +0; ")
}

// A hint older than what the chat has, or of a chat not in the list, is
// nothing new.
func TestTooLongOfWhatIsKnown(t *testing.T) {
	v := &hintServer{last: map[int64]int{10: 5, 11: 5, 12: 5}}
	s := v.away(t)
	was := rows(s)
	other := hintOf(99, 9, true)
	s.seeTooLong(t.Context(), []tg.UpdateClass{hintOf(10, 4, true), hintOf(10, 5, false), other, &tg.UpdateChannelTooLong{ChannelID: 11}}, hintUsers(), hintChats())
	if got := rows(s); got != was || len(s.topHints) != 0 {
		t.Fatalf("the list went from %s to %s", was, got)
	}
	var none model.Preview
	if p, ok := s.hintPreview(t.Context(), 1, &tg.MessageEmpty{ID: 3}, nil, nil); ok || !p.IsZero() || !none.IsZero() {
		t.Fatal("an empty message has a preview")
	}
}
