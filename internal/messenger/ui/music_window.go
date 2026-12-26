// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"fmt"
	"image"
	"math"
	"sync/atomic"

	"gio-mw/defaults"
	"gio-mw/exp/appearance"
	"gio-mw/token"

	"gioui.org/io/system"
	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"

	"komarugram/internal/appwindow"
	"komarugram/internal/messenger/chatmedia"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/preferences"
)

const (
	musicInitialWidth  unit.Dp = 420
	musicInitialHeight unit.Dp = 760
	musicMaxWidth              = 960 // pixels between the column's outer margins
)

// Reserve the slot before Host.Open. Build and Closed run on the child's
// goroutine and may arrive after the owner has closed or opened another window.
type musicWindowSlot struct {
	action  atomic.Pointer[musicAction]
	current atomic.Pointer[musicWindowRequest]
}
type musicWindowRequest struct {
	window atomic.Pointer[appwindow.Window]
	// kept says the window is closed with what plays going on: as the
	// account locks, or as it collapses into the main window.
	kept atomic.Bool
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
		r.kept.Store(true)
		if w := r.window.Load(); w != nil {
			w.PerformLater(system.ActionClose)
		}
	}
}

// openMusicWindow opens the window of the account's music, or raises it.
// It lives on its own: it needs nothing of this window, which may close
// first; see Music.
func (a *App) openMusicWindow() {
	music := a.music
	slot := &music.window
	if r := slot.current.Load(); r != nil {
		if w := r.window.Load(); w != nil {
			w.PerformLater(system.ActionRaise)
		}
		return
	}
	r := new(musicWindowRequest)
	slot.current.Store(r)
	l, source, store, prefs := a.catalog(), a.history.source, a.store, a.preferences
	mode := func() themeMode { return themeMode(prefs.Global().Theme) }
	opts := appwindow.Options{Title: l.T("audio.window"), Width: musicInitialWidth, Height: musicInitialHeight, Locale: a.Locale()}
	a.openWindow(appwindow.Spec{Options: opts, Build: func(w *appwindow.Window) appwindow.Content {
		p := &musicWindow{w: w, player: music.player, ownerChanged: music.ownerChanged, l: l, media: chatmedia.New(source, w.Invalidate), store: store, source: source, mode: mode, prefs: prefs}
		p.music, p.request = music, r
		p.stopMotion = watchAuxiliaryMotion(w, prefs)
		p.unsubscribe = prefs.Subscribe(w.Invalidate)
		r.window.Store(w)
		if slot.current.Load() != r {
			w.PerformLater(system.ActionClose)
		}
		return p
	}, Closed: func() { slot.current.CompareAndSwap(r, nil) }})
}

type musicWindow struct {
	caption int
	// music is the account's player the window is of, and request the
	// window's place in its slot; nil in tests that draw the window alone.
	music   *Music
	request *musicWindowRequest
	// profile saves to the account's playlist where there is no music.
	profile *chatInfo
	visual  musicVisuals
	menu    musicMenu
	// tips shows the tooltips of the player's buttons.
	tips         tooltips
	artworkImage image.Image
	playing      bool

	w                                     *appwindow.Window
	player                                *audioPlayer
	ownerChanged, unsubscribe, stopMotion func()
	l                                     localization.Catalog
	media                                 *chatmedia.Manager
	images                                imageOps
	cover                                 audioRow
	compact                               layout.List
	musicControls
	lyrics musicLyrics
	prefs  *preferences.Store
	// notice tells what came of what the window did: errors, a song
	// forwarded, a value copied.
	notice toast
	// forward is the picker of the chat to forward the song to, over the
	// window, as the media viewer's; avatars draws the chats' avatars in
	// it while it is open.
	forward forwardPicker
	avatars *avatarImages
	// titleMarquee runs the title of the song across its line when it is
	// too long for it.
	titleMarquee marquee
	queuePanel   musicQueuePanel
	store        model.Store
	source       model.ConversationStore
	shown        model.MessageKey
	closing      bool
	mode         func() themeMode
	theme        *token.Theme
	fonts        uint64
	dark         bool
}

// appwindow removes its own caption from the content constraints.
func (p *musicWindow) SetNativeView(_ uintptr, caption int) { p.caption = caption }

