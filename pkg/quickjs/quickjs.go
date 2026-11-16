// SPDX-License-Identifier: Unlicense OR MIT

// Package quickjs runs JavaScript this client did not write, the scripts of
// HTML widgets (docs/HTML_WIDGETS.md), with the engine Telegram's own
// clients run them with: its fork of QuickJS-ng
// (https://github.com/TelegramMessenger/quickjs, at the commit
// widget-sandbox v0.6.5 pins, b526a817).
//
// The fork (MIT; LICENSE.quickjs) is compiled to WebAssembly (build/),
// embedded, and run by wazero in the sandbox of pkg/sandbox, which bounds
// its memory. Each Context is an instance of its own: one script's
// globals, heap and state, gone with Close. A script reaches nothing but
// what it is given: no files, network, environment or modules to import;
// its ways out are the functions the host registers (Register).
//
// The engine has had memory errors a script could reach, and will have
// more. Here one is the script's own instance gone wrong, which the design
// assumes anyway: nothing a Context answers is to be trusted, lengths and
// kinds included, and this package reads them as a stranger's.
//
// Time is the engine's own to keep. Every call into a script runs to a
// deadline (Limits.Call, SetDeadline), which the engine asks about as it
// runs, so a script that loops is stopped, fails with ErrInterrupted, and
// its Context can be called again; Interrupt stops one from another
// goroutine the same way. Nothing stops a script from outside the engine:
// wazero could, by a check at every loop of the module, which makes this
// interpreter five times slower (pkg/sandbox). So an engine broken enough
// not to ask runs on, holding its goroutine and a core, until its call
// ends, and its Context is closed then if the call took longer than
// Limits.Slow. Calls into scripts are for a goroutine that may be lost,
// never a window's.
package quickjs

import (
	"context"
	"crypto/rand"
	_ "embed"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"
	"time"

	"komarugram/internal/crash"
	"komarugram/pkg/sandbox"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
	"github.com/tetratelabs/wazero/imports/wasi_snapshot_preview1"
)

//go:embed quickjs.wasm.zst
var moduleZst []byte

// Limits bounds what a script may take.
type Limits struct {
	sandbox.Limits
	// Heap is the most the JavaScript heap of a Context may hold, in bytes.
	// A script that asks for more fails with ErrOutOfMemory.
	Heap int
	// Stack is how much stack a script may use, in bytes, before it fails
	// with a stack overflow of its own. It must stay below the module's
	// stack, 2 MB (build/build.sh).
	Stack int
	// Call is how long a call into a script may run before it is stopped,
	// unless SetDeadline says when.
	Call time.Duration
}

// DefaultLimits are those of Telegram's clients for a widget: a heap of
// 8 MB and a slice of 500 ms for a task. The instance's memory has room
// beside the heap for the stack, the engine's tables and what crosses.
var DefaultLimits = Limits{
	Limits: sandbox.Limits{Memory: 24 << 20, Slow: 5 * time.Second},
	Heap:   8 << 20,
	Stack:  1 << 20,
	Call:   500 * time.Millisecond,
}

var (
	// ErrInterrupted is a call stopped at its deadline, or by Interrupt.
	// The Context still answers after it.
	ErrInterrupted = errors.New("quickjs: the script was interrupted")
	// ErrOutOfMemory is a call that wanted more than the heap's limit. The
	// Context still answers after it.
	ErrOutOfMemory = errors.New("quickjs: the script ran out of memory")
	// ErrClosed is a call on a Context that was closed.
	ErrClosed = errors.New("quickjs: the context is closed")
	// ErrCrashed is a call that ended the engine itself: a trap of the
	// module, a panic of a host function, an answer that makes no sense.
	// The Context is closed, and every later call fails with it too.
	ErrCrashed = errors.New("quickjs: the engine failed")
)

// Error is an exception a script threw, as Telegram's clients describe
// one: the error's name and message, and its stack on the lines after.
type Error struct{ Message string }

func (e *Error) Error() string { return "quickjs: " + e.Message }

// maxErrorText bounds the text of an Error, which a script chooses.
const maxErrorText = 16 << 10

// Kind is what a Value is.
type Kind uint8

// The kinds of a Value. Their numbers are those of qjshim.c.
const (
	Undefined Kind = iota
	Null
	String
	Number
	Bytes
)

