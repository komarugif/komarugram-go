// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"bytes"
	"fmt"
	"image"
	"os"
	"os/exec"
	"runtime"
	"testing"
	"time"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/mockstore"
	"komarugram/internal/messenger/model"
	"komarugram/internal/testenv"

	"gioui.org/op"
)

// The section of GIFs of a profile plays each row of them with one FFmpeg,
// as the picker plays the saved ones, not one FFmpeg for each GIF. A GIF
// there may repeat, which the saved ones never do: it is decoded once for
// all its tiles, as before rows, not once in each row it is in.
func TestSharedGIFsPlayInRows(t *testing.T) {
	testenv.Integration(t, "runs FFmpeg")
	if runtime.GOOS != "linux" {
		t.Skip("counts processes in /proc")
	}
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("no ffmpeg")
	}
	t.Chdir("../../..")
	for _, c := range []struct {
		name string
		// ids names the file of each GIF of the section, in its order.
		ids func(i int) string
	}{
		{"unique", func(i int) string { return fmt.Sprint(i) }},
		// One GIF in both rows, twice in the second.
		{"repeated", func(i int) string {
			if i == 3 || i == 4 || i == 7 {
				return "again"
			}
			return fmt.Sprint(i)
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			store := mockstore.New(time.Now(), 0)
			var images imageOps
			info := newChatInfo(store, &images, func() {})
			defer info.Destroy()
			info.drawAvatar = avatar
			info.renderer.media.ConfigureDecoders(false, false, "")
			info.Open(model.Chat{ID: 2, Title: "Анна Смирнова", Kind: model.KindUser})
			awaitShared(t, info)
			info.selectSection(model.SharedGIFs)
			awaitShared(t, info)
			if len(info.messages) != 8 {
				t.Fatalf("%d GIFs in the demo's section, want 8", len(info.messages))
			}
			// The demo's GIFs are one file, and one of them a video: each
			// is made the GIF its case names, all of the size of the file.
			files := map[string]bool{}
			for i := range info.messages {
				media := model.MessageMedia{ID: "demo/gif/" + c.ids(i), MIMEType: "image/gif", Width: 240, Height: 140, Duration: 1440 * time.Millisecond}
				info.messages[i].Media = &media
				files[media.ID] = true
			}
			ops := new(op.Ops)
			l := localization.For("en")
			processes, inputs := 0, 0
			for until := time.Now().Add(3 * time.Second); time.Now().Before(until); {
				ops.Reset()
				gtx := sharedContext(ops, image.Pt(1000, 800))
				images.BeginFrame()
				end := mediaFrame(gtx, info.renderer.media)
				info.Layout(gtx, l, true)
				end()
				images.EndFrame()
				pids := testenv.ChildPIDs(t, "ffmpeg")
				n := 0
				for _, pid := range pids {
					n += ffmpegInputs(pid)
				}
				processes, inputs = max(processes, len(pids)), max(inputs, n)
				time.Sleep(15 * time.Millisecond)
			}
			rows := (len(info.messages) + info.gridColumns() - 1) / info.gridColumns()
			t.Logf("%d GIFs of %d files in %d rows: at most %d FFmpeg processes decoding %d inputs", len(info.messages), len(files), rows, processes, inputs)
			if processes == 0 {
				t.Fatal("no FFmpeg played the GIFs")
			}
			if processes >= len(files) && len(files) > rows {
				t.Fatalf("%d FFmpeg processes for %d rows of %d GIFs", processes, rows, len(files))
			}
			if inputs > len(files) {
				t.Fatalf("%d files decoded %d times", len(files), inputs)
			}
		})
	}
}

// ffmpegInputs is how many inputs the FFmpeg of pid reads, 0 for one gone.
func ffmpegInputs(pid string) int {
	cmdline, err := os.ReadFile("/proc/" + pid + "/cmdline")
	if err != nil {
		return 0
	}
	return bytes.Count(cmdline, []byte("\x00-i\x00"))
}
