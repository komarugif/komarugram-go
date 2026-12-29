// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"bytes"
	"image"
	"image/draw"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"gio-mw/defaults/schemes"
	"gio-mw/wdk"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/paint"
	"gioui.org/unit"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/secretchat"
)

// The sparks begin with the countdown, stay about its ring and as many as
// they were however long it is, and are the same wherever it shows.
func TestCountdownSparks(t *testing.T) {
	const radius, perDp = 20, 1
	take := func(ttl int, left time.Duration) (all []spark) {
		secretCountdown{ttl: ttl}.sparks(left, radius, perDp, func(s spark) { all = append(all, s) })
		return all
	}
	if n := len(take(10, 10*time.Second)); n > 1 {
		t.Fatal("sparks before anything burnt", n)
	}
	if n := len(take(10, 11*time.Second)); n != 0 {
		t.Fatal("sparks of a deadline of a clock ahead", n)
	}
	for _, ttl := range []int{1, 10, 60, 7 * 24 * 3600} {
		left := time.Duration(ttl) * time.Second / 4
		all := take(ttl, left)
		if len(all) < 30 || len(all) > 50 {
			t.Fatalf("%d sparks with a timer of %d", len(all), ttl)
		}
		for i, s := range all {
			if off := math.Hypot(float64(s.x), float64(s.y)); off > radius+25 || !(s.alpha > 0 && s.alpha <= 1) {
				t.Fatalf("spark %d of a timer of %d: %+v", i, ttl, s)
			}
			if again := take(ttl, left)[i]; again != s {
				t.Fatal("a spark differs from itself")
			}
		}
	}
}

// Without animations the ring burns alone, and draws no more frames for it.
func TestCountdownSparksOff(t *testing.T) {
	skipFrames(t)
	now := time.Unix(1000, 0)
	size := image.Pt(120, 120)
	frame := func(animations bool) *image.RGBA {
		ops := new(op.Ops)
		gtx := layout.Context{Ops: ops, Now: now, Constraints: layout.Exact(size), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Values: map[string]any{}}
		wdk.InitMaterialThemeInContext(gtx, testTheme(gtx, schemes.SchemeBaselineLight()))
		wdk.SetAnimationsEnabled(gtx, animations)
		offset(gtx, image.Pt(38, 38), func(gtx layout.Context) layout.Dimensions {
			return (secretCountdown{until: now.Add(6 * time.Second), ttl: 10}).badge(gtx, 44, true, wdk.AnimationViewer)
		})
		img, err := renderSnapshot(ops, size)
		if err != nil {
			t.Fatal(err)
		}
		return img
	}
	outside := func(img *image.RGBA) (n int) {
		for y := range size.Y {
			for x := range size.X {
				if math.Hypot(float64(x-60), float64(y-60)) > 24 && img.RGBAAt(x, y).A > 4 { // less is the noise of a stroke
					n++
				}
			}
		}
		return n
	}
	if outside(frame(true)) == 0 {
		t.Fatal("no spark leaves the ring")
	}
	if n := outside(frame(false)); n != 0 {
		t.Fatal("sparks with the animations off", n)
	}
}

