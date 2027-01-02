// SPDX-License-Identifier: Unlicense OR MIT

// Package asr turns speech into text on the device, without cgo.
//
// The recognizer is tinyasr (https://github.com/dkaraush/tinyasr, Apache-2.0),
// Telegram's own, compiled to WebAssembly and run in pkg/sandbox: recordings
// arrive from strangers, and one that makes the module fail takes down nothing
// but its instance. Neither the module nor the models are in this package: the
// caller has them downloaded and hands them to Open.
//
// An Engine holds one model, of a few languages, and reads one of them at a
// time: Detect tells which is spoken. A Recording is a sound that is all there,
// read piece by piece, each in its full context; a Session is one still being
// said, whose last words may change. Both take mono sound of Rate, which Mono16
// makes of the rate sound is played and recorded at.
package asr

import (
	"errors"
	"strings"
)

// Rate is how many samples a second the recognizer takes.
const Rate = 16000

// ErrUnsupported is why there is no recognizer here: in a browser, and where
// the sandbox only interprets its modules, it would not keep up with speech.
var ErrUnsupported = errors.New("asr: speech is not recognized on this system")

// ErrClosed is returned by an engine that was closed, or whose module failed:
// another one has to be opened.
var ErrClosed = errors.New("asr: closed")

// Files are the models on the disk, unpacked.
type Files struct {
	// Model is the recognizer's own, VAD what finds the speech in a sound.
	Model, VAD string
	// Paragraphs parts a long text, and Languages tells the language
	// spoken. Either may be empty.
	Paragraphs, Languages string
}

// Word is a word, or a break between lines, and when it was said, in seconds.
type Word struct {
	Text  string  `json:"text"`
	Start float64 `json:"start"`
	End   float64 `json:"end"`
	// Join is set where no space goes before it.
	Join bool `json:"join"`
}

// Text writes words as a text. each, if not nil, is told where in it, in
// bytes, each word begins.
func Text(words []Word, each func(w Word, offset int)) string {
	var b strings.Builder
	for _, w := range words {
		if !w.Join && b.Len() > 0 && !strings.HasSuffix(b.String(), "\n") {
			b.WriteByte(' ')
		}
		if each != nil && strings.TrimSpace(w.Text) != "" {
			each(w, b.Len())
		}
		b.WriteString(w.Text)
	}
	return b.String()
}
