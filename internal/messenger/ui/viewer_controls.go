// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"image/color"
	"time"

	"gio-mw/token"
	"gio-mw/wdk"

	"gioui.org/io/event"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

// videoControls are the controls of a video that plays in the viewer, on
// a plate over the bottom of the stage, as in Telegram Desktop: play or
// pause, the time, the bar of where it is, which moves it, the speed, the
// volume, and the external player. While it plays they go once the pointer
// has not moved for videoControlsIdle.
type videoControls struct {
	play, speed, volume, external surface
	slider                        volumeSlider
	// moved is when the pointer moved over the viewer last; moves is the
	// tag of its moves, and over is set while it is over the plate.
	moved time.Time
	moves struct{}
	over  bool
	plate struct{}
	// seeking is set while the bar is pressed, at where it is dragged to,
	// from 0 to 1; width is the bar's on the last frame.
	seeking bool
	at      float32
	width   int
	bar     struct{}
	shown   wdk.FloatTween
	// wave is how much the bar's part played waves: while it plays, as
	// the music player's does.
	wave wdk.FloatTween
	// speeds is the menu of the speed, the music player's, which the
	// speed button opens above it (speedOpen) in speedPanel; a press
	// around it (speedDismiss) closes it. speedAt is the top middle of the
	// button, where the menu opens from, on the last frame.
	speeds       speedMenu
	speedOpen    bool
	speedPanel   contextMenu
	speedDismiss struct{}
	speedAt      image.Point
}

// videoControlsIdle is how long the controls of a video that plays stay
// once the pointer stopped.
const videoControlsIdle = 3 * time.Second

// videoSeekStep is how far the keys move a video.
const videoSeekStep = 5 * time.Second

// videoPlate is the height of the plate of the controls. One too narrow for
// videoBarRoom of bar between the buttons has the bar above them, on a row of
// its own, videoBarRow higher.
const (
	videoPlate   = unit.Dp(48)
	videoBarRow  = unit.Dp(36)
	videoBarRoom = unit.Dp(180)
)

// wake shows the controls, as a move of the pointer does.
func (c *videoControls) wake(now time.Time) { c.moved = now }

// playVideo plays m from at, below 0 from the start: in the viewer, when
// the settings choose it and a decoder here takes m, or else in the
// external player.
func (v *mediaViewer) playVideo(gtx layout.Context, m model.Message, at time.Duration, l localization.Catalog) {
	engine := videoExternal
	if v.videoEngine != nil {
		engine = v.videoEngine(m)
	}
	if engine == videoExternal {
		if v.play != nil {
			v.play(gtx, m, at, l)
		}
		return
	}
	if v.pauseAudio != nil {
		v.pauseAudio()
	}
	ffmpeg := ""
	if v.ffmpeg != nil {
		ffmpeg = v.ffmpeg()
	}
	v.video.external = nil
	if v.play != nil {
		// A video none of the decoders here takes goes to the external
		// player, on the window's goroutine.
		v.video.external = func(m model.Message, start time.Duration) {
			v.externalMu.Lock()
			v.externalNext = &externalVideo{m: m, at: start}
			v.externalMu.Unlock()
			v.invalidate()
		}
	}
	v.video.open(v.source, m, engine, ffmpeg, at)
	v.controls.wake(gtx.Now)
}

// externalVideo is a video to open in the external player from a time.
type externalVideo struct {
	m  model.Message
	at time.Duration
}

// playState is what the controls show of m. A GIF plays in full, by the decoder
// that shows it: its bar needs only its length, which a .gif file may not tell.
func (v *mediaViewer) playState(m model.Message) videoState {
	if m.Kind == model.MessageGIF && m.Media != nil && m.Media.Duration > 0 {
		return videoState{active: true, playing: !v.full.GIFPaused(m), position: v.full.GIFPosition(m), duration: m.Media.Duration}
	}
	if m.Kind != model.MessageVideo {
		return videoState{}
	}
	return v.video.state(m)
}

// pagePlays is whether the page's own <video> may be playing m, with
// nothing decoded here for frames of the window to compete with.
func (v *mediaViewer) pagePlays(m model.Message) bool {
	if m.Kind == model.MessageGIF {
		return true
	}
	v.video.mu.Lock()
	defer v.video.mu.Unlock()
	return v.video.page != nil
}

