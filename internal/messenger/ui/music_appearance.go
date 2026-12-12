// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"math"
	"time"

	"gio-mw/token"
	"gio-mw/wdk"
	"gioui.org/f32"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"

	"komarugram/internal/messenger/preferences"
)

type musicPalette struct {
	image  image.Image
	accent token.MatColor
	base   token.MatColor
	fade   [9]wdk.ColorTween
}

// Weight colorful pixels more strongly than black borders or white lettering.
// The fixed grid bounds work independently of the size of the decoded cover.
func coverAccent(im image.Image) token.MatColor {
	b := im.Bounds()
	var red, green, blue, total uint64
	for i := range 16 {
		for j := range 16 {
			r, g, bv, a := im.At(b.Min.X+(2*i+1)*b.Dx()/32, b.Min.Y+(2*j+1)*b.Dy()/32).RGBA()
			if a < 0x8000 {
				continue
			}
			w := uint64(8 + (max(r, g, bv)-min(r, g, bv))/256)
			red += uint64(r) * w
			green += uint64(g) * w
			blue += uint64(bv) * w
			total += w
		}
	}
	if total == 0 {
		return token.MatColor{}
	}
	return token.MatColor{R: uint8(red / total / 257), G: uint8(green / total / 257), B: uint8(blue / total / 257), A: 255}
}

// Scope the cover palette to the player. Keep the existing text shaper and
// restore the caller's theme before the rest of the window draws.
func (a *musicPalette) apply(gtx layout.Context, im image.Image) func() {
	if a.image != im {
		a.image = im
		a.accent = token.MatColor{}
		if im != nil {
			a.accent = coverAccent(im)
		}
	}
	orig := wdk.GetMaterialTheme(gtx)
	sc := *orig.Scheme
	ink, bg := sc.Surface.OnColor, sc.Surface.Color
	if a.base != bg {
		a.base = bg
		a.fade = [9]wdk.ColorTween{}
	}
	tint := a.accent
	if tint.A != 0 {
		// Limit the luminance of the accent in each theme, including monochrome art.
		lo, hi := min(tint.R, tint.G, tint.B), max(tint.R, tint.G, tint.B)
		normalize := func(c uint8) uint8 { return uint8((int(c) - int(lo)) * 255 / max(80, int(hi)-int(lo))) }
		hue := token.MatColor{R: normalize(tint.R), G: normalize(tint.G), B: normalize(tint.B), A: 255}
		if hi-lo < 18 {
			hue = token.LerpColor(ink, bg, 0.5)
		}
		sc.Surface.Color = token.LerpColor(bg, hue, 0.085)
		sc.Primary.Color = token.LerpColor(ink, hue, 0.28)
		sc.Primary.OnColor = sc.Surface.Color
		sc.PrimaryContainer.Color = token.LerpColor(sc.Surface.Color, sc.Primary.Color, 0.21)
		sc.PrimaryContainer.OnColor = ink
		sc.SurfaceVariant.OnColor = token.LerpColor(ink, sc.Surface.Color, 0.22)
		sc.OutlineVariant = token.LerpColor(sc.Surface.Color, ink, 0.28)
		sc.SurfaceContainer = token.LerpColor(sc.Surface.Color, ink, 0.07)
		sc.SurfaceContainerHigh = token.LerpColor(sc.Surface.Color, ink, 0.12)
	}
	// Interpolate final colors, including the return to a theme with no
	// artwork. Interpolating the source pixel before normalization would
	// change hue abruptly near gray.
	for i, c := range []*token.MatColor{
		&sc.Surface.Color, &sc.Primary.Color, &sc.Primary.OnColor,
		&sc.PrimaryContainer.Color, &sc.PrimaryContainer.OnColor, &sc.SurfaceVariant.OnColor,
		&sc.OutlineVariant, &sc.SurfaceContainer, &sc.SurfaceContainerHigh,
	} {
		a.fade[i].Duration = token.DurationLong1
		*c = a.fade[i].Animate(gtx, *c)
	}
	themed := *orig
	themed.Scheme = &sc
	wdk.InitMaterialThemeInContext(gtx, &themed)
	return func() { wdk.InitMaterialThemeInContext(gtx, orig) }
}