// TestRenderCountdownSparks draws a countdown burning down over a picture, as
// it is in the history and in the viewer, at a phone's density.
func TestRenderCountdownSparks(t *testing.T) {
	dir := os.Getenv("EFFECTS_PNG_DIR")
	if dir == "" {
		t.Skip("set EFFECTS_PNG_DIR")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	cell := image.Pt(300, 300)
	lefts := []time.Duration{9900, 9700, 8000, 5500, 5480, 5460, 3000, 800}
	sheet := image.NewRGBA(image.Rect(0, 0, 4*cell.X, 2*cell.Y))
	picture := gradientImage(300, 300, 2)
	now := time.Unix(1000, 0)
	for i, left := range lefts {
		ops := new(op.Ops)
		gtx := layout.Context{Ops: ops, Now: now, Constraints: layout.Exact(cell), Metric: unit.Metric{PxPerDp: 2.5, PxPerSp: 2.5}, Values: map[string]any{}}
		wdk.InitMaterialThemeInContext(gtx, testTheme(gtx, schemes.SchemeBaselineLight()))
		paint.NewImageOp(picture).Add(ops)
		paint.PaintOp{}.Add(ops)
		offset(gtx, image.Pt(95, 95), func(gtx layout.Context) layout.Dimensions {
			return (secretCountdown{until: now.Add(left * time.Millisecond), ttl: 10}).badge(gtx, gtx.Dp(44), true, wdk.AnimationViewer)
		})
		img, err := renderSnapshot(ops, cell)
		if err != nil {
			t.Fatal(err)
		}
		at := image.Pt(i%4*cell.X, i/4*cell.Y)
		draw.Draw(sheet, image.Rectangle{Min: at, Max: at.Add(cell)}, img, image.Point{}, draw.Src)
	}
	var b bytes.Buffer
	if err := png.Encode(&b, sheet); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "countdown-sparks.png"), b.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

// The cost of a frame of a countdown, with its sparks and without.
func BenchmarkCountdown(b *testing.B) {
	for name, animate := range map[string]bool{"sparks": true, "ring": false} {
		b.Run(name, func(b *testing.B) {
			ops := new(op.Ops)
			now := time.Unix(1000, 0)
			gtx := layout.Context{Ops: ops, Now: now, Constraints: layout.Exact(image.Pt(300, 300)), Metric: unit.Metric{PxPerDp: 2.5, PxPerSp: 2.5}, Values: map[string]any{}}
			wdk.InitMaterialThemeInContext(gtx, testTheme(gtx, schemes.SchemeBaselineLight()))
			c := secretCountdown{until: now.Add(6 * time.Second), ttl: 10}
			b.ReportAllocs()
			for b.Loop() {
				ops.Reset()
				c.badge(gtx, gtx.Dp(44), animate, wdk.AnimationViewer)
			}
		})
	}
}

// A message whose timer runs counts down beside its time, in the same room to
// the end; one whose timer waits tells how long it is.
func TestCountdownLine(t *testing.T) {
	skipFrames(t)
	l := localization.For("ru")
	now := time.Unix(1000, 0)
	width := func(ttl int, left time.Duration) int {
		gtx := layout.Context{Ops: new(op.Ops), Now: now, Constraints: layout.Constraints{Max: image.Pt(400, 100)}, Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Values: map[string]any{}}
		wdk.InitMaterialThemeInContext(gtx, testTheme(gtx, schemes.SchemeBaselineLight()))
		return secretCountdown{until: now.Add(left), ttl: ttl}.line(gtx, l, scheme(gtx).Surface.OnColor).Size.X
	}
	for _, ttl := range []int{5, 30, 60, 3600, 86400, 604800} {
		whole := time.Duration(ttl) * time.Second
		want := width(ttl, whole)
		for _, left := range []time.Duration{whole - time.Second, whole / 2, whole / 7, time.Second, 300 * time.Millisecond, 0} {
			if got := width(ttl, left); got != want {
				t.Errorf("a timer of %d s with %v left takes %d, not %d", ttl, left, got, want)
			}
		}
	}
	for seconds, want := range map[int]string{0: "0:00", 24: "0:24", 90: "1:30", 86400: "24:00:00", 86401: "2 дня", 604800: "7 дней"} {
		if got := countdownText(l, seconds); got != want {
			t.Errorf("%d s left are told as %q", seconds, got)
		}
	}
	rendering(t, func(t *testing.T) {
		h := newColumnHarness(t, phoneSize)
		p := &h.a.secrets
		*p = *demoSecretPage("chat", secretchat.Established)
		h.now = time.Now()
		p.messages[2].Expires = h.now.Unix() + 25
		h.frame()
		waitFor(t, "the history", h.frame, func() bool { return p.page != nil && len(p.page.messages) == 4 })
		if m := p.page.messages; m[2].ExpiresAt.IsZero() || m[2].LocalStatus != "" || !m[3].ExpiresAt.IsZero() || m[3].LocalStatus == "" {
			t.Fatal("the timer that runs is not told from the one that waits")
		}
		heard := func() string {
			return countdownText(l, int(math.Ceil(p.page.messages[2].ExpiresAt.Sub(h.now).Seconds())))
		}
		if first := heard(); !h.shows(first) {
			t.Fatal("nothing counts down from", first)
		}
		h.now = h.now.Add(10 * time.Second)
		h.frame()
		if next := heard(); !h.shows(next) {
			t.Fatal("it does not go on to", next)
		}
		h.now = h.now.Add(20 * time.Second)
		h.frames(3)
		if len(p.page.messages) != 3 {
			t.Fatal("the message outlived its countdown")
		}
	})
}
