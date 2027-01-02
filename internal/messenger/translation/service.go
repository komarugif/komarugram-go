// SPDX-License-Identifier: Unlicense OR MIT

package translation

import (
	"context"
	"encoding/json"
	"errors"
	"hash/maphash"
	"maps"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/modelstore"
	"komarugram/internal/messenger/wasmmodule"
	"komarugram/pkg/mt"
)

// idle is how long the translator keeps its models after it was used last.
const idle = 2 * time.Minute

// maxPairs is how many pairs of languages are kept loaded, 25 MB each: a chat may
// be of two.
const maxPairs = 2

// cacheSize bounds the translations kept: a chat opened again has them there.
const cacheSize = 1024

// ErrNoLanguage is returned for a language that is not on the disk.
var ErrNoLanguage = errors.New("translation: a language is not downloaded")

// Engine translates with the part of the model all languages share loaded: an
// *mt.Engine, or a test's.
type Engine interface {
	Pair(ctx context.Context, files mt.Files) (Pair, error)
	Close()
}

// Pair is an mt.Pair.
type Pair interface {
	Translate(ctx context.Context, text string, told func(string)) (string, error)
	Close()
}

type engine struct{ *mt.Engine }

func (e engine) Pair(ctx context.Context, files mt.Files) (Pair, error) {
	p, err := e.Engine.Pair(ctx, files)
	if err != nil {
		return nil, err
	}
	return p, nil
}

// openEngine loads core with the module, which is downloaded the first time.
func openEngine(ctx context.Context, core string) (Engine, error) {
	module, err := wasmmodule.TinyTranslate.Load(ctx)
	if err != nil {
		return nil, err
	}
	e, err := mt.Open(ctx, module, core)
	if err != nil {
		return nil, err
	}
	return engine{e}, nil
}

// Download is a language on its way.
type Download struct {
	// Active is set until it is there, or failed with Err.
	Active      bool
	Done, Total int64
	Err         error

	stop context.CancelFunc
}

// Service is the languages of a directory and the translator of those in use.
type Service struct {
	store   *modelstore.Store
	catalog Catalog
	open    func(ctx context.Context, core string) (Engine, error)

	mu sync.Mutex
	// look is the directory as it was at lookedAt, and states what it has of
	// each language.
	look      modelstore.Look
	states    map[string]modelstore.State
	lookedAt  time.Time
	downloads map[string]Download
	watchers  map[int]func()
	watched   int
	seed      maphash.Seed
	cache     map[uint64]model.TranslatedText

	// turn is taken for a piece of a text: others have the translator between
	// them. What is below goes with it.
	turn   chan struct{}
	engine Engine
	pairs  []*loadedPair
	timer  *time.Timer
	used   time.Time
}

type loadedPair struct {
	Pair
	from, into string
}

var services struct {
	sync.Mutex
	open map[string]*Service
}

// Open returns the languages kept in dir: the same Service to all who ask.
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

// New is a Service of its own, with a catalog and a translator given.
func New(dir string, catalog Catalog, open func(ctx context.Context, core string) (Engine, error)) *Service {
	return &Service{
		store: modelstore.New(dir, []modelstore.File{catalog.Core}, catalog.packages()), catalog: catalog, open: open,
		downloads: map[string]Download{}, watchers: map[int]func(){}, seed: maphash.MakeSeed(), cache: map[uint64]model.TranslatedText{},
		turn: make(chan struct{}, 1),
	}
}

// Supported reports whether text can be translated here.
func Supported() bool { return mt.Supported() }

// Catalog are the languages there are.
func (s *Service) Catalog() Catalog { return s.catalog }

// looked is the directory, read at most once a second: every frame asks.
func (s *Service) looked() (modelstore.Look, map[string]modelstore.State) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if now := time.Now(); s.lookedAt.IsZero() || now.Sub(s.lookedAt) > time.Second {
		s.look, s.states, s.lookedAt = s.store.Look(), map[string]modelstore.State{}, now
		for _, l := range s.catalog.Languages {
			s.states[l.Code] = s.look.State(l.Code)
		}
	}
	return s.look, s.states
}

// State tells of a language.
func (s *Service) State(code string) modelstore.State {
	_, states := s.looked()
	return states[code]
}

// Installed are the codes of the languages there, in the catalog's order.
func (s *Service) Installed() []string {
	_, states := s.looked()
	var out []string
	for _, l := range s.catalog.Languages {
		if states[l.Code].Installed {
			out = append(out, l.Code)
		}
	}
	return out
}

