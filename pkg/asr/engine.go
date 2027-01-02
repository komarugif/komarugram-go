// SPDX-License-Identifier: Unlicense OR MIT

//go:build !js

package asr

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/tetratelabs/wazero/api"

	"komarugram/pkg/sandbox"
)

// limits suit a model of 40 MB: with a session going on it takes some 130 MB.
// A step of a recording is a few seconds of speech in their full context, two
// seconds of work on a slow desktop.
var limits = sandbox.Limits{Memory: 384 << 20, Slow: time.Minute}

// version is the version of the module this package was written for: another
// has other calls.
const version = 10

// errSize is how much the module may write of why it failed.
const errSize = 512

// maxText bounds what the module answers a call with.
const maxText = 8 << 20

// turns is how often the module's loops come back to Go (sandbox.Yielding): a step
// takes seconds, and without it the whole program stood still for as long whenever
// Go collected garbage. So often, it is stopped within some 20 ms, and the
// recognizer is no slower.
const turns = 128

// Supported reports whether speech can be recognized here: only where the
// sandbox compiles its modules to machine code.
func Supported() bool { return sandbox.Compiles() }

// Engine is the module's instance with a model loaded. Its calls wait for one
// another, a step at a time: a session goes on while a recording is read.
type Engine struct {
	mu      sync.Mutex
	runtime *sandbox.Runtime
	// module is nil once the engine is closed or its module failed.
	module sandbox.Module
	// models and detector are the module's handles; detector is 0 without
	// a model that tells languages. errs is where it writes errors.
	models, detector, errs uint64
	languages              []string
}

// Open compiles module, a tinyasr.wasm, and loads files.
func Open(ctx context.Context, module []byte, files Files) (*Engine, error) {
	if !Supported() {
		return nil, ErrUnsupported
	}
	l := limits
	l.Budget = sandbox.NewBudget(l.Memory)
	rt, err := sandbox.NewRuntime(ctx, l)
	if err != nil {
		return nil, err
	}
	e := &Engine{runtime: rt}
	if err := e.load(ctx, module, files); err != nil {
		_ = rt.Close(context.Background())
		return nil, err
	}
	return e, nil
}

func (e *Engine) load(ctx context.Context, binary []byte, files Files) error {
	started := time.Now()
	// The module asks for the time, and for nothing else.
	now := api.GoFunc(func(_ context.Context, out []uint64) { out[0] = api.EncodeF64(time.Since(started).Seconds()) })
	_, err := e.runtime.Wazero().NewHostModuleBuilder("env").NewFunctionBuilder().
		WithGoFunction(now, nil, []api.ValueType{api.ValueTypeF64}).Export("now").Instantiate(ctx)
	if err != nil {
		return err
	}
	if binary, err = sandbox.Yielding(binary, "env", "now", turns); err != nil {
		return err
	}
	compiled, err := e.runtime.CompileModule(ctx, binary)
	if err != nil {
		return fmt.Errorf("compile asr: %w", err)
	}
	if e.module, err = e.runtime.Open(ctx, compiled); err != nil {
		return fmt.Errorf("instantiate asr: %w", err)
	}
	if v, err := e.call(ctx, "tinyasr_version"); err != nil {
		return err
	} else if v != version {
		return fmt.Errorf("asr: the module is of version %d, not %d", v, version)
	}
	if e.errs, err = e.alloc(ctx, errSize); err != nil {
		return err
	}
	// What is not freed here goes with the instance: a failure closes it.
	model, modelSize, err := e.file(ctx, files.Model)
	if err != nil {
		return err
	}
	vad, vadSize, err := e.file(ctx, files.VAD)
	if err != nil {
		return err
	}
	if e.models, err = e.call(ctx, "tinyasr_load", model, modelSize, vad, vadSize, e.errs, errSize); err != nil {
		return err
	}
	if e.models == 0 {
		return e.reason("the model does not load")
	}
	if err := e.free(ctx, model, modelSize); err != nil {
		return err
	}
	if files.Paragraphs != "" {
		at, size, err := e.file(ctx, files.Paragraphs)
		if err != nil {
			return err
		}
		if ok, err := e.call(ctx, "tinyasr_set_para", e.models, at, size, e.errs, errSize); err != nil {
			return err
		} else if ok == 0 {
			return e.reason("the model of paragraphs does not load")
		}
		if err := e.free(ctx, at, size); err != nil {
			return err
		}
	}
	if files.Languages != "" {
		at, size, err := e.file(ctx, files.Languages)
		if err != nil {
			return err
		}
		if e.detector, err = e.call(ctx, "tinylid_load", at, size); err != nil {
			return err
		}
		if e.detector == 0 {
			return errors.New("asr: the model of languages does not load")
		}
		if _, err := e.call(ctx, "tinylid_set_vad", e.detector, vad, vadSize); err != nil {
			return err
		}
		if err := e.free(ctx, at, size); err != nil {
			return err
		}
	}
	if err := e.free(ctx, vad, vadSize); err != nil {
		return err
	}
	n, err := e.call(ctx, "tinyasr_lang_count", e.models)
	if err != nil {
		return err
	}
	for i := range min(n, 64) {
		at, err := e.call(ctx, "tinyasr_lang", e.models, i)
		if err != nil {
			return err
		}
		code, err := e.text(at)
		if err != nil {
			return err
		}
		e.languages = append(e.languages, code)
	}
	if len(e.languages) == 0 {
		return errors.New("asr: a model of no language")
	}
	return nil
}

