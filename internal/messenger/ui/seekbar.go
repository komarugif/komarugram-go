// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"math"
	"runtime"
	"time"

	"gio-mw/token"
	"gioui.org/f32"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
)

// seekBarStyle is how a bar of where a playback is draws, as the music
// player's does (exteraGram's): the part played a thick line, which waves
// while it plays; a gap; the rest a line of its own; and between them a
// tall thin thumb instead of a dot. Songs in chats and in profiles and
// the media viewer draw theirs so.
type seekBarStyle struct {
	heard, rest token.MatColor
	// stroke is how thick the lines are, gap how far they keep from the
	// thumb, and thumb how tall it is; a thumb of 0 draws none, and the
	// line of the rest from the part played on, as a bar of a song that
	// is not loaded.
	stroke, gap, thumb unit.Dp
}

// musicSeekBar is the music player's own bar.
func musicSeekBar(sc *token.Scheme) seekBarStyle {
	return seekBarStyle{heard: sc.Primary.Color, rest: sc.OutlineVariant, stroke: 4, gap: 5, thumb: 18}
}

// drawSeekBar draws a bar at progress, from 0 to 1, in size. wave is how
// much the part played waves, from 0, flat, to 1, at phase of its wave;
// drag, from 0 to 1, thins the thumb while it is held.
func drawSeekBar(gtx layout.Context, size image.Point, progress, wave, drag float32, phase float64, st seekBarStyle) {
	end := int(min(1, max(0, progress)) * float32(size.X))
	y := size.Y / 2
	stroke := max(1, gtx.Dp(st.stroke))
	bar := func(x0, x1, h int, c token.MatColor) {
		if x0 >= x1 {
			return
		}
		shape := clip.UniformRRect(image.Rect(x0, y-h/2, x1, y-h/2+h), min(stroke, h)/2)
		paint.FillShape(gtx.Ops, c.AsNRGBA(), shape.Op(gtx.Ops))
	}
	gap := 0
	if st.thumb > 0 {
		gap = gtx.Dp(st.gap)
		thin := max(1, int(float32(stroke)*(1-drag/2)+.5))
		thumb := min(max(0, size.X-thin), max(0, end-thin/2))
		bar(thumb, thumb+thin, min(gtx.Dp(st.thumb), size.Y), st.heard)
	}
	bar(end+gap, size.X, stroke, st.rest)
	end -= gap
	if end <= 0 {
		return
	}
	if wave <= 0 {
		bar(0, end, stroke, st.heard)
		return
	}
	// The wave grows in over the first tenth, not to start on a crest.
	wave *= min(1, progress*10)
	wavelength := float64(max(1, gtx.Dp(40)))
	height := float32(gtx.Dp(3)) * wave
	at := func(x int) f32.Point {
		return f32.Pt(float32(x), float32(y)+float32(math.Sin(float64(x)*2*math.Pi/wavelength+phase))*height)
	}
	var path clip.Path
	path.Begin(gtx.Ops)
	path.MoveTo(at(0))
	for x := gtx.Dp(2); x < end; x += max(1, gtx.Dp(2)) {
		path.LineTo(at(x))
	}
	path.LineTo(at(end))
	paint.FillShape(gtx.Ops, st.heard.AsNRGBA(), clip.Stroke{Path: path.End(), Width: float32(stroke)}.Op())
}

// In the browser the page also delivers decoder replies and fills the
// audio worklet. Share the top bar's tick instead of competing with it.
func audioRowInterval() time.Duration {
	if runtime.GOOS == "js" {
		return 100 * time.Millisecond
	}
	return 50 * time.Millisecond
}

// seekWavePhase is where the wave of a bar outside the music player is,
// on the frame's clock, travelling as the player's does at normal speed;
// on the web it follows playback updates and the video frames decoded
// here, and the viewer moves it over a video the page plays.
func seekWavePhase(gtx layout.Context, wave float32) float64 {
	if wave <= 0 || gtx.Now.IsZero() {
		return 0
	}
	if runtime.GOOS != "js" {
		gtx.Execute(op.InvalidateCmd{})
	}
	seconds := float64(gtx.Now.UnixNano()%int64(1e12)) / 1e9
	return math.Mod(seconds*2*math.Pi*24/40, 2*math.Pi)
}
