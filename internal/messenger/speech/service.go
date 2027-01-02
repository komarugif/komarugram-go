// SPDX-License-Identifier: Unlicense OR MIT

package speech

import (
	"context"
	"errors"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"komarugram/internal/messenger/modelstore"
	"komarugram/internal/messenger/wasmmodule"
	"komarugram/pkg/asr"
	"komarugram/pkg/audio"
)

// ErrNoModel is returned where no model is chosen, or the one chosen is not
// on the disk.
var ErrNoModel = errors.New("speech: no model")

// idle is how long the recognizer keeps its model after it was used last.
const idle = 2 * time.Minute

// Choice is what the user chose: a model, and a code of its to recognize, empty
// to tell the language by ear.
type Choice struct {
	Model, Language string
}

// Recognizer is an engine with a model loaded: an *asr.Engine, or a test's.
type Recognizer interface {
	Detect(ctx context.Context, pcm []float32, languages []string) (string, float32, error)
	Record(ctx context.Context, language string) (Recording, error)
	Listen(ctx context.Context, language string) (Session, error)
	Close()
}

// Recording is an asr.Recording.
type Recording interface {
	Push(ctx context.Context, pcm []float32) ([]asr.Word, error)
	Finish(ctx context.Context) ([]asr.Word, error)
	Close()
}

// Session is an asr.Session.
type Session interface {
	Push(ctx context.Context, pcm []float32) error
	Finish(ctx context.Context) error
	Words() []asr.Word
	Close()
}

type engine struct{ *asr.Engine }

func (e engine) Record(ctx context.Context, language string) (Recording, error) {
	return e.NewRecording(ctx, language)
}

func (e engine) Listen(ctx context.Context, language string) (Session, error) {
	return e.NewSession(ctx, language)
}

// openEngine loads files with the module, which is downloaded the first time.
func openEngine(ctx context.Context, files asr.Files) (Recognizer, error) {
	module, err := wasmmodule.TinyASR.Load(ctx)
	if err != nil {
		return nil, err
	}
	e, err := asr.Open(ctx, module, files)
	if err != nil {
		return nil, err
	}
	return engine{e}, nil
}

// Service is the models of a directory and the recognizer of the one in use.
type Service struct {
	store   *modelstore.Store
	catalog Catalog
	open    func(context.Context, asr.Files) (Recognizer, error)

	mu sync.Mutex
	// heard is the language recognized last of each model, to begin with.
	heard map[string]string

	// loading is held while an engine is opened or let go.
	loading sync.Mutex
	current *loaded
}

// loaded is an engine in use, or kept a while for the next one.
type loaded struct {
	Recognizer
	model string
	// users counts those at work, failed is set once it did: it is not
	// given to others. timer closes it idle.
	users  int
	failed bool
	timer  *time.Timer
}

var services struct {
	sync.Mutex
	open map[string]*Service
}

// Open returns the models kept in dir: the same Service to all who ask.
func Open(dir string) *Service {
	dir = filepath.Clean(dir)
	services.Lock()
	defer services.Unlock()
	if s := services.open[dir]; s != nil {
		return s
	}
	s := New(dir, Builtin(), openEngine)
	if services.open == nil {
		services.open = map[string]*Service{}
	}
	services.open[dir] = s
	return s
}

// New is a Service of its own, with a catalog and a recognizer given.
func New(dir string, catalog Catalog, open func(context.Context, asr.Files) (Recognizer, error)) *Service {
	return &Service{store: modelstore.New(dir, catalog.helpers(), catalog.packages()), catalog: catalog, open: open, heard: map[string]string{}}
}

// Supported reports whether speech can be recognized here.
func Supported() bool { return asr.Supported() }

// Catalog are the models there are.
func (s *Service) Catalog() Catalog { return s.catalog }

// States are what there is of each model on the disk, and how much is to be downloaded
// for it: itself, and what all models need unless it is there.
func (s *Service) States() (states map[string]State, sizes map[string]int64) {
	states, sizes = map[string]State{}, map[string]int64{}
	look := s.store.Look()
	for _, m := range s.catalog.Models {
		states[m.ID], sizes[m.ID] = look.State(m.ID), look.DownloadSize(m.ID)
	}
	return states, sizes
}

// State tells of model m.
func (s *Service) State(m Model) State { return s.store.Look().State(m.ID) }

// DownloadSize is how much is to be downloaded for m.
func (s *Service) DownloadSize(m Model) int64 { return s.store.Look().DownloadSize(m.ID) }

// Install downloads m and what it needs (modelstore.Store.Install).
func (s *Service) Install(ctx context.Context, m Model, progress func(done, total int64)) error {
	return s.store.Install(ctx, m.ID, progress)
}