// call runs a function of the module. One that fails or crawls leaves the
// engine closed. The caller holds e.mu, or has e to itself.
func (e *Engine) call(ctx context.Context, name string, args ...uint64) (uint64, error) {
	if e.module == nil {
		return 0, ErrClosed
	}
	fail := func(err error) (uint64, error) {
		_ = e.module.Close(context.Background())
		e.module = nil
		return 0, fmt.Errorf("asr: %s: %w", name, err)
	}
	fn := e.module.ExportedFunction(name)
	if fn == nil {
		return fail(errors.New("missing export"))
	}
	started := time.Now()
	res, err := fn.Call(ctx, args...)
	if err != nil {
		return fail(err)
	}
	if err := e.runtime.Check(ctx, e.module, started); err != nil {
		return fail(err)
	}
	if len(res) == 0 {
		return 0, nil
	}
	return res[0], nil
}

func (e *Engine) alloc(ctx context.Context, size uint64) (uint64, error) {
	at, err := e.call(ctx, "tinyasr_alloc", size)
	if err == nil && at == 0 {
		err = errors.New("asr: sandbox out of memory")
	}
	return at, err
}

func (e *Engine) free(ctx context.Context, at, size uint64) error {
	_, err := e.call(ctx, "tinyasr_dealloc", at, size)
	return err
}

// file reads the file at path right into the module's memory.
func (e *Engine) file(ctx context.Context, path string) (at, size uint64, err error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, 0, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return 0, 0, err
	}
	size = uint64(info.Size())
	if size == 0 || size > limits.Memory/2 {
		return 0, 0, fmt.Errorf("asr: a model of %d bytes", size)
	}
	if at, err = e.alloc(ctx, size); err != nil {
		return 0, 0, err
	}
	view, ok := e.module.Memory().Read(uint32(at), uint32(size))
	if !ok {
		return 0, 0, errors.New("asr: sandbox out of memory")
	}
	_, err = io.ReadFull(f, view)
	return at, size, err
}

// put copies b into the module's memory.
func (e *Engine) put(ctx context.Context, b []byte) (uint64, error) {
	at, err := e.alloc(ctx, uint64(len(b)))
	if err != nil {
		return 0, err
	}
	if !e.module.Memory().Write(uint32(at), b) {
		return 0, errors.New("asr: sandbox out of memory")
	}
	return at, nil
}

func (e *Engine) putSound(ctx context.Context, pcm []float32) (at, size uint64, err error) {
	b := make([]byte, 4*len(pcm))
	for i, v := range pcm {
		binary.LittleEndian.PutUint32(b[4*i:], math.Float32bits(v))
	}
	at, err = e.put(ctx, b)
	return at, uint64(len(b)), err
}

