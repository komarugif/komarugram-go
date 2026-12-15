// SPDX-License-Identifier: Unlicense OR MIT

package chatmedia

import (
	"errors"
	"image"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"komarugram/internal/messenger/model"
	"komarugram/internal/testenv"
	"komarugram/pkg/hwvideo"
	"komarugram/pkg/program"
)

// hardwareHelperEnv makes the test binary the helper that decodes on the
// GPU, as the client's binary is with its flag.
const hardwareHelperEnv = "KOMARUGRAM_CHATMEDIA_TEST_HELPER"

// hardwareHelperFails, as hardwareHelperEnv, makes the helper end at once and
// silently, as one whose driver falls.
const hardwareHelperFails = "fail"

func hardwareClient(t *testing.T) *hwvideo.Client {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	c := hwvideo.NewClient(func() *exec.Cmd {
		cmd := program.Command(self)
		cmd.Env = append(os.Environ(), hardwareHelperEnv+"=1")
		return cmd
	})
	t.Cleanup(c.Close)
	return c
}

func savedGIF(t *testing.T) (*fakeSource, model.Message) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "..", "assets", "video.mp4"))
	if err != nil {
		t.Fatal(err)
	}
	return &fakeSource{data: data}, model.Message{Kind: model.MessageGIF, Media: &model.MessageMedia{ID: "gif/saved", MIMEType: "video/mp4", Width: 720, Height: 1280}}
}

// savedFrame draws one frame of the picker and reports whether FFmpeg
// took the whole row instead of the hardware decoder taking the tile.
func savedFrame(m *Manager, msg model.Message) (image.Image, bool) {
	m.BeginFrameAt(time.Now())
	_, row := m.GIFRow([]model.Message{msg}, []int{72}, 128)
	im := m.StatusFit(msg, true, image.Pt(72, 128), true).Frame
	m.EndFrame()
	return im, row
}

// The helper decodes a saved GIF on machines with an H.264 decoder.
func TestSavedGIFPlaysOnGPU(t *testing.T) {
	testenv.Waits(t, "2 s of a saved GIF played on the GPU")
	source, msg := savedGIF(t)
	client := hardwareClient(t)
	m := NewShared(source, func() {})
	defer m.Close()
	m.SetHardware(client)
	// Start measuring playback at the first picture. Starting the helper
	// and preparing the GPU can take longer than the playback interval.
	seen := map[image.Image]bool{}
	row := false
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); {
		im, wholeRow := savedFrame(m, msg)
		row = row || wholeRow
		if client.Failed() != nil {
			break
		}
		if im != nil {
			if len(seen) == 0 {
				deadline = time.Now().Add(2 * time.Second)
			}
			seen[im] = true
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := client.Failed(); err != nil {
		t.Skipf("no hardware decoder: %v", err)
	}
	if row {
		t.Error("the row was played as one, with FFmpeg")
	}
	if client.Opened() == 0 {
		t.Fatal("the helper opened no video")
	}
	if _, failed := m.hardwareFailed.Load(msg.Media.ID); failed {
		t.Fatal("the GIF was left to software")
	}
	if len(seen) == 0 {
		t.Fatal("no first picture in 10 s")
	}
	if len(seen) < 20 {
		t.Fatalf("%d pictures in 2 s", len(seen))
	}
}

// Where nothing decodes in hardware, a machine without a decoder or a
// helper that ended, the list of saved GIFs plays as it does without:
// nothing is asked of the helper again.
func TestSavedGIFsWithoutHardwarePlayAsBefore(t *testing.T) {
	source, msg := savedGIF(t)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	// A helper that ends at once, as one whose driver falls.
	client := hwvideo.NewClient(func() *exec.Cmd {
		cmd := program.Command(self)
		cmd.Env = append(os.Environ(), hardwareHelperEnv+"="+hardwareHelperFails)
		return cmd
	})
	t.Cleanup(client.Close)
	m := NewShared(source, func() {})
	defer m.Close()
	m.SetHardware(client)
	if !m.hardwareRow([]model.Message{msg}) {
		t.Fatal("the row is not for the hardware before it failed")
	}
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		savedFrame(m, msg)
		if _, failed := m.hardwareFailed.Load(msg.Media.ID); failed && client.Failed() != nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if client.Failed() == nil {
		t.Fatal("the client did not fail")
	}
	if m.hardwareRow([]model.Message{msg}) {
		t.Fatal("the row is still for the hardware after it failed")
	}
	if _, failed := m.hardwareFailed.Load(msg.Media.ID); !failed {
		t.Fatal("the GIF was not left to software")
	}
}

// stoppedVideo is a video whose helper was stopped.
type stoppedVideo struct{ gifVideo }

func (stoppedVideo) Err() error { return hwvideo.ErrStopped }

// A picture missing because the helper was stopped, every window hidden,
// tells so, for the GIF not to be taken as failed on the GPU.
func TestNoPictureTellsWhy(t *testing.T) {
	err := noPicture(stoppedVideo{})
	if !errors.Is(err, errNoPicture) || !errors.Is(err, hwvideo.ErrStopped) {
		t.Fatalf("%v", err)
	}
}
