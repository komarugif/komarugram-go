// SPDX-License-Identifier: Unlicense OR MIT

//go:build !js

package mt

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"

	"komarugram/pkg/sandbox"
)

// limits suit the part all languages share, of 60 MB, and a few pairs of 25 MB.
// A step is a word of the translation, tens of milliseconds, but the first reads the
// whole text, up to a second.
var limits = sandbox.Limits{Memory: 384 << 20, Slow: time.Minute}

// version is the version of the module this package was written for: another has
// other calls.
const version = 3

// errSize is how much the module may write of why it failed.
const errSize = 512

// maxText bounds what the module answers a call with.
const maxText = 1 << 20

// beam is how many translations the model weighs at once, as many as its authors
// advise for the best of them: half as many are a third faster, and choose worse
// words.
const beam = 4

// turns is how often the module's loops come back to Go (sandbox.Yielding): the
// windows would stand still while a text is read.
const turns = 128

// Supported reports whether text can be translated here: only where the sandbox
// compiles its modules to machine code.
func Supported() bool { return sandbox.Compiles() }

// Engine is the module's instance with the part of the model all languages share.
// Its calls wait for one another, a step at a time.
type Engine struct {
	mu      sync.Mutex
	runtime *sandbox.Runtime
	// module is nil once the engine is closed or its module failed.
	module sandbox.Module
	// core is the module's handle, errs where it writes errors.
	core, errs uint64
}

// Open compiles module, a tinytranslate.wasm, and loads the file core.
func Open(ctx context.Context, module []byte, core string) (*Engine, error) {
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
	if err := e.load(ctx, module, core); err != nil {
		_ = rt.Close(context.Background())
		return nil, err
	}
	return e, nil
}

func (e *Engine) load(ctx context.Context, binary []byte, core string) error {
	binary, err := sandbox.Yielding(binary, "", "", turns)
	if err != nil {
		return err
	}
	compiled, err := e.runtime.CompileModule(ctx, binary)
	if err != nil {
		return fmt.Errorf("compile mt: %w", err)
	}
	if e.module, err = e.runtime.Open(ctx, compiled); err != nil {
		return fmt.Errorf("instantiate mt: %w", err)
	}
	if v, err := e.call(ctx, "version"); err != nil {
		return err
	} else if v != version {
		return fmt.Errorf("mt: the module is of version %d, not %d", v, version)
	}
	if e.errs, err = e.alloc(ctx, errSize); err != nil {
		return err
	}
	// What is not freed here goes with the instance: a failure closes it.
	at, size, err := e.file(ctx, core)
	if err != nil {
		return err
	}
	if e.core, err = e.call(ctx, "core_load", at, size, e.errs, errSize); err != nil {
		return err
	}
	if e.core == 0 {
		return e.reason("the model does not load")
	}
	return e.free(ctx, at, size)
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
		return 0, fmt.Errorf("mt: %s: %w", name, err)
	}
	fn := e.module.ExportedFunction("tinytranslate_" + name)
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
	at, err := e.call(ctx, "alloc", size)
	if err == nil && at == 0 {
		err = errors.New("mt: sandbox out of memory")
	}
	return at, err
}

func (e *Engine) free(ctx context.Context, at, size uint64) error {
	_, err := e.call(ctx, "dealloc", at, size)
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
	if size == 0 || size > limits.Memory/4 {
		return 0, 0, fmt.Errorf("mt: a model of %d bytes", size)
	}
	if at, err = e.alloc(ctx, size); err != nil {
		return 0, 0, err
	}
	view, ok := e.module.Memory().Read(uint32(at), uint32(size))
	if !ok {
		return 0, 0, errors.New("mt: sandbox out of memory")
	}
	if _, err = io.ReadFull(f, view); err != nil {
		_ = e.free(ctx, at, size)
	}
	return at, size, err
}

// text reads the string at, which ends with a zero.
func (e *Engine) text(at uint64) (string, error) {
	memory := e.module.Memory()
	size := uint64(memory.Size())
	if at == 0 || at >= size {
		return "", errors.New("mt: a string out of memory")
	}
	b, ok := memory.Read(uint32(at), uint32(min(size-at, maxText)))
	if !ok {
		return "", errors.New("mt: a string out of memory")
	}
	end := bytes.IndexByte(b, 0)
	if end < 0 {
		return "", errors.New("mt: a string without an end")
	}
	return strings.ToValidUTF8(string(b[:end]), "\ufffd"), nil
}