// text reads the string at, which ends with a zero.
func (e *Engine) text(at uint64) (string, error) {
	memory := e.module.Memory()
	size := uint64(memory.Size())
	if at == 0 || at >= size {
		return "", errors.New("asr: a string out of memory")
	}
	b, ok := memory.Read(uint32(at), uint32(min(size-at, maxText)))
	if !ok {
		return "", errors.New("asr: a string out of memory")
	}
	end := bytes.IndexByte(b, 0)
	if end < 0 {
		return "", errors.New("asr: a string without an end")
	}
	return string(b[:end]), nil
}

// reason is what the module wrote of why a call failed.
func (e *Engine) reason(what string) error {
	if why, err := e.text(e.errs); err == nil && why != "" {
		what += ": " + why
	}
	return errors.New("asr: " + what)
}

// Close gives the memory of the model back.
func (e *Engine) Close() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.module = nil
	_ = e.runtime.Close(context.Background())
}

// Languages are the codes of the model's languages, as "en" or "uz-Cyrl".
func (e *Engine) Languages() []string { return slices.Clone(e.languages) }

// Detect tells which of the languages, codes of the model, is spoken in pcm,
// and how sure it is, from 0 to 1. It answers "" for a sound with no speech, and
// without a model that tells languages.
func (e *Engine) Detect(ctx context.Context, pcm []float32, languages []string) (string, float32, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.module == nil {
		return "", 0, ErrClosed
	}
	if e.detector == 0 || len(pcm) == 0 || len(languages) == 0 {
		return "", 0, nil
	}
	const answer = 64
	codes, err := e.put(ctx, []byte(strings.Join(languages, ",")+"\x00"))
	if err != nil {
		return "", 0, err
	}
	defer e.free(ctx, codes, uint64(len(strings.Join(languages, ","))+1))
	out, err := e.put(ctx, make([]byte, answer))
	if err != nil {
		return "", 0, err
	}
	defer e.free(ctx, out, answer)
	sound, size, err := e.putSound(ctx, pcm)
	if err != nil {
		return "", 0, err
	}
	defer e.free(ctx, sound, size)
	// The probability goes after the code.
	found, err := e.call(ctx, "tinylid_detect", e.detector, sound, uint64(len(pcm)), codes, out, answer-4, out+answer-4)
	if err != nil || int32(found) != 1 {
		return "", 0, err
	}
	code, err := e.text(out)
	if err != nil {
		return "", 0, err
	}
	p, ok := e.module.Memory().ReadUint32Le(uint32(out + answer - 4))
	if !ok || !slices.Contains(languages, code) {
		return "", 0, nil
	}
	return code, math.Float32frombits(p), nil
}

// Recording is a sound all there, or its beginning.
type Recording struct {
	e      *Engine
	handle uint64
}

// NewRecording begins to read a recording in language, one of the model's.
func (e *Engine) NewRecording(ctx context.Context, language string) (*Recording, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	handle, err := e.begin(ctx, language, func(code uint64) (uint64, error) {
		return e.call(ctx, "tinyasr_file_new", e.models, code, 0, e.errs, errSize)
	})
	if err != nil {
		return nil, err
	}
	return &Recording{e: e, handle: handle}, nil
}

func (e *Engine) begin(ctx context.Context, language string, call func(code uint64) (uint64, error)) (uint64, error) {
	if e.module == nil {
		return 0, ErrClosed
	}
	code, err := e.put(ctx, []byte(language+"\x00"))
	if err != nil {
		return 0, err
	}
	defer e.free(ctx, code, uint64(len(language)+1))
	handle, err := call(code)
	if err == nil && handle == 0 {
		err = e.reason("the language is not recognized")
	}
	return handle, err
}

// Push gives the recording more sound, and returns the words that came of it,
// final ones.
func (r *Recording) Push(ctx context.Context, pcm []float32) ([]Word, error) {
	if err := r.e.push(ctx, pcm, func(at uint64) error {
		_, err := r.e.call(ctx, "tinyasr_file_push", r.handle, at, uint64(len(pcm)))
		return err
	}); err != nil {
		return nil, err
	}
	return r.drain(ctx)
}

// Finish ends the recording, and returns its last words.
func (r *Recording) Finish(ctx context.Context) ([]Word, error) {
	r.e.mu.Lock()
	_, err := r.e.call(ctx, "tinyasr_file_finish", r.handle)
	r.e.mu.Unlock()
	if err != nil {
		return nil, err
	}
	return r.drain(ctx)
}

