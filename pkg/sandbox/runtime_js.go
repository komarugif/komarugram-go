// SPDX-License-Identifier: Unlicense OR MIT

package sandbox

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"strconv"
	"sync"
	"syscall/js"
)

// Runtime owns the browser instances created by one decoder. The compiled
// WebAssembly.Module is cloned into workers without copying its bytecode.
type Runtime struct {
	limits Limits
	mu     sync.Mutex
	live   map[Module]bool
	reader func(context.Context) (io.ReaderAt, int64)
}

type CompiledModule = *compiledModule
type compiledModule struct {
	code    js.Value
	exports map[string]bool
	initial uint64
}

func (c *compiledModule) ExportedFunctions() map[string]bool { return c.exports }

type Module = *instance
type Function = *function
type function struct {
	m    Module
	name string
}

type instance struct {
	runtime  *Runtime
	compiled CompiledModule
	mu       sync.Mutex
	remote   js.Value
	reader   js.Func
	size     uint64
	closed   bool
}

func NewRuntime(ctx context.Context, l Limits) (*Runtime, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	l, err := normalizeLimits(l)
	if err != nil {
		return nil, err
	}
	return &Runtime{limits: l, live: make(map[Module]bool)}, nil
}

// The browser has no profiling mode that requires an interpreter.
func Interpret(bool) {}

// Compiles is true: the browser compiles its modules itself.
func Compiles() bool { return true }

// decoder.js supplies the closed set of libc imports used by the codecs.
func (r *Runtime) EnableWASI(ctx context.Context) error { return ctx.Err() }

// SetReader binds the range source for dr_libs at instance creation.
func (r *Runtime) SetReader(reader func(context.Context) (io.ReaderAt, int64)) { r.reader = reader }

// Decoder modules define their own memory. Supplying an imported memory
// would leave memory.grow unbounded. Cap the single wasm32 memory section
// before compilation, retaining any stricter maximum in the original.
func capMemory(src []byte, pages uint64) ([]byte, uint64, error) {
	invalid := errors.New("sandbox: invalid or unsupported wasm memory")
	if len(src) < 8 {
		return nil, 0, invalid
	}
	for pos := 8; pos < len(src); {
		id := src[pos]
		pos++
		size, n := binary.Uvarint(src[pos:])
		if n <= 0 || size > uint64(len(src)-pos-n) {
			return nil, 0, invalid
		}
		end := pos + n + int(size)
		if id != 5 {
			pos = end
			continue
		}
		body := src[pos+n : end]
		if len(body) < 3 || body[0] != 1 || body[1] > 1 {
			return nil, 0, invalid
		}
		initial, k := binary.Uvarint(body[2:])
		if k <= 0 || initial > pages {
			return nil, 0, invalid
		}
		rest := body[2+k:]
		if body[1] == 1 {
			maxPages, j := binary.Uvarint(rest)
			if j <= 0 || j != len(rest) || maxPages < initial {
				return nil, 0, invalid
			}
			pages = min(pages, maxPages)
		} else if len(rest) != 0 {
			return nil, 0, invalid
		}
		section := binary.AppendUvarint([]byte{1, 1}, initial)
		section = binary.AppendUvarint(section, pages)
		out := make([]byte, 0, len(src)+5)
		out = append(out, src[:pos]...)
		out = binary.AppendUvarint(out, uint64(len(section)))
		out = append(out, section...)
		return append(out, src[end:]...), initial * pageSize, nil
	}
	return src, 0, nil
}

func typed(b []byte) js.Value {
	a := js.Global().Get("Uint8Array").New(len(b))
	js.CopyBytesToJS(a, b)
	return a
}

