// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"errors"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/preferences"
	"komarugram/internal/messenger/speech"
	"komarugram/pkg/asr"
)

// speechTools recognize speech on the device for a window: voice messages, when
// the user chose it, and their own voice as they record. The models and the
// recognizer are the process's (speech.Service).
type speechTools struct {
	service *speech.Service
	// prefs are the user's choices, and catalog the interface's texts, in
	// whose language a recording is taken to be when it cannot be told.
	prefs   func() preferences.Speech
	catalog func() localization.Catalog
	// open gives the sound of a recording; tests replace it.
	open openSound
	// results are those of the chats; a secret chat keeps its own.
	results    *speechResults
	invalidate func()
	ctx        context.Context
	cancel     context.CancelFunc

	// ready is whether the model chosen is there, asked of the disk at
	// readyAt: every frame asks, and another window may download it.
	mu         sync.Mutex
	ready      bool
	readyModel string
	readyAt    time.Time
}

// speechDir is where the models are kept: beside the settings, or, for settings
// kept in memory, as the demo's are, in the system's temporary directory.
func speechDir(prefs *preferences.Store) string {
	if dir := prefs.DataDir("speech"); dir != "" {
		return dir
	}
	return filepath.Join(os.TempDir(), "komarugram-go-demo", "speech")
}

func newSpeechTools(service *speech.Service, prefs func() preferences.Speech, catalog func() localization.Catalog, invalidate func()) *speechTools {
	ctx, cancel := context.WithCancel(context.Background())
	return &speechTools{service: service, prefs: prefs, catalog: catalog, open: recordingSound, results: new(speechResults), invalidate: invalidate, ctx: ctx, cancel: cancel}
}

// close ends what is being recognized for the window.
func (t *speechTools) close() {
	if t != nil {
		t.cancel()
	}
}

// choice is the model chosen and its language; ok tells whether it is there.
func (t *speechTools) choice() (c speech.Choice, ok bool) {
	if t == nil || !speech.Supported() {
		return c, false
	}
	p := t.prefs()
	if p.Model == "" {
		return c, false
	}
	c = speech.Choice{Model: p.Model, Language: p.Language}
	t.mu.Lock()
	defer t.mu.Unlock()
	if now := time.Now(); t.readyModel != p.Model || now.Sub(t.readyAt) > time.Second {
		t.ready, t.readyModel, t.readyAt = t.service.Ready(c), p.Model, now
	}
	return c, t.ready
}

// voice tells whether voice messages are recognized here.
func (t *speechTools) voice() bool {
	_, ok := t.choice()
	return ok && t.prefs().Voice == preferences.SpeechDevice
}

// likely is the language speech is taken to be in when it cannot be told: the
// interface's.
func (t *speechTools) likely() string { return string(t.catalog().Language()) }

// speechResults are the texts of recordings, by their files: one forwarded has
// the text of the first. They are kept in memory alone, as Telegram's are.
type speechResults struct {
	mu      sync.Mutex
	entries map[string]*recognized
	closed  bool
	// turn is taken for each recording: one is read at a time.
	turn sync.Mutex
}

type recognized struct {
	state model.Transcription
	// cancel ends the work on it.
	cancel  context.CancelFunc
	updated time.Time
}

// maxRecognized bounds the texts kept by a window open for days.
const maxRecognized = 256

func (r *speechResults) state(m model.Message) model.Transcription {
	r.mu.Lock()
	defer r.mu.Unlock()
	if e := r.entries[m.Media.ID]; e != nil {
		return e.state
	}
	return model.Transcription{Available: true, OnDevice: true}
}

// begin makes the entry of a recording that is to be recognized; nil where it is
// already, or was.
func (r *speechResults) begin(id string, cancel context.CancelFunc) *recognized {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed || r.entries[id] != nil {
		return nil
	}
	if r.entries == nil {
		r.entries = map[string]*recognized{}
	}
	if len(r.entries) >= maxRecognized {
		oldest := ""
		for id, e := range r.entries {
			if !e.state.Pending && (oldest == "" || e.updated.Before(r.entries[oldest].updated)) {
				oldest = id
			}
		}
		delete(r.entries, oldest)
	}
	e := &recognized{state: model.Transcription{Available: true, OnDevice: true, Pending: true}, cancel: cancel, updated: time.Now()}
	r.entries[id] = e
	return e
}

func (r *speechResults) put(e *recognized, t *model.Transcript, pending bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	e.state.Result, e.state.Pending, e.updated = t, pending, time.Now()
}

func (r *speechResults) drop(id string, e *recognized) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.entries[id] == e {
		delete(r.entries, id)
	}
}

// close forgets the texts, and ends the work on more of them.
func (r *speechResults) close() {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, e := range r.entries {
		e.cancel()
	}
	r.entries, r.closed = nil, true
}

// deviceTranscriber recognizes the recordings of a page's store on the device.
type deviceTranscriber struct {
	tools   *speechTools
	source  model.ConversationStore
	results *speechResults
}

var _ model.Transcriber = deviceTranscriber{}

func (d deviceTranscriber) Transcription(m model.Message) model.Transcription {
	return d.results.state(m)
}

func (deviceTranscriber) RateTranscription(context.Context, model.Message, int64, bool) error {
	return model.ErrTranscriptionUnavailable
}

