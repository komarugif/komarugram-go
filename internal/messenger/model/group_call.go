// SPDX-License-Identifier: Unlicense OR MIT

package model

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"time"
)

// GroupCalls reads the video chats of groups and the live streams of channels,
// one a chat, and does to them what needs no presence in them. What it gives
// is a snapshot, not to be changed.
type GroupCalls interface {
	// CallMark tells whether chat has a call, for the list of chats.
	CallMark(chat int64) CallMark
	// GroupCall is what is known of chat's call, nil for none.
	GroupCall(chat int64) *GroupCall
	// LoadGroupCall asks Telegram for chat's call and its first members, for
	// the bar over the chat.
	LoadGroupCall(ctx context.Context, chat int64) error
	// WatchGroupCall has the store keep all the members it reads of chat's
	// call, and call changed, from any goroutine, with each change of it,
	// until the function given is called: a room shows them.
	WatchGroupCall(chat int64, changed func()) (stop func())
	// MoreCallMembers reads the next page of the members.
	MoreCallMembers(ctx context.Context, chat int64) error
	// RemindOfCall has Telegram tell of a scheduled call as it starts, or not.
	RemindOfCall(ctx context.Context, chat int64, on bool) error
	// EditCallMember changes what a member may do, or how they are heard here.
	EditCallMember(ctx context.Context, chat, member int64, edit CallEdit) error
	// RemoveCallMember bans the member from the chat, and so from the call.
	RemoveCallMember(ctx context.Context, chat, member int64) error
	// EndCall ends the call for all.
	EndCall(ctx context.Context, chat int64) error
	// CallSession is the account's presence in a call, nil where the client
	// cannot enter one yet.
	CallSession() CallSession
}

// ErrNoCall: the chat has no call, or it is over.
var ErrNoCall = errors.New("the chat has no call")

// CallMark is what the list of chats tells of a chat's call.
type CallMark uint8

const (
	CallNone CallMark = iota
	// CallEmpty is one nobody is in, CallActive one with members.
	CallEmpty
	CallActive
)

// Going tells whether there is a call at all.
func (m CallMark) Going() bool { return m != CallNone }

// GroupCall is a call of a chat.
type GroupCall struct {
	Chat int64
	ID   int64
	// Title is the call's own name, empty for one named as its chat.
	Title string
	// Channel: a live stream, not a video chat.
	Channel bool
	// Start is when a scheduled call begins, zero for one that goes on.
	Start time.Time
	// Reminder: the account asked to be told as it begins.
	Reminder bool
	// RTMP: the picture and the sound come from a program such as OBS.
	RTMP bool
	// Count is how many are in it, more than Members may hold.
	Count int
	// ListenersHidden: Members are only those who speak.
	ListenersHidden bool
	// OldestFirst: who joined earlier is higher.
	OldestFirst bool
	// CanManage: the account may mute others and end the call.
	CanManage bool
	// JoinMuted: who joins may not speak until allowed, which the account
	// may change with CanChangeJoinMuted.
	JoinMuted, CanChangeJoinMuted bool
	// Loaded: Telegram told of the members, and All, of all of them.
	Loaded, All bool
	// Members are in the order Telegram gave them; CallOrder sorts them.
	Members []CallMember
}

// Scheduled tells whether the call has not begun.
func (c *GroupCall) Scheduled() bool { return !c.Start.IsZero() }

// Member is the one with the id.
func (c *GroupCall) Member(id int64) (CallMember, bool) {
	for _, m := range c.Members {
		if m.Chat.ID == id {
			return m, true
		}
	}
	return CallMember{}, false
}

// The volume of a member: CallVolumeFull is 100 %.
const (
	CallVolumeFull = 10000
	CallVolumeMost = 20000
)

// callSpeaking is how long after a voice was heard its owner is speaking, as
// in Telegram Desktop.
const callSpeaking = 6 * time.Second

// CallMember is who is in a call: a user, or a chat somebody speaks for.
type CallMember struct {
	Chat Chat
	// Self is the account, or the chat it speaks for.
	Self bool
	// Source is the SSRC of their sound.
	Source uint32
	// Muted: the microphone is off, and with CanUnmute they may turn it on.
	Muted, CanUnmute bool
	// MutedHere: the account does not hear them.
	MutedHere bool
	// Volume is how loud they are here.
	Volume int
	// Hand is not zero for one who asks to speak; a higher one asked earlier.
	Hand int64
	// Joined is when they came, and Active, when they were last heard.
	Joined, Active time.Time
	About          string
	// Camera and Screen: they show them, CameraPaused, for now with no
	// picture.
	Camera, Screen, CameraPaused bool
}