type musicVisuals struct {
	drag                        coverGesture
	jump                        playerSpring
	prior, delta                float32
	hasProgress                 bool
	prefs                       preferences.MusicAppearance
	palette                     musicPalette
	shrink, pause, swap         playerSpring
	modes                       [4]playerSpring
	presses                     [3]playerSpring
	lyrics, queue, bubble, wave wdk.FloatTween
	phase                       float64
	previous                    image.Image
	switching                   bool
	direction                   int
	last                        time.Time
	level                       float32
	suspended                   bool
	metered                     *audioSource
}

func (p *musicWindow) meter(on bool) {
	var source *audioSource
	if on {
		p.player.mu.Lock()
		source = p.player.source
		p.player.mu.Unlock()
	}
	if p.visual.metered != source {
		if prev := p.visual.metered; prev != nil {
			prev.meter.Store(false)
		}
		p.visual.metered = source
		if source != nil {
			source.meter.Store(true)
		}
		p.visual.level = 0
	}
}

func (p *musicWindow) background(gtx layout.Context, state audioState, speed float64) {
	v := &p.visual
	sc := scheme(gtx)
	size := gtx.Constraints.Max
	motion := wdk.AnimationEnabled(gtx, wdk.AnimationProgress) && state.playing && !v.suspended
	particles := motion && !v.prefs.NoParticles && !p.queuePanel.open && !p.lyrics.open
	p.meter(motion && (particles || !v.prefs.NoRhythm))
	if state.playing && !v.suspended {
		interval := 100 * time.Millisecond
		if motion {
			interval = time.Second / 30
		}
		gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(interval)})
	}
	dt := min(0.25, max(0, gtx.Now.Sub(v.last).Seconds()))
	v.last = gtx.Now
	if motion {
		v.phase = math.Mod(v.phase+dt*2*math.Pi*24/40*min(speed, 2), 2*math.Pi)
	}
	v.level = max(state.level, v.level*float32(math.Exp(-5*dt)))
	strength := float32(0.095)
	if motion && !v.prefs.NoRhythm {
		strength += 0.12 * v.level
	}
	if p.queuePanel.open || p.lyrics.open {
		strength *= 0.52
	}
	base := sc.Surface.Color
	glow := token.LerpColor(base, sc.Primary.Color, strength)
	mid := size.Y * 2 / 5
	for _, part := range []struct {
		y0, y1     int
		start, end token.MatColor
	}{{0, mid, base, glow}, {mid, size.Y, glow, base}} {
		paint.LinearGradientOp{Stop1: f32.Pt(0, float32(part.y0)), Stop2: f32.Pt(0, float32(part.y1)), Color1: part.start.AsNRGBA(), Color2: part.end.AsNRGBA()}.Add(gtx.Ops)
		area := clip.Rect(image.Rect(0, part.y0, size.X, part.y1)).Push(gtx.Ops)
		paint.PaintOp{}.Add(gtx.Ops)
		area.Pop()
	}
	if !particles {
		return
	}
	// Fixed seeds and the source clock keep seeks deterministic. No particle
	// objects or timers survive suspension.
	t := state.elapsed.Seconds()
	radius := float64(min(size.X, gtx.Dp(450))) * 0.48
	for i := range 96 {
		phase := math.Mod(float64(i)*0.618+t*0.24, 1)
		angle := float64(i) * 2.4
		r := radius * (0.68 + phase*(0.65+0.25*float64(v.level)))
		x := size.X/2 + int(math.Cos(angle)*r)
		y := mid + int(math.Sin(angle)*r) - int(phase*28)
		d := max(1, gtx.Dp(1))
		if i%4 == 0 {
			d = gtx.Dp(2)
		}
		col := sc.Primary.Color.SetOpacity(token.OpacityLevel((0.16 + 0.24*float64(v.level)) * (1 - phase)))
		paint.FillShape(gtx.Ops, col.AsNRGBA(), clip.Ellipse(image.Rect(x, y, x+d, y+d)).Op(gtx.Ops))
	}
}
