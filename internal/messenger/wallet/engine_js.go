// SPDX-License-Identifier: Unlicense OR MIT

package wallet

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"syscall/js"
	"time"

	"komarugram/internal/messenger/wasmmodule"
	"komarugram/pkg/sandbox"
)

// In a browser each engine has a worker, web/wallet-worker.js, which runs
// nothing else and ends with the engine: the decoders' workers, which are
// given what strangers send, get neither the wallet's secrets nor a way to
// ask for them. The worker asks for what the engine's imports need by its
// reply to a call, and is given the answer by the next request, so nothing
// here is called from JavaScript and waited for, and an import may take as
// long as Telegram does. How the engine stands still meanwhile is told in
// the worker.

type (
	engineRuntime = *engineWorker
	engineModule  = *engineWorker
)

// moduleKept is how long the compiled module is kept after its last use: a
// transfer takes three engines, one after another.
const moduleKept = time.Minute

// compiledModules holds the module compiled last.
var compiledModules struct {
	sync.Mutex
	source wasmmodule.Module
	env    string
	module js.Value
	timer  *time.Timer
}

// compileModule compiles the engine's module. Load checks the module against
// its digest, and what is compiled is made here of the bytes it returned,
// with the cap on the memory written in: nothing is fetched or read again.
func compileModule(ctx context.Context, source wasmmodule.Module) (js.Value, error) {
	c := &compiledModules
	c.Lock()
	defer c.Unlock()
	env := os.Getenv(source.Env)
	if c.timer != nil {
		c.timer.Stop()
	}
	if !c.module.Truthy() || c.source != source || c.env != env {
		c.module = js.Undefined()
		code, err := source.Load(ctx)
		if err != nil {
			return js.Undefined(), fmt.Errorf("wallet: engine module: %w", err)
		}
		module, err := compile(code)
		if err != nil {
			return js.Undefined(), err
		}
		c.source, c.env, c.module = source, env, module
	}
	module := c.module
	c.timer = time.AfterFunc(moduleKept, func() {
		c.Lock()
		defer c.Unlock()
		c.module = js.Undefined()
	})
	return module, nil
}

func compile(code []byte) (js.Value, error) {
	code, err := sandbox.CapMemory(code, engineMemory)
	if err != nil {
		return js.Undefined(), fmt.Errorf("wallet: compile: %w", err)
	}
	type result struct {
		module js.Value
		err    error
	}
	done := make(chan result, 1)
	compiled := js.FuncOf(func(_ js.Value, args []js.Value) any {
		done <- result{module: args[0]}
		return nil
	})
	defer compiled.Release()
	failed := js.FuncOf(func(_ js.Value, args []js.Value) any {
		done <- result{err: errors.New("wallet: compile: " + args[0].Call("toString").String())}
		return nil
	})
	defer failed.Release()
	js.Global().Get("WebAssembly").Call("compile", jsBytes(code)).Call("then", compiled, failed)
	r := <-done
	return r.module, r.err
}

func jsBytes(b []byte) js.Value {
	array := js.Global().Get("Uint8Array").New(len(b))
	js.CopyBytesToJS(array, b)
	return array
}

func newEngine(ctx context.Context, host Host, source wasmmodule.Module) (*Engine, error) {
	if err := checkHost(host); err != nil {
		return nil, err
	}
	module, err := compileModule(ctx, source)
	if err != nil {
		return nil, err
	}
	worker, err := openWorker(module, engineSlow)
	if err != nil {
		return nil, err
	}
	e := &Engine{runtime: worker, module: worker, host: host}
	worker.host = map[string]func(context.Context, engineModule, []uint64){
		"host_statusless_http":          e.onHTTP,
		"host_secret_read":              e.onSecretRead,
		"host_secret_store":             e.onSecretStore,
		"host_secret_delete":            e.onSecretDelete,
		"host_journal_load":             e.onJournalLoad,
		"host_journal_compare_exchange": e.onJournalCompareExchange,
	}
	// Asked now, and kept: the host's answers go there, and the engine cannot
	// be asked while it waits for one.
	if _, err := e.scratch(); err != nil {
		_ = worker.Close(ctx)
		return nil, err
	}
	if err := e.start(ctx); err != nil {
		_ = worker.Close(ctx)
		return nil, err
	}
	return e, nil
}

// engineWorker is the worker of one engine, and the module in it. It takes
// one request at a time; the host's functions, which are called within a
// call, make requests of their own.
type engineWorker struct {
	worker  js.Value
	funcs   []js.Func
	replies chan js.Value
	// slow is how long the engine may compute without a word: the time it
	// waits for the host is the host's to limit.
	slow    time.Duration
	exports map[string]bool
	host    map[string]func(context.Context, engineModule, []uint64)
	// asking is set while the host answers the engine. scratch is where the
	// module's scratch buffer is, which the host asks for then.
	asking  bool
	scratch []uint64

	mu   sync.Mutex
	id   int
	dead error
}

var errEngineClosed = errors.New("wallet: the engine is closed")

