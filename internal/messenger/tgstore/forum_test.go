// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/telegram"
	"github.com/gotd/td/tg"

	"komarugram/internal/messenger/model"
)

// forumServer is a forum, channel 30, that answers for its topics and their
// messages and records what else is asked of it.
type forumServer struct {
	mu     sync.Mutex
	topics []tg.ForumTopicClass
	// count is how many topics the forum has in all.
	count    int
	messages []tg.MessageClass
	// requests are the topic pages asked for; sent, replies and reads what
	// went to it.
	requests []*tg.MessagesGetForumTopicsRequest
	replies  []*tg.MessagesGetRepliesRequest
	sent     []*tg.MessagesSendMessageRequest
	reads    []*tg.MessagesReadDiscussionRequest
	// replyPage, if set, answers the requests for replies; replyCount is
	// how many replies they count in all.
	replyPage  func(*tg.MessagesGetRepliesRequest) []tg.MessageClass
	replyCount int
	// searches are the searches asked for, found what they find, with
	// foundTopics, the topics of what they found.
	searches    []*tg.MessagesSearchRequest
	found       []tg.MessageClass
	foundTopics []tg.ForumTopicClass
}

func topicMessage(id, topic int, out bool, text string) tg.MessageClass {
	m := &tg.Message{ID: id, PeerID: &tg.PeerChannel{ChannelID: 30}, Message: text, Date: 1000 + id, Out: out}
	if !out {
		m.FromID = &tg.PeerUser{UserID: 5}
	}
	if topic != model.GeneralTopic {
		m.ReplyTo = &tg.MessageReplyHeader{ReplyToMsgID: topic, ForumTopic: true}
	}
	m.SetFlags()
	return m
}

func newForumServer() *forumServer {
	release := &tg.ForumTopic{ID: 7, Title: "Release", Pinned: true, IconColor: 0xCB86DB, TopMessage: 45, UnreadCount: 3, UnreadMentionsCount: 1}
	release.SetIconEmojiID(555)
	release.NotifySettings.SetMuteUntil(int(time.Now().Add(time.Hour).Unix()))
	return &forumServer{
		topics: []tg.ForumTopicClass{
			release,
			&tg.ForumTopic{ID: 9, Title: "Chat", IconColor: 0x6FB9F0, TopMessage: 50},
			&tg.ForumTopic{ID: 1, Title: "General", TopMessage: 40},
			&tg.ForumTopic{ID: 11, Title: "Hidden", Hidden: true, TopMessage: 41},
		},
		count: 4,
		messages: []tg.MessageClass{
			topicMessage(45, 7, false, "ship it"), topicMessage(50, 9, true, "ok"), topicMessage(40, 1, false, "welcome"),
		},
	}
}

func (f *forumServer) client() *tg.Client {
	return tg.NewClient(telegram.InvokeFunc(func(_ context.Context, in bin.Encoder, out bin.Decoder) error {
		f.mu.Lock()
		defer f.mu.Unlock()
		switch req := in.(type) {
		case *tg.MessagesGetForumTopicsRequest:
			f.requests = append(f.requests, req)
			res := out.(*tg.MessagesForumTopics)
			res.Count, res.Topics, res.Messages = f.count, f.topics, f.messages
			res.Users = []tg.UserClass{&tg.User{ID: 5, FirstName: "Анна"}}
		case *tg.MessagesGetRepliesRequest:
			f.replies = append(f.replies, req)
			page := []tg.MessageClass{topicMessage(46, 7, false, "second"), topicMessage(45, 7, false, "first")}
			if f.replyPage != nil {
				page = f.replyPage(req)
			}
			out.(*tg.MessagesMessagesBox).Messages = &tg.MessagesChannelMessages{
				Messages: page,
				Count:    max(f.replyCount, len(page)),
				Users:    []tg.UserClass{&tg.User{ID: 5, FirstName: "Анна"}},
			}
		case *tg.MessagesSearchRequest:
			f.searches = append(f.searches, req)
			out.(*tg.MessagesMessagesBox).Messages = &tg.MessagesChannelMessages{
				Messages: f.found,
				Count:    len(f.found),
				Topics:   f.foundTopics,
				Users:    []tg.UserClass{&tg.User{ID: 5, FirstName: "Анна"}},
			}
		case *tg.MessagesSendMessageRequest:
			f.sent = append(f.sent, req)
			out.(*tg.UpdatesBox).Updates = &tg.Updates{}
		case *tg.MessagesReadDiscussionRequest:
			f.reads = append(f.reads, req)
			out.(*tg.BoolBox).Bool = &tg.BoolTrue{}
		default:
			return fmt.Errorf("unexpected request %T", in)
		}
		return nil
	}))
}

