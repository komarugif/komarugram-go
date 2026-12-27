// SPDX-License-Identifier: Unlicense OR MIT

package model

import (
	"errors"
	"image"
	"time"
)

// CallState is how far a call with a person is.
type CallState int

const (
	// CallNone is no call.
	CallNone CallState = iota
	// CallRequesting is one the account makes, before Telegram has told the
	// other side, and CallRinging one the other side's devices ring of.
	CallRequesting
	CallRinging
	// CallIncoming is one the account may answer.
	CallIncoming
	// CallConnecting is one both sides want, that has no sound yet, and
	// CallLost one that lost its connection and may have it again.
	CallConnecting
	CallActive
	CallLost
	// CallEnded is one that is over, kept for a moment to tell why.
	CallEnded
)

// CallEnd is why a call ended.
type CallEnd int

const (
	// CallHungUp was ended by either side after it was answered, or by the
	// account before.
	CallHungUp CallEnd = iota
	// CallBusy: the other side turned it down or talks to someone else.
	CallBusy
	// CallNoAnswer: nobody answered it.
	CallNoAnswer
	// CallElsewhere: it was answered or turned down on another device.
	CallElsewhere
	// CallFailed: Err tells of what.
	CallFailed
)

// Why a call could not be made, where it is known.
var (
	ErrCallPrivacy     = errors.New("the person does not take calls from the account")
	ErrCallOldVersion  = errors.New("the other side's application has no such calls")
	ErrCallConnection  = errors.New("the two sides could not connect")
	ErrCallUnsupported = errors.New("this version makes no calls")
)

// Call is a call with a person.
type Call struct {
	State CallState
	// Peer is the chat of the other side, and Name what it is called.
	Peer int64
	Name string
	// Outgoing: the account called. Video: the call was asked for with it.
	Outgoing, Video bool
	// Since is when the sides were connected, zero before that.
	Since time.Time
	// Emoji are the pictures both sides see for the same key.
	Emoji [4]string
	// Muted is this side's microphone, PeerMuted the other's.
	Muted, PeerMuted bool
	// MicError is why the microphone gives no sound, nil while it does.
	MicError error
	// Camera is whether this side's camera is on, Cameras how many there are
	// once one was, and CameraError why it went off by itself. PeerCamera is
	// whether the other side's is on.
	Camera, PeerCamera bool
	Cameras            int
	CameraError        error
	// Weak is a connection that loses a good part of the other side's sound.
	Weak bool
	// End, Err and Duration tell of a call that ended.
	End      CallEnd
	Err      error
	Duration time.Duration
}

// Ongoing reports whether there is a call that has not ended.
func (c Call) Ongoing() bool { return c.State != CallNone && c.State != CallEnded }

// CallSound is what the user chose for the sound of calls.
type CallSound struct {
	// Microphone and Speaker are the system's identifiers of devices
	// (voice.Devices), "" for those it chooses.
	Microphone, Speaker string
	// Volume of the other side is in percent, up to 200; 0 is
	// taken for 100.
	Volume int
}

// Caller calls people. There is one call at a time; its changes are told as
// every change of the store is.
type Caller interface {
	// CanCall reports whether chat is a person the account may try to call.
	CanCall(chat int64) bool
	Call() Call
	// CallLevels are how loud this side and the other are, from 0 to 1.
	CallLevels() (own, other float32)
	// StartCall calls chat, unless there is a call. ffmpeg is the program
	// that reads the microphone where the system does not, "" for the one
	// found.
	StartCall(chat int64, video bool, ffmpeg string)
	// AnswerCall takes an incoming call, with the camera on if video is set.
	AnswerCall(video bool, ffmpeg string)
	// EndCall ends the call, turns an incoming one down, or lets go of one
	// that ended.
	EndCall()
	SetCallMuted(muted bool)
	// SetCallSound sets the devices of this call and of those to come, and how
	// loud the other side is in this one.
	SetCallSound(CallSound)
	// SetCallCamera turns the camera on or off, and NextCallCamera goes on with
	// another one.
	SetCallCamera(on bool)
	NextCallCamera()
	// CallPictures are the latest pictures of this side's camera, as in a
	// mirror, and of the other's; nil for none. They do not change.
	CallPictures() (own, peer *image.RGBA)
	// WatchCall has f called with each new picture, from any goroutine, until
	// stop: they are too many to be told as changes of the store.
	WatchCall(f func()) (stop func())
}
