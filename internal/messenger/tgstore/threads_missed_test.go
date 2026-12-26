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

// missedServer is Telegram for an account of two supergroups: forum 30, whose
// topic 7 has the messages 8..last, and group 40, with 1..last. Every message
// is one pts of its channel, and a difference of more than 100 is too long.
type missedServer struct {
	mu   sync.Mutex
	last int
}

func (v *missedServer) message(channel int64, id int) tg.MessageClass {
	if channel == 30 {
		return topicMessage(id, 7, false, fmt.Sprint("m", id))
	}
	m := &tg.Message{ID: id, PeerID: &tg.PeerChannel{ChannelID: channel}, FromID: &tg.PeerUser{UserID: 5}, Message: fmt.Sprint("m", id), Date: 1000 + id}
	m.SetFlags()
	return m
}

func (v *missedServer) chats() []tg.ChatClass {
	forum := &tg.Channel{ID: 30, Megagroup: true, Forum: true, Title: "Team"}
	forum.SetAccessHash(31)
	group := &tg.Channel{ID: 40, Megagroup: true, Title: "Group"}
	group.SetAccessHash(41)
	return []tg.ChatClass{forum, group}
}

func (v *missedServer) users() []tg.UserClass {
	u := &tg.User{ID: 5, FirstName: "Анна"}
	u.SetAccessHash(1)
	return []tg.UserClass{u}
}

func (v *missedServer) dialog(channel int64) *tg.Dialog {
	d := &tg.Dialog{Peer: &tg.PeerChannel{ChannelID: channel}, TopMessage: v.last, ReadInboxMaxID: v.last}
	d.SetPts(v.last)
	return d
}

func (v *missedServer) invoke(_ context.Context, in bin.Encoder, out bin.Decoder) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	users := v.users()
	switch r := in.(type) {
	case *tg.MessagesGetForumTopicsRequest:
		*out.(*tg.MessagesForumTopics) = tg.MessagesForumTopics{Count: 1, Topics: []tg.ForumTopicClass{&tg.ForumTopic{ID: 7, Title: "Release", TopMessage: v.last}},
			Messages: []tg.MessageClass{v.message(30, v.last)}, Users: users}
	case *tg.MessagesGetRepliesRequest:
		out.(*tg.MessagesMessagesBox).Messages = &tg.MessagesChannelMessages{Messages: repliesOf(7, 8, v.last)(r), Count: v.last - 7, Users: users}
	case *tg.MessagesGetHistoryRequest:
		channel := r.Peer.(*tg.InputPeerChannel).ChannelID
		var msgs []tg.MessageClass
		for _, id := range historyPage(idsFrom(1, v.last, 1), r) {
			msgs = append(msgs, v.message(channel, id))
		}
		out.(*tg.MessagesMessagesBox).Messages = &tg.MessagesChannelMessages{Messages: msgs, Count: v.last, Users: users}
	case *tg.MessagesGetDialogFiltersRequest:
		*out.(*tg.MessagesDialogFilters) = tg.MessagesDialogFilters{}
	case *tg.MessagesGetPinnedDialogsRequest:
		*out.(*tg.MessagesPeerDialogs) = tg.MessagesPeerDialogs{}
	case *tg.MessagesGetDialogsRequest:
		if r.FolderID == 1 {
			out.(*tg.MessagesDialogsBox).Dialogs = &tg.MessagesDialogs{}
			return nil
		}
		out.(*tg.MessagesDialogsBox).Dialogs = &tg.MessagesDialogs{Dialogs: []tg.DialogClass{v.dialog(30), v.dialog(40)},
			Messages: []tg.MessageClass{v.message(30, v.last), v.message(40, v.last)}, Chats: v.chats(), Users: users}
	case *tg.UpdatesGetStateRequest:
		*out.(*tg.UpdatesState) = tg.UpdatesState{Pts: 10, Date: 1, Seq: 1}
	case *tg.UpdatesGetDifferenceRequest:
		// The common difference names the channels that went on.
		out.(*tg.UpdatesDifferenceBox).Difference = &tg.UpdatesDifference{Chats: v.chats(), State: tg.UpdatesState{Pts: 10, Date: 1, Seq: 1},
			OtherUpdates: []tg.UpdateClass{&tg.UpdateChannelTooLong{ChannelID: 30}, &tg.UpdateChannelTooLong{ChannelID: 40}}}
	case *tg.UpdatesGetChannelDifferenceRequest:
		channel := r.Channel.(*tg.InputChannel).ChannelID
		box := out.(*tg.UpdatesChannelDifferenceBox)
		switch missed := v.last - r.Pts; {
		case missed <= 0:
			box.ChannelDifference = &tg.UpdatesChannelDifferenceEmpty{Final: true, Pts: r.Pts}
		case missed > 100:
			box.ChannelDifference = &tg.UpdatesChannelDifferenceTooLong{Final: true, Dialog: v.dialog(channel),
				Messages: []tg.MessageClass{v.message(channel, v.last)}, Chats: v.chats(), Users: users}
		default:
			d := &tg.UpdatesChannelDifference{Final: true, Pts: v.last, Chats: v.chats(), Users: users}
			for id := r.Pts + 1; id <= v.last; id++ {
				d.NewMessages = append(d.NewMessages, v.message(channel, id))
			}
			box.ChannelDifference = d
		}
	default:
		return fmt.Errorf("unexpected request %T", in)
	}
	return nil
}

