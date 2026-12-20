// SPDX-License-Identifier: Unlicense OR MIT

// Command test-failures reads the events of go test -json and tells what
// failed, each test with all it printed, so that nothing is lost to a tail
// or a grep of a long run:
//
//	go test -json [flags] [packages] | go run ./cmd/test-failures [-o file]
//
// It prints, for each test that failed, its package, its name and its own
// output; for a package that failed outside its tests (a panic in a
// goroutine, a timeout, a TestMain), the package's output; for a package
// that did not build, the compiler's; and lines that are not events, as
// go test prints when it cannot start. Last comes a line of counts. A
// parent test whose subtests failed is named, without repeating their
// output. The whole stream, events as they came, is kept in a file of the
// system's temporary directory, whose path the last line names, to read
// again rather than run again; -o names another. It exits 1 when something
// failed, 0 otherwise, so that it can end a script as go test would.
package main

import (
	"bufio"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
)

// event is one of test2json's (go doc test2json).
type event struct {
	Action, Package, Test, Output string
	// ImportPath names the package of a build event (build-output,
	// build-fail).
	ImportPath string
}

// key is a test of a package; a package's own output has no Test.
type key struct{ pkg, test string }

// report is what a stream of events tells.
type report struct {
	// output is what each test, and each package outside its tests,
	// printed; build what each package's build did.
	output map[key][]string
	build  map[string][]string
	// failed are the tests and packages that failed, in the order they did;
	// started the tests that ran, in order, and ended those that passed,
	// failed or were skipped: one that never ended was running when its
	// package died, and its output tells why.
	failed      []key
	started     []key
	ended       map[key]bool
	buildFailed []string
	// stray are the lines that were not events.
	stray        []string
	passed, fail int
}

func read(r io.Reader, raw io.Writer) (*report, error) {
	rep := &report{output: map[key][]string{}, build: map[string][]string{}, ended: map[key]bool{}}
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 1<<20), 64<<20)
	for sc.Scan() {
		line := sc.Text()
		if raw != nil {
			fmt.Fprintln(raw, line)
		}
		var e event
		if !strings.HasPrefix(line, "{") || json.Unmarshal([]byte(line), &e) != nil {
			rep.stray = append(rep.stray, line)
			continue
		}
		k := key{e.Package, e.Test}
		switch e.Action {
		case "run":
			rep.started = append(rep.started, k)
		case "pass", "fail", "skip":
			rep.ended[k] = true
		}
		switch e.Action {
		case "output":
			rep.output[k] = append(rep.output[k], e.Output)
		case "build-output":
			rep.build[e.ImportPath] = append(rep.build[e.ImportPath], e.Output)
		case "build-fail":
			rep.buildFailed = append(rep.buildFailed, e.ImportPath)
		case "fail":
			rep.failed = append(rep.failed, k)
			if e.Test == "" {
				rep.fail++
			}
		case "pass":
			if e.Test == "" {
				rep.passed++
			}
		}
	}
	return rep, sc.Err()
}

// write prints the report; it tells whether anything failed.
func (rep *report) write(w io.Writer) bool {
	failedTest := map[string]bool{}
	for _, k := range rep.failed {
		if k.test != "" {
			failedTest[k.pkg] = true
		}
	}
	for _, pkg := range rep.buildFailed {
		fmt.Fprintf(w, "=== build of %s failed\n", pkg)
		for _, line := range rep.build[pkg] {
			fmt.Fprint(w, line)
		}
	}
	for _, k := range rep.failed {
		if k.test == "" {
			if failedTest[k.pkg] {
				continue
			}
			// It failed outside its tests, as a panic in a goroutine or a
			// timeout ends them all: the tests it was running, which never
			// ended, and the package itself tell why.
			fmt.Fprintf(w, "=== %s failed outside its tests\n", k.pkg)
			for _, t := range rep.started {
				if t.pkg == k.pkg && !rep.ended[t] {
					fmt.Fprintf(w, "--- running %s\n", t.test)
					for _, line := range rep.output[t] {
						fmt.Fprint(w, line)
					}
				}
			}
			for _, line := range rep.output[k] {
				fmt.Fprint(w, line)
			}
			continue
		}
		// A parent's failure is its subtests': name it, and let them speak.
		parent := slices.ContainsFunc(rep.failed, func(o key) bool {
			return o.pkg == k.pkg && strings.HasPrefix(o.test, k.test+"/")
		})
		fmt.Fprintf(w, "=== %s %s failed\n", k.pkg, k.test)
		if parent {
			continue
		}
		for _, line := range rep.output[k] {
			fmt.Fprint(w, line)
		}
	}
	if len(rep.stray) > 0 {
		fmt.Fprintln(w, "=== not events")
		for _, line := range rep.stray {
			fmt.Fprintln(w, line)
		}
	}
	fmt.Fprintf(w, "%d packages passed, %d failed, %d did not build\n", rep.passed, rep.fail, len(rep.buildFailed))
	return rep.fail > 0 || len(rep.buildFailed) > 0 || len(rep.failed) > 0
}

func main() {
	out := flag.String("o", "", "keep the whole stream in this file, rather than in one of the system's temporary directory")
	flag.Parse()
	var f *os.File
	var err error
	if *out != "" {
		f, err = os.Create(*out)
	} else {
		f, err = os.CreateTemp("", "komarugram-test-*.json")
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	rep, err := read(os.Stdin, f)
	f.Close()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	failed := rep.write(os.Stdout)
	fmt.Printf("the whole run is in %s\n", f.Name())
	if failed {
		os.Exit(1)
	}
}