// The kinds qjshim.c answers a call with beside a value's.
const (
	kindError = iota + uint32(Bytes) + 1
	kindInterrupted
	kindMemory
)

// Value is what crosses between a script and the host. A call into a
// script returns its string, its number, or Undefined for anything else; a
// host function may return any kind, Bytes reaching the script as an
// ArrayBuffer. The zero Value is undefined.
type Value struct {
	Kind Kind
	Text string  // of a String
	Num  float64 // of a Number
	Data []byte  // of Bytes
}

// StringValue is the string s.
func StringValue(s string) Value { return Value{Kind: String, Text: s} }

// NumberValue is the number n.
func NumberValue(n float64) Value { return Value{Kind: Number, Num: n} }

// BytesValue is an ArrayBuffer of b.
func BytesValue(b []byte) Value { return Value{Kind: Bytes, Data: b} }

// NullValue is null.
func NullValue() Value { return Value{Kind: Null} }

// HostFunc is a function of the host's a script calls by the name it was
// registered under. Its arguments come as text, as the glue of Telegram's
// clients gets them: strings as they are, numbers written out (whole ones
// without a fraction), anything else empty; at most 16, those after are
// dropped. An error is thrown in the script as a TypeError with its
// message.
//
// It runs inside a call of its Context, which it must not call again,
// SetDeadline, Extend and Interrupt apart. A panic in it ends the Context
// (ErrCrashed).
type HostFunc func(ctx context.Context, args []string) (Value, error)

// Runtime makes Contexts from the compiled engine.
type Runtime struct {
	limits   Limits
	sandbox  *sandbox.Runtime
	compiled wazero.CompiledModule
}

type contextKey struct{}

// NewRuntime compiles the engine under limits.
func NewRuntime(ctx context.Context, limits Limits) (*Runtime, error) {
	if limits.Heap <= 0 || limits.Heap > math.MaxUint32 || limits.Stack <= 0 || limits.Stack >= moduleStack || limits.Call <= 0 {
		return nil, errors.New("quickjs: limits out of range")
	}
	sb, err := sandbox.NewRuntime(ctx, limits.Limits)
	if err != nil {
		return nil, err
	}
	fail := func(err error) (*Runtime, error) {
		sb.Close(ctx)
		return nil, err
	}
	if _, err := wasi_snapshot_preview1.Instantiate(ctx, sb.Wazero()); err != nil {
		return fail(fmt.Errorf("quickjs: wasi: %w", err))
	}
	current := func(ctx context.Context) *Context { c, _ := ctx.Value(contextKey{}).(*Context); return c }
	_, err = sb.Wazero().NewHostModuleBuilder("host").
		NewFunctionBuilder().WithFunc(func(ctx context.Context) int32 {
		if c := current(ctx); c != nil && !c.deadline.passed() {
			return 0
		}
		return 1
	}).Export("interrupt").
		NewFunctionBuilder().WithFunc(func(ctx context.Context, m api.Module, fn int32, args, size uint32) uint64 {
		c := current(ctx)
		if c == nil {
			return uint64(kindError) << 32
		}
		return c.hostCall(ctx, m, fn, args, size)
	}).Export("call").
		NewFunctionBuilder().WithFunc(func(ctx context.Context, m api.Module, dst uint32) {
		if c := current(ctx); c != nil {
			// Out of the memory's range, nothing is written: the engine
			// asked for it there.
			m.Memory().Write(dst, c.answer)
			c.answer = nil
		}
	}).Export("take").
		Instantiate(ctx)
	if err != nil {
		return fail(fmt.Errorf("quickjs: host: %w", err))
	}
	compiled, err := sb.CompileZstdModule(ctx, moduleZst)
	if err != nil {
		return fail(err)
	}
	return &Runtime{limits: limits, sandbox: sb, compiled: compiled}, nil
}

// moduleStack is the stack the module is linked with (build/build.sh).
const moduleStack = 2 << 20

// Close lets the sandbox, every Context of it and the compiled engine go.
func (r *Runtime) Close(ctx context.Context) error { return r.sandbox.Close(ctx) }