func (p *musicWindow) canCompact(gtx layout.Context) bool {
	if p.w != nil && !p.w.Resizable() {
		return false
	}
	size := gtx.Constraints.Max
	return size.X > gtx.Dp(musicInitialWidth) || size.Y+p.caption > gtx.Dp(musicInitialHeight)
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
		p.notice.Show(mediaErrorText(err))
	}
	if p.updateForward(gtx) {
		// The picker takes the keys and the pointer while it is open.
		return
	}
	if p.updateMenu(gtx) {
		return
	}
	p.updateCover(gtx)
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
	if p.visual.suspended {
		return
	}
	if p.shown != m.Key {
		if p.shown != (model.MessageKey{}) {
			v := &p.visual
			v.previous = p.artworkImage
			v.swap = playerSpring{last: gtx.Now}
			v.switching = true
			v.direction = songIndex(p.queuePanel.tracks, m.Key) - songIndex(p.queuePanel.tracks, p.shown)
		}
		if offset := p.visual.drag.offset; offset != 0 && p.visual.switching {
			p.visual.direction = 1
			if offset > 0 {
				p.visual.direction = -1
			}
			p.visual.swap.position = math.Abs(float64(offset))
		}
		p.visual.drag = coverGesture{}
		p.visual.hasProgress = false
		p.visual.delta = 0
		p.visual.phase = 0
		p.scrub.active = false
		p.menu.page = ""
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
	p.player.mu.Lock()
	q.reversed = session != nil && session.reversed
	p.player.mu.Unlock()
	p.shown = m.Key
	p.images.BeginFrame()
	defer p.images.EndFrame()
	defer mediaFrame(gtx, p.media)()
	p.playing = state.playing
	if p.prefs != nil {
		p.visual.prefs, _ = p.prefs.MusicSettings()
	}
	viewport := gtx.Constraints.Max
	margin := gtx.Dp(20)
	if viewport.X < gtx.Dp(360) {
		margin = gtx.Dp(12)
	}
	width := min(musicMaxWidth, max(0, viewport.X-2*margin))
	// StatusFit rounds requests into decode buckets as the window grows.
	side := min(musicMaxWidth, max(gtx.Dp(musicInitialWidth), min(width, viewport.Y)))
	p.artworkImage = p.cover.songCover(p.media, m, image.Pt(side, side))
	var tint image.Image
	if !p.visual.prefs.PlainCover {
		tint = p.artworkImage
	}
	defer p.visual.palette.apply(gtx, tint)()
	p.background(gtx, state, speed)
	// The tooltips of its buttons show over all of it, its menus too.
	tips := p.tips.begin(gtx)
	// An open menu covers the player with its dimming, which takes the
	// pointer: what is under it sees the pointer leave, as under the app's
	// other menus. Disabling it instead would leave the menu's button
	// hovered, for it would never see the pointer go.
	// The same column positions the controls and their popups. Record
	// the vertical edges of the two button rows as they are measured.
	left := (viewport.X - width) / 2
	anchors := image.Rect(left, 0, left+width, 0)
	layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints = layout.Exact(image.Pt(width, viewport.Y))
		if viewport.Y >= gtx.Dp(410) {
			return p.nowPlaying(gtx, m, state, speed, &anchors)
		}
		p.compact.Axis = layout.Vertical
		dims := p.compact.Layout(gtx, 1, func(gtx layout.Context, _ int) layout.Dimensions {
			gtx.Constraints = layout.Exact(image.Pt(width, gtx.Dp(410)))
			return p.nowPlaying(gtx, m, state, speed, &anchors)
		})
		anchors = anchors.Sub(image.Pt(0, p.compact.Position.Offset))
		return dims
	})
	p.layoutMenu(gtx, m, state, speed, anchors)
	p.layoutForward(gtx)
	p.notice.Layout(gtx, image.Rectangle{Max: gtx.Constraints.Max})
	p.tips.layout(gtx)
	tips.Pop()
}