// DownloadSize is how much is to be downloaded for the languages, with what all of
// them need unless it is there.
func (s *Service) DownloadSize(codes ...string) int64 {
	look, _ := s.looked()
	_, core := look.Path(s.catalog.Core)
	var size int64
	for i, code := range codes {
		size += look.DownloadSize(code)
		if i > 0 && !core {
			size -= s.catalog.Core.Size
		}
	}
	return size
}

// Missing are those of the languages that are to be downloaded; ok tells that the
// catalog has them all.
func (s *Service) Missing(codes ...string) (missing []string, ok bool) {
	_, states := s.looked()
	for _, code := range codes {
		state, known := states[code]
		if !known {
			return nil, false
		}
		if !state.Installed && !slices.Contains(missing, code) {
			missing = append(missing, code)
		}
	}
	return missing, true
}

// Watch has changed called, from any goroutine, as languages come, go and are on
// their way, until stop.
func (s *Service) Watch(changed func()) (stop func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.watched++
	id := s.watched
	s.watchers[id] = changed
	return func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		delete(s.watchers, id)
	}
}

func (s *Service) changed() {
	s.mu.Lock()
	watchers := slices.Collect(maps.Values(s.watchers))
	s.mu.Unlock()
	for _, w := range watchers {
		w()
	}
}

// Downloads are the languages on their way, and those that failed to come.
func (s *Service) Downloads() map[string]Download {
	s.mu.Lock()
	defer s.mu.Unlock()
	return maps.Clone(s.downloads)
}

// Download begins to download a language, unless it is on its way.
func (s *Service) Download(code string) {
	size := s.DownloadSize(code)
	ctx, stop := context.WithCancel(context.Background())
	s.mu.Lock()
	if s.downloads[code].Active {
		s.mu.Unlock()
		stop()
		return
	}
	s.downloads[code] = Download{Active: true, Total: size, stop: stop}
	s.mu.Unlock()
	s.changed()
	go func() {
		defer stop()
		end := func(err error) {
			s.mu.Lock()
			if err == nil || errors.Is(err, context.Canceled) {
				delete(s.downloads, code)
			} else {
				s.downloads[code] = Download{Err: err}
			}
			s.lookedAt = time.Time{}
			s.mu.Unlock()
			s.changed()
		}
		defer crash.Recover("download a language", func(p *crash.Panic) { end(p) })
		var told time.Time
		end(s.store.Install(ctx, code, func(done, total int64) {
			if now := time.Now(); now.Sub(told) > 100*time.Millisecond {
				told = now
				s.mu.Lock()
				s.downloads[code] = Download{Active: true, Done: done, Total: total, stop: stop}
				s.mu.Unlock()
				s.changed()
			}
		}))
	}()
}

// Cancel ends the download of a language, and forgets that it failed.
func (s *Service) Cancel(code string) {
	s.mu.Lock()
	d := s.downloads[code]
	if !d.Active {
		delete(s.downloads, code)
	}
	s.mu.Unlock()
	if d.stop != nil {
		d.stop()
	}
}

// Remove deletes a language, and what all need with the last of them.
func (s *Service) Remove(code string) error {
	err := s.store.Remove(code)
	s.mu.Lock()
	s.lookedAt = time.Time{}
	s.mu.Unlock()
	s.changed()
	return err
}

// Text is what is to be translated.
type Text struct {
	// From and Into are codes of the catalog.
	From, Into string
	Text       string
	Entities   []model.Entity
	// Private keeps the translation out of the cache: a secret chat's.
	Private bool
}

func (s *Service) key(t Text) uint64 {
	t.Private = false
	b, _ := json.Marshal(t)
	return maphash.Bytes(s.seed, b)
}

// Coming is a translation on its way: what there is of it, and from Left on, in UTF-16
// units, the rest of the text as it was, so that it takes about as much room as it will.
type Coming struct {
	model.TranslatedText
	Left int
}

