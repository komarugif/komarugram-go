// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"math"
	"time"

	"gio-mw/token"
	"gio-mw/wdk"
	"gioui.org/unit"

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
	play, previous, next, mute, speed surface
	volume                            widget.Float

	scrub musicScrub
}

type musicScrub struct {
	width    int
	active   bool
	fraction float32
	key      model.MessageKey
	id       pointer.ID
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
			if p.lyrics.open {
				p.lyrics.dismiss()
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
			if state.duration > 0 && !state.loading {
				event.Op(gtx.Ops, &p.scrub)
				pointer.CursorPointer.Add(gtx.Ops)
				semantic.DescriptionOp(p.l.T("audio.seek")).Add(gtx.Ops)
			}
			v := &p.visual
			amp := v.wave.AnimateFor(gtx, wdk.AnimationProgress, boolAmount(state.playing && wdk.AnimationEnabled(gtx, wdk.AnimationProgress)))
			bubble := v.bubble.AnimateFor(gtx, wdk.AnimationProgress, boolAmount(p.scrub.active))
			if v.hasProgress && !p.scrub.active && math.Abs(float64(progress-v.prior)) > 0.05 && wdk.AnimationEnabled(gtx, wdk.AnimationProgress) {
				v.delta = v.prior - progress
				v.jump = playerSpring{last: gtx.Now}
			}
			v.prior, v.hasProgress = progress, true
			if p.scrub.active {
				v.delta = 0
			}
			if v.delta != 0 {
				amount := v.jump.value(gtx, true, false)
				progress = min(1, max(0, progress+v.delta*(1-amount)))
				if amount == 1 {
					v.delta = 0
				}
			}
			drawMusicProgress(gtx, size, progress, amp, bubble, v.phase)
			trackClip.Pop()
			if bubble > 0 {
				defer paint.PushOpacity(gtx.Ops, bubble).Pop()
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

func drawMusicProgress(gtx layout.Context, size image.Point, progress, amplitude, drag float32, phase float64) {
	sc := scheme(gtx)
	end := int(progress * float32(size.X))
	y := size.Y / 2
	stroke := max(1, gtx.Dp(4))
	bar := func(x0, x1, h int, c token.MatColor) {
		if x0 >= x1 {
			return
		}
		shape := clip.UniformRRect(image.Rect(x0, y-h/2, x1, y-h/2+h), min(stroke, h)/2)
		paint.FillShape(gtx.Ops, c.AsNRGBA(), shape.Op(gtx.Ops))
	}
	gap := gtx.Dp(5)
	bar(end+gap, size.X, stroke, sc.OutlineVariant)
	thin := gtx.Dp(unit.Dp(4 - 2*drag))
	thumb := min(max(0, size.X-thin), max(0, end-thin/2))
	bar(thumb, thumb+thin, gtx.Dp(18), sc.Primary.Color)
	end -= gap
	if end <= 0 {
		return
	}
	if amplitude <= 0 {
		bar(0, end, stroke, sc.Primary.Color)
		return
	}
	var path clip.Path
	path.Begin(gtx.Ops)
	amplitude *= min(1, progress*10)
	wave := func(x int) f32.Point {
		return f32.Pt(float32(x), float32(y)+float32(math.Sin(float64(x)*2*math.Pi/float64(max(1, gtx.Dp(40)))+phase))*float32(gtx.Dp(3))*amplitude)
	}
	path.MoveTo(wave(0))
	for x := gtx.Dp(2); x < end; x += max(1, gtx.Dp(2)) {
		path.LineTo(wave(x))
	}
	path.LineTo(wave(end))
	paint.FillShape(gtx.Ops, sc.Primary.Color.AsNRGBA(), clip.Stroke{Path: path.End(), Width: float32(stroke)}.Op())
}

func musicIcon(gtx layout.Context, b *surface, name string, icon wdk.IconWidget, w, h, r, d unit.Dp, bg, ink token.MatColor) layout.Dimensions {
	size := gtx.Constraints.Constrain(image.Pt(gtx.Dp(w), gtx.Dp(h)))
	if gtx.Focused(&b.click) {
		bg = token.LerpColor(scheme(gtx).Surface.Color, ink, 0.3)
	}
	return b.Layout(gtx, size, surfaceStyle{radius: gtx.Dp(r), background: bg, content: ink, button: name}, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints = layout.Exact(size)
		return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			side := min(size.X, size.Y, gtx.Dp(d))
			return exact(gtx, image.Pt(side, side), func(gtx layout.Context) layout.Dimensions { return icon(gtx, ink) })
		})
	})
}