// post adds n messages to each channel; the last of them is told to m, as
// Telegram pushes it, unless m is nil: the client is not connected.
func (v *missedServer) post(t *testing.T, n int, m *updates.Manager) int {
	t.Helper()
	v.mu.Lock()
	v.last += n
	last := v.last
	v.mu.Unlock()
	if m == nil {
		return last
	}
	for _, channel := range []int64{30, 40} {
		if err := m.Handle(context.Background(), &tg.Updates{Chats: v.chats(), Users: v.users(), Date: 1000 + last,
			Updates: []tg.UpdateClass{&tg.UpdateNewChannelMessage{Message: v.message(channel, last), Pts: last, PtsCount: 1}}}); err != nil {
			t.Fatal(err)
		}
	}
	return last
}

// connect runs the store's updates manager as the client does for a
// connection, until the function returned is called.
func (v *missedServer) connect(t *testing.T, s *Store) (*updates.Manager, func()) {
	t.Helper()
	api := tg.NewClient(telegram.InvokeFunc(v.invoke))
	s.history.mu.Lock()
	s.history.api = api
	s.history.mu.Unlock()
	m := s.Updates()
	ctx, cancel := context.WithCancel(context.Background())
	started, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		_ = m.Run(ctx, api, 1, updates.AuthOptions{OnStart: func(context.Context) { close(started) }})
	}()
	<-started
	stop := sync.OnceFunc(func() { cancel(); <-done })
	t.Cleanup(stop)
	return m, stop
}

