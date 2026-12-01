// SPDX-License-Identifier: Unlicense OR MIT

package widget

import (
	"context"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

var shared struct {
	sync.Once
	rt  *Runtime
	err error
}

// testRuntime is a runtime the tests share: the engine compiles once for
// them all.
func testRuntime(t testing.TB) *Runtime {
	t.Helper()
	shared.Do(func() { shared.rt, shared.err = NewRuntime(context.Background()) })
	if shared.err != nil {
		t.Fatal(shared.err)
	}
	return shared.rt
}

// settled waits until the engine has nothing to do: its queue is empty and
// nothing runs.
func (e *Engine) settled() {
	e.mu.Lock()
	for (len(e.queue) > 0 || e.running) && !e.closed {
		e.idle.Wait()
	}
	e.mu.Unlock()
}

// testClock is a clock of the test's: it moves when the test moves it.
type testClock struct {
	mu     sync.Mutex
	now    time.Duration
	seq    int
	timers map[int]*testTimer
}

type testTimer struct {
	at time.Duration
	f  func()
}

func newTestClock() *testClock { return &testClock{timers: map[int]*testTimer{}} }

func (c *testClock) Now() time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *testClock) AfterFunc(d time.Duration, f func()) func() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.seq++
	id := c.seq
	c.timers[id] = &testTimer{c.now + max(d, 0), f}
	return func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		_, ok := c.timers[id]
		delete(c.timers, id)
		return ok
	}
}

// due takes the timers due by at, in order.
func (c *testClock) due(at time.Duration) []*testTimer {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []*testTimer
	for id, t := range c.timers {
		if t.at <= at {
			out = append(out, t)
			delete(c.timers, id)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].at < out[j].at })
	return out
}

func (c *testClock) next() (time.Duration, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	first, ok := time.Duration(0), false
	for _, t := range c.timers {
		if !ok || t.at < first {
			first, ok = t.at, true
		}
	}
	return first, ok
}

// advance moves the clock by d, firing what comes due on the way, and has
// the engine done with each before the next.
func (c *testClock) advance(e *Engine, d time.Duration) {
	e.settled()
	end := c.Now() + d
	for {
		at, ok := c.next()
		if !ok || at > end {
			break
		}
		c.mu.Lock()
		c.now = max(c.now, at)
		c.mu.Unlock()
		for _, t := range c.due(at) {
			t.f()
		}
		e.settled()
	}
	c.mu.Lock()
	c.now = end
	c.mu.Unlock()
	e.settled()
}

// widget is a widget under test on a clock of the test's.
type widget struct {
	*Host
	clock *testClock
}