func (p *musicWindow) transport(gtx layout.Context, state audioState, pause float32) layout.Dimensions {
	sc := scheme(gtx)
	before, after := p.player.neighbors(false)
	side, h, gap := unit.Dp(56), unit.Dp(72), unit.Dp(8)
	if gtx.Constraints.Max.X < gtx.Dp(310) || gtx.Constraints.Max.Y < gtx.Dp(72) {
		side, h, gap = 44, 56, 4
	}
	// Keep the total width constant as the pressed button grows.
	prev := unit.Dp(p.visual.presses[0].value(gtx, p.previous.click.Pressed(), true))
	center := unit.Dp(p.visual.presses[1].value(gtx, p.play.click.Pressed(), true))
	next := unit.Dp(p.visual.presses[2].value(gtx, p.next.click.Pressed(), true))
	width := h + unit.Dp(24*(1-pause))
	grow := width * 0.15 * center
	skip := func(b *surface, k string, icon wdk.IconWidget, enabled bool, press unit.Dp) layout.FlexChild {
		return layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			ink := sc.PrimaryContainer.OnColor
			if !enabled {
				gtx = gtx.Disabled()
				ink = ink.SetOpacity(0.38)
			}
			return musicIcon(gtx, b, p.l.T(k), icon, side*(1+0.15*press)-grow/2, side, side/2-(side/2-12)*press, 26, sc.PrimaryContainer.Color, ink)
		})
	}
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions { return p.modeButton(gtx, true) }),
		layout.Flexed(1, layout.Spacer{}.Layout),
		skip(&p.previous, "audio.previous", iconSkipPrevious, before, prev),
		layout.Rigid(layout.Spacer{Width: gap}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			k := "audio.play"
			if state.playing {
				k = "audio.pause"
			}
			ink := sc.Primary.OnColor
			if state.loading {
				gtx = gtx.Disabled()
				ink = ink.SetOpacity(0.38)
			}
			radius := unit.Dp(float32(h) * (0.33 + 0.17*pause))
			return musicIcon(gtx, &p.play, p.l.T(k), playGlyph(pause), width+grow-side*0.15*(prev+next), h, radius-(radius-16)*center, 36, sc.Primary.Color, ink)
		}), layout.Rigid(layout.Spacer{Width: gap}.Layout),
		skip(&p.next, "audio.next", iconSkipNext, after, next),
		layout.Flexed(1, layout.Spacer{}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions { return p.modeButton(gtx, false) }))
}

func (p *musicWindow) volumeAndSpeed(gtx layout.Context, speed float64) layout.Dimensions {
	volume := p.player.loudness()
	sc := scheme(gtx)
	width := unit.Dp(62)
	if gtx.Constraints.Max.X < gtx.Dp(330) {
		width = 46
	}
	mode := func(b *surface, k string, icon wdk.IconWidget, active bool) layout.FlexChild {
		return layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			bg, ink := sc.SurfaceContainer, sc.Surface.OnColor
			if active {
				bg = sc.Primary.Color
			}
			index := 0
			if b == &p.queuePanel.toggle {
				index = 1
			}
			selected := unit.Dp(p.visual.modes[index].value(gtx, active, true))
			if selected > 0.5 {
				ink = sc.Primary.OnColor
			}
			return musicIcon(gtx, b, p.l.T(k), icon, width, 48, 13+11*selected, 24, bg, ink)
		})
	}
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			size := image.Pt(gtx.Dp(62), gtx.Dp(36))
			outline := clip.UniformRRect(image.Rectangle{Max: size}, size.Y/2)
			paint.FillShape(gtx.Ops, sc.OutlineVariant.AsNRGBA(), clip.Stroke{Path: outline.Path(gtx.Ops), Width: float32(gtx.Dp(1))}.Op())
			return p.speed.Layout(gtx, size, surfaceStyle{radius: size.Y / 2, content: sc.Primary.Color, button: p.l.T("player.speed")}, func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints = layout.Exact(size)
				return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return label(gtx, speedText(speed), token.TypestyleLabelLarge, sc.Surface.OnColor, 1)
				})
			})
		}),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			// Center the volume group in the space between speed and the two
			// view buttons, even after the slider reaches its maximum width.
			return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return musicIcon(gtx, &p.mute, p.l.T("audio.volume"), volumeIcon(volume), 38, 40, 19, 20, token.MatColor{}, sc.SurfaceVariant.OnColor)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						size := image.Pt(min(gtx.Constraints.Max.X*2/3, gtx.Dp(160)), gtx.Dp(32))
						if !p.volume.Dragging() {
							p.volume.Value = float32(volume)
						}
						gtx.Constraints = layout.Exact(size)
						if size.X > 0 {
							drawBar(gtx, size, p.volume.Value, true, sc.Primary.Color, sc.OutlineVariant)
						}
						return p.volume.Layout(gtx, layout.Horizontal, 0)
					}))
			})
		}),
		mode(&p.lyrics.toggle, "lyrics.title", iconLyrics, p.lyrics.open),
		layout.Rigid(layout.Spacer{Width: 2}.Layout),
		mode(&p.queuePanel.toggle, "audio.queue", iconQueue, p.queuePanel.open))
}
