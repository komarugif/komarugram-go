// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/telegram"
	"github.com/gotd/td/tg"

	"komarugram/internal/messenger/model"
)

// discussion is Telegram with channel 8, whose post 4 is discussed in group
// 20, which the account is not in, under message 100: its comments are
// 101..last, each a pts of the group.
type discussion struct {
	mu   sync.Mutex
	last int
	// joined: the account is in the group. fail refuses the discussion;
	// tooLong the differences.
	joined, fail, tooLong bool
	differences           []int
}

func (d *discussion) comment(id int) tg.MessageClass {
	m := &tg.Message{ID: id, PeerID: &tg.PeerChannel{ChannelID: 20}, FromID: &tg.PeerUser{UserID: 5}, Message: fmt.Sprint("c", id), Date: 1000 + id}
	if id > 100 {
		m.ReplyTo = &tg.MessageReplyHeader{ReplyToMsgID: 100}
	}
	m.SetFlags()
	return m
}

func (d *discussion) invoke(_ context.Context, in bin.Encoder, out bin.Decoder) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	users := []tg.UserClass{&tg.User{ID: 5, FirstName: "Анна"}}
	switch r := in.(type) {
	case *tg.MessagesGetDiscussionMessageRequest:
		if d.fail {
			return errors.New("connection lost")
		}
		*out.(*tg.MessagesDiscussionMessage) = tg.MessagesDiscussionMessage{Messages: []tg.MessageClass{d.comment(100)},
			Chats: []tg.ChatClass{&tg.Channel{ID: 20, AccessHash: 21, Megagroup: true, Left: !d.joined, Title: "chat"}}}
	case *tg.MessagesGetRepliesRequest:
		var page []tg.MessageClass
		for _, m := range repliesOf(100, 101, d.last)(r) {
			page = append(page, d.comment(m.GetID()))
		}
		out.(*tg.MessagesMessagesBox).Messages = &tg.MessagesChannelMessages{Pts: d.last, Count: d.last - 100, Users: users, Messages: page}
	case *tg.ChannelsGetFullChannelRequest:
		out.(*tg.MessagesChatFull).FullChat = &tg.ChannelFull{ID: 20, Pts: d.last}
	case *tg.UpdatesGetChannelDifferenceRequest:
		d.differences = append(d.differences, r.Pts)
		box := out.(*tg.UpdatesChannelDifferenceBox)
		switch {
		case r.Pts >= d.last:
			box.ChannelDifference = &tg.UpdatesChannelDifferenceEmpty{Final: true, Pts: r.Pts}
		case d.tooLong:
			dialog := &tg.Dialog{Peer: &tg.PeerChannel{ChannelID: 20}, TopMessage: d.last}
			dialog.SetPts(d.last)
			box.ChannelDifference = &tg.UpdatesChannelDifferenceTooLong{Final: true, Dialog: dialog}
		default:
			diff := &tg.UpdatesChannelDifference{Final: true, Pts: d.last, Users: users}
			for id := r.Pts + 1; id <= d.last; id++ {
				diff.NewMessages = append(diff.NewMessages, d.comment(id))
			}
			box.ChannelDifference = diff
		}
	default:
		return fmt.Errorf("unexpected request %T", in)
	}
	return nil
}

func (d *discussion) set(change func()) {
	d.mu.Lock()
	defer d.mu.Unlock()
	change()
}

func discussionStore(t *testing.T, last int) (*Store, *discussion, model.Message) {
	t.Helper()
	first, every, retry := pollFirst, pollDefault, pollRetry
	pollFirst, pollDefault, pollRetry = 20*time.Millisecond, 10*time.Millisecond, 10*time.Millisecond
	s := testStore(t)
	t.Cleanup(func() {
		s.Close()
		pollFirst, pollDefault, pollRetry = first, every, retry
	})
	s.rememberPeers(nil, []tg.ChatClass{&tg.Channel{ID: 8, AccessHash: 9, Broadcast: true, Title: "news"}})
	d := &discussion{last: last}
	s.history.api = tg.NewClient(telegram.InvokeFunc(d.invoke))
	return s, d, model.Message{Key: model.MessageKey{AccountID: "a", ChatID: peerID(&tg.PeerChannel{ChannelID: 8}), MessageID: 4}, Post: true, CommentsOpen: true}
}

// commentsWait is how long the comments are waited for: far longer than they
// take, since each is written to the cache, and a whole run of the tests
// keeps the disk busy.
const commentsWait = 20 * time.Second