// Remove deletes m, and what all models need with the last of them.
func (s *Service) Remove(m Model) error { return s.store.Remove(m.ID) }

// Ready reports whether the model chosen can be used.
func (s *Service) Ready(c Choice) bool {
	m, ok := s.catalog.Model(c.Model)
	return ok && s.State(m).Installed
}

// take gives the engine of model m, loading it unless it is there; done lets it
// go. The one of another model is closed once nobody uses it.
func (s *Service) take(ctx context.Context, m Model) (*loaded, func(err error), error) {
	s.loading.Lock()
	defer s.loading.Unlock()
	if s.current != nil && (s.current.failed || s.current.model != m.ID) {
		s.dropCurrent()
	}
	if s.current == nil {
		files, err := s.paths(m)
		if err != nil {
			return nil, nil, err
		}
		var e Recognizer
		err = s.store.Read(func() (err error) {
			e, err = s.open(ctx, files)
			return err
		})
		if err != nil {
			return nil, nil, err
		}
		s.current = &loaded{Recognizer: e, model: m.ID}
	}
	l := s.current
	l.users++
	if l.timer != nil {
		l.timer.Stop()
		l.timer = nil
	}
	return l, func(err error) { s.release(l, err) }, nil
}

func (s *Service) release(l *loaded, err error) {
	s.loading.Lock()
	defer s.loading.Unlock()
	l.users--
	if err != nil && !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
		// What failed in it may have left it broken.
		l.failed = true
	}
	switch {
	case l.users > 0:
	case s.current != l:
		l.Close()
	case l.failed:
		s.dropCurrent()
	default:
		l.timer = time.AfterFunc(idle, func() {
			s.loading.Lock()
			defer s.loading.Unlock()
			if s.current == l && l.users == 0 {
				s.dropCurrent()
			}
		})
	}
}

// dropCurrent forgets the engine; the last of its users closes it. The caller
// holds s.loading.
func (s *Service) dropCurrent() {
	l := s.current
	s.current = nil
	if l.timer != nil {
		l.timer.Stop()
	}
	if l.users == 0 {
		l.Close()
	}
}

func (s *Service) paths(m Model) (asr.Files, error) {
	look := s.store.Look()
	model, _ := look.Path(m.File)
	vad, _ := look.Path(s.catalog.VAD)
	if model == "" || vad == "" {
		return asr.Files{}, ErrNoModel
	}
	files := asr.Files{Model: model, VAD: vad}
	files.Paragraphs, _ = look.Path(s.catalog.Paragraphs)
	if len(m.Spoken()) > 1 {
		files.Languages, _ = look.Path(s.catalog.Languages)
	}
	return files, nil
}

// fallback is the language to take while it is not known: the one heard last, or
// else likely, the interface's say, or else the model's first.
func (s *Service) fallback(m Model, likely string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if code := s.heard[m.ID]; code != "" {
		return code
	}
	for _, code := range m.Spoken() {
		if strings.EqualFold(Base(code), Base(strings.ReplaceAll(likely, "_", "-"))) {
			return code
		}
	}
	return m.Languages[0]
}

func (s *Service) remember(m Model, code string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.heard[m.ID] = code
}

// chosen is the language c names, if m has it.
func chosen(m Model, c Choice) string {
	if slices.Contains(m.Languages, c.Language) {
		return c.Language
	}
	return ""
}

const (
	// heardEnough is how much of a recording its language is told by.
	heardEnough = 30 * asr.Rate
	// guess is how sure a language heard must be for a whole recording.
	guess = 0.4
	// piece is how much of a recording is read at a time.
	piece = asr.InputRate
)