// drain takes the pieces that are ready, letting others have the engine
// between them: each is seconds of work.
func (r *Recording) drain(ctx context.Context) ([]Word, error) {
	var out []Word
	for {
		if err := ctx.Err(); err != nil {
			return out, err
		}
		words, more, err := r.next(ctx)
		if err != nil || !more {
			return out, err
		}
		out = append(out, words...)
	}
}

func (r *Recording) next(ctx context.Context) (words []Word, more bool, err error) {
	r.e.mu.Lock()
	defer r.e.mu.Unlock()
	at, err := r.e.call(ctx, "tinyasr_file_next", r.handle)
	if err != nil || at == 0 {
		return nil, false, err
	}
	text, err := r.e.text(at)
	if err == nil {
		err = json.Unmarshal([]byte(text), &words)
	}
	return words, err == nil, err
}

// Close drops what the recording holds in the engine.
func (r *Recording) Close() { r.e.drop("tinyasr_file_free", &r.handle) }

func (e *Engine) drop(free string, handle *uint64) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if *handle != 0 && e.module != nil {
		_, _ = e.call(context.Background(), free, *handle)
	}
	*handle = 0
}

func (e *Engine) push(ctx context.Context, pcm []float32, call func(at uint64) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if len(pcm) == 0 {
		return nil
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.module == nil {
		return ErrClosed
	}
	at, size, err := e.putSound(ctx, pcm)
	if err != nil {
		return err
	}
	if err := call(at); err != nil {
		return err
	}
	return e.free(ctx, at, size)
}

// Session is speech as it is said.
type Session struct {
	e      *Engine
	handle uint64
	// final are the words that stay, open those that may still change.
	final, open []Word
}

// NewSession begins to listen to language, one of the model's.
func (e *Engine) NewSession(ctx context.Context, language string) (*Session, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	// The last but one argument has it work less: it falls behind speech
	// less often, and the words come as soon.
	handle, err := e.begin(ctx, language, func(code uint64) (uint64, error) {
		clock, err := e.call(ctx, "tinyasr_clock")
		if err != nil {
			return 0, err
		}
		return e.call(ctx, "tinyasr_session_new", e.models, code, clock, 0, 1, e.errs, errSize)
	})
	if err != nil {
		return nil, err
	}
	return &Session{e: e, handle: handle}, nil
}

// sessionEvent is what the module tells of a session.
type sessionEvent struct {
	Type              string
	Words, Open, Tail []Word
}

// Push gives the session what was said next.
func (s *Session) Push(ctx context.Context, pcm []float32) error {
	return s.e.push(ctx, pcm, func(at uint64) error {
		return s.take(s.e.call(ctx, "tinyasr_session_push", s.handle, at, uint64(len(pcm))))
	})
}

// Finish ends the session: its words are final then.
func (s *Session) Finish(ctx context.Context) error {
	s.e.mu.Lock()
	defer s.e.mu.Unlock()
	err := s.take(s.e.call(ctx, "tinyasr_session_finish", s.handle))
	if err == nil {
		s.final, s.open = append(s.final, s.open...), nil
	}
	return err
}

// take reads the events at; the caller holds the engine.
func (s *Session) take(at uint64, err error) error {
	if err != nil || at == 0 {
		return err
	}
	text, err := s.e.text(at)
	if err != nil {
		return err
	}
	var events []sessionEvent
	if err := json.Unmarshal([]byte(text), &events); err != nil {
		return fmt.Errorf("asr: events: %w", err)
	}
	for _, ev := range events {
		switch ev.Type {
		case "commit":
			s.final, s.open = append(s.final, ev.Words...), nil
		case "replace":
			s.final, s.open = ev.Words, nil
		case "partial":
			s.open = append(ev.Open, ev.Tail...)
		}
	}
	return nil
}

// Words are those heard so far. The session's own goroutine asks.
func (s *Session) Words() []Word { return slices.Concat(s.final, s.open) }

// Close drops what the session holds in the engine.
func (s *Session) Close() { s.e.drop("tinyasr_session_free", &s.handle) }
