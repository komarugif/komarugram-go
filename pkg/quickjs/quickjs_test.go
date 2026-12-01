// SPDX-License-Identifier: Unlicense OR MIT

package quickjs

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"komarugram/pkg/sandbox"
)

// testLimits are the defaults with a call short enough to wait for.
func testLimits() Limits {
	l := DefaultLimits
	l.Call = 100 * time.Millisecond
	return l
}

var shared struct {
	sync.Once
	runtime *Runtime
	err     error
}

// newTestContext starts a context of a runtime the tests share: the
// engine compiles once for them all.
func newTestContext(t testing.TB) *Context {
	t.Helper()
	ctx := context.Background()
	shared.Do(func() { shared.runtime, shared.err = NewRuntime(ctx, testLimits()) })
	if shared.err != nil {
		t.Fatal(shared.err)
	}
	return newContextOf(t, shared.runtime)
}

func newContextOf(t testing.TB, r *Runtime) *Context {
	t.Helper()
	ctx := context.Background()
	c, err := r.NewContext(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close(ctx) })
	return c
}

// newTestRuntime makes a runtime of limits of the test's own.
func newTestRuntime(t testing.TB, limits Limits) *Runtime {
	t.Helper()
	ctx := context.Background()
	r, err := NewRuntime(ctx, limits)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Close(ctx) })
	return r
}

func evalString(t testing.TB, c *Context, code string) string {
	t.Helper()
	v, err := c.Eval(context.Background(), "test.js", code)
	if err != nil {
		t.Fatalf("%s: %v", code, err)
	}
	if v.Kind != String {
		t.Fatalf("%s: kind %d, want a string", code, v.Kind)
	}
	return v.Text
}

// A script keeps its globals between calls, and answers with its string,
// its number, or nothing; its functions are called with strings.
func TestEvalAndCall(t *testing.T) {
	ctx := context.Background()
	c := newTestContext(t)
	if v, err := c.Eval(ctx, "init.js", `var count = 0; function add(a, b) { count += Number(a); return a + "+" + b + "=" + count; } 6 * 7`); err != nil || v.Kind != Number || v.Num != 42 {
		t.Fatalf("eval: %+v, %v", v, err)
	}
	if v, err := c.Call(ctx, "add", "2", "два\x00три"); err != nil || v.Text != "2+два\x00три=2" {
		t.Fatalf("call: %+v, %v", v, err)
	}
	if got := evalString(t, c, `String(count)`); got != "2" {
		t.Fatalf("count is %s after one call", got)
	}
	for _, code := range []string{`undefined`, `null`, `({a: 1})`, `true`, `add`} {
		if v, err := c.Eval(ctx, "", code); err != nil || v.Kind != Undefined {
			t.Errorf("%s: %+v, %v, want nothing", code, v, err)
		}
	}
	var thrown *Error
	if _, err := c.Call(ctx, "missing"); !errors.As(err, &thrown) {
		t.Fatalf("a call of no function: %v", err)
	}
	// More arguments than cross are dropped, not written past the buffer.
	if v, err := c.Call(ctx, "add", strings.Split(strings.Repeat("7 ", 40), " ")...); err != nil || !strings.HasPrefix(v.Text, "7+7=") {
		t.Fatalf("a call of 40 arguments: %+v, %v", v, err)
	}
}

// A function kept is called after the script has lost it, as the glue
// hides its dispatcher from a widget.
func TestCapture(t *testing.T) {
	ctx := context.Background()
	c := newTestContext(t)
	if _, err := c.Eval(ctx, "", `globalThis.dispatch = function (kind, arg) { return kind + ":" + arg; }`); err != nil {
		t.Fatal(err)
	}
	if ok, err := c.Capture(ctx, "dispatch"); err != nil || !ok {
		t.Fatalf("capture: %v, %v", ok, err)
	}
	if ok, err := c.Capture(ctx, "nothing"); err != nil || ok {
		t.Fatalf("capture of no function: %v, %v", ok, err)
	}
	if _, err := c.Eval(ctx, "", `delete globalThis.dispatch; globalThis.dispatch = () => "the widget's"`); err != nil {
		t.Fatal(err)
	}
	if v, err := c.Call(ctx, "dispatch", "tick", "1"); err != nil || v.Text != "tick:1" {
		t.Fatalf("call of the kept function: %+v, %v", v, err)
	}
}