func newWidget(t *testing.T, html string, configure ...func(*Config)) *widget {
	t.Helper()
	cfg := DefaultConfig()
	clock := newTestClock()
	cfg.Clock = clock
	for _, f := range configure {
		f(&cfg)
	}
	h, err := testRuntime(t).NewHost(context.Background(), html, cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(h.Close)
	w := &widget{h, clock}
	h.Start()
	if !h.WaitLoaded(30 * time.Second) {
		t.Fatal("the widget did not load")
	}
	h.engine.settled()
	return w
}

func (w *widget) advance(d time.Duration) { w.clock.advance(w.engine, d) }

func (w *widget) logs() []string {
	var out []string
	for _, l := range w.Record().Logs {
		out = append(out, l.Level+": "+l.Text)
	}
	return out
}

func (w *widget) hasLog(text string) bool {
	for _, l := range w.Record().Logs {
		if l.Text == text {
			return true
		}
	}
	return false
}

// A widget boots: its HTML becomes validated ops, its script runs, and its
// console reaches the host.
func TestBoot(t *testing.T) {
	w := newWidget(t, `<p id="x">hello</p><script>console.log("from " + document.getElementById("x").textContent)</script>`)
	r := w.Record()
	if r.Died != "" {
		t.Fatalf("died: %s", r.Died)
	}
	if !w.hasLog("from hello") {
		t.Errorf("logs: %q", w.logs())
	}
	ops := strings.Join(r.Ops, "")
	if !strings.Contains(ops, `"hello"`) || !strings.Contains(ops, `"tag":"p"`) {
		t.Errorf("ops: %.400s", ops)
	}
	t.Logf("%d batches, %d nodes, %+v, diags %v", len(r.Ops), r.Nodes, r.Stats, r.Diags)
}

// nodeID is the node id the shim gave the element of id attribute id, from
// the validated ops.
func (w *widget) nodeID(t *testing.T, id string) int {
	t.Helper()
	for _, b := range w.Record().Ops {
		ops, _ := parseJSON(b, false)
		for _, op := range ops.a {
			if op.get("op").text() != "el" {
				continue
			}
			for _, a := range op.get("attrs").a {
				if a.at(0).text() == "id" && a.at(1).text() == id {
					return op.get("id").intOr(0)
				}
			}
		}
	}
	t.Fatalf("no element #%s in the ops", id)
	return 0
}

// tap is a user's tap on the element, as a renderer reports one: trusted
// or not.
func (w *widget) tap(t *testing.T, id string, trusted bool) {
	t.Helper()
	target := strconv.Itoa(w.nodeID(t, id))
	for _, typ := range []string{"pointerdown", "pointerup", "click"} {
		w.Input(`{"type":"`+typ+`","targetId":`+target+`,"clientX":5,"clientY":5,"button":0,"detail":1,"pointerType":"mouse","isPrimary":true}`, trusted)
	}
	w.engine.settled()
}

// The host's functions and the shim's dispatcher are gone from the global
// object before the widget's code runs.
func TestHostFunctionsHidden(t *testing.T) {
	w := newWidget(t, `<script>console.log([typeof __host, typeof __hostBinary, typeof __twDispatch].join())</script>`)
	if !w.hasLog("undefined,undefined,undefined") {
		t.Errorf("logs: %q", w.logs())
	}
}

// Timers run by their times, and at one time in the order they were set.
func TestTimers(t *testing.T) {
	w := newWidget(t, `<script>
		setTimeout(() => console.log("20"), 20);
		setTimeout(() => console.log("10"), 10);
		setTimeout(() => console.log("0a"), 0);
		setTimeout(() => console.log("0b"), 0);
		const id = setTimeout(() => console.log("cleared"), 5);
		clearTimeout(id);
	</script>`)
	w.advance(50 * time.Millisecond)
	if got := strings.Join(w.logs(), "|"); got != "log: 0a|log: 0b|log: 10|log: 20" {
		t.Errorf("logs: %s", got)
	}
}

// Off screen a widget's timers tick at 1 Hz and it gets no frames; seen
// again, the frame it asked for is asked for.
func TestHidden(t *testing.T) {
	w := newWidget(t, `<script>
		let n = 0;
		setInterval(() => console.log("tick " + ++n), 10);
		requestAnimationFrame(() => console.log("frame"));
	</script>`, func(c *Config) { c.Hidden = true })
	if r := w.Record(); r.FrameRequests != 0 {
		t.Errorf("%d frames asked for while hidden", r.FrameRequests)
	}
	w.advance(900 * time.Millisecond)
	if len(w.logs()) != 0 {
		t.Fatalf("hidden, in 0.9 s: %q", w.logs())
	}
	w.advance(2200 * time.Millisecond)
	if n := len(w.logs()); n < 1 || n > 3 {
		t.Errorf("hidden, in 3.1 s %d ticks: %q", n, w.logs())
	}
	w.engine.SetVisible(true)
	w.advance(100 * time.Millisecond)
	r := w.Record()
	if r.FrameRequests != 1 {
		t.Errorf("%d frames asked for once seen", r.FrameRequests)
	}
	if n := len(r.Logs); n < 5 {
		t.Errorf("seen, %d ticks in all", n)
	}
}

// A script that never ends is stopped at its slice, and a widget that takes
// memory without end at its heap's limit: the widget is dead, the program
// lives.
func TestLimits(t *testing.T) {
	for name, c := range map[string]struct{ html, died string }{
		"a loop":   {`<script>for (;;) {}</script>`, "CPU limit exceeded: more than 500 ms of continuous execution (inline-script-1.js)"},
		"memory":   {`<script>const hold = []; for (;;) hold.push(new Array(100000).fill(1))</script>`, "Memory limit exceeded (8 MB)"},
		"an event": {`<button id="b">b</button><script>document.getElementById("b").onclick = () => { for (;;) {} }</script>`, "CPU limit exceeded: more than 500 ms of continuous execution (event)"},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWidget(t, c.html)
			if name == "an event" {
				w.tap(t, "b", true)
			}
			if !w.Wait(10*time.Second, func(r *Record) bool { return r.Died != "" }) || w.Record().Died != c.died {
				t.Errorf("died: %q", w.Record().Died)
			}
			if got := w.engine.Probe("1 + 1"); got != "ERROR no runtime" {
				t.Errorf("a dead widget answers %q", got)
			}
		})
	}
}

