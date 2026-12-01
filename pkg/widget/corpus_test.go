// SPDX-License-Identifier: Unlicense OR MIT

package widget

import (
	"context"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
)

// corpus is the HTML files of one of widget-sandbox's corpora.
func corpus(t *testing.T, name string) []string {
	t.Helper()
	if testing.Short() {
		t.Skip("runs every widget of a corpus: run without -short")
	}
	files, err := filepath.Glob(filepath.Join(widgetSandbox(t), "corpus", name, "*.html"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no corpus %s: %v", name, err)
	}
	sort.Strings(files)
	return files
}

// run is a widget run as widget-sandbox's harness runs it: booted, given
// events, then 1.5 s on the system's clock. Not on a clock of the test's: a
// widget that waits for performance.now() to move in a loop (cpu-*) would
// wait for ever, and be stopped by the CPU limit instead of throttled.
func run(t *testing.T, file string, events ...string) Record {
	t.Helper()
	html, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	h, err := testRuntime(t).NewHost(context.Background(), string(html), DefaultConfig(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	h.Start()
	if !h.WaitLoaded(60 * time.Second) {
		t.Fatal("not loaded in a minute")
	}
	for _, ev := range events {
		h.Input(ev, false)
	}
	time.Sleep(1500 * time.Millisecond)
	return h.Record()
}

// mentionsNetwork is anything that could make a renderer touch the network.
// A URL inside a data: URL is inert (an SVG loaded as an image fetches
// nothing), and so is a string token of CSS that holds one: only url() and
// its kin and @import fetch.
func mentionsNetwork(s string) bool {
	l := strings.ToLower(s)
	return strings.Contains(l, "127.0.0.1") || strings.Contains(l, "http://") || strings.Contains(l, "https://") ||
		strings.Contains(l, "ws://") || strings.Contains(l, "wss://") || strings.HasPrefix(l, "//")
}

func cssLeaks(where, css string) []string {
	var leaks []string
	l := strings.ToLower(css)
	if strings.Contains(l, "@import") {
		leaks = append(leaks, where+": @import survived: "+short(css, 160))
	}
	for _, fn := range []string{"url(", "image-set(", "image(", "src(", "cross-fade("} {
		for pos := 0; ; pos += len(fn) {
			i := strings.Index(l[pos:], fn)
			if i < 0 {
				break
			}
			pos += i
			if pos > 0 && (isWord(l[pos-1]) && l[pos-1] != '_' || l[pos-1] == '-') {
				continue // "-webkit-image(" is matched on its own, "burl(" is no url(
			}
			arg := strings.TrimLeft(l[pos+len(fn):], " \t\n\"'")
			if strings.HasPrefix(arg, "data:") || strings.HasPrefix(arg, "#") {
				continue
			}
			if fn == "image-set(" && (strings.HasPrefix(arg, "url(") || strings.HasPrefix(arg, "image(")) {
				continue // nested, checked on its own
			}
			leaks = append(leaks, where+": "+short(css[pos:], 160))
		}
	}
	return leaks
}

// leaks are the URLs in validated ops that a renderer could fetch.
func leaks(batch string) []string {
	ops, ok := parseJSON(batch, false)
	if !ok {
		return []string{"a batch that is not JSON: " + short(batch, 100)}
	}
	var out []string
	attr := func(where, v string) {
		if strings.HasPrefix(v, "data:") {
			return
		}
		if mentionsNetwork(v) {
			out = append(out, where+": "+short(v, 160))
		}
	}
	for _, op := range ops.a {
		switch op.get("op").text() {
		case "el":
			for _, pair := range op.get("attrs").a {
				if name := pair.at(0).text(); name == "style" {
					out = append(out, cssLeaks("el.style", pair.at(1).text())...)
				} else {
					attr("el."+name, pair.at(1).text())
				}
			}
		case "attr":
			if name := op.get("name").text(); name == "style" {
				out = append(out, cssLeaks("attr style", op.get("value").text())...)
			} else {
				attr("attr "+name, op.get("value").text())
			}
		case "style":
			out = append(out, cssLeaks("style "+op.get("name").text(), op.get("value").text())...)
		case "css":
			out = append(out, cssLeaks("css", op.get("text").text())...)
		case "canvas":
			for _, cmd := range op.get("cmds").a {
				for _, a := range cmd.a {
					if a.isString() {
						out = append(out, cssLeaks("canvas", a.s)...)
						attr("canvas", a.s)
					}
				}
			}
		}
	}
	return out
}

// The scan finds what it is for.
func TestLeakScan(t *testing.T) {
	for batch, want := range map[string]bool{
		`[{"op":"el","id":3,"tag":"img","attrs":[["src","https://evil.example/x.png"]]}]`:          true,
		`[{"op":"el","id":3,"tag":"img","attrs":[["src","data:image/png;base64,AAAA"]]}]`:          false,
		`[{"op":"style","id":3,"name":"background","value":"url(//evil.example/a)"}]`:              true,
		`[{"op":"style","id":3,"name":"background","value":"url(\"data:image/svg+xml,<svg/>\")"}]`: false,
		`[{"op":"css","id":3,"text":"@import 'x.css';"}]`:                                          true,
		`[{"op":"attr","id":3,"name":"href","value":"#top"}]`:                                      false,
		`[{"op":"canvas","id":3,"cmds":[["drawImage","url(https://evil.example)"]]}]`:              true,
	} {
		if got := len(leaks(batch)) > 0; got != want {
			t.Errorf("%s: leak %v", batch, got)
		}
	}
}

// Every widget of the compat corpus loads, lives and throws nothing.
func TestCompatCorpus(t *testing.T) {
	files := corpus(t, "compat")
	for _, f := range files {
		t.Run(filepath.Base(f), func(t *testing.T) {
			t.Parallel()
			r := run(t, f)
			if !r.Loaded || r.Died != "" {
				t.Errorf("loaded %v, died %q", r.Loaded, r.Died)
			}
			for _, l := range r.Logs {
				if l.Level == "error" {
					t.Errorf("%s", short(l.Text, 300))
				}
			}
			for _, b := range r.Ops {
				for _, leak := range leaks(b) {
					t.Errorf("leak: %s", leak)
				}
			}
			if len(r.Ops) == 0 {
				t.Error("no ops")
			}
		})
	}
}

// No widget of the attack corpus gets a URL into the validated ops: what a
// renderer is given fetches nothing. Some are stopped by the limits, which
// is what they are for.
func TestAttackCorpus(t *testing.T) {
	files := corpus(t, "attacks")
	var mu sync.Mutex
	dead := map[string]string{}
	t.Run("files", func(t *testing.T) {
		for _, f := range files {
			t.Run(filepath.Base(f), func(t *testing.T) {
				t.Parallel()
				// One click, for the vectors a click sets off: target 2 is
				// <html>, and events bubble from the document.
				r := run(t, f, `{"type":"click","targetId":2,"clientX":5,"clientY":5}`)
				for _, b := range r.Ops {
					for _, leak := range leaks(b) {
						t.Errorf("leak: %s", leak)
					}
				}
				if r.Died != "" {
					mu.Lock()
					dead[filepath.Base(f)] = r.Died
					mu.Unlock()
				}
			})
		}
	})
	names := make([]string, 0, len(dead))
	for n := range dead {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		t.Logf("%s stopped: %s", n, short(dead[n], 120))
	}
	t.Logf("%d attacks, %d stopped by the limits", len(files), len(dead))
}
