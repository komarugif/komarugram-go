// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"math"
	"slices"
	"time"

	"gio-mw/token"
	"gio-mw/widget/button"
	"gioui.org/f32"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/io/semantic"
	"gioui.org/io/system"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/widget"

	"komarugram/internal/messenger/model"
)

var musicSpeeds = []float64{0.5, 1, 1.2, 1.5, 1.7, 2}

type musicControls struct {
	play, previous, next, mute, speed *button.Button
	volume                            widget.Float
	presets                           tabRow
	speedsOpen                        bool
	scrub                             musicScrub
}

type musicScrub struct {
	width    int
	active   bool
	fraction float32
	key      model.MessageKey
	id       pointer.ID
}

func newMusicControls() musicControls {
	return musicControls{play: button.Filled(), previous: button.Text(), next: button.Text(), mute: button.Text(), speed: button.Text()}
}

// Use the decoded length for seeking. It can differ from the document tags.
func (v *audioPlayer) seekMusic(key model.MessageKey, fraction float32) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.key == key && v.msg.Kind == model.MessageMusic && v.playback != nil && v.samples > 0 {
		_ = v.playback.SeekSample(int64(float64(v.samples) * float64(min(max(fraction, 0), 1))))
	}
}

func (v *audioPlayer) chooseTempo(key model.MessageKey, speed float64) {
	save := func() func(float64) {
		v.mu.Lock()
		defer v.mu.Unlock()
		if key != v.key || v.msg.Kind != model.MessageMusic {
			return nil
		}
		save := v.saveMusicSpeed
		if speedChanges(v.msg) {
			v.speed = speed
			save = v.saveSpeed
		} else {
			v.musicSpeed = speed
		}
		if v.stretch != nil {
			v.stretch.SetTempo(speed)
		}
		return save
	}()
	if save != nil {
		save(speed)
	}
}

func (s *musicScrub) update(gtx layout.Context, shown model.MessageKey, player *audioPlayer) bool {
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: s, Kinds: pointer.Press | pointer.Drag | pointer.Release | pointer.Cancel})
		if !ok {
			return false
		}
		e, ok := ev.(pointer.Event)
		if !ok || s.width <= 0 {
			continue
		}
		at := min(max(e.Position.X/float32(s.width), 0), 1)
		switch e.Kind {
		case pointer.Press:
			if s.active || e.Source == pointer.Mouse && e.Buttons != pointer.ButtonPrimary {
				continue
			}
			s.key, s.active, s.id, s.fraction = shown, true, e.PointerID, at
			gtx.Execute(pointer.GrabCmd{Tag: s, ID: e.PointerID})
		case pointer.Drag:
			if s.active && e.PointerID == s.id {
				s.fraction = at
			}
		case pointer.Release:
			if s.active && e.PointerID == s.id {
				s.active = false
				player.seekMusic(s.key, at)
				return true
			}
		case pointer.Cancel:
			s.active = false
		}
	}
}