// Translate translates a text, its formatting with it. told, if not nil, is given
// the translation so far as it comes.
func (s *Service) Translate(ctx context.Context, t Text, told func(Coming)) (model.TranslatedText, error) {
	if missing, ok := s.Missing(t.From, t.Into); !ok || len(missing) > 0 {
		return model.TranslatedText{}, ErrNoLanguage
	}
	key := s.key(t)
	s.mu.Lock()
	known, ok := s.cache[key]
	s.mu.Unlock()
	if ok {
		return known, nil
	}
	src := newSource(t.Text, t.Entities)
	done, at := result{}, 0
	// read and written are how much was translated, and into how much: what is
	// left of a piece is told by it.
	read, written := 0, 0
	for _, p := range src.pieces {
		// White space between the pieces has no formatting of its own.
		done.text = append(done.text, src.text[at:p.from]...)
		at = p.to
		if p.copied {
			done.copyOf(src, p.from, p.to)
			continue
		}
		m := src.markup(p)
		partly := func(text string) {
			r := result{text: slices.Clone(done.text), spans: slices.Clone(done.spans)}
			r.unmark(m, text, false)
			share := 1.
			if written > 0 {
				share = float64(read) / float64(written)
			}
			next := src.reached(p, len(r.text)-len(done.text), share)
			if next < p.to && len(r.text) > len(done.text) && !space(r.text[len(r.text)-1]) {
				r.text = append(r.text, ' ')
			}
			left := len(r.text)
			r.copyOf(src, next, len(src.text))
			told(Coming{r.translated(src), left})
		}
		if told == nil {
			partly = nil
		}
		text, err := s.piece(ctx, t.From, t.Into, m.text, partly)
		if err != nil {
			return model.TranslatedText{}, err
		}
		if text == "" {
			done.copyOf(src, p.from, p.to)
			continue
		}
		before := len(done.text)
		done.unmark(m, text, true)
		read, written = read+p.to-p.from, written+len(done.text)-before
	}
	done.text = append(done.text, src.text[at:]...)
	out := done.translated(src)
	if !t.Private {
		s.mu.Lock()
		if len(s.cache) >= cacheSize {
			clear(s.cache)
		}
		s.cache[key] = out
		s.mu.Unlock()
	}
	return out, nil
}

// piece translates a piece of a text, when its turn comes.
func (s *Service) piece(ctx context.Context, from, into, text string, told func(string)) (string, error) {
	select {
	case s.turn <- struct{}{}:
	case <-ctx.Done():
		return "", ctx.Err()
	}
	defer func() { <-s.turn }()
	p, err := s.pair(ctx, from, into)
	if err == nil {
		text, err = p.Translate(ctx, text, told)
	}
	if err != nil {
		if ctx.Err() == nil {
			// What failed in it may have left it broken.
			s.drop()
		}
		return "", err
	}
	s.used = time.Now()
	if s.timer == nil {
		s.timer = time.AfterFunc(idle, s.rest)
	}
	return text, nil
}

// pair gives the languages loaded, the one used last first. The caller has the turn.
func (s *Service) pair(ctx context.Context, from, into string) (Pair, error) {
	for i, p := range s.pairs {
		if p.from == from && p.into == into {
			s.pairs = slices.Insert(slices.Delete(s.pairs, i, i+1), 0, p)
			return p, nil
		}
	}
	a, okFrom := s.catalog.Language(from)
	b, okInto := s.catalog.Language(into)
	if !okFrom || !okInto {
		return nil, ErrNoLanguage
	}
	var loaded Pair
	err := s.store.Read(func() (err error) {
		look := s.store.Look()
		path := func(f modelstore.File) string {
			at, _ := look.Path(f)
			if at == "" {
				err = ErrNoLanguage
			}
			return at
		}
		core := path(s.catalog.Core)
		files := mt.Files{FromWords: path(a.Words), FromIn: path(a.In), IntoWords: path(b.Words), IntoOut: path(b.Out)}
		if err != nil {
			return err
		}
		if s.engine == nil {
			if s.engine, err = s.open(ctx, core); err != nil {
				s.engine = nil
				return err
			}
		}
		for len(s.pairs) >= maxPairs {
			last := len(s.pairs) - 1
			s.pairs[last].Close()
			s.pairs = s.pairs[:last]
		}
		loaded, err = s.engine.Pair(ctx, files)
		return err
	})
	if err != nil {
		return nil, err
	}
	s.pairs = slices.Insert(s.pairs, 0, &loadedPair{loaded, from, into})
	return loaded, nil
}

// drop lets the translator go. The caller has the turn.
func (s *Service) drop() {
	s.pairs = nil
	if s.engine != nil {
		s.engine.Close()
		s.engine = nil
	}
}

// rest drops the translator once nobody asked for it for long.
func (s *Service) rest() {
	s.turn <- struct{}{}
	defer func() { <-s.turn }()
	if left := idle - time.Since(s.used); left > 0 {
		s.timer.Reset(left)
		return
	}
	s.timer = nil
	s.drop()
}