// Speaking tells whether m is speaking now.
func (m CallMember) Speaking(now time.Time) bool {
	return !m.Silenced() && !m.Active.IsZero() && now.Sub(m.Active) < callSpeaking
}

// Quiet is when m stops being one who speaks, zero for one who does not.
func (m CallMember) Quiet(now time.Time) time.Time {
	if !m.Speaking(now) {
		return time.Time{}
	}
	return m.Active.Add(callSpeaking)
}

// Silenced: an admin has muted m, who may not speak.
func (m CallMember) Silenced() bool { return m.Muted && !m.CanUnmute }

// CallMemberState is what a row tells of a member.
type CallMemberState uint8

const (
	CallListening CallMemberState = iota
	CallSpeaking
	// CallHand asks to speak.
	CallHand
	// CallMutedHere is not heard by the account alone.
	CallMutedHere
	// CallSilenced may not speak.
	CallSilenced
)

// State is the one of m to show.
func (m CallMember) State(now time.Time) CallMemberState {
	switch {
	case m.MutedHere:
		return CallMutedHere
	case m.Silenced() && m.Hand != 0:
		return CallHand
	case m.Silenced():
		return CallSilenced
	case m.Speaking(now):
		return CallSpeaking
	}
	return CallListening
}

// CallOrder are the members as a room lists them: for who manages it, those
// who ask to speak, the first to ask first; then those speaking and those
// heard lately; then by when they came.
func (c *GroupCall) CallOrder(now time.Time) []CallMember {
	rank := func(m CallMember) int {
		switch {
		case c.CanManage && m.State(now) == CallHand:
			return 0
		case m.Speaking(now):
			return 1
		case !m.Active.IsZero() && !m.Silenced():
			return 2
		}
		return 3
	}
	out := slices.Clone(c.Members)
	slices.SortStableFunc(out, func(a, b CallMember) int {
		ra, rb := rank(a), rank(b)
		if ra != rb {
			return ra - rb
		}
		switch ra {
		case 0:
			return cmp.Compare(b.Hand, a.Hand)
		case 2:
			// To the minute, or the rows would change places all the time.
			if o := b.Active.Truncate(time.Minute).Compare(a.Active.Truncate(time.Minute)); o != 0 {
				return o
			}
		}
		if c.OldestFirst {
			return a.Joined.Compare(b.Joined)
		}
		return b.Joined.Compare(a.Joined)
	})
	return out
}

// CallEdit changes a member of a call; what is nil stays.
type CallEdit struct {
	// Muted: by an admin, the member may not speak; by another, the account
	// does not hear them.
	Muted *bool
	// Volume is how loud the member is, 1 to CallVolumeMost.
	Volume *int
	// Hand raises the account's own hand.
	Hand *bool
}

// CallPhase is where the account stands with the call it enters.
type CallPhase uint8

const (
	// CallOut: in none.
	CallOut CallPhase = iota
	CallJoining
	CallIn
	// CallReturning: the connection was lost, and is made again.
	CallReturning
)

// CallMicrophone is what the account's microphone is doing.
type CallMicrophone uint8

const (
	MicrophoneOff CallMicrophone = iota
	MicrophoneOn
	// MicrophoneSilenced: an admin keeps it off; MicrophoneHand, and the
	// account asked to speak.
	MicrophoneSilenced
	MicrophoneHand
)

// CallPresence is the account in a call.
type CallPresence struct {
	Phase CallPhase
	// Chat is whose call it is, and As, who the account is there.
	Chat, As   int64
	Microphone CallMicrophone
	Camera     bool
}

// In tells whether the account is in a call, or on its way there.
func (p CallPresence) In() bool { return p.Phase != CallOut }

// CallSession enters calls, one at a time for all of the client.
type CallSession interface {
	Presence() CallPresence
	// CallAs are who the account may be in chat's call: itself first.
	CallAs(ctx context.Context, chat int64) ([]Chat, error)
	// JoinCall enters chat's call as one of CallAs, 0 for the account, with the
	// microphone off, leaving the one it is in.
	JoinCall(ctx context.Context, chat, as int64) error
	LeaveCall(ctx context.Context) error
	// SetMicrophone turns the microphone on or off; where an admin keeps it
	// off, on asks to speak and off takes that back.
	SetMicrophone(on bool) error
	SetCamera(on bool) error
}