func (d deviceTranscriber) TranscribeAudio(ctx context.Context, m model.Message) (_ model.Transcription, err error) {
	t := d.tools
	choice, ok := t.choice()
	if !ok || !m.CanRecognize() {
		return model.Transcription{}, model.ErrTranscriptionUnavailable
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer context.AfterFunc(t.ctx, cancel)()
	e := d.results.begin(m.Media.ID, cancel)
	if e == nil {
		return d.results.state(m), nil
	}
	// A panic too leaves no recording waiting for ever.
	finished := false
	defer func() {
		if !finished {
			d.results.drop(m.Media.ID, e)
			t.invalidate()
		}
	}()
	t.invalidate()
	d.results.turn.Lock()
	defer d.results.turn.Unlock()
	if err := ctx.Err(); err != nil {
		return model.Transcription{}, err
	}
	sound, release, err := t.open(ctx, d.source, m)
	if err != nil {
		log.Printf("open a recording to recognize: %v", err)
		return model.Transcription{}, model.ErrTranscriptionUnavailable
	}
	defer release()
	round := m.Kind == model.MessageRound
	words, err := t.service.Transcribe(ctx, choice, t.likely(), sound, func(words []asr.Word) {
		d.results.put(e, spokenText(words, round), true)
		t.invalidate()
	})
	if err != nil {
		if ctx.Err() == nil {
			log.Printf("recognize a recording: %v", err)
		}
		return model.Transcription{}, model.ErrTranscriptionFailed
	}
	finished = true
	d.results.put(e, spokenText(words, round), false)
	t.invalidate()
	return d.results.state(m), nil
}

// spokenText is words as the history shows a transcript: with when each was said,
// for a click on it to play from there, but in a video message, which has none.
func spokenText(words []asr.Word, round bool) *model.Transcript {
	t := &model.Transcript{}
	last := -1
	t.Text = strings.TrimRight(asr.Text(words, func(w asr.Word, offset int) {
		if ms := int(w.Start * 1000); !round && ms > last {
			last = ms
			t.Stamps = append(t.Stamps, model.TranscriptStamp{Offset: offset, TimeMS: ms})
		}
	}), "\n ")
	return t
}

// transcriber is what recognizes the recording of m on this page: the device,
// where the user chose it, or Telegram; nil for neither. What Telegram told
// already stays as it is.
func (p *chatPage) transcriber(m model.Message) model.Transcriber {
	store, _ := p.source.(model.Transcriber)
	if p.secret != nil || !m.CanTranscribe() {
		store = nil
	}
	if store != nil {
		if s := store.Transcription(m); s.Result != nil || s.Pending {
			return store
		}
	}
	if p.speech != nil && m.CanRecognize() && p.speech.voice() {
		results := p.speech.results
		if p.secret != nil {
			// They go with the page, as all of a secret chat does.
			results = &p.secretSpeech
		}
		return deviceTranscriber{p.speech, p.source, results}
	}
	if store == nil {
		return nil
	}
	return store
}

// transcriptTimeout bounds how long a recording is waited for: Telegram answers
// at once, and the device may read an hour of speech.
func transcriptTimeout(t model.Transcriber) time.Duration {
	if _, ok := t.(deviceTranscriber); ok {
		return time.Hour
	}
	return 45 * time.Second
}

// dictation is a voice message recognized as it is recorded. Its goroutine reads
// the recording from a place of its own: behind speech, it catches up, and
// never holds the recording up.
type dictation struct {
	cancel context.CancelFunc
	// ended is closed once the recording is, to have the rest of it
	// recognized; done brings the text then.
	ended chan struct{}
	done  chan string

	mu   sync.Mutex
	text string
}

// growingRecorder is a recorder that can be read while it records.
type growingRecorder interface{ Since(n int) []int16 }

// dictationPiece is how much of a recording is recognized at a time, in samples:
// the text shows as often, and a recording dropped is let go as soon.
const dictationPiece = asr.InputRate / 2

// dictate begins to recognize what rec records; nil where nothing is to.
func (t *speechTools) dictate(ctx context.Context, rec voiceRecorder) *dictation {
	growing, ok := rec.(growingRecorder)
	if !ok {
		return nil
	}
	choice, ok := t.choice()
	if !ok {
		return nil
	}
	ctx, cancel := context.WithCancel(ctx)
	d := &dictation{cancel: cancel, ended: make(chan struct{}), done: make(chan string, 1)}
	recordingWorkers.Go(func() {
		defer cancel()
		// Whoever waits for the text gets what there is.
		defer func() { d.done <- d.shown(); t.invalidate() }()
		defer crash.Recover("dictation", nil)
		if err := d.run(ctx, t, choice, growing); err != nil && ctx.Err() == nil && !errors.Is(err, speech.ErrNoModel) {
			log.Printf("recognize a recording as it goes: %v", err)
		}
	})
	return d
}

func (d *dictation) run(ctx context.Context, t *speechTools, choice speech.Choice, rec growingRecorder) error {
	s, err := t.service.Dictate(ctx, choice, t.likely())
	if err != nil {
		return err
	}
	defer s.Close()
	show := func() {
		text := s.Text()
		d.mu.Lock()
		changed := d.text != text
		d.text = text
		d.mu.Unlock()
		if changed {
			t.invalidate()
		}
	}
	at, over := 0, false
	for {
		pcm := rec.Since(at)
		if len(pcm) == 0 {
			if over {
				break
			}
			select {
			case <-d.ended:
				// The last of the sound may have come since.
				over = true
			case <-time.After(100 * time.Millisecond):
			case <-ctx.Done():
				return ctx.Err()
			}
			continue
		}
		at += len(pcm)
		for len(pcm) > 0 {
			n := min(len(pcm), dictationPiece)
			if err := s.Push(ctx, pcm[:n]); err != nil {
				return err
			}
			pcm = pcm[n:]
			show()
		}
	}
	if err := s.Finish(ctx); err != nil {
		return err
	}
	show()
	return nil
}

// shown is the text so far.
func (d *dictation) shown() string {
	if d == nil {
		return ""
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.text
}

// stop drops the dictation.
func (d *dictation) stop() {
	if d != nil {
		d.cancel()
	}
}