func (p *musicWindow) nowPlaying(gtx layout.Context, m model.Message, state audioState, speed float64, anchors *image.Rectangle) layout.Dimensions {
	gap, extra := unit.Dp(14), unit.Dp(0)
	if gtx.Constraints.Max.Y < gtx.Dp(600) {
		gap = 6
	}
	if gtx.Constraints.Max.Y > gtx.Dp(720) {
		extra = 16
	}
	v := &p.visual
	shrink := min(1, max(0, v.shrink.value(gtx, p.queuePanel.open || p.lyrics.open, false)))
	pause := v.pause.value(gtx, !state.playing, false)
	queueAlpha := v.queue.Animate(gtx, boolAmount(p.queuePanel.open))
	lyricsAlpha := v.lyrics.Animate(gtx, boolAmount(p.lyrics.open))
	return layout.Inset{Top: gap, Bottom: gap + extra}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		bottom := gtx.Dp(gap) + gtx.Constraints.Max.Y
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				dims := p.header(gtx)
				anchors.Min.Y = gtx.Dp(gap) + dims.Size.Y
				return dims
			}), vspace(gap),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				size := gtx.Constraints.Max
				gtx.Constraints = layout.Exact(size)
				if v.showLights {
					p.drawLights(gtx, shrink)
				}
				stage := clip.Rect(image.Rectangle{Max: size}).Push(gtx.Ops)
				blend := shrink * shrink * (3 - 2*shrink)
				playerPane(gtx, lyricsAlpha*blend, func(gtx layout.Context) layout.Dimensions {
					if !p.lyrics.open {
						gtx = gtx.Disabled()
					}
					if p.lyrics.key != m.Key || p.lyrics.mediaID != m.Media.ID {
						return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions { return p.lyrics.loading.sized(gtx, p.l, 36) })
					}
					return p.layoutLyrics(gtx, state)
				})
				if lyricsAlpha == 0 && !p.lyrics.open && p.lyrics.key != (model.MessageKey{}) {
					p.lyrics.reset()
				}
				playerPane(gtx, queueAlpha*blend, func(gtx layout.Context) layout.Dimensions {
					if !p.queuePanel.open {
						gtx = gtx.Disabled()
					}
					return p.layoutQueue(gtx)
				})
				if queueAlpha == 0 && !p.queuePanel.open {
					p.queuePanel.covers = nil
				}
				stage.Pop()
				full := int(float32(min(size.X, size.Y)) * (1 - 0.06*pause))
				small := gtx.Dp(50)
				side := full + int(float32(small-full)*shrink)
				start := image.Pt((size.X-full)/2, (size.Y-full)/2)
				end := image.Pt(0, size.Y+gtx.Dp(gap))
				pos := start.Add(image.Pt(int(float32(end.X-start.X)*shrink), int(float32(end.Y-start.Y)*shrink)))
				// Keep the bottom edge above the title until the cover fits
				// in the space already vacated by the moving text.
				room := int(float32(gtx.Dp(64))*shrink) - pos.X
				// Ease down into the thumbnail slot over the last part of the travel.
				rise := min(1, max(0, float32(side-room)/float32(max(1, small))))
				pos.Y = min(pos.Y, end.Y-side+int(float32(small)*(1-rise)*(1-rise)))
				offset(gtx, pos, func(gtx layout.Context) layout.Dimensions {
					radius := min(side/2, gtx.Dp(unit.Dp(28-14*shrink)))
					if v.showParticles && side > 0 && shrink < 1 {
						v.particles.step(v.step, float32(radius)/float32(side), v.sound)
						v.particles.draw(gtx, side, image.Rectangle{Max: size}.Sub(pos), 1-shrink, v.sound.mid)
					}
					return p.drawCover(gtx, side, radius, shrink)
				})
				return layout.Dimensions{Size: size}
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				width := gtx.Constraints.Max.X
				height := gtx.Dp(50)
				title, artist := audioTitle(m, gtx.Now, p.l)
				sc := scheme(gtx)
				return layout.Inset{Top: gap}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints = layout.Exact(image.Pt(width, height))
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(layout.Spacer{Width: unit.Dp(64 * shrink)}.Layout),
						layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
							style := token.TypestyleTitleLargeEmphasized
							if width < gtx.Dp(340) {
								style = token.TypestyleTitleMediumEmphasized
							}
							return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									// A title too long for the line runs across it.
									return p.titleMarquee.Layout(gtx, title, style, sc.Surface.OnColor)
								}),
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									return label(gtx, artist, token.TypestyleBodyMedium, sc.SurfaceVariant.OnColor, 1)
								}))
						}), layout.Rigid(func(gtx layout.Context) layout.Dimensions { return p.heart(gtx, m) }))
				})
			}), vspace(gap),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions { return p.timeline(gtx, m, state) }), vspace(gap+extra/2),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions { return p.transport(gtx, state, pause) }), vspace(gap+extra),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				dims := p.volumeAndSpeed(gtx, speed)
				anchors.Max.Y = bottom - dims.Size.Y
				return dims
			}))
	})
}