// togglePlay pauses m, or plays it on.
func (v *mediaViewer) togglePlay(m model.Message) {
	if m.Kind == model.MessageGIF {
		v.full.ToggleGIF(m)
		return
	}
	v.video.toggle()
}

// seekTo moves m to at, paused or not as it was.
func (v *mediaViewer) seekTo(m model.Message, at time.Duration) {
	if m.Kind == model.MessageGIF {
		v.full.SeekGIF(m, at, false)
		return
	}
	v.video.seek(at)
}

// videoKey does what a key of the video's asks: play or pause, a move back
// or ahead, or the sound off or on.
func (v *mediaViewer) videoKey(gtx layout.Context, m model.Message, id string) {
	if motion, ok := motionOf(m); ok && id == "viewer.play_pause" {
		// It has nothing to move through, or to mute.
		v.full.ToggleGIF(motion)
		gtx.Execute(op.InvalidateCmd{})
		return
	}
	if m.Kind != model.MessageVideo && m.Kind != model.MessageGIF {
		return
	}
	s := v.playState(m)
	if !s.active {
		if m.Kind == model.MessageGIF {
			return
		}
		if id == "viewer.play_pause" {
			v.picture.Click()
		}
		return
	}
	switch id {
	case "viewer.play_pause":
		v.togglePlay(m)
	case "viewer.seek_back":
		v.seekTo(m, max(0, s.position-videoSeekStep))
	case "viewer.seek_forward":
		v.seekTo(m, min(s.duration, s.position+videoSeekStep))
	case "viewer.mute":
		if m.Kind == model.MessageVideo {
			v.video.toggleMute()
		}
	}
	v.controls.wake(gtx.Now)
	gtx.Execute(op.InvalidateCmd{})
}

// updateVideo takes the input of the controls of m, before they are drawn.
func (v *mediaViewer) updateVideo(gtx layout.Context, m model.Message, l localization.Catalog) {
	c := &v.controls
	v.externalMu.Lock()
	next := v.externalNext
	v.externalNext = nil
	v.externalMu.Unlock()
	if next != nil && v.play != nil {
		v.play(gtx, next.m, next.at, l)
	}
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: &c.moves, Kinds: pointer.Move | pointer.Drag | pointer.Press})
		if !ok {
			break
		}
		if _, ok := ev.(pointer.Event); ok {
			c.wake(gtx.Now)
		}
	}
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: &c.plate, Kinds: pointer.Enter | pointer.Leave | pointer.Cancel | pointer.Press})
		if !ok {
			break
		}
		if e, ok := ev.(pointer.Event); ok {
			switch e.Kind {
			case pointer.Press:
				// A press where the hidden plate is shows it.
				c.wake(gtx.Now)
			default:
				c.over = e.Kind == pointer.Enter
			}
		}
	}
	s := v.playState(m)
	if !s.active {
		c.seeking, c.speedOpen = false, false
		return
	}
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: &c.bar, Kinds: pointer.Press | pointer.Drag | pointer.Release | pointer.Cancel})
		if !ok {
			break
		}
		e, ok := ev.(pointer.Event)
		if !ok || c.width <= 0 {
			continue
		}
		at := max(0, min(1, e.Position.X/float32(c.width)))
		switch e.Kind {
		case pointer.Press:
			if e.Source == pointer.Mouse && e.Buttons != pointer.ButtonPrimary {
				continue
			}
			gtx.Execute(pointer.GrabCmd{Tag: &c.bar, ID: e.PointerID})
			c.seeking, c.at = true, at
		case pointer.Drag:
			if c.seeking {
				c.at = at
			}
		case pointer.Release:
			if c.seeking {
				v.seekTo(m, time.Duration(float64(at)*float64(s.duration)))
				gtx.Execute(op.InvalidateCmd{})
			}
			c.seeking = false
		case pointer.Cancel:
			c.seeking = false
		}
	}
	if c.play.Clicked(gtx) {
		v.togglePlay(m)
		gtx.Execute(op.InvalidateCmd{})
	}
	if m.Kind != model.MessageVideo {
		// A GIF has no sound, and plays on its own, here alone.
		c.speedOpen = false
		return
	}
	if c.speed.Clicked(gtx) {
		c.speedOpen = !c.speedOpen
	}
	if c.speedOpen {
		for {
			ev, ok := gtx.Event(pointer.Filter{Target: &c.speedDismiss, Kinds: pointer.Press})
			if !ok {
				break
			}
			if _, ok := ev.(pointer.Event); ok {
				c.speedOpen = false
			}
		}
		if tempo, chosen, done := c.speeds.update(gtx, v.video.currentSpeed()); chosen {
			v.video.setSpeed(tempo)
			if done {
				c.speedOpen = false
			}
		}
	}
	if c.volume.Clicked(gtx) {
		v.video.toggleMute()
	}
	if volume, changed, keep := c.slider.update(gtx, volumePanel(gtx), v.video.loudness()); changed {
		v.video.setVolume(volume, keep)
	}
	if c.external.Clicked(gtx) && v.play != nil {
		v.video.stop()
		v.play(gtx, m, s.position, l)
	}
}

