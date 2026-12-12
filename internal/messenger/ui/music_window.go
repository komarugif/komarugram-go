// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"sync/atomic"
	"time"

	"gio-mw/defaults"
	"gio-mw/exp/appearance"
	"gio-mw/token"

	"gioui.org/io/system"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/widget"

	"komarugram/internal/appwindow"
	"komarugram/internal/messenger/chatmedia"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/preferences"
)

// Reserve the slot before Host.Open. Build and Closed run on the child's
// goroutine and may arrive after the owner has closed or opened another window.
type musicWindowSlot struct {
	current atomic.Pointer[musicWindowRequest]
}
type musicWindowRequest struct {
	window atomic.Pointer[appwindow.Window]
}

func (s *musicWindowSlot) changed(music bool) {
	if !music {
		s.close()
		return
	}
	if r := s.current.Load(); r != nil {
		if w := r.window.Load(); w != nil {
			w.Invalidate()
		}
	}
}

func (s *musicWindowSlot) close() {
	if r := s.current.Swap(nil); r != nil {
		if w := r.window.Load(); w != nil {
			w.PerformLater(system.ActionClose)
		}
	}
}

func (a *App) openMusicWindow() {
	slot := &a.musicWindow
	if r := slot.current.Load(); r != nil {
		if w := r.window.Load(); w != nil {
			w.PerformLater(system.ActionRaise)
		}
		return
	}
	r := new(musicWindowRequest)
	slot.current.Store(r)
	l, player, source := a.catalog(), a.history.audio, a.history.source
	ownerChanged := a.window.Invalidate
	opts := appwindow.Options{Title: l.T("audio.window"), Width: 400, Height: 540, Locale: a.Locale()}
	a.openWindow(appwindow.Spec{Options: opts, Build: func(w *appwindow.Window) appwindow.Content {
		p := &musicWindow{w: w, player: player, ownerChanged: ownerChanged, l: l, media: chatmedia.New(source, w.Invalidate), musicControls: newMusicControls(), store: a.store, source: source, mode: a.themeMode, prefs: a.preferences}
		p.stopMotion = watchAuxiliaryMotion(w, a.preferences)
		p.unsubscribe = a.preferences.Subscribe(w.Invalidate)
		r.window.Store(w)
		if slot.current.Load() != r {
			w.PerformLater(system.ActionClose)
		}
		return p
	}, Closed: func() { slot.current.CompareAndSwap(r, nil) }})
}

type musicWindow struct {
	w                                     *appwindow.Window
	player                                *audioPlayer
	ownerChanged, unsubscribe, stopMotion func()
	l                                     localization.Catalog
	media                                 *chatmedia.Manager
	images                                imageOps
	cover                                 audioRow
	compact                               layout.List
	musicControls
	lyrics     musicLyrics
	prefs      *preferences.Store
	orderError toast
	queuePanel musicQueuePanel
	store      model.Store
	source     model.ConversationStore
	shown      model.MessageKey
	closing    bool
	mode       func() themeMode
	theme      *token.Theme
	fonts      uint64
	dark       bool
}

func (p *musicWindow) Locale() system.Locale { return WindowLocale(p.l) }

func (p *musicWindow) Theme(gtx layout.Context) *token.Theme {
	mode := p.mode()
	dark := mode == themeDark || mode == themeAuto && p.w.Appearance.Scheme() == appearance.Dark
	if fonts := defaults.FontsVersion(); p.theme == nil || fonts != p.fonts || dark != p.dark {
		p.fonts, p.dark = fonts, dark
		p.theme = defaults.NewTheme(gtx, appColors{}.scheme(dark))
	}
	p.w.SetFrameDark(dark)
	p.w.SetFrameColor(p.theme.Scheme.Surface.Color.AsNRGBA())
	return p.theme
}

func (p *musicWindow) Update(gtx layout.Context) {
	if err := p.player.takeQueueError(); err != nil {
		p.orderError.Show(mediaErrorText(err))
	}
	p.updateQueue(gtx)
	p.updateLyrics(gtx)
	p.updateControls(gtx)
}