func (p *musicWindow) header(gtx layout.Context) layout.Dimensions {
	sc := scheme(gtx)
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return p.musicIcon(gtx, &p.menu.collapse, p.l.T("player.collapse"), iconExpandMore, 40, 40, 20, 22, token.MatColor{}, sc.Surface.OnColor)
		}),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			title := p.l.T("audio.queue")
			q := &p.queuePanel
			if q.session != nil && q.session.origin.own {
				title = p.l.T("player.own")
			}
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return centeredLabel(gtx, title, token.TypestyleTitleMediumEmphasized, sc.Surface.OnColor, 1)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					i := songIndex(q.tracks, p.shown)
					if i < 0 {
						return layout.Dimensions{}
					}
					if q.reversed {
						i = len(q.tracks) - 1 - i
					}
					return centeredLabel(gtx, fmt.Sprintf(p.l.T("player.position"), i+1, len(q.tracks)), token.TypestyleBodySmall, sc.SurfaceVariant.OnColor, 1)
				}))
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return p.musicIcon(gtx, &p.menu.more, p.l.T("player.menu"), iconMore, 40, 40, 20, 22, token.MatColor{}, sc.Surface.OnColor)
		}))
}

func (p *musicWindow) drawCover(gtx layout.Context, side, radius int, compact float32) layout.Dimensions {
	v := &p.visual
	if v.switching {
		t := min(1, max(0, v.swap.value(gtx, true, false)))
		if t < 1 {
			// A skip slides in from the adjacent side. A distant selection and
			// the thumbnail in a compact view crossfade in place.
			travel := 0
			if v.direction == 1 || v.direction == -1 {
				travel = int(float32(side+gtx.Dp(20))*(1-compact)) * v.direction
			}
			layer := func(im image.Image, x int, alpha float32) layout.Dimensions {
				defer paint.PushOpacity(gtx.Ops, alpha).Pop()
				d := int(float32(side) * (0.94 + 0.06*alpha))
				return offset(gtx, image.Pt(x+(side-d)/2, (side-d)/2), func(gtx layout.Context) layout.Dimensions { return p.artwork(gtx, im, d, radius) })
			}
			layer(v.previous, -int(float32(travel)*t), 1-t)
			return layer(p.artworkImage, int(float32(travel)*(1-t)), t)
		}
		v.previous = nil
		v.switching = false
	}
	if compact == 0 && !p.queuePanel.open && !p.lyrics.open {
		defer v.drag.place(gtx, side).Pop()
	} else {
		v.drag = coverGesture{}
	}
	return p.artwork(gtx, p.artworkImage, side, radius)
}

func (p *musicWindow) artwork(gtx layout.Context, im image.Image, side, radius int) layout.Dimensions {
	sc := scheme(gtx)
	if side <= 0 {
		return layout.Dimensions{}
	}
	size := image.Pt(side, side)
	defer clip.UniformRRect(image.Rectangle{Max: size}, radius).Push(gtx.Ops).Pop()
	gtx.Constraints = layout.Exact(size)
	if im != nil {
		return widget.Image{Src: p.images.Op(im), Fit: widget.Cover, Position: layout.Center}.Layout(gtx)
	}
	fillRect(gtx, sc.PrimaryContainer.Color, size)
	return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		d := min(side, gtx.Dp(64))
		return exact(gtx, image.Pt(d, d), func(gtx layout.Context) layout.Dimensions { return iconMusic(gtx, sc.PrimaryContainer.OnColor) })
	})
}

func (p *musicWindow) SetSuspended(hidden bool) {
	p.visual.suspended = hidden
	if hidden {
		p.meter(false)
		p.artworkImage = nil
		p.visual = musicVisuals{suspended: true}
		p.queuePanel.covers = nil
		p.images.Release()
		p.media.Release()
		p.cover = audioRow{}
	}
}

// Close closes the window. Closed by the user with no main window to go on
// in, it ends what plays, as Telegram Desktop's player does when it is
// closed (Instance::stopAndClose): nothing would be left to stop it with.
// Collapsed, or closed as the account locks, it leaves what plays alone.
func (p *musicWindow) Close() {
	if p.music != nil && p.request != nil {
		p.music.window.current.CompareAndSwap(p.request, nil)
		if !p.request.kept.Load() && !p.music.attached() {
			p.player.stop()
		}
	}
	p.meter(false)
	p.lyrics.reset()
	p.queuePanel.cancelLoad()
	p.stopMotion()
	p.unsubscribe()
	p.media.Close()
	p.closeAvatars()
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
		v.stopFadingLocked()
		v.playback.Pause()
		v.skipDelayLocked()
	} else {
		v.playback.Resume()
	}
}