// reason is what the module wrote of why a call failed.
func (e *Engine) reason(what string) error {
	if why, err := e.text(e.errs); err == nil && why != "" {
		what += ": " + why
	}
	return errors.New("mt: " + what)
}

// Close gives the memory of the model back.
func (e *Engine) Close() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.module = nil
	_ = e.runtime.Close(context.Background())
}

// Pair translates from a language into another.
type Pair struct {
	e      *Engine
	handle uint64
}

// Pair loads the files of a pair of languages.
func (e *Engine) Pair(ctx context.Context, files Files) (*Pair, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.module == nil {
		return nil, ErrClosed
	}
	args := []uint64{e.core}
	// The module keeps nothing of them. One that failed is not freed from.
	defer func() {
		for i := 1; i+1 < len(args) && e.module != nil; i += 2 {
			_ = e.free(context.Background(), args[i], args[i+1])
		}
	}()
	for _, path := range []string{files.FromWords, files.FromIn, files.IntoWords, files.IntoOut} {
		at, size, err := e.file(ctx, path)
		if err != nil {
			return nil, err
		}
		args = append(args, at, size)
	}
	handle, err := e.call(ctx, "load", append(append([]uint64(nil), args...), e.errs, errSize)...)
	if err != nil {
		return nil, err
	}
	if handle == 0 {
		return nil, e.reason("the languages do not load")
	}
	return &Pair{e: e, handle: handle}, nil
}

// Translate translates text with its tags. It is to be a few sentences: the model
// reads some 500 characters at once, and parts a longer text by itself. told, if not
// nil, is given the translation so far, word by word, whose words may still change
// and whose tags be open.
func (p *Pair) Translate(ctx context.Context, text string, told func(string)) (string, error) {
	if text == "" {
		return "", nil
	}
	stream, free, err := p.begin(ctx, text)
	if err != nil {
		return "", err
	}
	defer free()
	out := ""
	for {
		// Others have the engine between the words.
		if err := ctx.Err(); err != nil {
			return "", err
		}
		more, ok, err := p.step(ctx, stream)
		if err != nil {
			return "", err
		}
		if !ok {
			return out, nil
		}
		if out = more; told != nil {
			told(out)
		}
	}
}

func (p *Pair) begin(ctx context.Context, text string) (stream uint64, free func(), err error) {
	e := p.e
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.module == nil || p.handle == 0 {
		return 0, nil, ErrClosed
	}
	size := uint64(len(text))
	at, err := e.alloc(ctx, size)
	if err != nil {
		return 0, nil, err
	}
	if !e.module.Memory().Write(uint32(at), []byte(text)) {
		return 0, nil, errors.New("mt: sandbox out of memory")
	}
	const tags = 1
	if stream, err = e.call(ctx, "stream_new", p.handle, at, size, tags, beam, 0); err != nil {
		return 0, nil, err
	}
	if err := e.free(ctx, at, size); err != nil {
		return 0, nil, err
	}
	if stream == 0 {
		return 0, nil, errors.New("mt: the text is not translated")
	}
	return stream, func() {
		e.mu.Lock()
		defer e.mu.Unlock()
		if e.module != nil {
			_, _ = e.call(context.Background(), "stream_free", stream)
		}
	}, nil
}

func (p *Pair) step(ctx context.Context, stream uint64) (text string, ok bool, err error) {
	p.e.mu.Lock()
	defer p.e.mu.Unlock()
	at, err := p.e.call(ctx, "stream_next", stream)
	if err != nil || at == 0 {
		return "", false, err
	}
	text, err = p.e.text(at)
	return text, err == nil, err
}

// Close lets the languages go. What they translate is to have ended.
func (p *Pair) Close() {
	p.e.mu.Lock()
	defer p.e.mu.Unlock()
	if p.handle != 0 && p.e.module != nil {
		_, _ = p.e.call(context.Background(), "free", p.handle)
	}
	p.handle = 0
}
