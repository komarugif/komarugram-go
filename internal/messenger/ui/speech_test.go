// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"errors"
	"image"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"gioui.org/gpu/headless"
	"gioui.org/io/semantic"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/preferences"
	"komarugram/internal/messenger/speech"
	"komarugram/internal/messenger/speech/speechtest"
	"komarugram/pkg/asr"
	"komarugram/pkg/audio"
)

// speechToolsOf are tools on s, with the choices v, which the test may change.
func speechToolsOf(t *testing.T, s *speech.Service, v *preferences.Speech) *speechTools {
	t.Helper()
	tools := newSpeechTools(s, func() preferences.Speech { return *v }, func() localization.Catalog { return localization.For("ru") }, func() {})
	tools.open = func(context.Context, model.ConversationStore, model.Message) (audio.Source, func(), error) {
		return &quiet{left: 6*asr.InputRate + asr.InputRate/100}, func() {}, nil
	}
	t.Cleanup(tools.close)
	return tools
}

// quiet is a sound of so many frames.
type quiet struct{ left int }

func (q *quiet) Read(out []audio.Frame) (int, error) {
	n := min(len(out), q.left)
	if q.left -= n; n == 0 {
		return 0, io.EOF
	}
	return n, nil
}
func (*quiet) SeekSample(int64) error { return nil }
func (*quiet) Position() int64        { return 0 }

// speaking is a recorder whose sound a test gives.
type speaking struct {
	fakeRecorder
	mu  sync.Mutex
	pcm int
}

func (r *speaking) say(d time.Duration) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.pcm += int(d * asr.InputRate / time.Second)
}

func (r *speaking) Since(n int) []int16 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return make([]int16, max(0, r.pcm-n))
}

func speakingHarness(t *testing.T, ids ...string) (*menuHarness, *speaking, *speechtest.Fake) {
	h, _ := voiceHarness(t)
	fake := &speechtest.Fake{}
	h.page.speech = speechToolsOf(t, speechtest.Installed(t, t.TempDir(), fake, ids...), &preferences.Speech{Model: "ru-en"})
	c := h.page.composer
	c.speech = h.page.speech
	rec := &speaking{}
	c.voice.record = func(context.Context, string) (voiceRecorder, error) { return rec, nil }
	return h, rec, fake
}

// What is said while a voice message records shows over the field, and a click on
// it puts all of it there: the last words too, said before the click and not
// heard yet. Nothing is sent, and the recording goes.
func TestDictatedTextTaken(t *testing.T) {
	h, rec, fake := speakingHarness(t)
	gate := make(chan struct{})
	fake.Gate = gate
	c, l := h.page.composer, localization.For("en")
	c.micClick.click.Click()
	h.frames(3)
	rec.say(2 * time.Second)
	for range 2 {
		gate <- struct{}{}
	}
	waitFor(t, "the first words", h.frame, func() bool { return c.recording.dictation.shown() != "" })
	h.frames(20)
	if got := c.recording.dictation.shown(); len(strings.Fields(got)) > 3 {
		t.Fatalf("heard %q of a second", got)
	}
	rec.say(time.Second + 10*time.Millisecond)
	button := semanticsOf(&h.router).control(t, semantic.Button, l.T("speech.take"))
	h.press(0, center(button.Desc.Bounds))
	h.finger().tap(center(button.Desc.Bounds))
	h.frames(2)
	if !c.recording.taken || c.draft(1).editor.Text() != "" {
		t.Fatal("the text was not waited for")
	}
	close(gate)
	waitFor(t, "the text", h.frame, func() bool { return c.recording == nil })
	h.frames(2)
	d := c.draft(1)
	if got, want := d.editor.Text(), strings.Join(strings.Fields(speechtest.Text)[:6], " "); got != want {
		t.Errorf("the field has %q, not %q", got, want)
	}
	if !h.router.Source().Focused(&d.editor) {
		t.Error("the field has no focus")
	}
	if start, end := d.editor.Selection(); start != end || end != d.editor.Len() {
		t.Error("the caret is not after the text")
	}
	h.store.mu.Lock()
	defer h.store.mu.Unlock()
	if len(h.store.sent) != 0 || !rec.stopped {
		t.Errorf("sent %+v, the recorder stopped %v", h.store.sent, rec.stopped)
	}
}

