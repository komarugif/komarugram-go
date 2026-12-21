// SPDX-License-Identifier: Unlicense OR MIT

package main

import (
	"archive/zip"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// A build's sum is found by its name in sha256sum's format, binary or not.
func TestChecksum(t *testing.T) {
	sums := "aa11  ffmpeg-a.zip\nBB22 *ffmpeg-b.tar.xz\n"
	if checksum(sums, "ffmpeg-a.zip") != "aa11" || checksum(sums, "ffmpeg-b.tar.xz") != "bb22" || checksum(sums, "ffmpeg-c.zip") != "" {
		t.Fatal("checksums misread")
	}
}

// The directory goes first on the PATH, which is added when there is none.
func TestWithPath(t *testing.T) {
	sep := string(os.PathListSeparator)
	got := withPath([]string{"A=1", "PATH=/usr/bin"}, "/ff")
	if !slices.Equal(got, []string{"A=1", "PATH=/ff" + sep + "/usr/bin"}) {
		t.Fatal(got)
	}
	if got := withPath([]string{"A=1"}, "/ff"); !slices.Equal(got, []string{"A=1", "PATH=/ff"}) {
		t.Fatal(got)
	}
}

// An archive is unpacked into its directory, ffmpeg and ffprobe are found
// where they lie, and a name that climbs out of the directory is refused.
func TestUnzipAndFind(t *testing.T) {
	exe := ""
	if runtime.GOOS == "windows" {
		exe = ".exe"
	}
	dir := t.TempDir()
	archive := filepath.Join(dir, "a.zip")
	write := func(names ...string) {
		f, err := os.Create(archive)
		if err != nil {
			t.Fatal(err)
		}
		w := zip.NewWriter(f)
		for _, name := range names {
			out, err := w.Create(name)
			if err != nil {
				t.Fatal(err)
			}
			out.Write([]byte("x"))
		}
		w.Close()
		f.Close()
	}
	write("ffmpeg-n9/bin/ffmpeg"+exe, "ffmpeg-n9/bin/ffprobe"+exe, "ffmpeg-n9/doc/readme")
	into := filepath.Join(dir, "into")
	if err := unzip(archive, into); err != nil {
		t.Fatal(err)
	}
	bin, err := findBin(into)
	if err != nil || bin != filepath.Join(into, "ffmpeg-n9", "bin") {
		t.Fatal(bin, err)
	}
	write("../out")
	if err := unzip(archive, filepath.Join(dir, "other")); err == nil || !strings.Contains(err.Error(), "leaves") {
		t.Fatal("a name out of the directory was unpacked:", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "out")); err == nil {
		t.Fatal("the file out of the directory was written")
	}
}
