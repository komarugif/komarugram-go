// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"math/rand/v2"
	"os"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"komarugram/pkg/program"
	"komarugram/pkg/unpack"
)

// inBubble is set while a render test draws in rendering's bubble.
var inBubble atomic.Bool

// rendering runs f, the part of a render test that draws, in a synctest
// bubble, so that two runs draw the same pixels and renders can be
// compared (cmd/render-all -compare). The bubble's clock starts at
// 2000-01-01 00:00 UTC, for time.Now in the UI and in the demo's data
// alike, and moves only while everything in the bubble waits: a frame's
// time, the dates the history shows and the phase of an animation are
// the same in every run. The local time is UTC, so that machines in
// other zones draw the same hours. settleBubble lets the work a frame
// started end before the next frame is drawn.
//
// Nothing in the bubble may wait on the world outside it: a goroutine
// reading a pipe or a socket stops its clock for good, and the test hangs
// until its timeout. So programs of the system (FFmpeg, players, browsers)
// are not looked for, as with the client's -no-integrations, and what
// they would draw is drawn as on a machine without them; the window's
// motion settings watch no D-Bus (motion.Unwatched). A render of what a
// program draws runs outside the bubble, and is not one to compare.
func rendering(t *testing.T, f func(t *testing.T)) {
	t.Helper()
	local := time.Local
	time.Local = time.UTC
	defer func() { time.Local = local }()
	// What the process keeps for good is made outside the bubbles: one made
	// in a bubble may not be used from the next, a subtest's (the zstd
	// decoder of the embedded modules waits on channels of its own).
	unpack.Zstd(nil)
	perm := coverPerm
	coverPerm = rand.New(rand.NewPCG(1, 2)).Perm
	defer func() { coverPerm = perm }()
	searching := program.Searching()
	program.SetSearching(false)
	defer program.SetSearching(searching)
	synctest.Test(t, func(t *testing.T) {
		inBubble.Store(true)
		defer inBubble.Store(false)
		// Last of the cleanups: the workers that stay while there is work
		// (code highlighting and formulas keep theirs two minutes idle)
		// end on the bubble's clock, which a sleep moves at once. A
		// goroutine still there after it is a leak, and the bubble panics.
		t.Cleanup(func() { time.Sleep(drainIdle) })
		f(t)
	})
}

// renderingWith is rendering for a test that checks what the user sees and
// also saves PNGs where env names: in the bubble only while env is set, as
// cmd/render-all sets it, and otherwise as a test of its own.
func renderingWith(t *testing.T, env string, f func(t *testing.T)) {
	t.Helper()
	if os.Getenv(env) == "" {
		f(t)
		return
	}
	rendering(t, f)
}

// renderingRun is t.Run of a subtest run by renderingWith.
func renderingRun(t *testing.T, name, env string, f func(t *testing.T)) {
	t.Helper()
	t.Run(name, func(t *testing.T) { renderingWith(t, env, f) })
}

// drainIdle is how long rendering's bubble waits at its end for the
// workers to go idle: longer than any of theirs.
const drainIdle = 10 * time.Minute

// settleBubble waits, in rendering's bubble, until every goroutine there waits
// on something of the bubble's: the images, pages and decodings a frame
// asked for are there for the next. Outside the bubble it does nothing.
func settleBubble() {
	if inBubble.Load() {
		synctest.Wait()
	}
}