func openWorker(module js.Value, slow time.Duration) (*engineWorker, error) {
	constructor := js.Global().Get("Worker")
	if !constructor.Truthy() {
		return nil, errors.New("wallet: the browser has no workers")
	}
	w := &engineWorker{slow: slow, replies: make(chan js.Value, 1), exports: map[string]bool{}}
	tell := func(reply js.Value) {
		select {
		case w.replies <- reply:
		default:
		}
	}
	onMessage := js.FuncOf(func(_ js.Value, args []js.Value) any {
		tell(args[0].Get("data"))
		return nil
	})
	// The file missing, or an error outside a request.
	onError := js.FuncOf(func(js.Value, []js.Value) any {
		tell(js.Undefined())
		return nil
	})
	w.funcs = []js.Func{onMessage, onError}
	w.worker = constructor.New("wallet-worker.js")
	w.worker.Set("onmessage", onMessage)
	w.worker.Set("onerror", onError)
	w.worker.Set("onmessageerror", onError)
	reply, err := w.request("open", map[string]any{"module": module})
	if err != nil {
		return nil, fmt.Errorf("wallet: instantiate: %w", err)
	}
	names := reply.Get("exports")
	for i := range names.Length() {
		w.exports[names.Index(i).String()] = true
	}
	return w, nil
}

// request makes one request and waits for its reply. An engine that failed
// or is silent for too long is ended, with all it held: every later request
// fails as this one did.
func (w *engineWorker) request(op string, message map[string]any, transfer ...any) (js.Value, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.dead != nil {
		return js.Undefined(), w.dead
	}
	w.id++
	message["op"], message["id"] = op, w.id
	w.worker.Call("postMessage", message, transfer)
	timeout := time.NewTimer(w.slow)
	defer timeout.Stop()
	select {
	case reply := <-w.replies:
		if reply.IsUndefined() || reply.Get("id").Int() != w.id {
			return js.Undefined(), w.end(errors.New("the engine's worker ended"))
		}
		if reason := reply.Get("error"); reason.Truthy() {
			return js.Undefined(), w.end(errors.New(reason.String()))
		}
		return reply, nil
	case <-timeout.C:
		return js.Undefined(), w.end(sandbox.ErrSlow)
	}
}

// end stops the worker, whatever it does, and answers why; mu is held.
func (w *engineWorker) end(why error) error {
	w.dead = why
	w.worker.Call("terminate")
	for _, f := range w.funcs {
		f.Release()
	}
	return why
}

// Close wipes the engine's memory and ends the worker.
func (w *engineWorker) Close(context.Context) error {
	_, _ = w.request("close", map[string]any{})
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.dead == nil {
		_ = w.end(errEngineClosed)
	}
	return nil
}

type engineFunction struct {
	worker *engineWorker
	name   string
}

func (w *engineWorker) ExportedFunction(name string) *engineFunction {
	if !w.exports[name] {
		return nil
	}
	return &engineFunction{w, name}
}

// Call runs an export to its end, with the host's answers to what it asks.
func (f *engineFunction) Call(ctx context.Context, args ...uint64) ([]uint64, error) {
	const scratch = "shim_scratch_ptr"
	w := f.worker
	if f.name == scratch && w.scratch != nil {
		return w.scratch, nil
	}
	if w.asking {
		return nil, errors.New("wallet: the host called into the engine")
	}
	values := make([]any, len(args))
	for i, x := range args {
		values[i] = uint32(x) // The exports take nothing wider.
	}
	reply, err := w.request("call", map[string]any{"name": f.name, "args": values})
	for err == nil {
		question := reply.Get("host")
		if !question.Truthy() {
			value := reply.Get("value")
			if value.IsUndefined() {
				return nil, nil
			}
			results := []uint64{uint64(value.Float())}
			if f.name == scratch {
				w.scratch = results
			}
			return results, nil
		}
		var answer uint32
		if answer, err = w.ask(ctx, question.String(), reply.Get("args")); err == nil {
			reply, err = w.request("answer", map[string]any{"value": answer})
		}
	}
	return nil, err
}

// ask has the host answer the engine. A panic of the host's fails the call,
// as it does in the desktop's sandbox.
func (w *engineWorker) ask(ctx context.Context, name string, args js.Value) (answer uint32, err error) {
	host := w.host[name]
	if host == nil {
		return 0, fmt.Errorf("the host has no %s", name)
	}
	stack := make([]uint64, max(1, args.Length()))
	for i := range args.Length() {
		stack[i] = uint64(args.Index(i).Float())
	}
	w.asking = true
	defer func() {
		w.asking = false
		if p := recover(); p != nil {
			err = fmt.Errorf("%s panicked: %v", name, p)
		}
		if err != nil {
			w.mu.Lock()
			defer w.mu.Unlock()
			if w.dead == nil {
				_ = w.end(err)
			}
		}
	}()
	host(ctx, w, stack)
	return uint32(stack[0]), nil
}

func (w *engineWorker) Memory() *engineWorker { return w }

// Read answers a copy, which the caller clears if it is secret.
func (w *engineWorker) Read(ptr, length uint32) ([]byte, bool) {
	reply, err := w.request("read", map[string]any{"at": ptr, "length": length})
	if err != nil {
		return nil, false
	}
	bytes := reply.Get("bytes")
	if bytes.IsUndefined() {
		return nil, false
	}
	b := make([]byte, length)
	ok := js.CopyBytesToGo(b, bytes) == len(b)
	bytes.Call("fill", 0)
	return b, ok
}

// Write hands the worker a copy, which leaves none on the page.
func (w *engineWorker) Write(ptr uint32, b []byte) bool {
	bytes := jsBytes(b)
	reply, err := w.request("write", map[string]any{"at": ptr, "bytes": bytes}, bytes.Get("buffer"))
	return err == nil && reply.Get("ok").Bool()
}

func wipeMemory(w engineModule, ptr, length uint32) {
	_, _ = w.request("wipe", map[string]any{"at": ptr, "length": length})
}
