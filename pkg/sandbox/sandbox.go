// SPDX-License-Identifier: Unlicense OR MIT

// Package sandbox holds the limits every WebAssembly sandbox of this project
// runs under. The modules decode input that arrives from strangers, so a
// hostile file must not be able to take the client down or starve the rest of
// the system: a sandbox gets a memory cap of its own, a share of a budget it
// splits with its neighbours, and a time limit for every operation.
//
// Running out of memory is an error for that one sandbox: the module sees its
// memory.grow fail, which a C or Rust allocator turns into a failed allocation
// or an abort — a trap that wazero hands back as an error.
//
// In a browser the engine runs in dedicated workers (runtime_js.go).
// The following implementation details apply to native builds.
// Time is checked after the fact. wazero can interrupt a running call, but only
// by compiling a check into every loop and call, which made libvpx twice and
// tlottie five times slower. So a slow operation is allowed to finish, and then
// its sandbox is closed: an input that makes a decoder crawl costs one slow
// frame rather than every frame after it. An operation that never finishes is
// not caught; memory caps bound how much work libvpx can be given, but not
// what a Lottie file can ask of tlottie.
//
// A call holds the whole program while Go waits to collect garbage: compiled code
// has no point where it can be stopped. Calls are to be short, or their module made
// to come back to Go from its loops (Yielding).
//
// Runtimes share compiled code through a Cache: in memory, so that two
// decoders of one kind compile their module once, and on disk when the
// program sets a NewDiskCache, so that the next start does not compile it
// again. See cache.go for how the disk cache keeps out code it did not
// write.
package sandbox

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"komarugram/pkg/unpack"
)

const pageSize = 64 << 10

// Limits bounds what one runtime's sandboxes may take from the host.
type Limits struct {
	// Memory caps the linear memory of one sandbox, in bytes. It is rounded
	// down to whole 64 KiB pages.
	Memory uint64
	// Budget is shared by the sandboxes of every runtime given the same one.
	// A nil Budget gives the runtime a budget of its own, of DefaultBudget.
	Budget *Budget
	// Slow is how long one operation on a sandbox may take. An operation that
	// takes longer fails with ErrSlow, and its sandbox is closed.
	Slow time.Duration
	// PerFrame has Slow be the limit of an operation that a frame waits
	// for, as a picture of a sticker or a unit of sound: FrameSlow when the
	// runtime is made, whatever Slow says.
	PerFrame bool
}

func normalizeLimits(l Limits) (Limits, error) {
	pages := l.Memory / pageSize
	if pages == 0 || pages > 65536 {
		return Limits{}, fmt.Errorf("sandbox: memory limit %d is out of range", l.Memory)
	}
	if l.PerFrame {
		l.Slow = FrameSlow()
	}
	if l.Slow <= 0 {
		return Limits{}, fmt.Errorf("sandbox: time limit %v is out of range", l.Slow)
	}
	if l.Budget == nil {
		l.Budget = NewBudget(DefaultBudget)
	}
	return l, nil
}

// FrameSlow is the limit of an operation a frame waits for (Limits.PerFrame):
// 300 ms, and 600 ms while windows are drawn by a software rasterizer
// (SetSoftwareRendered). A machine that draws on the CPU is almost surely a
// virtual one, whose rasterizer takes much of the time the decoders need: a
// sticker's frame took 300 to 600 ms there, and at 250 ms the sticker was
// left blank.
func FrameSlow() time.Duration {
	if softwareRendered.Load() {
		return 600 * time.Millisecond
	}
	return 300 * time.Millisecond
}

// softwareRendered is set by SetSoftwareRendered.
var softwareRendered atomic.Bool

// SetSoftwareRendered tells that windows are drawn by a software rasterizer
// (llvmpipe, WARP), which FrameSlow allows longer for. Runtimes made before
// keep their limits.
func SetSoftwareRendered(on bool) { softwareRendered.Store(on) }

// DefaultBudget is the budget a runtime gets when its Limits name none.
const DefaultBudget = 256 << 20

// ErrBudget is returned when a new sandbox would not fit in the budget.
var ErrBudget = errors.New("sandbox: memory budget exhausted")

// ErrSlow is returned for an operation that took longer than Limits.Slow.
var ErrSlow = errors.New("sandbox: operation too slow")

// CompileZstdModule compiles a module embedded zstd-compressed, as the
// modules of this program are: unpacked for the compiling only, so that the
// program carries about a quarter of their size and keeps none of them
// unpacked.
func (r *Runtime) CompileZstdModule(ctx context.Context, zst []byte) (CompiledModule, error) {
	binary, err := unpack.Zstd(zst)
	if err != nil {
		return nil, err
	}
	return r.CompileModule(ctx, binary)
}

// Budget returns the budget this runtime's sandboxes draw on.
func (r *Runtime) Budget() *Budget { return r.limits.Budget }

// Check ends one operation on module, which began at started. An operation
// that took longer than the time limit closes module and fails with ErrSlow.
func (r *Runtime) Check(ctx context.Context, module Module, started time.Time) error {
	took := time.Since(started)
	if took <= r.limits.Slow {
		return nil
	}
	_ = module.Close(ctx)
	return fmt.Errorf("%w: took %v, limit %v", ErrSlow, took.Round(time.Microsecond), r.limits.Slow)
}

// Budget is a memory allowance shared by many sandboxes. Its zero value is
// not usable; create one with NewBudget.
type Budget struct {
	mu          sync.Mutex
	limit, used uint64
	// grew is how large the memory freed last grew, of the memories of
	// each module, which are told apart by the most they may hold.
	grew map[uint64]uint64
}

// NewBudget returns a budget of the given size in bytes.
func NewBudget(bytes uint64) *Budget {
	return &Budget{limit: bytes}
}

// Used reports how much of the budget the live sandboxes hold.
func (b *Budget) Used() uint64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.used
}

func (b *Budget) fits(n uint64) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.used+n <= b.limit
}

// take reserves n bytes. A forced reservation always succeeds: wazero cannot
// cope with a module's initial memory being refused, so that is checked
// before instantiation instead and granted here unconditionally.
func (b *Budget) take(n uint64, force bool) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !force && b.used+n > b.limit {
		return false
	}
	b.used += n
	return true
}

func (b *Budget) release(n uint64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.used -= min(n, b.used)
}