// Settle from a fresh JS turn. Never block a syscall/js callback waiting
// for the browser to dispatch its own message.
func await(p js.Value) (js.Value, error) {
	type result struct {
		v   js.Value
		err error
	}
	done := make(chan result, 1)
	ok := js.FuncOf(func(_ js.Value, a []js.Value) any { done <- result{v: a[0]}; return nil })
	fail := js.FuncOf(func(_ js.Value, a []js.Value) any {
		err := errors.New(a[0].String())
		if err.Error() == "decoder timeout" {
			err = ErrSlow
		}
		done <- result{err: err}
		return nil
	})
	defer ok.Release()
	defer fail.Release()
	p.Call("then", ok, fail)
	res := <-done
	return res.v, res.err
}

func (r *Runtime) CompileModule(ctx context.Context, src []byte) (CompiledModule, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	data, initial, err := capMemory(src, min(r.limits.Memory, r.Budget().limit)/pageSize)
	if err != nil {
		return nil, err
	}
	wasm := js.Global().Get("WebAssembly")
	code, err := await(wasm.Call("compile", typed(data)))
	if err != nil {
		return nil, err
	}
	exports := make(map[string]bool)
	list := wasm.Get("Module").Call("exports", code)
	for i := 0; i < list.Length(); i++ {
		e := list.Index(i)
		if e.Get("kind").String() == "function" {
			exports[e.Get("name").String()] = true
		}
	}
	return &compiledModule{code, exports, initial}, nil
}

// Provide bytes from this decoder's ReaderAt only. A JSPI read may wait
// on Telegram, so start the I/O after returning control to the page.
func fileReader(file io.ReaderAt, size int64) js.Func {
	return js.FuncOf(func(_ js.Value, a []js.Value) any {
		offset, n, reply := int64(a[0].Float()), a[1].Int(), a[2]
		go func() {
			if offset < 0 || n < 0 {
				reply.Invoke(nil)
				return
			}
			buf := make([]byte, min(int64(n), max(0, size-offset), 1<<20))
			if len(buf) > 0 {
				count, err := file.ReadAt(buf, offset)
				if count == 0 && err != nil {
					reply.Invoke(nil)
					return
				}
				buf = buf[:count]
			}
			reply.Invoke(typed(buf))
		}()
		return nil
	})
}

func (r *Runtime) Open(ctx context.Context, c CompiledModule, start ...string) (Module, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	bridge := js.Global().Get("decoderSandbox")
	if !bridge.Truthy() {
		return nil, errors.New("sandbox: missing web/sandbox.js")
	}
	m := &instance{runtime: r, compiled: c}
	var read, file any
	if r.reader != nil {
		source, size := r.reader(ctx)
		if source == nil || size < 0 {
			return nil, errors.New("sandbox: missing audio source")
		}
		if js.Global().Get("WebAssembly").Get("Suspending").Truthy() {
			m.reader = fileReader(source, size)
			read = m.reader
		} else {
			if size > 8<<20 {
				return nil, errors.New("sandbox: streaming audio requires WebAssembly.Suspending")
			}
			buf := make([]byte, size)
			if _, err := io.ReadFull(io.NewSectionReader(source, 0, size), buf); err != nil {
				return nil, err
			}
			file = typed(buf)
		}
	}
	if !r.Budget().take(c.initial, false) {
		m.reader.Release()
		return nil, ErrBudget
	}
	m.size = c.initial
	names := make([]any, len(start))
	for i, s := range start {
		names[i] = s
	}
	remote, err := await(bridge.Call("open", c.code, max(1, r.limits.Slow.Milliseconds()), names, read, file))
	if err != nil {
		r.Budget().release(m.size)
		m.reader.Release()
		return nil, err
	}
	m.remote = remote
	r.mu.Lock()
	if r.live == nil {
		err = errors.New("sandbox: runtime closed")
	} else if !m.account(remote) {
		err = ErrBudget
	} else {
		r.live[m] = true
	}
	r.mu.Unlock()
	if err != nil {
		m.Close(ctx)
		return nil, err
	}
	return m, nil
}