// A link opens only from a real tap on the widget seen, one per tap; what
// opens is the link checked.
func TestLinkNeedsATap(t *testing.T) {
	w := newWidget(t, `<button id="b">open</button><script>
		TelegramWidget.openLink("https://example.com/boot");
		document.getElementById("b").addEventListener("click", () => {
			TelegramWidget.openLink("https://example.com/é");
			TelegramWidget.openLink("https://example.com/second");
		});
	</script>`)
	if r := w.Record(); len(r.Actions) != 0 || !r.HasDiag("activation-blocked") {
		t.Fatalf("at boot: %+v", r.Actions)
	}
	w.tap(t, "b", false)
	if r := w.Record(); len(r.Actions) != 0 {
		t.Fatalf("an untrusted tap opened %+v", r.Actions)
	}
	w.tap(t, "b", true)
	r := w.Record()
	if len(r.Actions) != 1 || r.Actions[0].Kind != ActionOpenLink || r.Actions[0].URL != "https://example.com/%C3%A9" {
		t.Fatalf("a tap opened %+v", r.Actions)
	}
	w.engine.SetVisible(false)
	w.tap(t, "b", true)
	if r := w.Record(); len(r.Actions) != 1 {
		t.Errorf("a tap on a hidden widget opened %+v", r.Actions[1:])
	}
}

// A request goes out on a tap where the message allows them, one at a time,
// and its answer reaches the widget; without can_query none goes.
func TestRequest(t *testing.T) {
	const html = `<button id="b">ask</button><script>
		document.getElementById("b").addEventListener("click", () => {
			TelegramWidget.request("vote:1").then(a => console.log("result " + a.result), e => console.log("error " + e.code));
			TelegramWidget.request("vote:2").then(a => console.log("second " + a.result), e => console.log("second error " + e.code));
		});
	</script>`
	var respond []Responder
	w := newWidget(t, html, func(c *Config) { c.Message = Message{CanQuery: true, ChatType: "private"} })
	w.OnRequest = func(_ Request, rs Responder) { respond = append(respond, rs) }
	w.tap(t, "b", true)
	r := w.Record()
	if len(r.Requests) != 1 || r.Requests[0].Data != "vote:1" || len(respond) != 1 {
		t.Fatalf("requests %+v", r.Requests)
	}
	result := `{"score":3}`
	respond[0].Respond(Outcome{Answer: Answer{Result: &result}})
	respond[0].Respond(Outcome{Failure: Failed}) // once only
	w.advance(10 * time.Millisecond)
	if !w.hasLog(`result {"score":3}`) || !w.hasLog("second error BUSY") || w.hasLog("error FAILED") {
		t.Errorf("logs: %q", w.logs())
	}

	w = newWidget(t, html)
	w.tap(t, "b", true)
	w.advance(10 * time.Millisecond)
	if r := w.Record(); len(r.Requests) != 0 || !w.hasLog("error NOT_ALLOWED") {
		t.Errorf("without can_query: %+v, logs %q", r.Requests, w.logs())
	}
}

// Web Storage reaches the client at the end of the task that changed it, a
// lone surrogate as it was, and comes back as the client kept it.
func TestStorage(t *testing.T) {
	w := newWidget(t, `<script>
		console.log("was " + localStorage.getItem("k"));
		localStorage.setItem("k", "v\ud800");
	</script>`, func(c *Config) { c.Storage = Storage{Local: map[string]string{"k": "old"}} })
	r := w.Record()
	if !w.hasLog("was old") || len(r.StorageCommits) != 1 || r.StorageCommits[0].Area != "local" || r.StorageCommits[0].Values["k"] != "v\xED\xA0\x80" {
		t.Errorf("logs %q, commits %+v", w.logs(), r.StorageCommits)
	}
}

// Close stops a script that is running, without waiting for it.
func TestCloseStopsAScript(t *testing.T) {
	w := newWidget(t, `<button id="b">b</button><script>document.getElementById("b").onclick = () => { console.log("in"); for (;;) {} }</script>`)
	id := strconv.Itoa(w.nodeID(t, "b"))
	w.Input(`{"type":"click","targetId":`+id+`,"detail":1}`, false)
	if !w.Wait(5*time.Second, func(r *Record) bool { return len(r.Logs) > 0 && r.Logs[0].Text == "in" }) {
		t.Fatal("the handler did not run")
	}
	started := time.Now()
	w.Close()
	select {
	case <-w.engine.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("the engine ran on after Close")
	}
	if took := time.Since(started); took > 400*time.Millisecond {
		t.Errorf("Close took %v to stop the script", took)
	}
	if r := w.Record(); r.Died != "terminated" {
		t.Errorf("died: %q", r.Died)
	}
}
