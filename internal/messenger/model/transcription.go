// SPDX-License-Identifier: Unlicense OR MIT

package model

import (
	"context"
	"errors"
	"time"
)

// Transcription is the account's own result, separate from a transcript
// sent by the author. A partial result is replaced, never appended to.
type Transcription struct {
	Available bool
	ID        int64
	Result    *Transcript
	Pending   bool
	// Deadline bounds the wait for an update lost during a disconnect.
	Deadline      time.Time
	Rating, Rated bool
	// Trial means a request would use the free quota or the reply
	// reported its balance. Remaining is -1 for an unknown balance.
	Trial     bool
	Remaining int
	ResetAt   time.Time
	// OnDevice is set for a result of the device's own recognizer, and while it
	// works: nothing was sent, and there is nobody to rate it to.
	OnDevice bool
}

var (
	ErrTranscriptionUnavailable = errors.New("recording unavailable for transcription")
	ErrTranscriptionPremium     = errors.New("transcription requires premium")
	ErrTranscriptionLong        = errors.New("recording too long")
	ErrTranscriptionLimit       = errors.New("free transcriptions exhausted")
	ErrTranscriptionBusy        = errors.New("transcription in progress")
	ErrTranscriptionFailed      = errors.New("transcription failed")
)

// Transcriber reads session state without making an RPC. Only an explicit
// action may request a new transcription or submit a rating.
type Transcriber interface {
	Transcription(Message) Transcription
	TranscribeAudio(context.Context, Message) (Transcription, error)
	RateTranscription(context.Context, Message, int64, bool) error
}

// CanTranscribe excludes local and time-limited copies. Attached text is
// always read locally, even when no server recognition is available.
func (m Message) CanTranscribe() bool {
	return (m.Kind == MessageVoice || m.Kind == MessageRound) && m.Media != nil &&
		m.Transcript == nil && m.Key.MessageID > 0 && m.Key.ChatID != 0 && !IsSecretDialog(m.Key.ChatID) &&
		!m.Local() && !m.Deleted && m.Scheduled == nil && m.WelcomeID == 0 &&
		m.MediaTTL == 0 && !m.Playlist
}

// CanRecognize tells whether the recording of m may be recognized on the
// device: nobody is asked then, so one of a secret chat may be too. One that is
// heard once is not read.
func (m Message) CanRecognize() bool {
	return (m.Kind == MessageVoice || m.Kind == MessageRound) && m.Media != nil && m.Media.ID != "" &&
		m.Transcript == nil && m.Key.MessageID > 0 && !m.Local() && !m.Deleted && m.Scheduled == nil && m.WelcomeID == 0 &&
		m.MediaTTL == 0 && !m.Playlist
}
