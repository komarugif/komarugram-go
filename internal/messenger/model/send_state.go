// SPDX-License-Identifier: Unlicense OR MIT

package model

// SendState is how far a message the account sent has gone, as the marks
// beside its time show.
type SendState uint8

const (
	// SendNone: no mark, as for a message the account did not send.
	SendNone SendState = iota
	// SendSending: on its way to Telegram, a clock.
	SendSending
	// SendSent: Telegram has it, one check.
	SendSent
	// SendRead: the other side read it, two checks.
	SendRead
	SendFailed
)

// MessageSendState is the state of m, a message of a chat of kind whose
// other side read the account's messages up to readOutbox. As in Telegram
// Desktop, a channel's posts and service messages carry no mark, and the account's messages in
// Saved Messages and to bots are read as they come.
func MessageSendState(m Message, kind ChatKind, readOutbox MessageID) SendState {
	switch {
	case m.SendError != "":
		return SendFailed
	case m.Sending:
		return SendSending
	case m.WelcomeID != 0 || m.Ephemeral != nil || m.Scheduled != nil || !m.Outgoing || m.Post || m.Kind == MessageService || m.Streaming || m.LocalPremium && m.Key.MessageID < 0:
		return SendNone
	}
	return sentState(m.Key.MessageID, kind, readOutbox)
}

// LastSendState is the state of the last message of c, as its list shows
// it.
func (c Chat) LastSendState() SendState {
	return c.Last.SendState(c.Kind, c.ReadOutbox)
}

// LastSendState is the state of the topic's last message, as the list of
// topics shows it: a topic is read apart from its forum.
func (t Topic) LastSendState() SendState {
	return t.Last.SendState(KindGroup, t.ReadOutbox)
}

// SendState is the state of the last message p is of, in a list. As in
// Telegram Desktop (HistoryItem::needCheck), whatever the account sent has a
// mark there: a service message too, a gift, a call or a pin, which has none
// in the history, unless it tells nothing, and a channel's post, which is
// read as it comes.
func (p Preview) SendState(kind ChatKind, readOutbox MessageID) SendState {
	switch {
	case p.SendFailed:
		return SendFailed
	case p.Sending:
		return SendSending
	case !p.Sent || p.Service != nil && p.Service.Service != nil && p.Service.Service.Kind == ServiceHidden:
		return SendNone
	}
	return sentState(p.ID, kind, readOutbox)
}

func sentState(id MessageID, kind ChatKind, readOutbox MessageID) SendState {
	if kind == KindSaved || kind == KindBot || kind == KindChannel || id <= readOutbox {
		return SendRead
	}
	return SendSent
}