// Transcribe recognizes the speech of sound, a recording, with the model chosen.
// likely is a language to take when none is heard. told, if not nil, is given the
// words so far as they come.
func (s *Service) Transcribe(ctx context.Context, c Choice, likely string, sound audio.Source, told func([]asr.Word)) (words []asr.Word, err error) {
	m, ok := s.catalog.Model(c.Model)
	if !ok {
		return nil, ErrNoModel
	}
	e, done, err := s.take(ctx, m)
	if err != nil {
		return nil, err
	}
	// Only the engine's own failures are against it.
	var broken error
	defer func() { done(broken) }()

	var down asr.Mono16
	frames, pcm := make([]audio.Frame, piece), make([]int16, piece)
	read := func() ([]float32, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		n, err := sound.Read(frames)
		for i, f := range frames[:n] {
			pcm[i] = f.Mono()
		}
		return down.Write(pcm[:n]), err
	}
	language := chosen(m, c)
	var ahead []float32
	var ended bool
	if spoken := m.Spoken(); language == "" && len(spoken) == 1 {
		language = spoken[0]
	} else if language == "" {
		for len(ahead) < heardEnough && !ended {
			b, err := read()
			ahead = append(ahead, b...)
			if ended = errors.Is(err, io.EOF); err != nil && !ended {
				return nil, err
			}
		}
		code, p, err := e.Detect(ctx, ahead, spoken)
		if err != nil {
			broken = err
			return nil, err
		}
		if language = s.fallback(m, likely); code != "" && p >= guess {
			language = code
		}
	}
	r, err := e.Record(ctx, language)
	if err != nil {
		broken = err
		return nil, err
	}
	defer r.Close()
	add := func(more []asr.Word, err error) error {
		if words = append(words, more...); len(more) > 0 && told != nil {
			told(words)
		}
		broken = err
		return err
	}
	for i := 0; i < len(ahead); i += asr.Rate {
		if err := add(r.Push(ctx, ahead[i:min(i+asr.Rate, len(ahead))])); err != nil {
			return words, err
		}
	}
	for !ended {
		b, err := read()
		if ended = errors.Is(err, io.EOF); err != nil && !ended {
			return words, err
		}
		if err := add(r.Push(ctx, b)); err != nil {
			return words, err
		}
	}
	return words, add(r.Finish(ctx))
}

// checks are how much was said, in samples, when the language is told again, and
// how sure it must be to change it.
var checks = []struct {
	at   int
	sure float32
}{{asr.Rate * 3 / 2, .85}, {3 * asr.Rate, .75}, {6 * asr.Rate, .6}, {12 * asr.Rate, .6}}

// Dictation is speech recognized as it is said, in a goroutine of its caller.
type Dictation struct {
	s       *Service
	m       Model
	e       *loaded
	done    func(error)
	session Session
	// language is the one listened to; fixed, that it is the user's choice.
	language string
	down     asr.Mono16
	// said is the sound while the language may still change, and next the
	// check to come; past the last of them it is not kept.
	said []float32
	next int
	sure bool
	err  error
}

// Dictate begins a dictation with the model chosen.
func (s *Service) Dictate(ctx context.Context, c Choice, likely string) (*Dictation, error) {
	m, ok := s.catalog.Model(c.Model)
	if !ok {
		return nil, ErrNoModel
	}
	e, done, err := s.take(ctx, m)
	if err != nil {
		return nil, err
	}
	d := &Dictation{s: s, m: m, e: e, done: done, language: chosen(m, c)}
	if d.language != "" || len(m.Spoken()) == 1 {
		d.next = len(checks)
	}
	if d.language == "" {
		d.language = s.fallback(m, likely)
	}
	if d.session, err = e.Listen(ctx, d.language); err != nil {
		done(err)
		return nil, err
	}
	return d, nil
}

// Push gives the dictation pcm, sound of asr.InputRate. It takes about as long as
// the sound does on a slow machine.
func (d *Dictation) Push(ctx context.Context, pcm []int16) error {
	sound := d.down.Write(pcm)
	if d.next < len(checks) {
		d.said = append(d.said, sound...)
		if len(d.said) >= checks[d.next].at {
			sure := checks[d.next].sure
			for d.next < len(checks) && len(d.said) >= checks[d.next].at {
				sure = checks[d.next].sure
				d.next++
			}
			code, p, err := d.e.Detect(ctx, d.said, d.m.Spoken())
			if err != nil {
				return d.fail(err)
			}
			if code != "" && p >= sure {
				d.sure = true
				if code != d.language {
					// All of it is listened to again.
					sound = d.said
					d.session.Close()
					if d.session, err = d.e.Listen(ctx, code); err != nil {
						d.session = nil
						return d.fail(err)
					}
					d.language = code
				}
			}
			if d.next == len(checks) {
				defer func() { d.said = nil }()
			}
		}
	}
	return d.fail(d.session.Push(ctx, sound))
}

func (d *Dictation) fail(err error) error {
	if err != nil && d.err == nil {
		d.err = err
	}
	return err
}

// Finish ends the speech: Text is final then.
func (d *Dictation) Finish(ctx context.Context) error {
	err := d.fail(d.session.Finish(ctx))
	if err == nil && d.sure {
		d.s.remember(d.m, d.language)
	}
	return err
}

// Text is what was heard so far.
func (d *Dictation) Text() string { return strings.TrimSpace(asr.Text(d.session.Words(), nil)) }

// Close lets the recognizer go.
func (d *Dictation) Close() {
	if d.session != nil {
		d.session.Close()
	}
	d.done(d.err)
}