// A script's calls reach the host with their arguments as text, and get
// every kind of value back; the host's error is thrown in the script.
func TestHostFunctions(t *testing.T) {
	ctx := context.Background()
	c := newTestContext(t)
	var got [][]string
	err := c.Register(ctx, "__host", func(_ context.Context, args []string) (Value, error) {
		got = append(got, args)
		switch args[0] {
		case "string":
			return StringValue("ответ\x00x"), nil
		case "number":
			return NumberValue(-0.5), nil
		case "null":
			return NullValue(), nil
		case "bytes":
			return BytesValue([]byte{1, 2, 0, 255}), nil
		case "empty":
			return BytesValue(nil), nil
		case "fail":
			return Value{}, errors.New("no such thing")
		}
		return Value{}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Register(ctx, "__second", func(context.Context, []string) (Value, error) { return StringValue("second"), nil }); err != nil {
		t.Fatal(err)
	}
	for code, want := range map[string]string{
		`__host("string")`:                        "ответ\x00x",
		`String(__host("number"))`:                "-0.5",
		`String(__host("null"))`:                  "null",
		`String(__host("other"))`:                 "undefined",
		`String(new Uint8Array(__host("bytes")))`: "1,2,0,255",
		`String(__host("empty") instanceof ArrayBuffer) + __host("empty").byteLength`: "true0",
		`try { __host("fail") } catch (e) { e.name + ": " + e.message }`:              "TypeError: no such thing",
		`__second()`: "second",
	} {
		if s := evalString(t, c, code); s != want {
			t.Errorf("%s = %q, want %q", code, s, want)
		}
	}
	got = nil
	if _, err := c.Eval(ctx, "", `__host("args", 42, -7.25, 1e21, "текст\0", {a: 1}, null, undefined, true, NaN)`); err != nil {
		t.Fatal(err)
	}
	want := []string{"args", "42", "-7.25", "1e+21", "текст\x00", "", "", "", "", "nan"}
	if len(got) != 1 || strings.Join(got[0], "|") != strings.Join(want, "|") {
		t.Fatalf("arguments %q, want %q", got, want)
	}
	got = nil
	if _, err := c.Eval(ctx, "", `__host(...new Array(40).fill("x"))`); err != nil || len(got) != 1 || len(got[0]) != maxArgs {
		t.Fatalf("a call of 40 arguments: %v, %d reached the host", err, len(got[0]))
	}
}

// What promises queue waits for RunJob, a job at a time, and a job's
// exception is its error.
func TestJobs(t *testing.T) {
	ctx := context.Background()
	c := newTestContext(t)
	if _, err := c.Eval(ctx, "", `var log = ""; Promise.resolve().then(() => { log += "a"; }).then(() => { log += "b"; }); log += "0"`); err != nil {
		t.Fatal(err)
	}
	if s := evalString(t, c, `log`); s != "0" {
		t.Fatalf("jobs ran before they were asked to: %q", s)
	}
	if pending, err := c.JobPending(ctx); err != nil || !pending {
		t.Fatalf("pending: %v, %v", pending, err)
	}
	ran := 0
	for {
		ok, err := c.RunJob(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if !ok {
			break
		}
		ran++
	}
	if s := evalString(t, c, `log`); s != "0ab" || ran < 2 {
		t.Fatalf("after %d jobs the log is %q", ran, s)
	}
	if pending, _ := c.JobPending(ctx); pending {
		t.Fatal("a job is pending after the queue was run")
	}
	if _, err := c.Eval(ctx, "", `Promise.resolve().then(() => { for (;;) {} })`); err != nil {
		t.Fatal(err)
	}
	if ok, err := c.RunJob(ctx); !ok || !errors.Is(err, ErrInterrupted) {
		t.Fatalf("a job that loops: %v, %v", ok, err)
	}
}

// An exception is told with its name, its message and where it was thrown.
func TestErrors(t *testing.T) {
	ctx := context.Background()
	c := newTestContext(t)
	var thrown *Error
	_, err := c.Eval(ctx, "widget.js", "function f() {\n  throw new RangeError('too far');\n}\nf()")
	if !errors.As(err, &thrown) || !strings.HasPrefix(thrown.Message, "RangeError: too far\n") || !strings.Contains(thrown.Message, "widget.js:2") {
		t.Fatalf("a thrown error: %v", err)
	}
	if _, err := c.Eval(ctx, "", `throw "просто строка"`); !errors.As(err, &thrown) || thrown.Message != "просто строка" {
		t.Fatalf("a thrown string: %v", err)
	}
	if _, err := c.Eval(ctx, "bad.js", `let = = 1`); !errors.As(err, &thrown) || !strings.HasPrefix(thrown.Message, "SyntaxError: ") {
		t.Fatalf("a syntax error: %v", err)
	}
	// The script chooses what an exception says of itself, and how much.
	_, err = c.Eval(ctx, "", `throw { get name() { throw 1 }, message: "x".repeat(1 << 20), get stack() { return {} } }`)
	if !errors.As(err, &thrown) || len(thrown.Message) > maxErrorText {
		t.Fatalf("an exception of the script's making: %.80v", err)
	}
	if s := evalString(t, c, `"alive"`); s != "alive" {
		t.Fatal(s)
	}
}

// A script has the language and nothing of the system's.
func TestNothingToReach(t *testing.T) {
	ctx := context.Background()
	c := newTestContext(t)
	got := evalString(t, c, `["require", "std", "os", "process", "fetch", "WebAssembly", "console", "print", "scriptArgs", "gc", "navigator"].filter(n => typeof globalThis[n] !== "undefined").join()`)
	if got != "" {
		t.Errorf("the global object has %s", got)
	}
	if _, err := c.Eval(ctx, "", `var imported = "pending"; import("fs").then(() => { imported = "yes" }, () => { imported = "no" })`); err != nil {
		t.Fatal(err)
	}
	for {
		if ok, err := c.RunJob(ctx); err != nil || !ok {
			break
		}
	}
	if s := evalString(t, c, `imported`); s != "no" {
		t.Errorf("import() of a module: %s", s)
	}
	if _, err := c.EvalModule(ctx, "m.js", `import x from "other"; globalThis.loaded = 1`); err == nil {
		t.Error("a module imported another")
	}
	if _, err := c.EvalModule(ctx, "m.js", `globalThis.loaded = typeof import.meta`); err != nil {
		t.Errorf("a module of its own: %v", err)
	}
}

// A script that never ends is stopped at its deadline, whatever it loops
// in, cannot catch that, and its context answers after.
func TestLoopIsInterrupted(t *testing.T) {
	ctx := context.Background()
	for name, code := range map[string]string{
		"a loop":               `for (;;) {}`,
		"a loop that catches":  `for (;;) { try { for (;;) {} } catch (e) {} finally { for (;;) {} } }`,
		"a recursion":          `function f() { try { f() } catch (e) { f() } } f()`,
		"a regular expression": `/^(a+)+$/.test("a".repeat(40) + "b")`,
		"a sort":               `new Array(20000).fill(0).map((_, i) => i).sort((a, b) => { for (let i = 0; i < 1000; i++); return b - a })`,
		"a promise":            `new Promise(() => { for (;;) {} })`,
		"a getter":             `({ get x() { for (;;) {} } }).x`,
		"JSON":                 `JSON.stringify({ toJSON() { for (;;) {} } })`,
	} {
		t.Run(name, func(t *testing.T) {
			c := newTestContext(t)
			started := time.Now()
			_, err := c.Eval(ctx, "", code)
			took := time.Since(started)
			if !errors.Is(err, ErrInterrupted) {
				t.Fatalf("after %v: %v", took, err)
			}
			if limit := testLimits().Call; took < limit || took > limit+time.Second {
				t.Errorf("stopped after %v, the deadline is %v", took, limit)
			}
			if s := evalString(t, c, `"alive"`); s != "alive" {
				t.Fatal(s)
			}
		})
	}
}

// A task of many calls has one deadline, set for them all.
func TestSetDeadline(t *testing.T) {
	ctx := context.Background()
	c := newTestContext(t)
	// Each call is well within a deadline of its own. The task's is set for
	// several calls, by what one takes on this machine, timed under a
	// deadline far away: a fixed 30 ms was less than one call of 200,000
	// steps on Windows on a Ryzen 7 7735HS (45 ms, over 100 under load).
	const spin = `for (let i = 0; i < 50000; i++) {}`
	c.SetDeadline(time.Now().Add(time.Minute))
	started := time.Now()
	if _, err := c.Eval(ctx, "", spin); err != nil {
		t.Fatal(err)
	}
	limit := 5 * time.Since(started)
	c.SetDeadline(time.Now().Add(limit))
	started = time.Now()
	var err error
	calls := 0
	for ; err == nil && calls < 100000; calls++ {
		_, err = c.Eval(ctx, "", spin)
	}
	if took := time.Since(started); !errors.Is(err, ErrInterrupted) || calls < 2 || took > limit+time.Second {
		t.Fatalf("%d calls under a deadline of %v took %v: %v", calls, limit, took, err)
	}
	c.SetDeadline(time.Time{})
	if _, err := c.Eval(ctx, "", spin); err != nil {
		t.Fatalf("a call of its own deadline: %v", err)
	}
}

// What a host function waits for is not the script's time, once the
// function says so.
func TestExtend(t *testing.T) {
	ctx := context.Background()
	c := newTestContext(t)
	wait := 2 * testLimits().Call
	extend := true
	if err := c.Register(ctx, "wait", func(context.Context, []string) (Value, error) {
		time.Sleep(wait)
		if extend {
			c.Extend(wait)
		}
		return Value{}, nil
	}); err != nil {
		t.Fatal(err)
	}
	// The loop after the wait makes the engine ask.
	const code = `wait(); for (let i = 0; i < 100000; i++) {} "done"`
	if s := evalString(t, c, code); s != "done" {
		t.Fatal(s)
	}
	extend = false
	if _, err := c.Eval(ctx, "", code); !errors.Is(err, ErrInterrupted) {
		t.Fatalf("a wait not taken off the script's time: %v", err)
	}
}

// Interrupt stops a script from another goroutine, long before its
// deadline, and the calls after it until a deadline is set again.
func TestInterruptFromOutside(t *testing.T) {
	ctx := context.Background()
	c := newTestContext(t)
	c.SetDeadline(time.Now().Add(time.Minute))
	running := make(chan struct{})
	if err := c.Register(ctx, "started", func(context.Context, []string) (Value, error) {
		close(running)
		return Value{}, nil
	}); err != nil {
		t.Fatal(err)
	}
	go func() {
		<-running
		c.Interrupt()
	}()
	started := time.Now()
	_, err := c.Eval(ctx, "", `started(); for (;;) {}`)
	if took := time.Since(started); !errors.Is(err, ErrInterrupted) || took > 10*time.Second {
		t.Fatalf("after %v: %v", took, err)
	}
	if _, err := c.Eval(ctx, "", `for (let i = 0; i < 100000; i++) {}`); !errors.Is(err, ErrInterrupted) {
		t.Fatalf("a call after the interrupt: %v", err)
	}
	c.SetDeadline(time.Time{})
	if s := evalString(t, c, `"alive"`); s != "alive" {
		t.Fatal(s)
	}
}

// Close does not wait for a script that is running: it stops it, and the
// context is closed behind it.
func TestCloseDoesNotWait(t *testing.T) {
	ctx := context.Background()
	c := newTestContext(t)
	c.SetDeadline(time.Now().Add(time.Minute))
	running := make(chan struct{})
	if err := c.Register(ctx, "started", func(context.Context, []string) (Value, error) {
		close(running)
		return Value{}, nil
	}); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := c.Eval(ctx, "", `started(); for (;;) {}`)
		done <- err
	}()
	<-running
	started := time.Now()
	if err := c.Close(ctx); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(started); took > 50*time.Millisecond {
		t.Errorf("Close waited %v for the script", took)
	}
	select {
	case err := <-done:
		if !errors.Is(err, ErrInterrupted) {
			t.Fatalf("the call that ran: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the script ran on after Close")
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		_, err := c.Eval(ctx, "", `1`)
		if errors.Is(err, ErrClosed) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("a call after Close: %v", err)
		}
		time.Sleep(time.Millisecond)
	}
	if err := c.Close(ctx); err != nil {
		t.Fatalf("Close again: %v", err)
	}
}

// A script that takes memory without end fails at the heap's limit, cannot
// catch that, and its context answers after, with the memory given back.
func TestOutOfMemory(t *testing.T) {
	ctx := context.Background()
	for name, code := range map[string]string{
		"arrays":          `var hold = []; for (;;) hold.push(new Array(1000).fill(hold.length))`,
		"a string":        `var s = "x"; for (;;) s += s`,
		"a buffer":        `new ArrayBuffer(64 << 20)`,
		"what it catches": `var hold = []; for (;;) { try { for (;;) hold.push(new Array(1000).fill(1)) } catch (e) { hold.push(e) } }`,
	} {
		t.Run(name, func(t *testing.T) {
			c := newTestContext(t)
			c.SetDeadline(time.Now().Add(time.Minute))
			_, err := c.Eval(ctx, "", code)
			if name == "a string" || name == "a buffer" {
				// One allocation refused is a RangeError or the heap's limit:
				// either way an error, and no more memory.
				if err == nil {
					t.Fatal("no error")
				}
			} else if !errors.Is(err, ErrOutOfMemory) {
				t.Fatalf("%v", err)
			}
			if held, err := c.Memory(ctx); err != nil || held > testLimits().Heap {
				t.Fatalf("the heap holds %d bytes of %d: %v", held, testLimits().Heap, err)
			}
			if _, err := c.Eval(ctx, "", `hold = s = null`); err != nil {
				t.Fatalf("a call after: %v", err)
			}
			if s := evalString(t, c, `"alive"`); s != "alive" {
				t.Fatal(s)
			}
		})
	}
}

// The memory of the instance is capped apart from the heap: a heap allowed
// more than the instance has ends in the same error, not in a trap.
func TestInstanceMemoryCap(t *testing.T) {
	ctx := context.Background()
	limits := testLimits()
	limits.Memory = 8 << 20
	limits.Heap = 64 << 20
	limits.Call = time.Minute
	c := newContextOf(t, newTestRuntime(t, limits))
	if _, err := c.Eval(ctx, "", `var hold = []; for (;;) hold.push(new Array(1000).fill(hold.length))`); !errors.Is(err, ErrOutOfMemory) {
		t.Fatalf("%v", err)
	}
	if s := evalString(t, c, `hold = null; "alive"`); s != "alive" {
		t.Fatal(s)
	}
}

// Recursion without end is the script's own error, and its context
// answers after. In wazero's interpreter, which the client runs modules in
// only while it profiles on Windows, the interpreter's own stack of 2000
// calls ends first: a trap, and the context is closed, not the program.
func TestStackOverflow(t *testing.T) {
	ctx := context.Background()
	scripts := map[string]string{
		"functions":            `function f(n) { return f(n + 1) + 1 } f(0)`,
		"builtins":             `function f() { return [1].map(f) } f()`,
		"getters":              `var o = { get x() { return this.x } }; o.x`,
		"a parser":             `eval("(".repeat(100000) + ")".repeat(100000))`,
		"a regular expression": `new RegExp("(".repeat(50000) + ")".repeat(50000)).test("")`,
		"toString":             `var o = { toString() { return String(o) } }; String(o)`,
	}
	run := func(t *testing.T, r *Runtime, compiled bool) {
		for name, code := range scripts {
			c := newContextOf(t, r)
			c.SetDeadline(time.Now().Add(time.Minute))
			_, err := c.Eval(ctx, "", code)
			var thrown *Error
			if !errors.As(err, &thrown) {
				if compiled || !errors.Is(err, ErrCrashed) {
					t.Errorf("%s: %v", name, err)
				}
				continue
			}
			if s := evalString(t, c, `"alive"`); s != "alive" {
				t.Errorf("%s: %s", name, s)
			}
		}
	}
	t.Run("compiled", func(t *testing.T) { run(t, newTestRuntime(t, testLimits()), true) })
	t.Run("interpreted", func(t *testing.T) {
		sandbox.Interpret(true)
		defer sandbox.Interpret(false)
		run(t, newTestRuntime(t, testLimits()), false)
	})
}

// The engine asks about its deadline every ten thousand loops and calls
// of the script, not by the clock: a script whose every step is a long
// builtin runs far past it. Such a call ends its context once it took
// longer than Limits.Slow.
func TestSlowCallEndsTheContext(t *testing.T) {
	ctx := context.Background()
	limits := testLimits()
	limits.Call = 10 * time.Millisecond
	limits.Slow = 50 * time.Millisecond
	c := newContextOf(t, newTestRuntime(t, limits))
	_, err := c.Eval(ctx, "", `var a = new Array(300000).fill("x"); for (let i = 0; i < 60; i++) a.join("")`)
	if !errors.Is(err, ErrCrashed) || !errors.Is(err, sandbox.ErrSlow) {
		t.Fatalf("%v", err)
	}
	if _, err := c.Eval(ctx, "", `1`); !errors.Is(err, ErrCrashed) {
		t.Fatalf("a call after: %v", err)
	}
}

// A panic of a host function ends the context, not the program, and the
// script goes no further.
func TestHostFunctionPanic(t *testing.T) {
	ctx := context.Background()
	c := newTestContext(t)
	if err := c.Register(ctx, "boom", func(context.Context, []string) (Value, error) { panic("the glue's bug") }); err != nil {
		t.Fatal(err)
	}
	_, err := c.Eval(ctx, "", `var after = 0; try { boom() } catch (e) {} for (;;) after++`)
	if !errors.Is(err, ErrCrashed) || !strings.Contains(err.Error(), "the glue's bug") {
		t.Fatalf("%v", err)
	}
	if _, err := c.Eval(ctx, "", `1`); !errors.Is(err, ErrCrashed) {
		t.Fatalf("a call after: %v", err)
	}
}

// A script is compiled into the container the bundles ship in, and run
// from it in another context; a container of another source is refused.
func TestBytecode(t *testing.T) {
	ctx := context.Background()
	source := []byte("globalThis.answer = function () {\n  return 'from bytecode';\n};\nfunction fail() { throw new Error('here'); }\n'evaluated'")
	blob, err := newTestContext(t).Compile(ctx, "bundle.js", source)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(blob, []byte("TWQB")) {
		t.Fatalf("the container begins with %q", blob[:min(len(blob), 4)])
	}
	c := newTestContext(t)
	if v, err := c.EvalBytecode(ctx, blob, source); err != nil || v.Text != "evaluated" {
		t.Fatalf("from bytecode: %+v, %v", v, err)
	}
	if v, err := c.Call(ctx, "answer"); err != nil || v.Text != "from bytecode" {
		t.Fatalf("%+v, %v", v, err)
	}
	// The lines of a stack trace are kept; the source is not.
	var thrown *Error
	if _, err := c.Call(ctx, "fail"); !errors.As(err, &thrown) || !strings.Contains(thrown.Message, "bundle.js:4") {
		t.Fatalf("a stack trace from bytecode: %v", err)
	}
	if s := evalString(t, c, `String(answer)`); strings.Contains(s, "from bytecode") {
		t.Errorf("the source came with the bytecode: %s", s)
	}
	fresh := newTestContext(t)
	for name, bad := range map[string][2][]byte{
		"another source":   {blob, append([]byte("//"), source...)},
		"a source as long": {blob, bytes.ToUpper(source)},
		"no container":     {source, source},
		"a short one":      {blob[:10], source},
		"another version":  {append([]byte("TWQB\x02"), blob[5:]...), source},
		"nothing":          {nil, nil},
	} {
		if _, err := fresh.EvalBytecode(ctx, bad[0], bad[1]); !errors.As(err, &thrown) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if s := evalString(t, fresh, `typeof answer`); s != "undefined" {
		t.Errorf("a container refused ran: answer is %s", s)
	}
	if _, err := newTestContext(t).Compile(ctx, "bad.js", []byte("let = = 1")); !errors.As(err, &thrown) {
		t.Errorf("compiling a syntax error: %v", err)
	}
}

// widgetJS is where Telegram's bundles are: KOMARUGRAM_WIDGET_JS, or the
// clone of Telegram Desktop in the repository's root (AGENTS.md, "Telegram
// sources"). They are not in the repository yet.
func widgetJS(t testing.TB) string {
	t.Helper()
	dir := os.Getenv("KOMARUGRAM_WIDGET_JS")
	if dir == "" {
		dir = filepath.Join("..", "..", "tdesktop", "Telegram", "ThirdParty", "widget-sandbox", "packages", "desktop", "WidgetJS")
	}
	if _, err := os.Stat(filepath.Join(dir, "sandbox-bundle.qbc")); err != nil {
		t.Skip("no bundles of widget-sandbox: set KOMARUGRAM_WIDGET_JS to its packages/desktop/WidgetJS")
	}
	return dir
}

// Telegram's bundles run from the bytecode they ship with, under the
// limits of a widget, and this engine compiles them to the same bytes: it
// is the engine they were made for.
func TestTelegramBundles(t *testing.T) {
	ctx := context.Background()
	dir := widgetJS(t)
	read := func(name string) []byte {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	for _, name := range []string{"validator-bundle", "sandbox-bundle"} {
		t.Run(name, func(t *testing.T) {
			source, blob := read(name+".js"), read(name+".qbc")
			c := newTestContext(t)
			c.SetDeadline(time.Now().Add(time.Minute))
			// The bundles call these as they load.
			for _, fn := range []string{"__host", "__hostBinary", "__diag"} {
				if err := c.Register(ctx, fn, func(context.Context, []string) (Value, error) { return Value{}, nil }); err != nil {
					t.Fatal(err)
				}
			}
			started := time.Now()
			if _, err := c.EvalBytecode(ctx, blob, source); err != nil {
				t.Fatalf("from bytecode: %v", err)
			}
			took := time.Since(started)
			held, err := c.Memory(ctx)
			if err != nil {
				t.Fatal(err)
			}
			t.Logf("%d KB of bytecode in %v, a heap of %d KB, an instance of %d KB", len(blob)>>10, took.Round(time.Millisecond), held>>10, c.module.Memory().Size()>>10)
			if held > testLimits().Heap/2 {
				t.Errorf("the bundle alone holds %d bytes of a heap of %d", held, testLimits().Heap)
			}
			compiled, err := newTestContext(t).Compile(ctx, name+".js", source)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(compiled, blob) {
				t.Errorf("compiled here the bundle is %d bytes, not the %d shipped, or differs in them", len(compiled), len(blob))
			}
		})
	}
}

// BenchmarkNewContext is what a widget pays for an engine of its own.
func BenchmarkNewContext(b *testing.B) {
	ctx := context.Background()
	newTestContext(b)
	for b.Loop() {
		c, err := shared.runtime.NewContext(ctx)
		if err != nil {
			b.Fatal(err)
		}
		c.Close(ctx)
	}
}

// BenchmarkSandboxBundle is a widget's engine with Telegram's DOM loaded.
func BenchmarkSandboxBundle(b *testing.B) {
	ctx := context.Background()
	dir := widgetJS(b)
	source, _ := os.ReadFile(filepath.Join(dir, "sandbox-bundle.js"))
	blob, _ := os.ReadFile(filepath.Join(dir, "sandbox-bundle.qbc"))
	newTestContext(b)
	run := func(b *testing.B, load func(c *Context) error) {
		for b.Loop() {
			c, err := shared.runtime.NewContext(ctx)
			if err != nil {
				b.Fatal(err)
			}
			c.SetDeadline(time.Now().Add(time.Minute))
			for _, fn := range []string{"__host", "__hostBinary"} {
				c.Register(ctx, fn, func(context.Context, []string) (Value, error) { return Value{}, nil })
			}
			if err := load(c); err != nil {
				b.Fatal(err)
			}
			c.Close(ctx)
		}
	}
	b.Run("bytecode", func(b *testing.B) {
		run(b, func(c *Context) error { _, err := c.EvalBytecode(ctx, blob, source); return err })
	})
	b.Run("source", func(b *testing.B) {
		code := string(source)
		run(b, func(c *Context) error { _, err := c.Eval(ctx, "sandbox-bundle.js", code); return err })
	})
}

// BenchmarkLoop is the interpreter's speed, and what asking the host about
// the deadline costs it.
func BenchmarkLoop(b *testing.B) {
	ctx := context.Background()
	c := newTestContext(b)
	c.SetDeadline(time.Now().Add(time.Hour))
	if _, err := c.Eval(ctx, "", `function spin() { let s = 0; for (let i = 0; i < 1000000; i++) s += i % 7; return String(s) }`); err != nil {
		b.Fatal(err)
	}
	for b.Loop() {
		if _, err := c.Call(ctx, "spin"); err != nil {
			b.Fatal(err)
		}
	}
}
