// SPDX-License-Identifier: Unlicense OR MIT

package widget

import (
	"math"
	"strconv"
)

// cpuBudget is the CPU quota of a widget, as widget-sandbox's four copies
// have it (cpu-budget.ts, CpuBudget.swift, CpuBudget.kt, cpu_budget.cpp) and
// its fixture checks (cpu-budget.json): a window of quotaWindowMs in ten
// buckets, of which a widget may spend quotaMs. Past it, tasks that can wait
// wait until the oldest busy bucket leaves the window: they are never dropped
// or killed. Events always run. Every task gets the whole slice of limitMs;
// what it spends past the quota is a debt, of one quota at most, that enters
// the window as its buckets leave.
//
// The engine keeps two (docs/decisions.md of widget-sandbox, "Strict limits
// from the start"): the script's time, and the host's own work for the
// widget, its layout queries and the modelled cost of the ops it sends
// (opsCostMs). A task that can wait waits while either is spent.
//
// Times are milliseconds on one clock. Pure: the engine decides before a task
// and records after it.
type cpuBudget struct {
	limitMs, quotaMs, windowMs, killAfterMs, bucketMs float64

	starts [cpuBuckets]float64
	ms     [cpuBuckets]float64
	// debtMs is time spent past the quota, not in the window yet.
	debtMs float64
	// settled is the last bucket the debt was settled at.
	settled                       float64
	throttledSince, lastThrottled float64
}

const cpuBuckets = 10

// Layout queries the host may answer in one task, whatever its slice, and
// how long they may block it in all.
const (
	queryLimit    = 128
	queryBudgetMs = 1000
)

// The modelled cost on the host's main thread of one op, and of one canvas
// command in it.
const (
	opCostMs            = 0.025
	canvasCommandCostMs = 0.002
)

func newCPUBudget(limitMs, quotaMs, windowMs, killAfterMs float64) *cpuBudget {
	b := &cpuBudget{limitMs: limitMs, quotaMs: quotaMs, windowMs: windowMs, killAfterMs: killAfterMs,
		bucketMs: max(1, windowMs/cpuBuckets), settled: math.Inf(-1), throttledSince: -1, lastThrottled: -1}
	for i := range b.starts {
		b.starts[i] = math.Inf(-1)
	}
	return b
}

// deferrable is whether tasks of kind may wait: boot, events and visibility
// always run.
func deferrable(kind string) bool {
	switch kind {
	case "timer", "frame", "viewport", "resize", "theme", "bridge":
		return true
	}
	return false
}

// queryLimitHit is whether a task that had queries answered, which blocked
// the host queryMs in all, is past the limit: "count", "time", or "" for
// none. Past either the task is interrupted and the widget stopped.
func queryLimitHit(queries int, queryMs float64) string {
	if queries > queryLimit {
		return "count"
	}
	if queryMs > queryBudgetMs {
		return "time"
	}
	return ""
}

// queryLimitReason is why a widget a task of kind stopped by queryLimitHit
// is stopped.
func queryLimitReason(hit, kind string) string {
	if hit == "count" {
		return "Layout query limit exceeded: more than " + strconv.Itoa(queryLimit) + " layout queries in one " + kind + " task"
	}
	return "Layout query limit exceeded: host queries blocked the renderer for more than " + strconv.Itoa(queryBudgetMs) + " ms in one " + kind + " task"
}

// opsCostMs is what a batch of ops with canvasCommands costs the host's main
// thread, by the model: deterministic, from what the widget sent.
func opsCostMs(ops, canvasCommands float64) float64 {
	return ops*opCostMs + canvasCommands*canvasCommandCostMs
}

// cpuDecision is to run a task with a slice of sliceMs, or to try it again
// at retryAt.
type cpuDecision struct {
	run              bool
	sliceMs, retryAt float64
}