// Context is one script's world. Its methods may be called from any
// goroutine; calls into the script run one at a time.
type Context struct {
	runtime *Runtime
	start   time.Time
	// deadline is apart from mu: it is read and moved while a call runs.
	deadline deadline

	// mu is held for the length of a call into the module.
	mu     sync.Mutex
	module api.Module
	// failed is why the Context answers no more: ErrClosed, or what
	// crashed it.
	failed error
	funcs  []HostFunc
	fn     struct{ in, out, register, eval, evalBytecode, compile, capture, call, job, jobPending, memory api.Function }
	// answer is what a host function returned, until the engine takes it.
	answer []byte
	// hostTime is how long the call running has spent in host functions.
	hostTime time.Duration
	// panicked is the panic of a host function in the call running.
	panicked *crash.Panic
	// inputSize is how large the engine's buffer of input is.
	inputSize int
}

// deadline is when the calls into a script are interrupted, in time since
// the Context began.
type deadline struct {
	sync.Mutex
	start time.Time
	at    time.Duration
	// fixed is a deadline set by SetDeadline or Interrupt, which holds for
	// every call until it is set again.
	fixed bool
}

func (d *deadline) passed() bool {
	d.Lock()
	defer d.Unlock()
	return time.Since(d.start) > d.at
}

// arm starts a call: one whose deadline was not set gets its own.
func (d *deadline) arm(call time.Duration) {
	d.Lock()
	defer d.Unlock()
	if !d.fixed {
		d.at = time.Since(d.start) + call
	}
}

// NewContext starts a context with nothing registered.
func (r *Runtime) NewContext(ctx context.Context) (*Context, error) {
	m, err := r.sandbox.Instantiate(ctx, r.compiled, wazero.NewModuleConfig().WithName("").
		WithStartFunctions("_initialize").WithSysWalltime().WithSysNanotime().WithRandSource(rand.Reader))
	if err != nil {
		return nil, err
	}
	c := &Context{runtime: r, module: m, start: time.Now()}
	c.deadline.start = c.start
	for name, f := range map[string]*api.Function{
		"qj_in": &c.fn.in, "qj_out": &c.fn.out, "qj_register": &c.fn.register, "qj_eval": &c.fn.eval,
		"qj_eval_bytecode": &c.fn.evalBytecode, "qj_compile": &c.fn.compile, "qj_capture": &c.fn.capture,
		"qj_call": &c.fn.call, "qj_job": &c.fn.job, "qj_job_pending": &c.fn.jobPending, "qj_memory": &c.fn.memory,
	} {
		if *f = m.ExportedFunction(name); *f == nil {
			m.Close(ctx)
			return nil, fmt.Errorf("quickjs: no %s in the module", name)
		}
	}
	made := m.ExportedFunction("qj_new")
	if made == nil {
		m.Close(ctx)
		return nil, errors.New("quickjs: no qj_new in the module")
	}
	res, err := made.Call(ctx, uint64(r.limits.Heap), uint64(r.limits.Stack))
	if err != nil || len(res) != 1 || uint32(res[0]) != 0 {
		m.Close(ctx)
		return nil, fmt.Errorf("quickjs: no context: %v", err)
	}
	return c, nil
}

// Close ends the context and frees its memory. It does not wait for a call
// that is running: that call is interrupted, and the context closed when
// it ends.
func (c *Context) Close(ctx context.Context) error {
	c.Interrupt()
	if c.mu.TryLock() {
		defer c.mu.Unlock()
		return c.close(ctx, ErrClosed)
	}
	ctx = context.WithoutCancel(ctx)
	go func() {
		defer crash.Recover("quickjs: closing a context", nil)
		c.mu.Lock()
		defer c.mu.Unlock()
		c.close(ctx, ErrClosed)
	}()
	return nil
}

// close ends the module, once; mu is held.
func (c *Context) close(ctx context.Context, why error) error {
	if c.failed != nil {
		return nil
	}
	c.failed = why
	c.funcs = nil
	return c.module.Close(ctx)
}

// SetDeadline says when the call that is running, and those after it, are
// interrupted: a task of many calls has one deadline for them all. The zero
// time gives every call from the next one on its own, of Limits.Call.
func (c *Context) SetDeadline(t time.Time) {
	c.deadline.Lock()
	defer c.deadline.Unlock()
	c.deadline.fixed = !t.IsZero()
	if c.deadline.fixed {
		c.deadline.at = t.Sub(c.start)
	}
}