// layoutVideoControls draws the controls of m, when it plays, over the
// bottom of stage, and returns the top of their plate and its menus (the
// volume's slider, the speed's menu) recorded, for the viewer to draw over
// the rest.
func (v *mediaViewer) layoutVideoControls(gtx layout.Context, m model.Message, stage image.Rectangle, l localization.Catalog) (int, op.CallOp, bool) {
	c := &v.controls
	s := v.playState(m)
	if !s.active {
		return 0, op.CallOp{}, false
	}
	hasSound := m.Kind == model.MessageVideo
	idle := gtx.Now.Sub(c.moved)
	visible := !s.playing || s.loading || c.over || c.seeking || idle < videoControlsIdle || c.slider.over || c.slider.dragging || c.speedOpen
	if s.playing {
		// The time and the bar move while it plays.
		gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(250 * time.Millisecond)})
		if visible && idle < videoControlsIdle {
			gtx.Execute(op.InvalidateCmd{At: c.moved.Add(videoControlsIdle)})
		}
	}
	c.shown.Duration = token.DurationShort4
	shown := c.shown.AnimateFor(gtx, wdk.AnimationViewer, boolFloat(visible))
	margin, h := gtx.Dp(12), gtx.Dp(videoPlate)
	width := min(stage.Dx()-2*margin, gtx.Dp(720))
	// The bar is between the time and the buttons at the right end.
	speedWide, buttons := gtx.Dp(48), 0
	if hasSound {
		buttons = gtx.Dp(40) + speedWide
		if v.play != nil {
			buttons += gtx.Dp(40)
		}
	}
	// The row of the buttons is the bottom one; the time is measured at its
	// longest, for the plate not to change as it plays.
	row := h
	if longest := measureLabel(gtx, playTime(s.duration)+" / "+playTime(s.duration), token.TypestyleLabelLarge); width-gtx.Dp(64)-longest.X-longest.Y/2-buttons < gtx.Dp(videoBarRoom) {
		h += gtx.Dp(videoBarRow)
	}
	plate := image.Rect(stage.Min.X+(stage.Dx()-width)/2, stage.Max.Y-margin-h, stage.Min.X+(stage.Dx()+width)/2, stage.Max.Y-margin)
	if width < gtx.Dp(200) {
		return plate.Min.Y, op.CallOp{}, true
	}
	if shown <= 0 {
		// Hidden, the plate takes a press, which shows it, rather than the
		// backdrop under it, which would close the viewer.
		area := clip.Rect(plate).Push(gtx.Ops)
		event.Op(gtx.Ops, &c.plate)
		area.Pop()
		return plate.Min.Y, op.CallOp{}, true
	}
	white := token.NewMatColorFromHexRGB(0xffffff)
	opacity := paint.PushOpacity(gtx.Ops, shown)
	volume, volumeShown := image.Point{}, false
	offset(gtx, plate.Min, func(gtx layout.Context) layout.Dimensions {
		size := plate.Size()
		// The plate's area holds its buttons and bar, so that the pointer
		// over them is over the plate too, and keeps it shown: an area of
		// their own beside the plate's took the pointer from it, and the
		// plate hid under the pointer, came back as the pointer met it
		// again, and hid again.
		area := clip.UniformRRect(image.Rectangle{Max: size}, gtx.Dp(8)).Push(gtx.Ops)
		v.plateFill(gtx, size, plate.Min, color.NRGBA{A: 160}, shown)
		event.Op(gtx.Ops, &c.plate)
		d := gtx.Dp(40)
		x := gtx.Dp(4)
		top := size.Y - row
		button := func(click *surface, icon wdk.IconWidget, tip string) {
			offset(gtx, image.Pt(x, top+(row-d)/2), func(gtx layout.Context) layout.Dimensions {
				return plateButton(gtx, &v.tips, click, image.Pt(d, d), tip, func(gtx layout.Context) layout.Dimensions {
					inner := gtx.Dp(24)
					return offset(gtx, image.Pt((d-inner)/2, (d-inner)/2), func(gtx layout.Context) layout.Dimensions {
						gtx.Constraints = layout.Exact(image.Pt(inner, inner))
						return icon(gtx, white)
					})
				})
			})
			x += d
		}
		playIcon, playTip := iconPauseFile, l.T("viewer.tip_pause")
		if !s.playing {
			playIcon, playTip = iconPlayFile, l.T("viewer.tip_play")
		}
		button(&c.play, playIcon, playTip)
		// The time: where it is, or where the bar is dragged to.
		position := s.position
		progress := float32(0)
		if s.duration > 0 {
			progress = min(1, float32(position)/float32(s.duration))
		}
		if c.seeking {
			progress = c.at
			position = time.Duration(float64(c.at) * float64(s.duration))
		}
		macro := op.Record(gtx.Ops)
		tgtx := gtx
		tgtx.Constraints.Min = image.Point{}
		times := label(tgtx, playTime(position)+" / "+playTime(s.duration), token.TypestyleLabelLarge, white, 1)
		call := macro.Stop()
		x += gtx.Dp(4)
		offset(gtx, image.Pt(x, top+(row-times.Size.Y)/2), func(gtx layout.Context) layout.Dimensions {
			call.Add(gtx.Ops)
			return times
		})
		x += times.Size.Y/2 + times.Size.X
		// The buttons at the right end, from the right.
		right := size.X - gtx.Dp(4)
		rightButton := func(click *surface, w layout.Widget, wide int, tip string) int {
			right -= wide
			offset(gtx, image.Pt(right, top+(row-d)/2), func(gtx layout.Context) layout.Dimensions {
				return plateButton(gtx, &v.tips, click, image.Pt(wide, d), tip, w)
			})
			return right
		}
		icon := func(icon wdk.IconWidget) layout.Widget {
			return func(gtx layout.Context) layout.Dimensions {
				inner := gtx.Dp(24)
				return offset(gtx, image.Pt((d-inner)/2, (d-inner)/2), func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints = layout.Exact(image.Pt(inner, inner))
					return icon(gtx, white)
				})
			}
		}
		volumeX := 0
		if hasSound {
			if v.play != nil {
				rightButton(&c.external, icon(iconExternalPlayer), d, l.T("viewer.tip_external"))
			}
			volumeTip := l.T("viewer.tip_mute")
			if v.video.loudness() == 0 {
				volumeTip = l.T("viewer.tip_unmute")
			}
			volumeX = rightButton(&c.volume, icon(volumeIcon(v.video.loudness())), d, volumeTip)
			c.speedAt = plate.Min.Add(image.Pt(right-speedWide/2, top))
			rightButton(&c.speed, func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints = layout.Exact(image.Pt(speedWide, d))
				return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints.Min = image.Point{}
					return label(gtx, speedText(v.video.currentSpeed()), token.TypestyleLabelLarge, white, 1)
				})
			}, speedWide, l.T("viewer.tip_speed"))
		}
		// The bar between them.
		barArea := image.Rect(x+gtx.Dp(4), 0, right-gtx.Dp(8), size.Y)
		if top > 0 {
			barArea = image.Rect(gtx.Dp(16), 0, size.X-gtx.Dp(16), top+(row-d)/2)
		}
		c.width = barArea.Dx()
		if barArea.Dx() > 0 {
			offset(gtx, barArea.Min, func(gtx layout.Context) layout.Dimensions {
				bsize := barArea.Size()
				area := clip.Rect{Max: bsize}.Push(gtx.Ops)
				event.Op(gtx.Ops, &c.bar)
				pointer.CursorPointer.Add(gtx.Ops)
				area.Pop()
				// The music player's bar, in white over the video.
				wave := c.wave.AnimateFor(gtx, wdk.AnimationProgress, boolAmount(s.playing && !c.seeking && wdk.AnimationEnabled(gtx, wdk.AnimationProgress)))
				style := seekBarStyle{
					heard:  token.MatColor{R: 255, G: 255, B: 255, A: 235},
					rest:   token.MatColor{R: 255, G: 255, B: 255, A: 80},
					stroke: 4, gap: 5, thumb: 18,
				}
				if wave > 0 && v.pagePlays(m) {
					// Its frames do not draw the window, and leave the bar
					// to move on its own.
					gtx.Execute(op.InvalidateCmd{})
				}
				drawSeekBar(gtx, bsize, progress, wave, boolAmount(c.seeking), seekWavePhase(gtx, wave), style)
				return layout.Dimensions{Size: bsize}
			})
		}
		area.Pop()
		// The volume's slider, over its button, as the audio bar's is under
		// its own: above the plate, out of its area.
		if hasSound && c.slider.visible(gtx, c.volume.click.Hovered()) {
			panel := volumePanel(gtx)
			volume, volumeShown = plate.Min.Add(image.Pt(volumeX+(d-panel.X)/2, top-panel.Y)), true
		}
		return layout.Dimensions{Size: size}
	})
	opacity.Pop()
	if !hasSound {
		return plate.Min.Y, op.CallOp{}, true
	}
	// The volume's slider and the speed's menu are recorded for the viewer
	// to draw over what goes over the plate, the caption among them: they
	// open out of the plate, over the caption above it, and a caption drawn
	// over them hid them and took their pointer.
	macro := op.Record(gtx.Ops)
	if volumeShown {
		func() {
			defer paint.PushOpacity(gtx.Ops, shown).Pop()
			offset(gtx, volume, func(gtx layout.Context) layout.Dimensions {
				c.slider.layout(gtx, volumePanel(gtx), v.video.loudness())
				return layout.Dimensions{}
			})
		}()
	}
	func() {
		defer paint.PushOpacity(gtx.Ops, shown).Pop()
		v.layoutSpeedMenu(gtx)
	}()
	return plate.Min.Y, macro.Stop(), true
}

