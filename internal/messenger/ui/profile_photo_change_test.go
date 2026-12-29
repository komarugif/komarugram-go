// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gio-mw/defaults/schemes"
	"gio-mw/wdk"

	"gioui.org/f32"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"komarugram/internal/messenger/model"
)

// photoStore is a profile's store that keeps the photos set.
type photoStore struct {
	model.SharedMediaSource
	set []string
	err error
}

func (s *photoStore) CanSetProfilePhoto(chat int64) bool { return chat == 8 }
func (s *photoStore) SetProfilePhoto(_ context.Context, _ int64, path string, _ func(int64, int64)) error {
	s.set = append(s.set, path)
	return s.err
}

// samplePhoto is a picture wider than it is high.
func samplePhoto(t *testing.T) string {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 600, 400))
	draw.Draw(img, img.Bounds(), image.NewUniform(color.NRGBA{R: 240, G: 150, B: 60, A: 255}), image.Point{}, draw.Src)
	draw.Draw(img, image.Rect(200, 100, 400, 300), image.NewUniform(color.NRGBA{R: 60, G: 90, B: 200, A: 255}), image.Point{}, draw.Src)
	path := filepath.Join(t.TempDir(), "photo.png")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
	return path
}

// channelInfo opens the info of a channel of the account's own.
func (h *columnHarness) channelInfo(id int64) *chatInfo {
	h.t.Helper()
	h.a.open(chatPick{ID: id})
	waitFor(h.t, "chat", h.frame, func() bool { return h.a.history.chat == id })
	c, _ := h.a.selectedChat()
	p := h.a.info
	p.Open(c)
	waitFor(h.t, "info", h.frame, func() bool { return p.modal.Entered() })
	h.frames(3)
	return p
}

// onAvatar is a point of the avatar of the info shown.
func onAvatar(h *columnHarness, p *chatInfo) f32.Point {
	size := image.Pt(min(h.size.X, 640), min(h.size.Y, 740))
	corner := h.size.Sub(size).Div(2)
	r := p.cover.avatar.Add(corner)
	return layout.FPt(r.Min.Add(r.Max).Div(2))
}

func TestProfilePhotoChange(t *testing.T) {
	h := newColumnHarness(t, image.Pt(1000, 800))
	p := h.channelInfo(8)
	store := &photoStore{SharedMediaSource: p.source}
	p.source = store
	h.frames(2)
	at := onAvatar(h, p)
	h.router.Queue(pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonSecondary, Position: at},
		pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: at})
	waitFor(t, "the menu", h.frame, func() bool { return p.photo.menu.open && h.shows("Сменить фото канала") })
	h.escape()
	waitFor(t, "closed", h.frame, func() bool { return !p.photo.menu.open })
	if !p.visible || p.modal.closing {
		t.Fatal("Escape closed the info with the menu")
	}
	// What the menu asks a file for, which the system's chooser gives.
	path := samplePhoto(t)
	p.runPhoto(func(context.Context) photoChanged { return photoOf(path) })
	waitFor(t, "the dialog", h.frame, func() bool { return p.photo.modal.Entered() })
	if b := p.photo.preview.Bounds(); b.Dx() != b.Dy() || len(store.set) != 0 {
		t.Fatal(b, store.set)
	}
	store.err = model.ErrProfilePhotoForbidden
	h.tap("Установить")
	waitFor(t, "a refusal", h.frame, func() bool { return len(store.set) == 1 && !p.photo.sending })
	if !p.photo.modal.Shown() {
		t.Fatal("the picture went with the refusal")
	}
	store.err = nil
	h.tap("Установить")
	waitFor(t, "set", h.frame, func() bool { return !p.photo.modal.Shown() })
	if len(store.set) != 2 || store.set[1] != path {
		t.Fatal(store.set)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal("the user's own file is gone", err)
	}
}

// Nobody is offered to change a photo that is not theirs.
func TestProfilePhotoOfAnother(t *testing.T) {
	h := newColumnHarness(t, image.Pt(1000, 800))
	p := h.channelInfo(2)
	at := onAvatar(h, p)
	h.router.Queue(pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonSecondary, Position: at},
		pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: at})
	h.frames(5)
	if p.photo.menu.open {
		t.Fatal("a menu for the photo of another")
	}
}

// A field of several lines grows with its text, to seven lines.
func TestFieldLines(t *testing.T) {
	f := manageField("", 255)
	f.editor.SingleLine = false
	heights := map[int]int{}
	var step int
	for lines := 1; lines <= 12; lines++ {
		f.editor.SetText(strings.Repeat("line\n", lines-1) + "line")
		gtx := layout.Context{Ops: new(op.Ops), Constraints: layout.Constraints{Max: image.Pt(400, 600)}, Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Values: map[string]any{}}
		wdk.InitMaterialThemeInContext(gtx, testTheme(gtx, schemes.SchemeBaselineLight()))
		heights[lines] = f.Layout(gtx, "About", false).Size.Y
		step = gtx.Sp(f.editor.LineHeight)
	}
	t.Logf("line height %d, field heights %v", step, heights)
	// Gio measures the first and last lines by the font's ascent and
	// descent. Only the distance between baselines is a full line height.
	// Five lines fit between the three-line minimum and seven-line cap.
	// Use that measurement to predict the unclamped height for each count.
	low, high := heights[1], heights[12]
	if step <= 0 || high-low != (7-3)*step {
		t.Fatalf("expected four lines of growth at %d px per line, got %v", step, heights)
	}
	for lines, got := range heights {
		want := min(high, max(low, heights[5]+(lines-5)*step))
		if got != want {
			t.Errorf("%d lines: height %d, want %d", lines, got, want)
		}
	}
}
