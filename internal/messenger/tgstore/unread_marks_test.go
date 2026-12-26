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
	"github.com/gotd/td/tg"

	"komarugram/internal/messenger/model"
)

// marksServer answers for a supergroup (10) with messages that name the
// account and for a private chat (5) with the account's messages reacted to.
type marksServer struct {
	mu        sync.Mutex
	mentions  []int
	reactions []int
	read      []int
	dialogs   int
}

func (m *marksServer) answer(in bin.Encoder) (bin.Encoder, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	switch r := in.(type) {
	case *tg.MessagesGetUnreadMentionsRequest:
		var out []tg.MessageClass
		for _, id := range slices.Backward(m.mentions) {
			out = append(out, mentionOf(id))
		}
		return &tg.MessagesChannelMessages{Count: len(out), Messages: out}, nil
	case *tg.MessagesGetUnreadReactionsRequest:
		var out []tg.MessageClass
		for _, id := range slices.Backward(m.reactions) {
			msg := &tg.Message{ID: id, Out: true, PeerID: &tg.PeerUser{UserID: 5}, Date: id}
			msg.SetReactions(reactedBy(true))
			out = append(out, msg)
		}
		return &tg.MessagesMessages{Messages: out}, nil
	case *tg.ChannelsReadMessageContentsRequest:
		m.read = append(m.read, r.ID...)
		return &tg.BoolTrue{}, nil
	case *tg.MessagesReadMessageContentsRequest:
		m.read = append(m.read, r.ID...)
		return &tg.MessagesAffectedMessages{}, nil
	case *tg.MessagesReadMentionsRequest:
		m.mentions = nil
		return &tg.MessagesAffectedHistory{}, nil
	case *tg.MessagesGetPeerDialogsRequest:
		m.dialogs++
		return &tg.MessagesPeerDialogs{Dialogs: []tg.DialogClass{
			&tg.Dialog{Peer: &tg.PeerChannel{ChannelID: 10}, UnreadMentionsCount: len(m.mentions)},
			&tg.Dialog{Peer: &tg.PeerUser{UserID: 5}, UnreadReactionsCount: len(m.reactions)},
		}}, nil
	}
	return nil, fmt.Errorf("unexpected %T", in)
}

func mentionOf(id int) *tg.Message {
	return &tg.Message{ID: id, PeerID: &tg.PeerChannel{ChannelID: 10}, FromID: &tg.PeerUser{UserID: 5}, Mentioned: true, MediaUnread: true, Message: "@me", Date: id}
}

// reactedBy is a reaction of the user 5, unseen by the account or seen.
func reactedBy(unseen bool) tg.MessageReactions {
	r := tg.MessageReactions{Results: []tg.ReactionCount{{Reaction: &tg.ReactionEmoji{Emoticon: "👍"}, Count: 1}}}
	r.SetRecentReactions([]tg.MessagePeerReaction{{Unread: unseen, PeerID: &tg.PeerUser{UserID: 5}, Reaction: &tg.ReactionEmoji{Emoticon: "👍"}}})
	return r
}

func marksStore(t *testing.T, server *marksServer) (s *Store, group int64) {
	t.Helper()
	s = peersStore(t)
	group = superChat(10)
	s.history.top[group], s.history.top[5] = 100, 100
	s.chats = []model.Chat{{ID: group, Kind: model.KindGroup, UnreadMentions: len(server.mentions)}, {ID: 5, Kind: model.KindUser, UnreadReactions: len(server.reactions)}}
	s.history.api = composerAPI(server.answer)
	return s, group
}

// marked waits for the store to have count messages of kind marked in chat,
// ids the oldest of them.
func marked(t *testing.T, s *Store, chat int64, kind model.UnreadMark, count int, ids ...model.MessageID) {
	t.Helper()
	var n int
	var got []model.MessageID
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(time.Millisecond) {
		if n, got = s.Marked(chat, kind); n == count && slices.Equal(got, ids) {
			return
		}
	}
	t.Fatalf("marked %d %v, want %d %v", n, got, count, ids)
}

// The mentions of a group load oldest first; one seen is read once, with
// Ghost's leave alone, and one that comes is counted.
func TestMentions(t *testing.T) {
	server := &marksServer{mentions: []int{20, 30, 40}}
	s, group := marksStore(t, server)
	marked(t, s, group, model.UnreadMentions, 3, 20, 30, 40)

	s.SeeMarked(group, model.UnreadMentions, []model.MessageID{20})
	marked(t, s, group, model.UnreadMentions, 3, 20, 30, 40)

	s.SetGhost(model.Ghost{SendRead: true})
	s.SeeMarked(group, model.UnreadMentions, []model.MessageID{20})
	s.SeeMarked(group, model.UnreadMentions, []model.MessageID{20})
	marked(t, s, group, model.UnreadMentions, 2, 30, 40)

	if err := s.Handle(context.Background(), &tg.Updates{Updates: []tg.UpdateClass{&tg.UpdateNewChannelMessage{Message: mentionOf(101)}}}); err != nil {
		t.Fatal(err)
	}
	marked(t, s, group, model.UnreadMentions, 3, 30, 40, 101)

	// Read on another device, and deleted by its author.
	if err := s.Handle(context.Background(), &tg.Updates{Updates: []tg.UpdateClass{
		&tg.UpdateChannelReadMessagesContents{ChannelID: 10, Messages: []int{30}},
		&tg.UpdateDeleteChannelMessages{ChannelID: 10, Messages: []int{40}},
	}}); err != nil {
		t.Fatal(err)
	}
	marked(t, s, group, model.UnreadMentions, 1, 101)

	// All of them, whatever Ghost says.
	s.SetGhost(model.Ghost{})
	if err := s.ReadMarked(context.Background(), group, model.UnreadMentions); err != nil {
		t.Fatal(err)
	}
	marked(t, s, group, model.UnreadMentions, 0)
	server.mu.Lock()
	defer server.mu.Unlock()
	if !slices.Equal(server.read, []int{20}) {
		t.Fatalf("read %v, want message 20 once", server.read)
	}
}