// Send sends the voice message as ever, however far its text is behind, and the
// work on the text ends.
func TestDictationDoesNotHoldVoice(t *testing.T) {
	h, rec, fake := speakingHarness(t)
	fake.Gate = make(chan struct{})
	c := h.page.composer
	c.micClick.click.Click()
	h.frames(3)
	rec.say(10 * time.Second)
	h.frames(3)
	d := c.recording.dictation
	c.send.click.Click()
	h.frames(2)
	if m := sentMessages(t, h)[0]; m.Voice == nil || m.Text != "" {
		t.Fatalf("sent %+v", m)
	}
	select {
	case <-d.done:
	case <-time.After(5 * time.Second):
		t.Fatal("the recording is still recognized")
	}
	if c.draft(1).editor.Text() != "" {
		t.Error("the text came into the field")
	}
}

// Without a model there is no text, and no engine; neither is there one where the
// recognizer fails, and the voice message records all the same.
func TestDictationAbsent(t *testing.T) {
	h, rec, fake := speakingHarness(t, "ko")
	c := h.page.composer
	c.micClick.click.Click()
	h.frames(3)
	if c.recording == nil || c.recording.dictation != nil {
		t.Fatal("recognized without a model")
	}
	c.cancelRecording()

	h, rec, fake = speakingHarness(t)
	fake.Err = errors.New("trap")
	c = h.page.composer
	c.micClick.click.Click()
	h.frames(2)
	rec.say(time.Second)
	waitFor(t, "the failure", h.frame, func() bool { return len(c.recording.dictation.done) == 1 })
	h.frames(3)
	if c.recording == nil || c.draft(1).err != nil {
		t.Fatal("the failure of the text ended the recording")
	}
}

// secretOf makes the page a secret chat's.
func secretOf(h *menuHarness) { h.page.secret = &secretPage{} }

// A voice message is recognized on the device where the user chose it, Telegram
// asked nothing; where Telegram told its text already, that stays.
func TestVoiceRecognizedOnDevice(t *testing.T) {
	for _, secret := range []bool{false, true} {
		h, store := speechHarness(t, false)
		store.state = model.Transcription{Trial: true}
		choice := preferences.Speech{Model: "ru-en", Language: "ru"}
		fake := &speechtest.Fake{}
		h.page.speech = speechToolsOf(t, speechtest.Installed(t, t.TempDir(), fake), &choice)
		if secret {
			secretOf(h)
		}
		h.frames(2)
		if h.page.rows[1].transcript != nil {
			t.Fatal("recognition offered by nobody")
		}
		choice.Voice = preferences.SpeechDevice
		h.frames(2)
		r := h.page.rows[1]
		r.transcript.toggle.click.Click()
		waitFor(t, "the text", h.frame, func() bool { s := r.transcript.state; return s.Result != nil && !s.Pending })
		h.frames(2)
		s := r.transcript.state
		if want := strings.Join(strings.Fields(speechtest.Text)[:12], " "); s.Result.Text != want || !s.OnDevice || r.transcript.canRate() || store.calls != 0 {
			t.Fatalf("secret %v: %+v, %d calls of Telegram", secret, s.Result, store.calls)
		}
		if at := s.Result.Stamps[2]; !strings.HasPrefix(s.Result.Text[at.Offset:], "я ") || at.TimeMS != 1000 {
			t.Errorf("the third word is at %+v", at)
		}
		// The row with its text open is measured once, not in every frame.
		waitFor(t, "the rows measured", h.frame, func() bool { return !h.page.measureLeft() })
		kept := len(h.page.speech.results.entries)
		if secret != (kept == 0) {
			t.Errorf("secret %v: %d texts kept for the window", secret, kept)
		}
		choice.Voice = ""
		h.frames(2)
		if h.page.rows[1].transcript != nil {
			t.Error("the device still recognizes")
		}
	}
	h, store := speechHarness(t, false)
	h.page.speech = speechToolsOf(t, speechtest.Installed(t, t.TempDir(), &speechtest.Fake{}), &preferences.Speech{Model: "ru-en", Voice: preferences.SpeechDevice})
	store.state = model.Transcription{Available: true, ID: 42, Result: &model.Transcript{Text: "of Telegram"}}
	h.frames(2)
	if got := h.page.rows[1].transcript.state; got.OnDevice || got.Result.Text != "of Telegram" {
		t.Errorf("Telegram's text gave way to %+v", got)
	}
}