func (r *Runtime) Close(ctx context.Context) error {
	r.mu.Lock()
	live := r.live
	r.live = nil
	r.mu.Unlock()
	for m := range live {
		m.Close(ctx)
	}
	return nil
}

func (m *instance) Close(ctx context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return nil
	}
	m.closed = true
	m.runtime.mu.Lock()
	delete(m.runtime.live, m)
	m.runtime.mu.Unlock()
	_, err := await(m.remote.Call("close"))
	m.reader.Release()
	m.runtime.Budget().release(m.size)
	m.size = 0
	return err
}

// Charge memory growth on return from the worker. The module maximum
// applies inside the call, even before the shared budget is reconciled.
func (m *instance) account(response js.Value) bool {
	size := uint64(response.Get("size").Float())
	if size < m.size || !m.runtime.Budget().take(size-m.size, false) {
		return false
	}
	m.size = size
	return true
}

func (m *instance) Memory() Module { return m }

func (m *instance) Size() uint32 {
	m.mu.Lock()
	defer m.mu.Unlock()
	return uint32(m.size)
}

func (m *instance) Write(at uint32, b []byte) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed || uint64(at)+uint64(len(b)) > m.size {
		return false
	}
	_, err := await(m.remote.Call("write", at, typed(b)))
	return err == nil
}

func (m *instance) Read(at, n uint32) ([]byte, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed || uint64(at)+uint64(n) > m.size {
		return nil, false
	}
	res, err := await(m.remote.Call("read", at, n))
	if err != nil {
		return nil, false
	}
	out := make([]byte, n)
	return out, js.CopyBytesToGo(out, res.Get("bytes")) == len(out)
}

func (m *instance) ExportedFunction(name string) Function {
	if !m.compiled.exports[name] {
		return nil
	}
	return &function{m, name}
}

func (f *function) Call(ctx context.Context, args ...uint64) ([]uint64, error) {
	values := make([]any, len(args))
	for i, x := range args {
		if x > 1<<53-1 {
			values[i] = strconv.FormatUint(x, 10)
		} else {
			values[i] = float64(x)
		}
	}
	res, err := f.m.Request(ctx, "call", f.name, values)
	if err != nil {
		return nil, err
	}
	v := res.Get("value")
	if v.IsUndefined() {
		return nil, nil
	}
	if v.Type() == js.TypeString {
		n, err := strconv.ParseUint(v.String(), 10, 64)
		return []uint64{n}, err
	}
	return []uint64{uint64(v.Float())}, nil
}

// Request runs one operation in the worker. Bulk operations avoid a
// separate trip through the page for every property of a decoded frame.
func (m *instance) Request(ctx context.Context, op string, args ...any) (js.Value, error) {
	if err := ctx.Err(); err != nil {
		return js.Undefined(), err
	}
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return js.Undefined(), errors.New("sandbox: closed module")
	}
	res, err := await(m.remote.Call(op, args...))
	if err == nil && !m.account(res) {
		err = ErrBudget
	}
	m.mu.Unlock()
	if err != nil {
		m.Close(ctx)
	}
	return res, err
}

// PCM decodes one packet (or reads one block from a file) in a single
// worker request. The worker checks the codec's count before copying.
func (m *instance) PCM(ctx context.Context, codec string, handle uint64, packet []byte, input, output uint64, limit, channels int) ([]byte, error) {
	var data js.Value
	if packet != nil {
		data = typed(packet)
	}
	res, err := m.Request(ctx, "pcm", codec, handle, data, input, output, limit, channels)
	if err != nil {
		return nil, err
	}
	bytes := res.Get("bytes")
	if bytes.IsUndefined() {
		return nil, nil
	}
	n := bytes.Length()
	if n > 2*limit*channels || n%2 != 0 {
		return nil, errors.New("sandbox: invalid PCM length")
	}
	raw := make([]byte, n)
	js.CopyBytesToGo(raw, bytes)
	return raw, nil
}