// Extend moves the deadline of the call that is running later by d: for a
// host function that waited for something not the script's doing.
func (c *Context) Extend(d time.Duration) {
	c.deadline.Lock()
	defer c.deadline.Unlock()
	if c.deadline.at != math.MinInt64 {
		c.deadline.at += d
	}
}

// Interrupt stops the call that is running the next time the engine asks,
// within a few thousand steps of the script, and every call after it, until
// SetDeadline sets a deadline again. They fail with ErrInterrupted.
func (c *Context) Interrupt() {
	c.deadline.Lock()
	defer c.deadline.Unlock()
	c.deadline.fixed = true
	c.deadline.at = math.MinInt64
}

// Register puts fn on the script's global object as the function name.
func (c *Context) Register(ctx context.Context, name string, fn HostFunc) error {
	if name == "" || strings.IndexByte(name, 0) >= 0 {
		return errors.New("quickjs: not a name")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	at, err := c.input(ctx, len(name))
	if err != nil {
		return err
	}
	put(c, at[0], name)
	c.funcs = append(c.funcs, fn)
	res, err := c.raw(ctx, c.fn.register, uint64(at[0]), uint64(len(c.funcs)-1))
	if err != nil {
		return err
	}
	if uint32(res) != 0 {
		c.funcs = c.funcs[:len(c.funcs)-1]
		return ErrOutOfMemory
	}
	return nil
}

// Eval runs code as a script of the global scope, file naming it in stack
// traces.
func (c *Context) Eval(ctx context.Context, file, code string) (Value, error) {
	return c.eval(ctx, file, code, 0)
}

// EvalModule runs code as a module. Nothing can be imported: there is no
// loader.
func (c *Context) EvalModule(ctx context.Context, file, code string) (Value, error) {
	return c.eval(ctx, file, code, 1)
}

func (c *Context) eval(ctx context.Context, file, code string, module uint64) (Value, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	at, err := c.input(ctx, len(code), len(file))
	if err != nil {
		return Value{}, err
	}
	put(c, at[0], code)
	put(c, at[1], file)
	return c.invoke(ctx, c.fn.eval, uint64(at[0]), uint64(len(code)), uint64(at[1]), module)
}

// EvalBytecode runs a script from its bytecode: blob is the container
// Telegram ships beside each of its bundles (.qbc), and source the bundle
// it was compiled from, which the container is checked against. A blob of
// another source, or of another engine's version, is an *Error, and the
// source can be evaluated in its place.
//
// The engine does not verify bytecode. It is for the host's own bundles,
// never for anything a stranger sent.
func (c *Context) EvalBytecode(ctx context.Context, blob, source []byte) (Value, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	at, err := c.input(ctx, len(blob), len(source))
	if err != nil {
		return Value{}, err
	}
	put(c, at[0], blob)
	put(c, at[1], source)
	return c.invoke(ctx, c.fn.evalBytecode, uint64(at[0]), uint64(len(blob)), uint64(at[1]), uint64(len(source)))
}

// Compile compiles source, a script of the global scope, into the
// container EvalBytecode runs, without running it.
func (c *Context) Compile(ctx context.Context, file string, source []byte) ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	at, err := c.input(ctx, len(source), len(file))
	if err != nil {
		return nil, err
	}
	put(c, at[0], source)
	put(c, at[1], file)
	v, err := c.invoke(ctx, c.fn.compile, uint64(at[0]), uint64(len(source)), uint64(at[1]))
	if err != nil {
		return nil, err
	}
	if v.Kind != Bytes {
		return nil, c.crash(ctx, errors.New("no bytecode compiled"))
	}
	return v.Data, nil
}

// Capture keeps the global function name, so that Call reaches it even
// after the script's global object has lost it, and reports whether there
// is such a function.
func (c *Context) Capture(ctx context.Context, name string) (bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	at, err := c.input(ctx, len(name))
	if err != nil {
		return false, err
	}
	put(c, at[0], name)
	res, err := c.raw(ctx, c.fn.capture, uint64(at[0]))
	return uint32(res) == 1, err
}

