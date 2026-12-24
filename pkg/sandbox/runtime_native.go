// SPDX-License-Identifier: Unlicense OR MIT

//go:build !js

package sandbox

import (
	"context"
	"crypto/sha256"
	"sync"
	"sync/atomic"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
	"github.com/tetratelabs/wazero/experimental"
	"github.com/tetratelabs/wazero/imports/wasi_snapshot_preview1"
)

// The decoders use the same small set of operations on either engine.
type CompiledModule = wazero.CompiledModule
type Module = api.Module
type Function = api.Function

func (r *Runtime) EnableWASI(ctx context.Context) error {
	_, err := wasi_snapshot_preview1.Instantiate(ctx, r.wazero)
	return err
}

func (r *Runtime) Open(ctx context.Context, compiled CompiledModule, start ...string) (Module, error) {
	config := wazero.NewModuleConfig().WithName("")
	if len(start) > 0 {
		config = config.WithStartFunctions(start...)
	}
	return r.Instantiate(ctx, compiled, config)
}

// Runtime is a wazero runtime set up to enforce Limits.
type Runtime struct {
	wazero wazero.Runtime
	limits Limits

	mu       sync.Mutex
	compiled []wazero.CompiledModule
}

// NewRuntime creates a wazero runtime that enforces l.
func NewRuntime(ctx context.Context, l Limits) (*Runtime, error) {
	var err error
	l, err = normalizeLimits(l)
	if err != nil {
		return nil, err
	}
	pages := l.Memory / pageSize
	var config wazero.RuntimeConfig
	if interpreted.Load() {
		// Several times slower: the time limit grows as much.
		config = wazero.NewRuntimeConfigInterpreter().WithMemoryLimitPages(uint32(pages))
		l.Slow *= interpreterSlowdown
	} else {
		// Every runtime has the same features, so they can share one cache:
		// wazero sets up a cache's compiler with the features of the first
		// runtime to use it.
		config = wazero.NewRuntimeConfig().WithMemoryLimitPages(uint32(pages)).WithCompilationCache(currentCache().wazero)
	}
	return &Runtime{wazero: wazero.NewRuntimeWithConfig(ctx, config), limits: l}, nil
}

// interpreted is set while the runtimes made run their modules in
// wazero's interpreter (Interpret).
var interpreted atomic.Bool

// interpreterSlowdown is how many times longer an operation may take in
// the interpreter than its Limits.Slow: decoders run there several times
// slower than compiled.
const interpreterSlowdown = 20

// Interpret has the runtimes made from now on run their modules in wazero's
// interpreter, which runs as Go code, rather than compile them to machine
// code, which runs on a stack of its own. The CPU profiler of Go on Windows
// cannot walk a thread stopped in such code, and the whole process dies
// (runtime.sigprof): the messenger interprets there while it profiles.
// Runtimes made before keep how they run.
func Interpret(on bool) { interpreted.Store(on) }

// Compiles reports whether modules run as machine code here, and not in the
// interpreter, over ten times slower: on a processor wazero has no compiler
// for, or where the system forbids a program to make code, as an Android may.
func Compiles() bool { return !interpreted.Load() && compiler() }

// compiler tries the compiler once: making its engine puts code of its own in
// executable memory, and panics where it cannot.
var compiler = sync.OnceValue(func() (ok bool) {
	defer func() { ok = recover() == nil }()
	ctx := context.Background()
	_ = wazero.NewRuntimeWithConfig(ctx, wazero.NewRuntimeConfigCompiler()).Close(ctx)
	return
})

// Wazero returns the underlying runtime, for setting up host modules.
// Modules must be compiled with CompileModule and sandboxes started with
// Instantiate, which is what charges them to the budget.
func (r *Runtime) Wazero() wazero.Runtime { return r.wazero }

// CompileModule compiles a module, or takes it from the cache. Close lets it
// go: with a shared cache, closing the runtime alone would keep its code in
// memory for the rest of the process.
func (r *Runtime) CompileModule(ctx context.Context, binary []byte) (wazero.CompiledModule, error) {
	compiled, err := func() (wazero.CompiledModule, error) {
		defer lockCompile(binary)()
		return r.wazero.CompileModule(ctx, binary)
	}()
	if err != nil {
		return nil, err
	}
	r.mu.Lock()
	r.compiled = append(r.compiled, compiled)
	r.mu.Unlock()
	return compiled, nil
}

