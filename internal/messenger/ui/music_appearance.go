// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"math"
	"runtime"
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
	fade   [10]wdk.ColorTween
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
		a.fade = [10]wdk.ColorTween{}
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
		// The settings' sliders draw their track in it.
		sc.SecondaryContainer.Color = sc.PrimaryContainer.Color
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
		&sc.SecondaryContainer.Color,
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
	tap                         *rhythmMeter
	lights                      rhythmLights
	particles                   coverParticles
	sound                       rhythmFrame
	step                        float32
	showParticles, showLights   bool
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
	v := &p.visual
	if v.metered == source {
		return
	}
	if v.metered != nil {
		// Closing a previous window must not detach its replacement.
		v.metered.meter.CompareAndSwap(v.tap, nil)
	}
	v.metered, v.tap = source, nil
	v.lights = rhythmLights{}
	v.particles = coverParticles{}
	if source != nil {
		v.tap = new(rhythmMeter)
		source.meter.Store(v.tap)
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
		if motion && runtime.GOOS != "js" {
			interval = time.Second / 30
		}
		gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(interval)})
	}
	dt := min(0.25, max(0, gtx.Now.Sub(v.last).Seconds()))
	v.last = gtx.Now
	if motion {
		v.phase = math.Mod(v.phase+dt*2*math.Pi*24/40*min(speed, 2), 2*math.Pi)
	}
	v.sound = rhythmFrame{}
	if v.tap != nil {
		v.sound = v.tap.heard(state.elapsed)
	}
	v.step = float32(min(dt, 0.05))
	v.showParticles = motion && !v.prefs.NoParticles
	v.showLights = motion && !v.prefs.NoRhythm
	dim := float32(1)
	if p.queuePanel.open || p.lyrics.open {
		dim = 0.52
	}
	strength := float32(0.095)
	if v.showLights {
		v.lights.advance(v.step, v.sound)
		strength += 0.028*v.lights.bass + 0.033*v.lights.pulse
	}
	strength *= dim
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
}