// forumStore is a store with the forum, a group of channel 30.
func forumStore(t *testing.T) (*Store, *forumServer, int64) {
	t.Helper()
	s := testStore(t)
	s.rememberPeers(nil, []tg.ChatClass{&tg.Channel{ID: 30, AccessHash: 31, Megagroup: true, Forum: true, Title: "Team"}})
	server := newForumServer()
	s.history.api = server.client()
	return s, server, peerID(&tg.PeerChannel{ChannelID: 30})
}

func waitTopics(t *testing.T, s *Store, chat int64, cond func(model.TopicList) bool) model.TopicList {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		list := s.Topics(chat)
		if !list.Loading && cond(list) {
			return list
		}
		if time.Now().After(deadline) {
			t.Fatalf("topics never came: %+v", list)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func titles(list model.TopicList) string {
	out := ""
	for _, topic := range list.Topics {
		out += topic.Title + ";"
	}
	return out
}

// The forum's topics come in the server's order, each with what the list
// shows of it; a hidden one is left out.
func TestForumTopics(t *testing.T) {
	s, server, chat := forumStore(t)
	if got := s.Topics(chat); len(got.Topics) != 0 {
		t.Fatalf("topics before opening: %+v", got)
	}
	s.OpenForum(chat)
	list := waitTopics(t, s, chat, func(l model.TopicList) bool { return len(l.Topics) > 0 })
	if got := titles(list); got != "Release;Chat;General;" {
		t.Fatalf("topics %q", got)
	}
	release, chatTopic, general := list.Topics[0], list.Topics[1], list.Topics[2]
	if !release.Pinned || release.Unread != 3 || release.Mentions != 1 || !release.Muted || release.IconColor != 0xCB86DB || release.IconEmoji != 555 ||
		topicText(release) != "ship it" || topicSender(release) != "Анна" || release.LastTime.IsZero() {
		t.Fatalf("release %+v", release)
	}
	if topicSender(chatTopic) != "Вы" || topicText(chatTopic) != "ok" || chatTopic.Muted || chatTopic.Pinned {
		t.Fatalf("chat %+v", chatTopic)
	}
	if !general.General || general.ID != model.GeneralTopic {
		t.Fatalf("general %+v", general)
	}
	if list.More || list.Err != nil {
		t.Fatalf("more %v, err %v", list.More, list.Err)
	}
	server.mu.Lock()
	defer server.mu.Unlock()
	if len(server.requests) != 1 || server.requests[0].Limit != topicPage || server.requests[0].OffsetID != 0 {
		t.Fatalf("requests %+v", server.requests)
	}
	if p, ok := server.requests[0].Peer.(*tg.InputPeerChannel); !ok || p.ChannelID != 30 || p.AccessHash != 31 {
		t.Fatalf("asked of %+v", server.requests[0].Peer)
	}
	// Opened again soon, it is not read again.
	server.mu.Unlock()
	s.OpenForum(chat)
	time.Sleep(20 * time.Millisecond)
	server.mu.Lock()
	if len(server.requests) != 1 {
		t.Fatalf("read again at once: %d requests", len(server.requests))
	}
}

// The account's last message of a topic is marked as far as the topic was
// read, which comes with it and by updates of its own.
func TestTopicReadOutbox(t *testing.T) {
	s, server, chat := forumStore(t)
	server.topics[1].(*tg.ForumTopic).ReadOutboxMaxID = 48
	s.OpenForum(chat)
	list := waitTopics(t, s, chat, func(l model.TopicList) bool { return len(l.Topics) > 0 })
	if release, own := list.Topics[0], list.Topics[1]; release.LastSendState() != model.SendNone || own.ReadOutbox != 48 || own.LastSendState() != model.SendSent {
		t.Fatalf("marks %v and %v", release.LastSendState(), own.LastSendState())
	}
	read := func(upTo int) model.SendState {
		if err := s.Handle(context.Background(), &tg.UpdateShort{Update: &tg.UpdateReadChannelDiscussionOutbox{ChannelID: 30, TopMsgID: 9, ReadMaxID: upTo}}); err != nil {
			t.Fatal(err)
		}
		return s.Topics(chat).Topics[1].LastSendState()
	}
	if got := read(50); got != model.SendRead {
		t.Fatalf("read: %v", got)
	}
	if got := read(47); got != model.SendRead {
		t.Fatalf("an older update: %v", got)
	}
}

// A forum with more topics than a page has says so, and the next page is
// asked for after the last topic.
func TestForumTopicsPages(t *testing.T) {
	s, server, chat := forumStore(t)
	server.topics = nil
	for i := 0; i < topicPage; i++ {
		server.topics = append(server.topics, &tg.ForumTopic{ID: 100 + i, Title: fmt.Sprintf("Topic %d", i), TopMessage: 200 + i})
	}
	server.messages = []tg.MessageClass{topicMessage(200+topicPage-1, 100+topicPage-1, false, "last")}
	server.count = topicPage + 2
	s.OpenForum(chat)
	list := waitTopics(t, s, chat, func(l model.TopicList) bool { return len(l.Topics) == topicPage })
	if !list.More {
		t.Fatal("no more topics offered")
	}
	server.mu.Lock()
	server.topics = []tg.ForumTopicClass{
		&tg.ForumTopic{ID: 300, Title: "Older", TopMessage: 301}, &tg.ForumTopic{ID: 100, Title: "Repeated", TopMessage: 200},
	}
	server.messages = nil
	server.mu.Unlock()
	s.LoadMoreTopics(chat)
	list = waitTopics(t, s, chat, func(l model.TopicList) bool { return len(l.Topics) > topicPage })
	if len(list.Topics) != topicPage+1 || list.More || list.Topics[topicPage].Title != "Older" {
		t.Fatalf("%d topics after the second page, more %v", len(list.Topics), list.More)
	}
	server.mu.Lock()
	defer server.mu.Unlock()
	if len(server.requests) != 2 || server.requests[1].OffsetTopic != 100+topicPage-1 || server.requests[1].OffsetID != 200+topicPage-1 {
		t.Fatalf("the second page was asked for with %+v", server.requests[len(server.requests)-1])
	}
}

func openedTopic(t *testing.T, s *Store, chat int64, id int) model.Chat {
	t.Helper()
	list := waitTopics(t, s, chat, func(l model.TopicList) bool { return len(l.Topics) > 0 })
	var topic model.Topic
	for _, one := range list.Topics {
		if one.ID == id {
			topic = one
		}
	}
	thread := s.OpenTopic(chat, topic)
	deadline := time.Now().Add(5 * time.Second)
	for s.History(thread.ID).LoadingOlder {
		if time.Now().After(deadline) {
			t.Fatal("the topic never loaded")
		}
		time.Sleep(2 * time.Millisecond)
	}
	return thread
}

// A topic opens as a chat of its own, whose messages are the topic's and
// whose messages go into it.
func TestOpenTopic(t *testing.T) {
	s, server, chat := forumStore(t)
	s.OpenForum(chat)
	thread := openedTopic(t, s, chat, 7)
	if !isThread(thread.ID) || thread.Title != "Release" {
		t.Fatalf("topic chat %+v", thread)
	}
	h := s.History(thread.ID)
	if len(h.Messages) != 2 || h.Messages[0].Text != "first" || h.Messages[1].Text != "second" || h.ThreadRoot != 7 || h.Err != nil {
		t.Fatalf("topic history %+v", h)
	}
	if !h.Messages[0].ForumTopic || h.Messages[0].TopicID() != 7 {
		t.Fatalf("the topic of a message: %+v", h.Messages[0])
	}
	server.mu.Lock()
	if len(server.replies) != 1 || server.replies[0].MsgID != 7 {
		t.Fatalf("replies asked as %+v", server.replies)
	}
	if p := server.replies[0].Peer.(*tg.InputPeerChannel); p.ChannelID != 30 {
		t.Fatalf("asked of %+v", p)
	}
	server.mu.Unlock()
	// Opened again, it is the same chat.
	if again := s.OpenTopic(chat, model.Topic{ID: 7, Title: "Release"}); again.ID != thread.ID {
		t.Fatalf("another chat %d for the same topic, first %d", again.ID, thread.ID)
	}

	// What is sent replies to the topic's root; a reply in it names the root
	// too.
	if err := s.Send(context.Background(), thread.ID, model.OutgoingMessage{RandomID: 1, Text: "hello"}); err != nil {
		t.Fatal(err)
	}
	if err := s.Send(context.Background(), thread.ID, model.OutgoingMessage{RandomID: 2, Text: "yes", ReplyTo: 46}); err != nil {
		t.Fatal(err)
	}
	server.mu.Lock()
	defer server.mu.Unlock()
	if len(server.sent) != 2 {
		t.Fatalf("%d messages sent", len(server.sent))
	}
	first := server.sent[0].ReplyTo.(*tg.InputReplyToMessage)
	second := server.sent[1].ReplyTo.(*tg.InputReplyToMessage)
	if first.ReplyToMsgID != 7 || first.TopMsgID != 0 {
		t.Fatalf("first reply %+v", first)
	}
	if top, _ := second.GetTopMsgID(); second.ReplyToMsgID != 46 || top != 7 {
		t.Fatalf("second reply %+v", second)
	}
}

// The General topic has no root to reply to.
func TestGeneralTopicSendsWithoutARoot(t *testing.T) {
	s, server, chat := forumStore(t)
	s.OpenForum(chat)
	thread := openedTopic(t, s, chat, model.GeneralTopic)
	if err := s.Send(context.Background(), thread.ID, model.OutgoingMessage{RandomID: 1, Text: "hello"}); err != nil {
		t.Fatal(err)
	}
	if err := s.Send(context.Background(), thread.ID, model.OutgoingMessage{RandomID: 2, Text: "yes", ReplyTo: 44}); err != nil {
		t.Fatal(err)
	}
	server.mu.Lock()
	sent := append([]*tg.MessagesSendMessageRequest(nil), server.sent...)
	server.mu.Unlock()
	if len(sent) != 2 || sent[0].ReplyTo != nil {
		t.Fatalf("sent %+v", sent)
	}
	if reply := sent[1].ReplyTo.(*tg.InputReplyToMessage); reply.ReplyToMsgID != 44 || reply.TopMsgID != 0 {
		t.Fatalf("reply in General %+v", reply)
	}
	// Its messages carry no header, yet they are its own; those of the other
	// topics are not.
	general := len(s.History(thread.ID).Messages)
	s.mergeUpdate(model.Message{Key: model.MessageKey{AccountID: "a", ChatID: chat, MessageID: 80}, Text: "plain", Date: time.Now()})
	s.mergeUpdate(model.Message{Key: model.MessageKey{AccountID: "a", ChatID: chat, MessageID: 81}, Text: "elsewhere", Date: time.Now(), ForumTopic: true, ReplyToMessageID: 9})
	s.mergeUpdate(model.Message{Key: model.MessageKey{AccountID: "a", ChatID: chat, MessageID: 82}, Text: "answer", Date: time.Now(), ForumTopic: true, ReplyToMessageID: 80, ReplyToTopID: 9})
	msgs := s.History(thread.ID).Messages
	if len(msgs) != general+1 || msgs[len(msgs)-1].Text != "plain" {
		t.Fatalf("General has %d messages, had %d", len(msgs), general)
	}
}

// A message that comes is shown by its topic, counted unread when it is new,
// and put where its topic goes; the topic open takes only its own.
func TestTopicsFollowMessages(t *testing.T) {
	s, server, chat := forumStore(t)
	s.OpenForum(chat)
	thread := openedTopic(t, s, chat, 7)
	message := func(id, topic int, text string, out bool) model.Message {
		m := model.Message{Key: model.MessageKey{AccountID: "a", ChatID: chat, MessageID: model.MessageID(id)}, Text: text, Date: time.Now(), Outgoing: out}
		if topic != model.GeneralTopic {
			m.ForumTopic, m.ReplyToMessageID = true, model.MessageID(topic)
		}
		return m
	}
	s.mergeUpdate(message(60, 9, "hi", false))
	list := s.Topics(chat)
	if got := titles(list); got != "Release;Chat;General;" || topicText(list.Topics[1]) != "hi" || list.Topics[1].Unread != 1 || topicSender(list.Topics[1]) != "" {
		t.Fatalf("after a message in Chat: %q %+v", titles(list), list.Topics[1])
	}
	// A newer message in General puts it before Chat, after the pinned.
	s.mergeUpdate(message(61, model.GeneralTopic, "news", false))
	list = s.Topics(chat)
	if got := titles(list); got != "Release;General;Chat;" || list.Topics[1].Unread != 1 {
		t.Fatalf("after a message in General: %q", got)
	}
	// One of the account's own is not unread.
	s.mergeUpdate(message(62, 9, "mine", true))
	if got := s.Topics(chat); got.Topics[0].Title != "Chat" && got.Topics[1].Title != "Chat" || got.Topics[0].Unread != 3 {
		t.Fatalf("own message: %+v", got.Topics)
	}
	for _, topic := range s.Topics(chat).Topics {
		if topic.Title == "Chat" && topic.Unread != 1 {
			t.Fatalf("own message counted unread: %d", topic.Unread)
		}
	}
	// Only the topic that is open takes a message.
	before := len(s.History(thread.ID).Messages)
	s.mergeUpdate(message(63, 7, "for the release", false))
	after := s.History(thread.ID).Messages
	if len(after) != before+1 || after[len(after)-1].Text != "for the release" {
		t.Fatalf("the open topic has %d messages, had %d", len(after), before)
	}
	s.mergeUpdate(message(64, 9, "elsewhere", false))
	s.mergeUpdate(message(65, model.GeneralTopic, "general", false))
	if got := len(s.History(thread.ID).Messages); got != before+1 {
		t.Fatalf("messages of other topics went into the open one: %d", got)
	}

	// Telegram's dates are whole seconds: of two messages of one second the
	// later, which has the greater id, puts its topic first.
	second := time.Now().Add(time.Hour).Truncate(time.Second)
	for id, topic := range []int{9, model.GeneralTopic} {
		m := message(66+id, topic, "same second", true)
		m.Date = second
		s.mergeUpdate(m)
	}
	if got := titles(s.Topics(chat)); got != "Release;General;Chat;" {
		t.Fatalf("after messages of one second: %q", got)
	}

	// A message of a topic the list lacks asks for the list again.
	server.mu.Lock()
	asked := len(server.requests)
	server.mu.Unlock()
	s.mergeUpdate(message(70, 12, "new topic", false))
	waitTopics(t, s, chat, func(model.TopicList) bool {
		server.mu.Lock()
		defer server.mu.Unlock()
		return len(server.requests) > asked
	})
}

// A topic read up to its last message has no unread count left, and it is
// told to Telegram only with Ghost's leave or when asked.
func TestTopicRead(t *testing.T) {
	s, server, chat := forumStore(t)
	s.OpenForum(chat)
	thread := openedTopic(t, s, chat, 7)
	unread := func() int {
		for _, topic := range s.Topics(chat).Topics {
			if topic.ID == 7 {
				return topic.Unread
			}
		}
		return -1
	}
	reads := func() int {
		server.mu.Lock()
		defer server.mu.Unlock()
		return len(server.reads)
	}
	s.MarkRead(thread.ID, 45, false)
	time.Sleep(30 * time.Millisecond)
	if reads() != 0 || unread() != 3 {
		t.Fatalf("read without Ghost's leave: %d reads, %d unread", reads(), unread())
	}
	s.SetGhost(model.Ghost{SendRead: true})
	s.MarkRead(thread.ID, 44, false)
	deadline := time.Now().Add(5 * time.Second)
	for reads() == 0 {
		if time.Now().After(deadline) {
			t.Fatal("nothing was told")
		}
		time.Sleep(2 * time.Millisecond)
	}
	server.mu.Lock()
	read := server.reads[0]
	server.mu.Unlock()
	if p := read.Peer.(*tg.InputPeerChannel); p.ChannelID != 30 || read.MsgID != 7 || read.ReadMaxID != 44 {
		t.Fatalf("told %+v %+v", p, read)
	}
	if unread() != 3 {
		t.Fatalf("read up to 44 of 45 left %d unread", unread())
	}
	s.MarkRead(thread.ID, 45, false)
	for unread() != 0 {
		if time.Now().After(deadline) {
			t.Fatal("the unread count stayed")
		}
		time.Sleep(2 * time.Millisecond)
	}
}

// A forum's unread count in the list is how many of its topics are unread,
// as Telegram Desktop counts it, from its topics read ahead of its opening:
// Telegram's count of the forum's dialog stays as it was when its topics are
// read (messages.readDiscussion), and a forum whose every topic was read
// kept its count, after a restart too.
func TestForumUnreadIsOfItsTopics(t *testing.T) {
	s, server, chat := forumStore(t)
	s.publish(func() { s.chats = []model.Chat{{ID: chat, Kind: model.KindGroup, Forum: true, Unread: 5}} })
	forumUnread := func() int {
		for _, c := range s.Chats() {
			if c.ID == chat {
				return c.Unread
			}
		}
		return -1
	}
	// The dialogs read, the forum's topics are read ahead.
	s.preloadForums()
	deadline := time.Now().Add(5 * time.Second)
	for forumUnread() != 1 {
		if time.Now().After(deadline) {
			t.Fatalf("the forum counts %d unread, not its one unread topic", forumUnread())
		}
		time.Sleep(2 * time.Millisecond)
	}
	server.mu.Lock()
	asked := len(server.requests)
	server.mu.Unlock()
	if asked != 1 {
		t.Fatalf("its topics were asked for %d times", asked)
	}
	// Its one unread topic read, nothing is unread.
	s.SetGhost(model.Ghost{SendRead: true})
	thread := openedTopic(t, s, chat, 7)
	s.MarkRead(thread.ID, 45, false)
	for forumUnread() != 0 {
		if time.Now().After(deadline) {
			t.Fatalf("every topic read, the forum counts %d unread", forumUnread())
		}
		time.Sleep(2 * time.Millisecond)
	}
}

// A message that came as an update before its topic was first opened in the
// run is in the topic's history: the list of topics showed it, and the topic
// opened without it until the client started again. The page asked for last,
// as by the button to the end, has the messages that came as well.
func TestTopicOpensWithMessagesThatCameBefore(t *testing.T) {
	s, server, chat := forumStore(t)
	server.replyPage = func(*tg.MessagesGetRepliesRequest) []tg.MessageClass {
		return []tg.MessageClass{topicMessage(60, 7, false, "came live"), topicMessage(46, 7, false, "second"), topicMessage(45, 7, false, "first")}
	}
	s.OpenForum(chat)
	waitTopics(t, s, chat, func(l model.TopicList) bool { return len(l.Topics) > 0 })
	came := &tg.Updates{Updates: []tg.UpdateClass{&tg.UpdateNewChannelMessage{Message: topicMessage(60, 7, false, "came live"), Pts: 2, PtsCount: 1}}}
	if err := s.Handle(context.Background(), came); err != nil {
		t.Fatal(err)
	}
	if got := topicText(s.Topics(chat).Topics[0]); got != "came live" {
		t.Fatalf("the list of topics shows %q", got)
	}
	texts := func(h model.History) string {
		out := ""
		for _, m := range h.Messages {
			out += m.Text + ";"
		}
		return out
	}
	const want = "first;second;came live;"
	thread := openedTopic(t, s, chat, 7)
	if got := texts(s.History(thread.ID)); got != want {
		t.Errorf("the topic opened with %q, want %q", got, want)
	}
	// Opened again, it is not asked for again: what it lacked it would lack.
	if again := openedTopic(t, s, chat, 7); texts(s.History(again.ID)) != want {
		t.Errorf("the topic opened again with %q, want %q", texts(s.History(again.ID)), want)
	}
	s.RevealLast(thread.ID)
	if got := texts(waitThread(t, s, thread.ID, func(h model.History) bool { return len(h.Messages) > 0 })); got != want {
		t.Errorf("the topic read again at its end has %q, want %q", got, want)
	}
}

// An edit that comes while the topic's page is on its way is not undone by
// the page, which has the message as it was, and a message deleted does not
// come back with it.
func TestTopicPageKeepsWhatCameMeanwhile(t *testing.T) {
	s, server, chat := forumStore(t)
	asked, answer := make(chan struct{}), make(chan struct{})
	server.replyPage = func(*tg.MessagesGetRepliesRequest) []tg.MessageClass {
		close(asked)
		<-answer
		return []tg.MessageClass{topicMessage(46, 7, false, "deleted"), topicMessage(45, 7, false, "before")}
	}
	thread := s.OpenTopic(chat, model.Topic{ID: 7, Title: "Release"})
	<-asked
	err := s.Handle(context.Background(), &tg.Updates{Updates: []tg.UpdateClass{
		&tg.UpdateEditChannelMessage{Message: topicMessage(45, 7, false, "edited"), Pts: 2, PtsCount: 1},
		&tg.UpdateDeleteChannelMessages{ChannelID: 30, Messages: []int{46}, Pts: 3, PtsCount: 1},
	}})
	close(answer)
	if err != nil {
		t.Fatal(err)
	}
	h := waitThread(t, s, thread.ID, func(h model.History) bool { return h.Counted })
	if len(h.Messages) != 1 || h.Messages[0].Text != "edited" {
		t.Fatalf("after the page: %+v", h.Messages)
	}
}

// A message that comes while a page of the topic is on its way, which was
// answered before it, is not lost with the page: the topic has more to page
// down to, and stops once it has it.
func TestTopicPageMissesWhatCameAfterIt(t *testing.T) {
	s, server, chat := forumStore(t)
	last := 45
	var hold chan struct{}
	asked := make(chan struct{}, 8)
	server.replyPage = func(req *tg.MessagesGetRepliesRequest) []tg.MessageClass {
		page := repliesOf(7, 44, last)(req)
		if gate := hold; gate != nil {
			asked <- struct{}{}
			<-gate
		}
		return page
	}
	s.OpenForum(chat)
	waitTopics(t, s, chat, func(l model.TopicList) bool { return len(l.Topics) > 0 })
	thread := openedTopic(t, s, chat, 7)
	// Updates were missed: the topic pages down.
	s.resync(chat)
	if h := s.History(thread.ID); !h.HasNewer {
		t.Fatal("the topic does not know it may lack messages")
	}
	server.mu.Lock()
	hold = make(chan struct{})
	server.mu.Unlock()
	s.LoadNewer(thread.ID)
	<-asked
	last = 46 // The page was answered; the server is held in it.
	if err := s.Handle(context.Background(), &tg.Updates{Updates: []tg.UpdateClass{&tg.UpdateNewChannelMessage{Message: topicMessage(46, 7, false, "meanwhile"), Pts: 2, PtsCount: 1}}}); err != nil {
		t.Fatal(err)
	}
	gate := hold
	hold = nil
	close(gate)
	h := waitThread(t, s, thread.ID, func(h model.History) bool { return !h.LoadingNewer })
	for range 3 {
		if !h.HasNewer {
			break
		}
		s.LoadNewer(thread.ID)
		h = waitThread(t, s, thread.ID, func(h model.History) bool { return !h.LoadingNewer })
	}
	if got := historyIDs(h); h.HasNewer || got[len(got)-1] != 46 {
		t.Fatalf("the topic has %v, more to load %v", got, h.HasNewer)
	}
}