func (p *musicWindow) Layout(gtx layout.Context) {
	m, state, speed, active := p.player.current()
	if !active || m.Kind != model.MessageMusic || m.Media == nil {
		if !p.closing {
			p.closing = true
			p.w.PerformLater(system.ActionClose)
		}
		return
	}
	if p.shown != m.Key {
		p.scrub.active = false
		p.speedsOpen = false
	}
	q := &p.queuePanel
	q.init()
	session, tracks, shuffle, repeat := p.player.queueView()
	if q.session != session {
		q.adding = false
		q.chat = 0
		q.cancelLoad()
		q.resetList(gtx)
	}
	q.session, q.tracks, q.shuffle, q.repeat = session, tracks, shuffle, repeat
	p.shown = m.Key
	p.images.BeginFrame()
	defer p.images.EndFrame()
	defer mediaFrame(gtx, p.media)()
	if state.playing {
		gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(100 * time.Millisecond)})
	}
	sc := scheme(gtx)
	fillRect(gtx, sc.Surface.Color, gtx.Constraints.Max)
	layout.UniformInset(20).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			if gtx.Constraints.Max.Y >= gtx.Dp(260) {
				return p.nowPlaying(gtx, m, state, speed)
			}
			p.compact.Axis = layout.Vertical
			return p.compact.Layout(gtx, 1, func(gtx layout.Context, _ int) layout.Dimensions {
				gtx.Constraints.Max.Y = gtx.Dp(260)
				return p.nowPlaying(gtx, m, state, speed)
			})
		})
	})
	p.orderError.Layout(gtx, image.Rectangle{Max: gtx.Constraints.Max})
}

func (p *musicWindow) nowPlaying(gtx layout.Context, m model.Message, state audioState, speed float64) layout.Dimensions {
	sc := scheme(gtx)
	gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(400))
	title, artist := audioTitle(m, gtx.Now, p.l)
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min.X = gtx.Constraints.Max.X
			if p.lyrics.open {
				if p.lyrics.key != m.Key || p.lyrics.mediaID != m.Media.ID {
					return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return label(gtx, p.l.T("history.loading"), token.TypestyleBodyMedium, sc.SurfaceVariant.OnColor, 1)
					})
				}
				return p.layoutLyrics(gtx, state)
			}
			if p.queuePanel.open {
				return p.layoutQueue(gtx)
			}
			return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return p.artwork(gtx, m)
			})
		}), vspace(12),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return label(gtx, title, token.TypestyleTitleLarge, sc.Surface.OnColor, 2)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return label(gtx, artist, token.TypestyleBodyMedium, sc.SurfaceVariant.OnColor, 1)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions { return p.timeline(gtx, m, state) }),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions { return p.transport(gtx, state) }),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions { return p.volumeAndSpeed(gtx, speed) }),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions { return p.speedChoices(gtx, speed) }),
	)
}

func (p *musicWindow) artwork(gtx layout.Context, m model.Message) layout.Dimensions {
	sc := scheme(gtx)
	side := min(gtx.Constraints.Max.X, gtx.Constraints.Max.Y)
	if side <= 0 {
		return layout.Dimensions{}
	}
	size := image.Pt(side, side)
	defer clip.UniformRRect(image.Rectangle{Max: size}, gtx.Dp(16)).Push(gtx.Ops).Pop()
	gtx.Constraints = layout.Exact(size)
	if im := p.cover.songCover(p.media, m, size); im != nil {
		return widget.Image{Src: p.images.Op(im), Fit: widget.Cover, Position: layout.Center}.Layout(gtx)
	}
	fillRect(gtx, sc.PrimaryContainer.Color, size)
	return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		d := min(side, gtx.Dp(64))
		return exact(gtx, image.Pt(d, d), func(gtx layout.Context) layout.Dimensions { return iconMusic(gtx, sc.PrimaryContainer.OnColor) })
	})
}

func (p *musicWindow) SetSuspended(hidden bool) {
	if hidden {
		p.images.Release()
		p.media.Release()
		p.cover = audioRow{}
	}
}

func (p *musicWindow) Close() {
	p.lyrics.reset()
	p.queuePanel.cancelLoad()
	p.stopMotion()
	p.unsubscribe()
	p.media.Close()
	p.images.Release()
}

func (v *audioPlayer) notifyMusicWindowLocked() {
	if v.changed != nil {
		v.changed(v.msg.Kind == model.MessageMusic)
	}
}

// Both windows issue commands to the same player. A click on a song that
// ended between frames must not pause its successor.
func (v *audioPlayer) toggleMusic(key model.MessageKey) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.key == key && v.msg.Kind == model.MessageMusic && v.playback != nil {
		v.togglePlaybackLocked()
	}
}

func (v *audioPlayer) togglePlaybackLocked() {
	if v.playback.Playing() {
		v.playback.Pause()
	} else {
		v.playback.Resume()
	}
}
