// SPDX-License-Identifier: Unlicense OR MIT

//go:build ignore

// runwasi runs a WebAssembly program built for WASI as a command, under
// wazero as the client runs its modules: build.sh runs twidget's own tests
// with it (TESTS=1).
//
//	go run ./pkg/litehtml/build/runwasi.go [-dir dir] program.wasm [args...]
//
// The program sees its arguments, the clocks and sleeping, and the
// directory given, read-only, as its root: a path of the guest's apart
// would be made a Windows one by Git's sh. Its exit code is runwasi's.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/imports/wasi_snapshot_preview1"
	"github.com/tetratelabs/wazero/sys"
)

func main() {
	dir := flag.String("dir", "", "the directory the program reads as its root, read-only")
	flag.Parse()
	if flag.NArg() < 1 {
		fmt.Fprintln(os.Stderr, "usage: runwasi [-dir dir] program.wasm [args...]")
		os.Exit(2)
	}
	binary, err := os.ReadFile(flag.Arg(0))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	fs := wazero.NewFSConfig()
	if *dir != "" {
		fs = fs.WithReadOnlyDirMount(*dir, "/")
	}
	ctx := context.Background()
	r := wazero.NewRuntime(ctx)
	defer r.Close(ctx)
	wasi_snapshot_preview1.MustInstantiate(ctx, r)
	started := time.Now()
	compiled, err := r.CompileModule(ctx, binary)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	compiledIn := time.Since(started)
	config := wazero.NewModuleConfig().WithArgs(flag.Args()...).WithFSConfig(fs).
		WithStdout(os.Stdout).WithStderr(os.Stderr).
		WithSysWalltime().WithSysNanotime().WithSysNanosleep()
	started = time.Now()
	_, err = r.InstantiateModule(ctx, compiled, config)
	fmt.Fprintf(os.Stderr, "runwasi: compiled in %v, ran in %v\n", compiledIn.Round(time.Millisecond), time.Since(started).Round(time.Millisecond))
	var exit *sys.ExitError
	if errors.As(err, &exit) {
		os.Exit(int(exit.ExitCode()))
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