func (p *musicWindow) updateControls(gtx layout.Context) {
	changed := p.scrub.update(gtx, p.shown, p.player)
	if p.play.Clicked(gtx) {
		p.player.toggleMusic(p.shown)
		changed = true
	}
	if p.previous.Clicked(gtx) {
		p.player.skipFrom(p.shown, -1)
		changed = true
	}
	if p.next.Clicked(gtx) {
		p.player.skipFrom(p.shown, 1)
		changed = true
	}
	if p.mute.Clicked(gtx) {
		p.player.toggleMute()
		changed = true
	}
	dragging := p.volume.Dragging()
	moved := p.volume.Update(gtx)
	if moved || dragging && !p.volume.Dragging() {
		p.player.setVolume(float64(p.volume.Value), !p.volume.Dragging())
		changed = true
	}
	if p.speed.Clicked(gtx) {
		p.speedsOpen = !p.speedsOpen
	}
	if p.speedsOpen {
		_, _, speed, _ := p.player.current()
		if i, clicked := p.presets.Clicked(gtx, slices.Index(musicSpeeds, speed), len(musicSpeeds)); clicked {
			p.player.chooseTempo(p.shown, musicSpeeds[i])
			p.speedsOpen = false
			changed = true
		}
	}
	for {
		var ev event.Event
		var ok bool
		if p.queuePanel.open && gtx.Focused(&p.queuePanel.search) {
			ev, ok = gtx.Event(key.Filter{Name: key.NameEscape})
		} else {
			ev, ok = gtx.Event(key.Filter{Name: key.NameSpace}, key.Filter{Name: key.NameLeftArrow}, key.Filter{Name: key.NameRightArrow}, key.Filter{Name: key.NameUpArrow}, key.Filter{Name: key.NameDownArrow}, key.Filter{Name: "M"}, key.Filter{Name: key.NameEscape})
		}
		if !ok {
			break
		}
		e, ok := ev.(key.Event)
		if !ok || e.State != key.Press {
			continue
		}
		switch e.Name {
		case key.NameSpace:
			p.player.toggleMusic(p.shown)
		case key.NameLeftArrow, key.NameRightArrow:
			m, state, _, _ := p.player.current()
			if m.Key == p.shown && state.duration > 0 {
				delta := 5 * time.Second
				if e.Name == key.NameLeftArrow {
					delta = -delta
				}
				p.player.seekMusic(m.Key, float32(float64(state.elapsed+delta)/float64(state.duration)))
			}
		case key.NameUpArrow, key.NameDownArrow:
			step := volumeWheelStep
			if e.Name == key.NameDownArrow {
				step = -step
			}
			p.player.setVolume(p.player.loudness()+step, true)
		case "M":
			p.player.toggleMute()
		case key.NameEscape:
			if p.speedsOpen {
				p.speedsOpen = false
			} else if p.lyrics.open {
				p.lyrics.open = false
				p.lyrics.reset()
			} else if p.queuePanel.open {
				p.queuePanel.back(gtx)
			} else {
				p.w.PerformLater(system.ActionClose)
			}
		}
		changed = true
	}
	if changed {
		p.ownerChanged()
	}
}

func (p *musicWindow) timeline(gtx layout.Context, m model.Message, state audioState) layout.Dimensions {
	sc := scheme(gtx)
	duration := state.duration
	if duration == 0 {
		duration = m.Media.Duration
	}
	elapsed, progress := state.elapsed, state.progress
	if p.scrub.active {
		progress = p.scrub.fraction
		elapsed = time.Duration(float64(state.duration) * float64(progress))
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			size := image.Pt(gtx.Constraints.Max.X, gtx.Dp(26))
			p.scrub.width = size.X
			trackClip := clip.Rect(image.Rectangle{Max: size}).Push(gtx.Ops)
			if state.duration > 0 {
				event.Op(gtx.Ops, &p.scrub)
				pointer.CursorPointer.Add(gtx.Ops)
				semantic.DescriptionOp(p.l.T("audio.seek")).Add(gtx.Ops)
			}
			drawMusicProgress(gtx, size, progress, state.playing && !p.scrub.active)
			trackClip.Pop()
			if p.scrub.active {
				gtx.Constraints.Min = image.Point{}
				macro := op.Record(gtx.Ops)
				d := pill(gtx, playTime(elapsed))
				badge := macro.Stop()
				x := max(0, min(size.X-d.Size.X, int(progress*float32(size.X))-d.Size.X/2))
				pos := op.Offset(image.Pt(x, -d.Size.Y+size.Y/4)).Push(gtx.Ops)
				badge.Add(gtx.Ops)
				pos.Pop()
			}
			return layout.Dimensions{Size: size}
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			left, right := playTime(elapsed), "—"
			if state.loading {
				left = p.l.T("history.loading")
			}
			if duration > 0 {
				right = playTime(duration)
			}
			return layout.Flex{}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return label(gtx, left, token.TypestyleLabelMedium, sc.SurfaceVariant.OnColor, 1)
				}),
				layout.Flexed(1, layout.Spacer{}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return label(gtx, right, token.TypestyleLabelMedium, sc.SurfaceVariant.OnColor, 1)
				}))
		}))
}

