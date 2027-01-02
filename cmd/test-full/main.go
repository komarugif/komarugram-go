// SPDX-License-Identifier: Unlicense OR MIT

// Command test-full runs the tests as they run before a push (AGENTS.md,
// "Tests"): every package, without -short, with what the integration
// tests need, and tells what failed as cmd/test-failures does:
//
//	go run ./cmd/test-full [-short] [-run regexp] [-timeout d] [-o file] [packages]
//
// The packages are ./internal/... ./cmd/... ./pkg/... ./assets unless
// named. Before the tests it makes ready, without asking:
//
//   - the WebAssembly modules the decoders' and the wallet's tests load
//     (internal/messenger/wasmmodule: AVCDec, AACDec, LangID, TinyASR,
//     TinyTranslate, GramWallet),
//     from the commits the client pins, checked against their SHA-256,
//     unpacked once into the cache directory's komarugram-go-test and
//     named to the tests by their variables; a variable already set is
//     left as it is;
//   - FFmpeg and ffprobe, when the system has neither on its PATH: a
//     static build of BtbN/FFmpeg-Builds (release "latest", the n9.1
//     line, GPL), checked against that release's checksums.sha256,
//     unpacked once into the same directory and put first on the tests'
//     PATH. BtbN builds for Linux and Windows on amd64 and arm64; on
//     other systems the tests that need FFmpeg skip themselves, and this
//     says so before they run.
//
// What it made ready is listed first; then each failed test with all it
// printed, the tests a dying package was running and the builds that
// failed, a line of counts, and the file that keeps the whole stream of
// events. It exits 1 when something failed or could not be made ready.
package main

import (
	"archive/zip"
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"komarugram/internal/messenger/wasmmodule"
	"komarugram/internal/testreport"
	"komarugram/pkg/program"
)

// The FFmpeg builds: BtbN's release "latest", rebuilt every day, of a
// release line that changes only by its fixes.
const (
	ffmpegRelease = "https://github.com/BtbN/FFmpeg-Builds/releases/download/latest/"
	ffmpegLine    = "n9.1"
	ffmpegVersion = "9.1"
)

var defaultPackages = []string{"./internal/...", "./cmd/...", "./pkg/...", "./assets"}

func main() {
	short := flag.Bool("short", false, "pass -short: the tests run between commits")
	run := flag.String("run", "", "pass -run: only the tests matching it")
	timeout := flag.Duration("timeout", 30*time.Minute, "the timeout of each package's tests")
	out := flag.String("o", "", "keep the whole stream of events in this file, rather than in one of the system's temporary directory")
	flag.Parse()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	env, ok := prepare(ctx)
	args := []string{"test", "-json", "-count=1", "-timeout", timeout.String()}
	if *short {
		args = append(args, "-short")
	}
	if *run != "" {
		args = append(args, "-run", *run)
	}
	packages := flag.Args()
	if len(packages) == 0 {
		packages = defaultPackages
	}
	args = append(args, packages...)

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
	cmd := program.CommandContext(ctx, "go", args...)
	cmd.Env = env
	r, w := io.Pipe()
	cmd.Stdout, cmd.Stderr = w, w
	done := make(chan error, 1)
	go func() {
		err := cmd.Run()
		w.Close()
		done <- err
	}()
	rep, err := testreport.Read(r, f)
	f.Close()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	runErr := <-done
	failed := rep.Write(os.Stdout)
	fmt.Printf("the whole run is in %s\n", f.Name())
	// go test fails too when what failed is not an event, as when it
	// cannot start: the lines above tell it.
	if failed || !ok || runErr != nil {
		os.Exit(1)
	}
}