// compiling holds a lock for each module compiled now, by the hash of its
// binary. wazero (1.12, and main of December 2026) shares a module it reads from its file cache with
// every runtime of the cache before it made the module's entries into its
// code (engine.getCompiledModule: addCompiledModuleToMemory, then
// compileEntryPreambles): a runtime that compiled the same module then took
// it from memory at once, and calling it ran into no entry, an index out
// of range in wazevo's moduleEngine.NewFunction. One compiling of a module
// at a time lets the next take it whole; modules apart compile together.
var compiling struct {
	sync.Mutex
	modules map[[sha256.Size]byte]*compileLock
}

type compileLock struct {
	sync.Mutex
	users int
}

// lockCompile waits for any compiling of binary to end, and returns what
// ends this one.
func lockCompile(binary []byte) (unlock func()) {
	key := sha256.Sum256(binary)
	compiling.Lock()
	if compiling.modules == nil {
		compiling.modules = map[[sha256.Size]byte]*compileLock{}
	}
	l := compiling.modules[key]
	if l == nil {
		l = &compileLock{}
		compiling.modules[key] = l
	}
	l.users++
	compiling.Unlock()
	l.Lock()
	return func() {
		l.Unlock()
		compiling.Lock()
		if l.users--; l.users == 0 {
			delete(compiling.modules, key)
		}
		compiling.Unlock()
	}
}

// Close tears down every sandbox of this runtime and lets its compiled
// modules go.
func (r *Runtime) Close(ctx context.Context) error {
	err := r.wazero.Close(ctx)
	r.mu.Lock()
	compiled := r.compiled
	r.compiled = nil
	r.mu.Unlock()
	for _, c := range compiled {
		_ = c.Close(ctx)
	}
	return err
}

// Instantiate starts a sandbox from compiled once the budget has room for the
// memory the module starts with.
func (r *Runtime) Instantiate(ctx context.Context, compiled wazero.CompiledModule, config wazero.ModuleConfig) (api.Module, error) {
	var initial uint64
	for _, memory := range compiled.ExportedMemories() {
		initial += uint64(memory.Min()) * pageSize
	}
	if !r.limits.Budget.fits(initial) {
		return nil, ErrBudget
	}
	// The allocator travels in the context; wazero reads it while creating the
	// module's memory, so this context need not outlive the call.
	ctx = experimental.WithMemoryAllocator(ctx, r.limits.Budget)
	return r.wazero.InstantiateModule(ctx, compiled, config)
}

// remember keeps how large a memory of a module grew, for the next one.
func (b *Budget) remember(max, size uint64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.grew == nil {
		b.grew = map[uint64]uint64{}
	}
	b.grew[max] = size
}

func (b *Budget) remembered(max uint64) uint64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.grew[max]
}

// Allocate implements experimental.MemoryAllocator.
func (b *Budget) Allocate(_, max uint64) experimental.LinearMemory {
	return &memory{budget: b, max: max}
}

// memory is a linear memory whose capacity is charged to a budget.
type memory struct {
	budget  *Budget
	buf     []byte
	max     uint64
	started bool
}

func (m *memory) Reallocate(size uint64) []byte {
	// Only the first call, which wazero makes for the initial memory, is forced.
	force := !m.started
	m.started = true
	if size > m.max {
		return nil
	}
	if size <= uint64(cap(m.buf)) {
		m.buf = m.buf[:size]
		return m.buf
	}

	// Grow by half again, so that page-by-page growth does not copy the whole
	// memory each time; fall back to the exact size when the budget is tight.
	old := uint64(cap(m.buf))
	grown := min(max(size, old+old/2), m.max)
	// A memory past a quarter of what the last one of its module grew to
	// is likely on its way there: it takes that at once. A decoder of
	// video grows to some 15 MB, and by halves it was allocated three
	// times over and copied twice, at each of its starts.
	if last := min(m.budget.remembered(m.max), m.max); !force && last > grown && size > last/4 && m.budget.take(last-old, false) {
		grown = last
	} else if !m.budget.take(grown-old, force) {
		if grown == size || !m.budget.take(size-old, false) {
			return nil
		}
		grown = size
	}
	buf := make([]byte, size, grown)
	copy(buf, m.buf)
	m.buf = buf
	return m.buf
}

func (m *memory) Free() {
	m.budget.release(uint64(cap(m.buf)))
	if m.started {
		m.budget.remember(m.max, uint64(len(m.buf)))
	}
	m.buf = nil
}
