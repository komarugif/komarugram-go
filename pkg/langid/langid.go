// SPDX-License-Identifier: Unlicense OR MIT

// Package langid tells the language of a text — a post of News, a message —
// without cgo, the same on every system.
//
// The detector is fastText's prediction with its language identification
// model lid.176.ftz (176 languages) inside, compiled to WebAssembly and
// executed by wazero: texts arrive from strangers, and one that makes the
// module fail takes down nothing but its instance, which the next call
// makes again. The module is not in this package: the model is under
// CC BY-SA, and it is built and published, with its sources, by
// https://github.com/komarugif/fasttext-wasm for the caller to hand to New.
//
// A short text, or one with no words in it (emoji, a link), gets a low
// probability, and a wrong language as likely as a right one: a caller
// takes an answer only above a threshold of its own.
package langid

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"komarugram/pkg/sandbox"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
	"github.com/tetratelabs/wazero/imports/wasi_snapshot_preview1"
)

// MaxText is how many bytes of a text are read: the language of a post is
// told by its start, and the time of a call stays short whatever the post.
const MaxText = 2000

// maxGuesses is the size of the module's table of results.
const maxGuesses = 8

// resultSize is one row of that table: a 12-byte code, a float32.
const resultSize = 16

// DefaultLimits suit the model: an instance takes about 4 MiB, loading the
// model a few hundred milliseconds, and a text well under a millisecond.
var DefaultLimits = sandbox.Limits{Memory: 32 << 20, Slow: 2 * time.Second}

// Guess is a language and its probability, from 0 to 1.
type Guess struct {
	// Language is the code lid.176 names it by: ISO 639-1 where there is
	// one ("en", "ru", "uk"), else ISO 639-2 or 639-3 ("ceb", "war"); "sh"
	// is Serbo-Croatian.
	Language    string
	Probability float32
}

// Detector holds the module's instance with the model loaded, for one
// call at a time.
type Detector struct {
	mu       sync.Mutex
	sandbox  *sandbox.Runtime
	compiled wazero.CompiledModule
	module   api.Module
	text     uint64
	table    uint32
	detect   api.Function
	closed   bool
}

// New compiles module, a langid.wasm, under DefaultLimits, and loads the
// model.
func New(ctx context.Context, module []byte) (*Detector, error) {
	rt, err := sandbox.NewRuntime(ctx, DefaultLimits)
	if err != nil {
		return nil, err
	}
	// The module's libc wants the WASI imports. It gets no preopened
	// directories, no arguments and no environment.
	if _, err := wasi_snapshot_preview1.Instantiate(ctx, rt.Wazero()); err != nil {
		_ = rt.Close(ctx)
		return nil, fmt.Errorf("wasi: %w", err)
	}
	compiled, err := rt.CompileModule(ctx, module)
	if err != nil {
		_ = rt.Close(ctx)
		return nil, fmt.Errorf("compile langid: %w", err)
	}
	d := &Detector{sandbox: rt, compiled: compiled}
	if err := d.start(ctx); err != nil {
		_ = rt.Close(ctx)
		return nil, err
	}
	return d, nil
}

// start makes the instance, loads the model and takes memory for a text.
// The caller holds d.mu, or has d to itself.
func (d *Detector) start(ctx context.Context) error {
	module, err := d.sandbox.Instantiate(ctx, d.compiled, wazero.NewModuleConfig().WithName("").WithStartFunctions("_initialize"))
	if err != nil {
		return fmt.Errorf("instantiate langid: %w", err)
	}
	call := func(name string, args ...uint64) (uint64, error) {
		fn := module.ExportedFunction(name)
		if fn == nil {
			return 0, fmt.Errorf("langid: missing export %s", name)
		}
		started := time.Now()
		res, err := fn.Call(ctx, args...)
		if err == nil {
			err = d.sandbox.Check(ctx, module, started)
		}
		if err != nil {
			return 0, fmt.Errorf("langid: %s: %w", name, err)
		}
		if len(res) == 0 {
			return 0, nil
		}
		return res[0], nil
	}
	fail := func(err error) error {
		_ = module.Close(ctx)
		return err
	}
	loaded, err := call("langid_init")
	if err != nil {
		return fail(err)
	}
	if loaded != 1 {
		return fail(errors.New("langid: the model does not load"))
	}
	text, err := call("langid_alloc", MaxText)
	if err != nil {
		return fail(err)
	}
	table, err := call("langid_results")
	if err != nil {
		return fail(err)
	}
	detect := module.ExportedFunction("langid_detect")
	if text == 0 || detect == nil {
		return fail(errors.New("langid: the module has no langid_detect, or no memory"))
	}
	d.module, d.text, d.table, d.detect = module, text, uint32(table), detect
	return nil
}

// Detect answers the k most probable languages of text (1 to 8), the most
// probable first; none for a text with nothing in it. Only the first
// MaxText bytes are read.
func (d *Detector) Detect(ctx context.Context, text string, k int) ([]Guess, error) {
	text = strings.TrimSpace(clip(text))
	if text == "" {
		return nil, nil
	}
	k = max(1, min(k, maxGuesses))
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		return nil, errors.New("langid: closed")
	}
	// A call that failed or crawled closed the instance: a text gets a
	// fresh one.
	if d.module == nil {
		if err := d.start(ctx); err != nil {
			return nil, err
		}
	}
	memory := d.module.Memory()
	if !memory.WriteString(uint32(d.text), text) {
		d.drop(ctx)
		return nil, errors.New("langid: sandbox out of memory")
	}
	started := time.Now()
	res, err := d.detect.Call(ctx, d.text, uint64(len(text)), uint64(k))
	if err == nil {
		err = d.sandbox.Check(ctx, d.module, started)
	}
	if err != nil {
		d.drop(ctx)
		return nil, fmt.Errorf("langid: %w", err)
	}
	n := int32(res[0])
	if n < 0 || n > int32(k) {
		d.drop(ctx)
		return nil, fmt.Errorf("langid: %d results", n)
	}
	table, ok := memory.Read(d.table, uint32(n)*resultSize)
	if !ok {
		d.drop(ctx)
		return nil, errors.New("langid: results out of memory")
	}
	guesses := make([]Guess, 0, n)
	for i := 0; i < int(n); i++ {
		r := table[i*resultSize : (i+1)*resultSize]
		code, _, _ := strings.Cut(string(r[:12]), "\x00")
		p := math.Float32frombits(binary.LittleEndian.Uint32(r[12:]))
		if code == "" || math.IsNaN(float64(p)) {
			continue
		}
		guesses = append(guesses, Guess{Language: code, Probability: min(max(p, 0), 1)})
	}
	return guesses, nil
}

// drop closes the instance after a failure. The caller holds d.mu.
func (d *Detector) drop(ctx context.Context) {
	if d.module != nil {
		_ = d.module.Close(ctx)
	}
	d.module, d.detect = nil, nil
}

// Close ends the detector and its sandbox.
func (d *Detector) Close() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.closed = true
	d.module, d.detect = nil, nil
	return d.sandbox.Close(context.Background())
}

// clip is text cut to MaxText bytes, at the start of a rune.
func clip(text string) string {
	if len(text) <= MaxText {
		return text
	}
	cut := MaxText
	for cut > 0 && !utf8.RuneStart(text[cut]) {
		cut--
	}
	return text[:cut]
}