// Call calls the function name, one kept by Capture or else a global one,
// with args as strings; at most 16, as a HostFunc gets.
func (c *Context) Call(ctx context.Context, name string, args ...string) (Value, error) {
	size := 4
	for _, a := range args {
		size += 4 + len(a)
	}
	list := make([]byte, 0, size)
	list = binary.LittleEndian.AppendUint32(list, uint32(len(args)))
	for _, a := range args {
		list = binary.LittleEndian.AppendUint32(list, uint32(len(a)))
		list = append(list, a...)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	at, err := c.input(ctx, len(name), len(list))
	if err != nil {
		return Value{}, err
	}
	put(c, at[0], name)
	put(c, at[1], list)
	return c.invoke(ctx, c.fn.call, uint64(at[0]), uint64(at[1]), uint64(len(list)))
}

// RunJob runs one job of those the script's promises have queued, and
// reports whether there was one. A job's exception is the error, with
// the job counted as run.
func (c *Context) RunJob(ctx context.Context) (bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	v, err := c.invoke(ctx, c.fn.job)
	if err != nil {
		var thrown *Error
		return errors.As(err, &thrown) || errors.Is(err, ErrInterrupted) || errors.Is(err, ErrOutOfMemory), err
	}
	return v.Kind != Null, nil
}

// JobPending reports whether a job waits for RunJob.
func (c *Context) JobPending(ctx context.Context) (bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	res, err := c.raw(ctx, c.fn.jobPending)
	return uint32(res) != 0, err
}

// Memory is what the script's heap holds, in bytes, as Limits.Heap counts
// it. The engine walks the whole heap to tell: not for every call.
func (c *Context) Memory(ctx context.Context) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	res, err := c.raw(ctx, c.fn.memory)
	return int(uint32(res)), err
}

// raw calls a function of the module that runs no script. mu is held. An
// i32 of wazero's has garbage above it: the callers take the lower half.
func (c *Context) raw(ctx context.Context, f api.Function, args ...uint64) (uint64, error) {
	if c.failed != nil {
		return 0, c.failed
	}
	res, err := f.Call(context.WithValue(ctx, contextKey{}, c), args...)
	if err != nil {
		return 0, c.crash(ctx, err)
	}
	if len(res) != 1 {
		return 0, c.crash(ctx, errors.New("no result"))
	}
	return res[0], nil
}

// invoke calls a function of the module that runs the script, to the
// deadline, and reads its answer. mu is held.
func (c *Context) invoke(ctx context.Context, f api.Function, args ...uint64) (Value, error) {
	if c.failed != nil {
		return Value{}, c.failed
	}
	c.deadline.arm(c.runtime.limits.Call)
	c.hostTime = 0
	started := time.Now()
	res, err := c.raw(ctx, f, args...)
	if err != nil {
		return Value{}, err
	}
	if p := c.panicked; p != nil {
		c.panicked = nil
		return Value{}, c.crash(ctx, fmt.Errorf("a host function panicked: %v", p.Value))
	}
	// An engine that ran past its deadline for this long did not ask about
	// it as it should: the time in host functions apart, which is not its.
	if err := c.runtime.sandbox.Check(ctx, c.module, started.Add(c.hostTime)); err != nil {
		c.close(ctx, fmt.Errorf("%w: %w", ErrCrashed, err))
		return Value{}, c.failed
	}
	if c.inputSize > largeInput {
		c.inputSize = 0
		if _, err := c.raw(ctx, c.fn.in, 0); err != nil {
			return Value{}, err
		}
	}
	kind, size := uint32(res>>32), uint32(res)
	var data []byte
	if size > 0 {
		at, err := c.raw(ctx, c.fn.out)
		if err != nil {
			return Value{}, err
		}
		var ok bool
		if data, ok = c.module.Memory().Read(uint32(at), size); !ok {
			return Value{}, c.crash(ctx, errors.New("an answer out of the module's memory"))
		}
	}
	switch kind {
	case uint32(Undefined), uint32(Null):
		return Value{Kind: Kind(kind)}, nil
	case uint32(String):
		return StringValue(string(data)), nil
	case uint32(Number):
		if len(data) != 8 {
			break
		}
		return NumberValue(math.Float64frombits(binary.LittleEndian.Uint64(data))), nil
	case uint32(Bytes):
		return BytesValue(append([]byte(nil), data...)), nil
	case kindError:
		return Value{}, &Error{Message: string(data[:min(len(data), maxErrorText)])}
	case kindInterrupted:
		return Value{}, ErrInterrupted
	case kindMemory:
		return Value{}, ErrOutOfMemory
	}
	return Value{}, c.crash(ctx, fmt.Errorf("an answer of kind %d, %d bytes", kind, size))
}