func drawMusicProgress(gtx layout.Context, size image.Point, progress float32, playing bool) {
	sc := scheme(gtx)
	if !playing {
		drawBar(gtx, size, progress, true, sc.Primary.Color, sc.OutlineVariant)
		return
	}
	end := int(progress * float32(size.X))
	y := float32(size.Y) / 2
	offset(gtx, image.Pt(end, 0), func(gtx layout.Context) layout.Dimensions {
		drawBar(gtx, image.Pt(size.X-end, size.Y), 0, false, sc.Primary.Color, sc.OutlineVariant)
		return layout.Dimensions{}
	})
	if end <= 0 {
		return
	}
	var path clip.Path
	path.Begin(gtx.Ops)
	phase := float64(gtx.Now.UnixMilli()%1200) * 2 * math.Pi / 1200
	wave := func(x int) f32.Point {
		return f32.Pt(float32(x), y+float32(math.Sin(float64(x)*2*math.Pi/float64(max(1, gtx.Dp(24)))+phase))*float32(gtx.Dp(2)))
	}
	path.MoveTo(wave(0))
	for x := gtx.Dp(2); x < end; x += max(1, gtx.Dp(2)) {
		path.LineTo(wave(x))
	}
	path.LineTo(wave(end))
	paint.FillShape(gtx.Ops, sc.Primary.Color.AsNRGBA(), clip.Stroke{Path: path.End(), Width: float32(gtx.Dp(3))}.Op())
}

func musicButtonContext(gtx layout.Context, b *button.Button, enabled bool) layout.Context {
	if !enabled {
		b.Disable()
		return gtx.Disabled()
	}
	b.Enable()
	return gtx
}

func (p *musicWindow) transport(gtx layout.Context, state audioState) layout.Dimensions {
	before, after := p.player.neighbors(false)
	gtx.Constraints.Min.X = gtx.Constraints.Max.X
	return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions { return p.modeButton(gtx, true) }),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				gtx = musicButtonContext(gtx, p.previous, before)
				return p.previous.LayoutIconOnly(gtx, p.l.T("audio.previous"), iconSkipPrevious)
			}),
			layout.Rigid(layout.Spacer{Width: 8}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				gtx = musicButtonContext(gtx, p.play, !state.loading)
				if state.playing {
					return p.play.LayoutIconOnly(gtx, p.l.T("audio.pause"), iconPauseFile)
				}
				return p.play.LayoutIconOnly(gtx, p.l.T("audio.play"), iconPlayFile)
			}),
			layout.Rigid(layout.Spacer{Width: 8}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				gtx = musicButtonContext(gtx, p.next, after)
				return p.next.LayoutIconOnly(gtx, p.l.T("audio.next"), iconSkipNext)
			}), layout.Rigid(func(gtx layout.Context) layout.Dimensions { return p.modeButton(gtx, false) }))
	})
}

func (p *musicWindow) volumeAndSpeed(gtx layout.Context, speed float64) layout.Dimensions {
	volume := p.player.loudness()
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions { return p.speed.Layout(gtx, speedText(speed)) }),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return p.queuePanel.toggle.LayoutIconOnly(gtx, p.l.T("audio.queue"), iconQueue)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if p.lyrics.toggle == nil {
				p.lyrics.toggle = button.Text()
			}
			return p.lyrics.toggle.LayoutIconOnly(gtx, p.l.T("lyrics.title"), iconLyrics)
		}),
		layout.Flexed(1, layout.Spacer{}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return p.mute.LayoutIconOnly(gtx, p.l.T("audio.volume"), volumeIcon(volume))
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			size := image.Pt(min(gtx.Constraints.Max.X, gtx.Dp(92)), gtx.Dp(32))
			if !p.volume.Dragging() {
				p.volume.Value = float32(volume)
			}
			gtx.Constraints = layout.Exact(size)
			drawBar(gtx, size, p.volume.Value, true, scheme(gtx).Primary.Color, scheme(gtx).OutlineVariant)
			return p.volume.Layout(gtx, layout.Horizontal, 0)
		}))
}

func (p *musicWindow) speedChoices(gtx layout.Context, speed float64) layout.Dimensions {
	if !p.speedsOpen {
		return layout.Dimensions{}
	}
	gtx.Constraints = layout.Exact(image.Pt(gtx.Constraints.Max.X, gtx.Dp(40)))
	labels := make([]string, len(musicSpeeds))
	for i, s := range musicSpeeds {
		labels[i] = speedText(s)
	}
	return p.presets.Layout(gtx, labels, slices.Index(musicSpeeds, speed))
}