// measureLabel is the size of txt on a line of its own.
func measureLabel(gtx layout.Context, txt string, style token.Typestyle) image.Point {
	macro := op.Record(gtx.Ops)
	gtx.Constraints.Min = image.Point{}
	size := label(gtx, txt, style, token.NewMatColorFromHexRGB(0xffffff), 1).Size
	macro.Stop()
	return size
}

// layoutSpeedMenu draws the menu of the speed, the music player's, above
// the speed button, while it is open or closing, over a layer that takes
// a press around it and closes it.
func (v *mediaViewer) layoutSpeedMenu(gtx layout.Context) {
	c := &v.controls
	viewport := gtx.Constraints.Max
	if c.speedOpen {
		area := clip.Rect{Max: viewport}.Push(gtx.Ops)
		event.Op(gtx.Ops, &c.speedDismiss)
		area.Pop()
	}
	size := c.speeds.size(gtx)
	margin, gap := gtx.Dp(8), gtx.Dp(8)
	size.Y = min(size.Y, max(0, c.speedAt.Y-gap-margin))
	x := max(margin, min(c.speedAt.X-size.X/2, viewport.X-margin-size.X))
	y := max(margin, c.speedAt.Y-gap-size.Y)
	radius := gtx.Dp(18)
	c.speedPanel.Layout(gtx, c.speedOpen, image.Rect(x, y, x+size.X, y+size.Y), menuFromBottomRight, radius, func(gtx layout.Context) layout.Dimensions {
		panel := gtx.Constraints.Max
		defer clip.UniformRRect(image.Rectangle{Max: panel}, radius).Push(gtx.Ops).Pop()
		fillRect(gtx, scheme(gtx).SurfaceContainer, panel)
		return c.speeds.layout(gtx, v.video.currentSpeed())
	})
}

// plateButton is a button of the controls' plate, of size, whose face w
// draws: the app's surface, in white over the video, with its hover fading
// in and its ripple, and its tooltip.
func plateButton(gtx layout.Context, tips *tooltips, b *surface, size image.Point, tip string, w layout.Widget) layout.Dimensions {
	gtx.Constraints = layout.Exact(size)
	style := surfaceStyle{radius: size.Y / 2, content: token.NewMatColorFromHexRGB(0xffffff), button: tip, tips: tips}
	return b.Layout(gtx, size, style, w)
}