// prepare makes ready what the integration tests need and returns the
// environment to run them in; ok is false when something needed could not
// be made ready, as it says.
func prepare(ctx context.Context) (env []string, ok bool) {
	ok = true
	env = os.Environ()
	cache, err := os.UserCacheDir()
	if err != nil {
		fmt.Printf("ready: no cache directory (%v): nothing fetched\n", err)
		return env, false
	}
	dir := filepath.Join(cache, "komarugram-go-test")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		fmt.Printf("ready: %v: nothing fetched\n", err)
		return env, false
	}
	for _, m := range []wasmmodule.Module{wasmmodule.AVCDec, wasmmodule.AACDec, wasmmodule.LangID, wasmmodule.TinyASR, wasmmodule.TinyTranslate, wasmmodule.GramWallet} {
		if v := os.Getenv(m.Env); v != "" {
			fmt.Printf("ready: %s from %s=%s\n", m.Name, m.Env, v)
			continue
		}
		path, err := module(ctx, dir, m)
		if err != nil {
			fmt.Printf("ready: %s: %v: its tests will fail or skip\n", m.Name, err)
			ok = false
			continue
		}
		fmt.Printf("ready: %s in %s\n", m.Name, path)
		env = append(env, m.Env+"="+path)
	}
	bin, note, err := ffmpeg(ctx, dir)
	switch {
	case err != nil:
		fmt.Printf("ready: FFmpeg: %v: the tests that need it skip themselves\n", err)
		ok = false
	case bin != "":
		fmt.Printf("ready: FFmpeg and ffprobe %s in %s\n", note, bin)
		env = withPath(env, bin)
	default:
		fmt.Printf("ready: FFmpeg %s\n", note)
	}
	return env, ok
}

// module writes m, unpacked, into dir once, from the client's cache of
// modules or a download checked against its SHA-256, and returns its path.
func module(ctx context.Context, dir string, m wasmmodule.Module) (string, error) {
	path := filepath.Join(dir, m.Name+"-"+m.SHA256[:16]+".wasm")
	if _, err := os.Stat(path); err == nil {
		return path, nil
	}
	b, err := m.Load(ctx)
	if err != nil {
		return "", err
	}
	return path, writeFile(path, b)
}

// writeFile writes b to path through a temporary file, so that a run
// stopped halfway leaves no file that looks whole.
func writeFile(path string, b []byte) error {
	tmp := path + ".part"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// ffmpeg returns a directory with ffmpeg and ffprobe to put first on the
// PATH, made from BtbN's build once, or "" when the system has both, with a
// note of where they come from.
func ffmpeg(ctx context.Context, dir string) (bin, note string, err error) {
	a, errA := program.LookPath("ffmpeg")
	_, errB := program.LookPath("ffprobe")
	if errA == nil && errB == nil {
		return "", "from the system (" + a + ")", nil
	}
	platform, ext := btbnPlatform()
	if platform == "" {
		// Nothing to fetch: not a failure of the run, which says so.
		return "", fmt.Sprintf("is not on the PATH, and BtbN builds none for %s/%s: the tests that need it skip themselves", runtime.GOOS, runtime.GOARCH), nil
	}
	name := "ffmpeg-" + ffmpegLine + "-latest-" + platform + "-gpl-" + ffmpegVersion
	target := filepath.Join(dir, name)
	if bin, err := findBin(target); err == nil {
		return bin, ffmpegLine + " of BtbN, fetched before", nil
	}
	sums, err := fetch(ctx, ffmpegRelease+"checksums.sha256")
	if err != nil {
		return "", "", err
	}
	want := checksum(string(sums), name+ext)
	if want == "" {
		return "", "", fmt.Errorf("%s is not in BtbN's checksums.sha256: its builds changed", name+ext)
	}
	fmt.Printf("ready: fetching %s from BtbN/FFmpeg-Builds…\n", name+ext)
	archive := filepath.Join(dir, name+ext+".part")
	defer os.Remove(archive)
	if err := download(ctx, ffmpegRelease+name+ext, archive, want); err != nil {
		return "", "", err
	}
	tmp := target + ".part"
	os.RemoveAll(tmp)
	defer os.RemoveAll(tmp)
	if err := os.MkdirAll(tmp, 0o755); err != nil {
		return "", "", err
	}
	if ext == ".zip" {
		err = unzip(archive, tmp)
	} else {
		// No xz in the standard library: the system's tar has it.
		var b []byte
		b, err = program.CommandContext(ctx, "tar", "-xJf", archive, "-C", tmp).CombinedOutput()
		if err != nil {
			err = fmt.Errorf("tar: %v: %s", err, strings.TrimSpace(string(b)))
		}
	}
	if err != nil {
		return "", "", err
	}
	os.RemoveAll(target)
	if err := os.Rename(tmp, target); err != nil {
		return "", "", err
	}
	bin, err = findBin(target)
	return bin, ffmpegLine + " of BtbN, fetched now", err
}

// btbnPlatform is BtbN's name of this system and the extension of its
// archives, "" where BtbN builds none.
func btbnPlatform() (string, string) {
	switch runtime.GOOS + "/" + runtime.GOARCH {
	case "linux/amd64":
		return "linux64", ".tar.xz"
	case "linux/arm64":
		return "linuxarm64", ".tar.xz"
	case "windows/amd64":
		return "win64", ".zip"
	case "windows/arm64":
		return "winarm64", ".zip"
	}
	return "", ""
}

// findBin finds the directory under root that holds ffmpeg and ffprobe.
func findBin(root string) (string, error) {
	exe := ""
	if runtime.GOOS == "windows" {
		exe = ".exe"
	}
	var found string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || d.Name() != "ffmpeg"+exe {
			return nil
		}
		if _, err := os.Stat(filepath.Join(filepath.Dir(path), "ffprobe"+exe)); err == nil {
			found = filepath.Dir(path)
			return fs.SkipAll
		}
		return nil
	})
	if err == nil && found == "" {
		err = errors.New("no ffmpeg and ffprobe in " + root)
	}
	return found, err
}