// A reaction to the account's message is counted when it comes and goes when
// it is taken back; one to a message not known is asked of Telegram.
func TestUnreadReactions(t *testing.T) {
	server := &marksServer{}
	s, _ := marksStore(t, server)
	react := func(id int, unseen bool) {
		t.Helper()
		if err := s.Handle(context.Background(), &tg.Updates{Updates: []tg.UpdateClass{&tg.UpdateMessageReactions{Peer: &tg.PeerUser{UserID: 5}, MsgID: id, Reactions: reactedBy(unseen)}}}); err != nil {
			t.Fatal(err)
		}
	}
	marked(t, s, 5, model.UnreadReactions, 0)
	react(50, true)
	react(50, true)
	marked(t, s, 5, model.UnreadReactions, 1, 50)
	react(50, false)
	marked(t, s, 5, model.UnreadReactions, 0)
	// A private chat has no mentions.
	if n, _ := s.Marked(5, model.UnreadMentions); n != 0 {
		t.Fatalf("%d mentions in a private chat", n)
	}

	// Two more in the dialog than the list has: which the update is of is
	// not known.
	server.mu.Lock()
	server.reactions = []int{60, 70}
	server.mu.Unlock()
	s.changeMarkCount(markKey{chat: 5, kind: model.UnreadReactions}, func(int) int { return 3 })
	react(70, true)
	marked(t, s, 5, model.UnreadReactions, 2, 60, 70)
}

// A forum's mentions are its topics', and one seen in a topic leaves both.
func TestTopicMentions(t *testing.T) {
	server := &marksServer{mentions: []int{20, 30}}
	s, forum := marksStore(t, server)
	p := s.history.peers[forum]
	p.Metadata.Forum = true
	s.history.setPeer(forum, p)
	s.chats[0].Forum = true
	topic := model.Topic{ID: 7, Title: "Topic", Mentions: 2}
	s.history.mu.Lock()
	f := s.history.forumOf(forum)
	f.topics, f.loaded = []topicEntry{{Topic: topic}, {Topic: model.Topic{ID: 8, Mentions: 1}}}, time.Now()
	thread := s.history.topicChat(forum, topic).ID
	s.history.mu.Unlock()
	s.changeMarkCount(markKey{chat: forum}, func(int) int { return 3 })
	if got := s.FolderDialogs()[0].UnreadMentions; got != 3 {
		t.Fatalf("the forum shows %d mentions, want its topics' 3", got)
	}
	marked(t, s, thread, model.UnreadMentions, 2, 20, 30)
	s.SetGhost(model.Ghost{SendRead: true})
	s.SeeMarked(thread, model.UnreadMentions, []model.MessageID{20})
	marked(t, s, thread, model.UnreadMentions, 1, 30)
	if got := s.FolderDialogs()[0].UnreadMentions; got != 2 {
		t.Fatalf("the forum shows %d mentions after one was seen, want 2", got)
	}
}

// Telegram tells of a reaction by an edit of its message as well, in a chat
// that is not open too: counted at once, once with the update that may follow,
// and gone when the reaction is.
func TestReactionByEdit(t *testing.T) {
	for _, tc := range []struct {
		name string
		peer tg.PeerClass
		edit func(m *tg.Message) tg.UpdateClass
	}{
		{"private", &tg.PeerUser{UserID: 5}, func(m *tg.Message) tg.UpdateClass { return &tg.UpdateEditMessage{Message: m} }},
		{"supergroup", &tg.PeerChannel{ChannelID: 10}, func(m *tg.Message) tg.UpdateClass { return &tg.UpdateEditChannelMessage{Message: m} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := marksStore(t, &marksServer{})
			chat := peerID(tc.peer)
			handle := func(u tg.UpdateClass) {
				t.Helper()
				if err := s.Handle(context.Background(), &tg.Updates{Updates: []tg.UpdateClass{u}}); err != nil {
					t.Fatal(err)
				}
			}
			count := func() int { return s.markCount(markKey{chat: chat, kind: model.UnreadReactions}) }
			message := func(reactions *tg.MessageReactions) *tg.Message {
				m := &tg.Message{ID: 50, Out: true, PeerID: tc.peer, Message: "mine", Date: 50, EditDate: 60, EditHide: true}
				if reactions != nil {
					m.SetReactions(*reactions)
				}
				return m
			}
			unseen := reactedBy(true)
			handle(tc.edit(message(&unseen)))
			if count() != 1 {
				t.Fatalf("%d unread reactions as the edit comes, want 1", count())
			}
			handle(&tg.UpdateMessageReactions{Peer: tc.peer, MsgID: 50, Reactions: unseen})
			marked(t, s, chat, model.UnreadReactions, 1, 50)
			handle(tc.edit(message(nil)))
			if count() != 0 {
				t.Fatalf("%d unread reactions once it was taken back", count())
			}
		})
	}
}

// A mention a page of the history brought before its update is counted by
// asking Telegram.
func TestMentionAfterItsPage(t *testing.T) {
	server := &marksServer{}
	s, group := marksStore(t, server)
	server.mu.Lock()
	server.mentions = []int{90}
	server.mu.Unlock()
	if err := s.Handle(context.Background(), &tg.Updates{Updates: []tg.UpdateClass{&tg.UpdateNewChannelMessage{Message: mentionOf(90)}}}); err != nil {
		t.Fatal(err)
	}
	marked(t, s, group, model.UnreadMentions, 1, 90)
}
