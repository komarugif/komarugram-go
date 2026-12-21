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
	"flag"
	"fmt"
	"os"

	"komarugram/internal/testreport"
)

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
	rep, err := testreport.Read(os.Stdin, f)
	f.Close()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	failed := rep.Write(os.Stdout)
	fmt.Printf("the whole run is in %s\n", f.Name())
	if failed {
		os.Exit(1)
	}
}