// checksum is the SHA-256 sums gives name, in sha256sum's format.
func checksum(sums, name string) string {
	sc := bufio.NewScanner(strings.NewReader(sums))
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) == 2 && strings.TrimPrefix(fields[1], "*") == name {
			return strings.ToLower(fields[0])
		}
	}
	return ""
}

func fetch(ctx context.Context, url string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: %s", url, resp.Status)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 1<<20))
}

// download writes url to path, and fails when its SHA-256 is not want.
func download(ctx context.Context, url, path, want string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s: %s", url, resp.Status)
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	h := sha256.New()
	_, err = io.Copy(io.MultiWriter(f, h), resp.Body)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != want {
		return fmt.Errorf("%s: SHA-256 %s, BtbN says %s", url, got, want)
	}
	return nil
}

// unzip unpacks the archive at path into dir, refusing any name that
// would reach out of it.
func unzip(path, dir string) error {
	r, err := zip.OpenReader(path)
	if err != nil {
		return err
	}
	defer r.Close()
	for _, f := range r.File {
		target := filepath.Join(dir, filepath.FromSlash(f.Name))
		if !strings.HasPrefix(target, filepath.Clean(dir)+string(filepath.Separator)) {
			return fmt.Errorf("%s: %q leaves the directory", path, f.Name)
		}
		if f.FileInfo().IsDir() {
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		in, err := f.Open()
		if err != nil {
			return err
		}
		out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
		if err != nil {
			in.Close()
			return err
		}
		_, err = io.Copy(out, in)
		in.Close()
		if cerr := out.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// withPath is env with dir first on its PATH.
func withPath(env []string, dir string) []string {
	key := "PATH"
	out := make([]string, 0, len(env)+1)
	set := false
	for _, kv := range env {
		name, value, _ := strings.Cut(kv, "=")
		if strings.EqualFold(name, key) {
			out = append(out, name+"="+dir+string(os.PathListSeparator)+value)
			set = true
			continue
		}
		out = append(out, kv)
	}
	if !set {
		out = append(out, key+"="+dir)
	}
	return out
}