// runTo waits until chat's history is one run of messages up to last, paging
// down as the history's page does while it shows its end (chatPage.layout).
func runTo(t *testing.T, s *Store, what string, chat func() int64, last int) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		id := chat()
		h := s.History(id)
		ids := historyIDs(h)
		if n := len(ids); n > 0 && ids[n-1] == last && !h.HasNewer {
			if ids[0] != last-n+1 || !slices.IsSorted(ids) {
				t.Fatalf("%s: a hole in the %d messages %d..%d", what, n, ids[0], last)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s: %d messages, the last %v; want %d; HasNewer %v, err %v", what, len(ids), ids[max(0, len(ids)-1):], last, h.HasNewer, h.Err)
		}
		if h.HasNewer && !h.LoadingNewer && h.Err == nil {
			s.LoadNewer(id)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

// Messages that came while the client was away and that no update brought it
// after — the channel's difference was too long, or the dialogs, read again,
// took its updates past them — are in the topic opened again, as in a group
// that is no forum, and in one that stayed open. The list of topics, which is
// read again as it is shown, had them, and the topic did not, until the
// client started again.
func TestTopicHasMessagesMissed(t *testing.T) {
	for _, away := range []string{"asleep", "connected again"} {
		for _, open := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, left open %t", away, open), func(t *testing.T) {
				s := testStore(t)
				server := &missedServer{last: 20}
				ctx := context.Background()
				if err := s.Cache().SetState(ctx, 1, updates.State{Pts: 10, Date: 1, Seq: 1}); err != nil {
					t.Fatal(err)
				}
				s.publish(func() { s.me.ID = 1 })
				m, stop := server.connect(t, s)
				load := func() {
					t.Helper()
					if err := s.loadDialogs(ctx, s.history.api, 1); err != nil {
						t.Fatal(err)
					}
				}
				load()
				forum, group := peerID(&tg.PeerChannel{ChannelID: 30}), peerID(&tg.PeerChannel{ChannelID: 40})
				waitTopics(t, s, forum, func(l model.TopicList) bool { return len(l.Topics) == 1 })
				page := new(int)
				openTopic := func() int64 {
					chat := s.OpenTopic(forum, s.Topics(forum).Topics[0]).ID
					s.WatchChat(page, chat)
					return chat
				}
				openGroup := func() int64 {
					s.OpenChat(group)
					return group
				}
				topic := openTopic()
				runTo(t, s, "the topic", func() int64 { return topic }, 20)
				runTo(t, s, "the group", openGroup, 20)

				// Connected, both have what comes.
				last := server.post(t, 1, m)
				runTo(t, s, "the topic, connected", func() int64 { return topic }, last)
				runTo(t, s, "the group, connected", openGroup, last)
				// The group is read, so it opens at its end.
				if err := m.Handle(ctx, &tg.UpdateShort{Update: &tg.UpdateReadChannelInbox{ChannelID: 40, MaxID: last, Pts: last}}); err != nil {
					t.Fatal(err)
				}
				waitFor := time.Now().Add(3 * time.Second)
				for slices.ContainsFunc(s.Chats(), func(c model.Chat) bool { return c.ID == group && c.Unread != 0 }) {
					if time.Now().After(waitFor) {
						t.Fatal("the group was not read")
					}
					time.Sleep(2 * time.Millisecond)
				}
				if !open {
					s.WatchChat(page, 0)
				}

				if away == "asleep" {
					last = server.post(t, 200, nil)
					// A session made anew after the sleep: gotd hands the
					// manager updatesTooLong (Client.onPrimaryNewSession).
					if err := m.Handle(ctx, &tg.UpdatesTooLong{}); err != nil {
						t.Fatal(err)
					}
				} else {
					// The connection failed, and the user asked for it
					// again (accountWindows.runClient).
					// The dialogs come before the updates here, which run
					// beside them; five messages are enough to be lost.
					stop()
					s.Disconnect()
					last = server.post(t, 5, nil)
					s.history.api = tg.NewClient(telegram.InvokeFunc(server.invoke))
					load()
					m, _ = server.connect(t, s)
				}
				runTo(t, s, "the group opened again", openGroup, last)

				// The forum shown more than forumRefresh after its topics
				// were read reads them again: its list has the messages.
				s.history.mu.Lock()
				s.history.forums[forum].loaded = time.Now().Add(-2 * forumRefresh)
				s.history.mu.Unlock()
				s.OpenForum(forum)
				waitTopics(t, s, forum, func(l model.TopicList) bool { return int(l.Topics[0].Last.ID) == last })

				if open {
					runTo(t, s, "the topic left open", func() int64 { return topic }, last)
				} else {
					runTo(t, s, "the topic opened again", openTopic, last)
				}
				last = server.post(t, 1, m)
				runTo(t, s, "the topic, after one more", func() int64 { return topic }, last)
			})
		}
	}
}