// crash closes a context whose engine failed, and returns why. mu is held.
func (c *Context) crash(ctx context.Context, err error) error {
	c.close(ctx, fmt.Errorf("%w: %w", ErrCrashed, err))
	return c.failed
}

// largeInput is past what the engine's buffer is kept at between calls: a
// bundle's megabyte is let go once it is evaluated.
const largeInput = 64 << 10

// input has the engine make room for what the next call reads, parts of
// these sizes with a zero after each, and returns where each begins. The
// buffer holds until the next input. mu is held.
func (c *Context) input(ctx context.Context, sizes ...int) ([]uint32, error) {
	total := 0
	for _, n := range sizes {
		total += n + 1
	}
	if total > math.MaxInt32 {
		return nil, errors.New("quickjs: input too large")
	}
	p, err := c.raw(ctx, c.fn.in, uint64(total))
	if err != nil {
		return nil, err
	}
	c.inputSize = total
	base := uint32(p)
	if _, ok := c.module.Memory().Read(base, uint32(total)); base == 0 || !ok {
		// The module's memory is at its cap: this call fails, the script's
		// state is as it was.
		return nil, ErrOutOfMemory
	}
	at := make([]uint32, len(sizes))
	for i, n := range sizes {
		at[i] = base
		base += uint32(n) + 1
	}
	return at, nil
}

// put writes a part of the input at its place, and the zero after it.
// input has checked that it fits.
func put[T string | []byte](c *Context, at uint32, part T) {
	m := c.module.Memory()
	switch part := any(part).(type) {
	case string:
		m.WriteString(at, part)
	case []byte:
		m.Write(at, part)
	}
	m.WriteByte(at+uint32(len(part)), 0)
}

// hostCall is a script calling the host function fn with the arguments
// the engine wrote at args. The answer is kept for the engine to take.
func (c *Context) hostCall(ctx context.Context, m api.Module, fn int32, at, size uint32) uint64 {
	answer := func(kind uint32, data []byte) uint64 {
		c.answer = data
		return uint64(kind)<<32 | uint64(len(data))
	}
	data, ok := m.Memory().Read(at, size)
	if !ok || fn < 0 || int(fn) >= len(c.funcs) {
		return answer(kindError, []byte("no such function of the host"))
	}
	args, ok := readArgs(data)
	if !ok {
		return answer(kindError, []byte("malformed arguments"))
	}
	var (
		v   Value
		err error
	)
	f := c.funcs[fn]
	started := time.Now()
	p := crash.Guard("quickjs: host function", func() { v, err = f(ctx, args) })
	c.hostTime += time.Since(started)
	if p != nil {
		// The script goes no further, and its context ends with the call.
		c.panicked = p
		c.Interrupt()
		return answer(kindError, []byte("the host failed"))
	}
	if err != nil {
		return answer(kindError, []byte(err.Error()))
	}
	switch v.Kind {
	case Null:
		return answer(uint32(Null), nil)
	case String:
		if len(v.Text) > maxAnswer {
			break
		}
		return answer(uint32(String), []byte(v.Text))
	case Number:
		return answer(uint32(Number), binary.LittleEndian.AppendUint64(nil, math.Float64bits(v.Num)))
	case Bytes:
		if len(v.Data) > maxAnswer {
			break
		}
		return answer(uint32(Bytes), v.Data)
	default:
		return answer(uint32(Undefined), nil)
	}
	return answer(kindError, []byte("an answer too large"))
}

// maxAnswer bounds what a host function returns into a script: more than
// any heap this package is given holds.
const maxAnswer = 256 << 20

// maxArgs is the most arguments qjshim.c passes.
const maxArgs = 16

// readArgs reads the arguments the engine wrote: a count, then a length
// and the bytes of each.
func readArgs(data []byte) ([]string, bool) {
	if len(data) < 4 {
		return nil, false
	}
	count := binary.LittleEndian.Uint32(data)
	data = data[4:]
	if count > maxArgs {
		return nil, false
	}
	args := make([]string, 0, count)
	for range count {
		if len(data) < 4 {
			return nil, false
		}
		n := binary.LittleEndian.Uint32(data)
		data = data[4:]
		if uint64(n) > uint64(len(data)) {
			return nil, false
		}
		args = append(args, string(data[:n]))
		data = data[n:]
	}
	return args, true
}