// The texts of a secret chat go with its page, and so does the work on them.
func TestSecretRecognitionEnds(t *testing.T) {
	h, _ := speechHarness(t, false)
	fake := &speechtest.Fake{Gate: make(chan struct{})}
	h.page.speech = speechToolsOf(t, speechtest.Installed(t, t.TempDir(), fake), &preferences.Speech{Model: "ru-en", Language: "ru", Voice: preferences.SpeechDevice})
	secretOf(h)
	h.frames(2)
	m := h.page.messages[0]
	done := make(chan error, 1)
	go func() { _, err := h.page.transcriber(m).TranscribeAudio(t.Context(), m); done <- err }()
	waitFor(t, "the work", h.frame, func() bool { opened, _, _ := fake.Told(); return opened == 1 })
	h.page.secretSpeech.close()
	select {
	case err := <-done:
		if err == nil || h.page.secretSpeech.entries != nil {
			t.Fatalf("something is left (%v)", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the work went on after the chat was left")
	}
}

// The model downloaded first is chosen, which unlocks the choice of what
// recognizes voice messages; without it Telegram does again.
func TestSpeechSettings(t *testing.T) {
	prefs := preferences.Memory()
	h := newSettingsApp(t, prefs, Services{}, false, image.Pt(1100, 900))
	service, _, _ := speechtest.New(t)
	s := h.app.settings.speech
	s.tools.service = service
	h.app.settings.section = settingsIntegrations
	frame := func() { h.frame(nil) }
	frame()
	if models, more := s.shown(); len(models) != 1 || models[0].ID != "ru-en" || more != 2 {
		t.Fatalf("first shown are %+v and %d more", models, more)
	}
	choose := func() {
		s.where.SetValue(preferences.SpeechDevice)
		frame()
	}
	if choose(); s.tools.voice() || s.where.GetValue() != speechTelegram {
		t.Fatal("the device is chosen without a model")
	}
	s.row("ru-en").download.click.Click()
	waitFor(t, "the download", frame, func() bool { _, ready := s.tools.choice(); return ready })
	if got := prefs.Global().Speech; got.Model != "ru-en" || got.Voice != "" {
		t.Fatalf("chosen %+v", got)
	}
	v := prefs.Global().Speech
	v.Voice, v.Language = preferences.SpeechDevice, "en"
	s.save(v)
	if frame(); !s.tools.voice() || s.where.GetValue() != preferences.SpeechDevice || s.languages.GetValue() != "en" {
		t.Fatal("the choice was not taken")
	}
	s.row("ru-en").remove.click.Click()
	frame()
	if _, ready := s.tools.choice(); ready || s.tools.voice() || prefs.Global().Speech.Model != "" || s.where.GetValue() != speechTelegram {
		t.Fatalf("after the model went: %+v", prefs.Global().Speech)
	}
	if s.all.click.Click(); true {
		frame()
	}
	if models, more := s.shown(); len(models) != 3 || more != 0 {
		t.Errorf("all are %d and %d more", len(models), more)
	}
}

func TestSpeechNames(t *testing.T) {
	l := localization.For("ru")
	for code, want := range map[string]string{"ru": "Русский", "uz-Cyrl": "Узбекский (кириллица)", "ar-EG": "Арабский (EG)", "yue": "Кантонский"} {
		if got := speechLanguage(l, code); !strings.EqualFold(got, want) {
			t.Errorf("%s is %q", code, got)
		}
	}
	for _, m := range speech.Builtin().Models {
		for _, code := range m.Spoken() {
			if name := speechBase(l, code); name == speech.Base(code) {
				t.Errorf("no name of %s", code)
			}
		}
	}
	if got := tail("раз два три четыре", 9); got != "…четыре" {
		t.Errorf("the end of a text: %q", got)
	}
}

// TestRenderSpeech draws the recognition of speech on the device: its models and
// the choice of what recognizes voice messages, the text over the composer, and
// that of a voice message:
//
//	SPEECH_PNG_DIR=/tmp/speech go test ./internal/messenger/ui -run RenderSpeech
func TestRenderSpeech(t *testing.T) { rendering(t, speechRender) }

func speechRender(t *testing.T) {
	dir := os.Getenv("SPEECH_PNG_DIR")
	if dir == "" {
		t.Skip("set SPEECH_PNG_DIR to a directory")
	}
	skipFrames(t)
	dir, err := filepath.Abs(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name, lang string
		dark       bool
		width      int
	}{{"light", "ru", false, 900}, {"dark", "en", true, 900}, {"narrow", "ru", false, 360}} {
		h := newColumnHarnessLanguage(t, image.Pt(c.width, 2900), c.lang)
		h.dark = c.dark
		a := h.a
		s := a.settings.speech
		win, err := headless.NewWindow(h.size.X, h.size.Y)
		if err != nil {
			t.Fatal(err)
		}
		a.openSection(h.context(), section{kind: sectionSettings})
		a.settings.section = settingsIntegrations
		shot := func(name string) {
			h.frames(20)
			saveInfoFrame(t, win, &h.ops, h.size, filepath.Join(dir, "settings-"+c.name+"-"+name+".png"))
		}
		s.tools.service = speechtest.Installed(t, t.TempDir(), &speechtest.Fake{}, "")
		shot("none")
		r := s.row("ru-en")
		r.stop, r.done, r.total = func() {}, 21<<20, 39<<20
		s.row("ko").err = errors.New("no space left on the device")
		shot("downloading")
		r.stop, s.row("ko").err = nil, nil
		s.tools.service = speechtest.Installed(t, t.TempDir(), &speechtest.Fake{}, "ru-en", "uz")
		s.save(preferences.Speech{Model: "ru-en", Voice: preferences.SpeechDevice})
		s.changed()
		shot("chosen")
		s.showAll = true
		s.save(preferences.Speech{Model: "uz", Language: "uz-Cyrl"})
		s.changed()
		shot("all")
		win.Release()
	}
	for _, c := range []struct {
		name          string
		dark, classic bool
		width         int
	}{{"light", false, false, 560}, {"dark", true, false, 560}, {"classic", false, true, 560}, {"narrow", false, false, 340}} {
		h, rec, fake := speakingHarness(t)
		h.dark, h.width = c.dark, c.width
		h.page.classic = func() bool { return c.classic }
		win, err := headless.NewWindow(c.width, 700)
		if err != nil {
			t.Fatal(err)
		}
		shot := func(name string) {
			h.frames(20)
			saveInfoFrame(t, win, h.ops, image.Pt(c.width, 700), filepath.Join(dir, "composer-"+c.name+"-"+name+".png"))
		}
		comp := h.page.composer
		comp.micClick.click.Click()
		h.frames(3)
		heard := func(words int) {
			waitFor(t, "the words", h.frame, func() bool { return len(strings.Fields(comp.recording.dictation.shown())) >= words })
		}
		rec.say(3 * time.Second)
		heard(5)
		shot("short")
		rec.say(40 * time.Second)
		heard(80)
		shot("long")
		button := center(semanticsOf(&h.router).control(t, semantic.Button, localization.For("en").T("speech.take")).Desc.Bounds)
		h.hover(button)
		shot("hover")
		fake.Set(func(f *speechtest.Fake) { f.Gate = make(chan struct{}) })
		h.finger().tap(button)
		shot("taken")
		comp.cancelRecording()
		win.Release()
	}
	for _, round := range []bool{false, true} {
		h, _ := speechHarness(t, round)
		fake := &speechtest.Fake{}
		h.page.speech = speechToolsOf(t, speechtest.Installed(t, t.TempDir(), fake), &preferences.Speech{Model: "ru-en", Language: "ru", Voice: preferences.SpeechDevice})
		gate := make(chan struct{})
		fake.Gate = gate
		h.frames(2)
		win, err := headless.NewWindow(h.width, 700)
		if err != nil {
			t.Fatal(err)
		}
		name := "voice"
		if round {
			name = "round"
		}
		shot := func(what string) {
			h.frames(30)
			saveInfoFrame(t, win, h.ops, image.Pt(h.width, 700), filepath.Join(dir, name+"-"+what+".png"))
		}
		r := h.page.rows[1]
		r.transcript.toggle.click.Click()
		h.frames(2)
		for range 3 {
			gate <- struct{}{}
		}
		waitFor(t, "the beginning", h.frame, func() bool { return r.transcript.state.Result != nil })
		shot("pending")
		close(gate)
		waitFor(t, "the text", h.frame, func() bool { return !r.transcript.state.Pending })
		shot("done")
		win.Release()
	}
}
