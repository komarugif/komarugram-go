// SPDX-License-Identifier: Unlicense OR MIT

package model

import "testing"

// The marks are Telegram Desktop's: none for what the account did not
// send and for a channel's posts, the clock on its way, two checks once
// read, and in Saved Messages and to bots at once.
func TestMessageSendState(t *testing.T) {
	out := func(id MessageID) Message { return Message{Key: MessageKey{MessageID: id}, Outgoing: true} }
	for _, c := range []struct {
		name string
		m    Message
		kind ChatKind
		read MessageID
		want SendState
	}{
		{"incoming", Message{Key: MessageKey{MessageID: 3}}, KindUser, 10, SendNone},
		{"read", out(3), KindUser, 3, SendRead},
		{"unread", out(4), KindUser, 3, SendSent},
		{"group", out(4), KindGroup, 5, SendRead},
		{"bot", out(4), KindBot, 0, SendRead},
		{"saved", out(4), KindSaved, 0, SendRead},
		{"post", Message{Key: MessageKey{MessageID: 4}, Outgoing: true, Post: true}, KindChannel, 0, SendNone},
		{"service", Message{Key: MessageKey{MessageID: 4}, Outgoing: true, Kind: MessageService}, KindUser, 0, SendNone},
		{"sending", Message{Key: MessageKey{MessageID: -5}, Outgoing: true, Sending: true}, KindUser, 100, SendSending},
	} {
		if got := MessageSendState(c.m, c.kind, c.read); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
	chat := Chat{Kind: KindUser, Last: Preview{ID: 7, Sent: true}, ReadOutbox: 6}
	if got := chat.LastSendState(); got != SendSent {
		t.Errorf("list, unread: %v", got)
	}
	chat.ReadOutbox = 7
	if got := chat.LastSendState(); got != SendRead {
		t.Errorf("list, read: %v", got)
	}
	chat.Last.Sent = false
	if got := chat.LastSendState(); got != SendNone {
		t.Errorf("list, incoming: %v", got)
	}
}

// In a list whatever the account sent has a mark, as Telegram Desktop's: a
// gift, a call or a pin, which has none in the history, and a channel's post,
// read as it comes; but not a service message that tells nothing. A topic is
// read apart from its forum.
func TestLastSendStateInLists(t *testing.T) {
	service := func(kind ServiceKind) *Message {
		return &Message{Kind: MessageService, Service: &ServiceAction{Kind: kind}}
	}
	for _, c := range []struct {
		name string
		last Preview
		kind ChatKind
		want SendState
	}{
		{"a gift sent", Preview{ID: 7, Sent: true, Service: service(ServiceStarGift)}, KindUser, SendSent},
		{"a gift read", Preview{ID: 5, Sent: true, Service: service(ServiceStarGift)}, KindUser, SendRead},
		{"a gift received", Preview{ID: 5, Service: service(ServiceStarGift)}, KindUser, SendNone},
		{"a call", Preview{ID: 5, Sent: true, Service: service(ServicePhoneCall)}, KindUser, SendRead},
		{"a pin in a group", Preview{ID: 7, Sent: true, Service: service(ServicePin)}, KindGroup, SendSent},
		{"one that tells nothing", Preview{ID: 5, Sent: true, Service: service(ServiceHidden)}, KindUser, SendNone},
		{"one not known", Preview{ID: 5, Sent: true, Media: "preview.service"}, KindUser, SendRead},
		{"a post", Preview{ID: 7, Sent: true}, KindChannel, SendRead},
		{"another's post", Preview{ID: 7}, KindChannel, SendNone},
		{"failed", Preview{ID: -1, Sent: true, SendFailed: true}, KindUser, SendFailed},
	} {
		if got := (Chat{Kind: c.kind, Last: c.last, ReadOutbox: 5}).LastSendState(); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
	topic := Topic{Last: Preview{ID: 9, Sent: true}, ReadOutbox: 8}
	if got := topic.LastSendState(); got != SendSent {
		t.Errorf("a topic: %v", got)
	}
	topic.ReadOutbox = 9
	if got := topic.LastSendState(); got != SendRead {
		t.Errorf("a topic read: %v", got)
	}
}