// commentsUpTo shows the comments, as their page does on each frame, until
// they are one run to last, the root first, and as many are counted.
func commentsUpTo(t *testing.T, s *Store, viewer any, id int64, what string, last int) model.History {
	t.Helper()
	deadline := time.Now().Add(commentsWait)
	for {
		s.WatchChat(viewer, id)
		h := s.History(id)
		ids := historyIDs(h)
		if n := len(ids); n > 0 && ids[n-1] == last && !h.HasNewer && !h.LoadingOlder {
			if !slices.Equal(ids, idsFrom(ids[0], last, 1)) {
				t.Fatalf("%s: a hole in %v", what, ids)
			}
			if h.Count != last-100 {
				t.Fatalf("%s: %d comments are counted of %d", what, h.Count, last-100)
			}
			return h
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s: %d comments up to %v, want %d; HasNewer %v, err %v", what, len(ids), ids[max(0, len(ids)-1):], last, h.HasNewer, h.Err)
		}
		if h.HasNewer && !h.LoadingNewer && h.Err == nil {
			s.LoadNewer(id)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

// Telegram tells nothing of a discussion group the account is not in, which
// is asked for what happened there while its comments are on screen. What
// came before they were first asked, and while they were closed, is there
// all the same.
func TestCommentsOfAGroupNotJoined(t *testing.T) {
	for _, tooLong := range []bool{false, true} {
		t.Run(fmt.Sprint("too long ", tooLong), func(t *testing.T) {
			s, d, post := discussionStore(t, 105)
			viewer := new(int)
			id := s.OpenComments(post).ID
			waitThread(t, s, id, func(h model.History) bool { return h.Counted })
			// Between the page and the first question of the poll.
			d.set(func() { d.last = 106 })
			commentsUpTo(t, s, viewer, id, "just opened", 106)
			d.set(func() { d.last = 107 })
			commentsUpTo(t, s, viewer, id, "on screen", 107)

			s.WatchChat(viewer, 0)
			time.Sleep(30 * time.Millisecond)
			d.set(func() { d.last, d.tooLong = 110, tooLong })
			if again := s.OpenComments(post).ID; again != id {
				t.Fatal("the same post got another comments chat")
			}
			commentsUpTo(t, s, viewer, id, "opened again", 110)
		})
	}
}

// Of a group the account is in, comments come as updates: those that came
// before the comments were first opened, while they were closed, and those
// missed, as after a sleep, are there when they are opened.
func TestCommentsOfAGroupJoined(t *testing.T) {
	s, d, post := discussionStore(t, 105)
	d.joined = true
	s.rememberPeers(nil, []tg.ChatClass{&tg.Channel{ID: 20, AccessHash: 21, Megagroup: true, Title: "chat"}})
	comes := func() int {
		t.Helper()
		var m tg.MessageClass
		d.set(func() { d.last++; m = d.comment(d.last) })
		if err := s.Handle(context.Background(), &tg.Updates{Updates: []tg.UpdateClass{&tg.UpdateNewChannelMessage{Message: m, Pts: m.GetID(), PtsCount: 1}}}); err != nil {
			t.Fatal(err)
		}
		return m.GetID()
	}
	comes()
	last := comes()
	viewer := new(int)
	id := s.OpenComments(post).ID
	commentsUpTo(t, s, viewer, id, "first opened", last)
	commentsUpTo(t, s, viewer, id, "on screen", comes())
	s.WatchChat(viewer, 0)
	last = comes()
	s.OpenComments(post)
	commentsUpTo(t, s, viewer, id, "opened again", last)
	s.WatchChat(viewer, 0)
	d.set(func() { d.last += 3; last = d.last })
	s.resync(peerID(&tg.PeerChannel{ChannelID: 20}))
	s.OpenComments(post)
	commentsUpTo(t, s, viewer, id, "after updates missed", last)
	d.set(func() {
		if len(d.differences) != 0 {
			t.Errorf("a group joined was polled: %v", d.differences)
		}
	})
}

// What a poll brings that is older than the comments loaded comes with their
// older pages, not among them, with a hole after it, nor counted twice.
func TestCommentsPolledBelowThePage(t *testing.T) {
	s, d, post := discussionStore(t, 105)
	viewer := new(int)
	id := s.OpenComments(post).ID
	commentsUpTo(t, s, viewer, id, "opened", 105)
	s.WatchChat(viewer, 0)
	time.Sleep(30 * time.Millisecond)
	// Many came, and the thread is read anew at its end, as by the button.
	d.set(func() { d.last = 180 })
	if !s.RevealLast(id) {
		t.Fatal("no jump to the end")
	}
	waitThread(t, s, id, func(h model.History) bool { return len(h.Messages) == threadPage })
	commentsUpTo(t, s, viewer, id, "after the jump", 180)
	deadline := time.Now().Add(commentsWait)
	for asked := false; !asked; time.Sleep(2 * time.Millisecond) {
		s.WatchChat(viewer, id)
		d.set(func() { asked = slices.Contains(d.differences, 180) })
		if time.Now().After(deadline) {
			t.Fatal("the group was not polled up to its end")
		}
	}
	h := commentsUpTo(t, s, viewer, id, "polled", 180)
	if len(h.Messages) != threadPage || !h.HasOlder {
		t.Fatalf("%d comments, more before %v", len(h.Messages), h.HasOlder)
	}
}

// Comments that failed to load are asked for again by the retry button.
func TestCommentsRetry(t *testing.T) {
	s, d, post := discussionStore(t, 105)
	d.set(func() { d.fail = true })
	id := s.OpenComments(post).ID
	waitThread(t, s, id, func(h model.History) bool { return h.Err != nil })
	d.set(func() { d.fail = false })
	s.Reload(id)
	commentsUpTo(t, s, new(int), id, "asked again", 105)
}