// slot is bucket b's place, emptied when it still holds an older bucket.
func (c *cpuBudget) slot(b float64) int {
	i := int(math.Mod(math.Mod(b, cpuBuckets)+cpuBuckets, cpuBuckets))
	if start := b * c.bucketMs; c.starts[i] != start {
		c.starts[i] = start
		c.ms[i] = 0
	}
	return i
}

// windowAt is the time in the window that ends with bucket b.
func (c *cpuBudget) windowAt(b float64) float64 {
	oldest := (b - cpuBuckets + 1) * c.bucketMs
	sum := 0.0
	for i := range cpuBuckets {
		if c.starts[i] >= oldest {
			sum += c.ms[i]
		}
	}
	return sum
}

// settle moves the debt into the window, bucket by bucket since the last
// call, as the buckets that filled it leave.
func (c *cpuBudget) settle(now float64) {
	cur := math.Floor(now / c.bucketMs)
	if c.debtMs > 0 {
		// At most one quota: the window has room for all of it within one
		// window, for any residue of the arithmetic within two.
		last := min(cur, c.settled+2*cpuBuckets)
		for b := c.settled + 1; b <= last && c.debtMs > 0; b++ {
			if pay := min(c.debtMs, c.quotaMs-c.windowAt(b)); pay > 0 {
				c.ms[c.slot(b)] += pay
				c.debtMs -= pay
			}
		}
		if last < cur {
			c.debtMs = 0
		}
	}
	if cur > c.settled {
		c.settled = cur
	}
}

// record accounts cpuMs of the widget's time for a task that ended at now:
// into the window up to the quota, the rest into the debt.
func (c *cpuBudget) record(cpuMs, now float64) {
	c.settle(now)
	b := math.Floor(now / c.bucketMs)
	i := c.slot(b)
	if !(cpuMs > 0) { // NaN and negatives are ignored
		return
	}
	into := min(cpuMs, max(0, c.quotaMs-c.windowAt(b)-c.debtMs))
	c.ms[i] += into
	c.debtMs = min(c.quotaMs, c.debtMs+cpuMs-into)
}

// used is the time charged now: the window ending now and the debt.
func (c *cpuBudget) used(now float64) float64 {
	c.settle(now)
	return c.windowAt(math.Floor(now/c.bucketMs)) + c.debtMs
}

// decide is, before a task, whether it runs with the whole slice, or when to
// try it again.
func (c *cpuBudget) decide(kind string, now float64) cpuDecision {
	remaining := c.quotaMs - c.used(now)
	if !(deferrable(kind) && remaining <= 0) {
		return cpuDecision{run: true, sliceMs: c.limitMs}
	}
	// A stretch of throttling goes on while deferrals are at most one window apart.
	if c.throttledSince < 0 || now-c.lastThrottled > c.windowMs {
		c.throttledSince = now
	}
	c.lastThrottled = now
	oldestBusy := (math.Floor(now/c.bucketMs) - cpuBuckets + 1) * c.bucketMs
	oldest := math.Inf(1)
	for i := range cpuBuckets {
		if c.ms[i] > 0 && c.starts[i] >= oldestBusy && c.starts[i] < oldest {
			oldest = c.starts[i]
		}
	}
	retryAt := now + c.bucketMs
	if !math.IsInf(oldest, 1) {
		retryAt = oldest + c.windowMs
	}
	if retryAt <= now {
		retryAt = now + c.bucketMs
	}
	return cpuDecision{retryAt: retryAt}
}

// throttledFor is how long the stretch of throttling now has lasted, 0 out
// of one.
func (c *cpuBudget) throttledFor(now float64) float64 {
	if c.throttledSince < 0 || now-c.lastThrottled > c.windowMs {
		return 0
	}
	return now - c.throttledSince
}

// shouldKill is whether throttling has lasted killAfterMs (0: never).
func (c *cpuBudget) shouldKill(now float64) bool {
	return c.killAfterMs > 0 && c.throttledFor(now) >= c.killAfterMs
}
