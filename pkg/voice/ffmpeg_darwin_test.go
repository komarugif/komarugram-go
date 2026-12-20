// SPDX-License-Identifier: Unlicense OR MIT

package voice

import (
	"testing"

	"komarugram/pkg/program"
)

// Finder launches the client without the shell's Homebrew paths.
func TestFFmpegFromFinder(t *testing.T) {
	t.Setenv("PATH", "/usr/bin:/bin:/usr/sbin:/sbin")
	for _, path := range []string{"/opt/homebrew/bin/ffmpeg", "/usr/local/bin/ffmpeg"} {
		if program.IsExecutable(path) {
			got, err := FFmpeg("")
			if err != nil || got != path {
				t.Fatalf("FFmpeg from Finder = %q, %v, want %q", got, err, path)
			}
			return
		}
	}
	t.Skip("no Homebrew FFmpeg")
}
