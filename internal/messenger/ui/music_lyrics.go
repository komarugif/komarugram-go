// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"errors"
	"fmt"
	"image"
	"io"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"gio-mw/token"
	"gio-mw/wdk"
	"gioui.org/f32"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/historycache"
	"komarugram/internal/messenger/lyrics"
	"komarugram/internal/messenger/model"
	"komarugram/pkg/audiotag"
)

type musicLyrics struct {
	loading                          loadingIndicator
	follow                           wdk.FloatTween
	scrolling                        bool
	destination                      int
	manualUntil                      time.Time
	highlight                        map[int]*wdk.FloatTween
	open, online                     bool
	key                              model.MessageKey
	mediaID                          string
	cancel                           context.CancelFunc
	reply                            <-chan lyrics.Result
	result                           lyrics.Result
	choices                          []lyrics.Recording
	list                             layout.List
	active                           int
	rows                             map[int]*surface
	toggle                           surface
	consent, retry, source, versions surface
}

func (l *musicLyrics) dismiss() {
	// Keep the text for the outgoing animation, but stop the request now.
	l.open = false
	if l.cancel != nil {
		l.cancel()
		l.cancel = nil
	}
}

func (l *musicLyrics) reset() {
	l.follow = wdk.FloatTween{Duration: token.DurationMedium3}
	l.scrolling = false
	l.manualUntil = time.Time{}
	l.highlight = nil
	if l.cancel != nil {
		l.cancel()
		l.cancel = nil
	}
	l.reply = nil
	l.result = lyrics.Result{}
	l.choices = nil
	l.rows = nil
	l.active = -2
	l.list = layout.List{Axis: layout.Vertical}
	l.key = model.MessageKey{}
	l.mediaID = ""
}

// Tag reads share the open file with the decoder. stopLocked waits for
// outstanding readers before releasing the file; the window never waits.
func (v *audioPlayer) embeddedLyrics(ctx context.Context, m model.Message) string {
	v.mu.Lock()
	f, work := v.lyricsFile, v.work
	if v.key != m.Key || f == nil || work == nil {
		v.mu.Unlock()
		return ""
	}
	work.Add(1)
	v.mu.Unlock()
	defer work.Done()
	r := &lyricsReader{ctx: ctx, r: f.r, left: 32 << 20}
	return audiotag.Lyrics(r, f.size, m.Media.MIMEType)
}

type lyricsReader struct {
	ctx  context.Context
	r    io.ReaderAt
	left int
}

func (r *lyricsReader) ReadAt(b []byte, off int64) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	if len(b) > r.left {
		return 0, io.ErrUnexpectedEOF
	}
	r.left -= len(b)
	return r.r.ReadAt(b, off)
}

func (p *musicWindow) loadLyrics(m model.Message, state audioState, choice *lyrics.Recording, versions bool) {
	l := &p.lyrics
	if l.cancel != nil {
		l.cancel()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	ch := make(chan lyrics.Result, 1)
	l.cancel, l.reply = cancel, ch
	l.key, l.mediaID = m.Key, m.Media.ID
	l.active = -2
	l.rows = nil
	l.list.Position = layout.Position{}
	title := strings.TrimSpace(m.Media.Title)
	if title == "" {
		name := filepath.Base(strings.ReplaceAll(m.Media.FileName, "\\", "/"))
		if name != "." {
			title = strings.TrimSuffix(name, filepath.Ext(name))
		}
	}
	track := lyrics.Track{MediaID: m.Media.ID, Title: title, Artist: m.Media.Performer, Duration: state.duration}
	if track.Duration <= 0 {
		track.Duration = m.Media.Duration
	}
	var cache lyrics.Cache
	if s, ok := p.source.(interface{ Cache() *historycache.Cache }); ok {
		if c := s.Cache(); c != nil {
			cache = c
		}
	}
	online := l.online
	go func() {
		defer cancel()
		deliver := func(r lyrics.Result) { ch <- r; p.w.Invalidate() }
		defer crash.Recover("music lyrics", func(e *crash.Panic) { deliver(lyrics.Result{Err: e}) })
		if versions {
			hits, _, err := lyrics.Red.Search(ctx, track)
			deliver(lyrics.Result{Choices: hits, Err: err})
			return
		}
		if choice == nil {
			song := lyrics.Parse(p.player.embeddedLyrics(ctx, m))
			if len(song.Lines) > 0 {
				deliver(lyrics.Result{Song: song})
				return
			}
		}
		deliver(lyrics.Red.Lookup(ctx, track, cache, online, choice))
	}()
}

func (p *musicWindow) updateLyrics(gtx layout.Context) {
	l := &p.lyrics
	if l.toggle.Clicked(gtx) {
		if l.open {
			l.dismiss()
			return
		}
		l.reset()
		l.open = true
		p.queuePanel.open = false
		p.queuePanel.cancelLoad()
		p.queuePanel.resetList(gtx)
	}
	if !l.open {
		return
	}
	m, state, _, ok := p.player.current()
	if !ok || m.Kind != model.MessageMusic || m.Media == nil {
		return
	}
	online := false
	if p.prefs != nil {
		_, online = p.prefs.MusicSettings()
	}
	if l.key != m.Key || l.mediaID != m.Media.ID || online != l.online {
		l.reset()
		l.online = online
		if !state.loading {
			p.loadLyrics(m, state, nil, false)
		}
		return
	}
	select {
	case r := <-l.reply:
		l.reply = nil
		l.result = r
		if len(r.Choices) > 0 {
			l.choices = r.Choices
		}
	default:
	}
	if l.consent.Clicked(gtx) && p.prefs != nil {
		if err := p.prefs.SetOnlineLyrics(!online); err != nil {
			p.orderError.Show(mediaErrorText(err))
			return
		}
		l.reset()
		l.online = !online
		p.loadLyrics(m, state, nil, false)
		return
	}
	if l.reply != nil {
		return
	}
	if l.source.Clicked(gtx) {
		target := l.result.Recording.URL()
		if target == "" {
			target = "https://lrc.red/"
		}
		openLater(target)
	}
	if l.retry.Clicked(gtx) {
		l.reset()
		p.loadLyrics(m, state, nil, false)
		return
	}
	if l.versions.Clicked(gtx) {
		if len(l.choices) == 0 && online {
			p.loadLyrics(m, state, nil, true)
			return
		}
		l.result = lyrics.Result{Choices: l.choices}
		l.rows = nil
		l.list.Position = layout.Position{}
		return
	}
	for i, row := range l.rows {
		if !row.Clicked(gtx) {
			continue
		}
		if len(l.result.Song.Lines) > 0 {
			if l.result.Song.Timed && state.duration > 0 {
				p.player.seekMusic(m.Key, float32(float64(l.result.Song.Lines[i].At)/float64(state.duration)))
				p.ownerChanged()
			}
		} else if i < len(l.result.Choices) {
			p.loadLyrics(m, state, &l.result.Choices[i], false)
		}
		return
	}
}

func (p *musicWindow) layoutLyrics(gtx layout.Context, state audioState) layout.Dimensions {
	l := &p.lyrics
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			var msg string
			switch {
			case l.reply != nil || state.loading:
				return l.loading.centered(gtx, p.l, 36)
			case len(l.result.Song.Lines) > 0:
				return p.lyricLines(gtx, state.elapsed)
			case l.result.Err == nil && len(l.result.Choices) > 0:
				return p.lyricChoices(gtx)
			case errors.Is(l.result.Err, lyrics.ErrConsent):
				msg = "lyrics.consent"
			case errors.Is(l.result.Err, lyrics.ErrMissing):
				msg = "lyrics.missing"
			case errors.Is(l.result.Err, lyrics.ErrOffline):
				msg = "lyrics.offline"
			case errors.Is(l.result.Err, lyrics.ErrLimited):
				msg = "lyrics.limited"
			default:
				msg = "lyrics.unavailable"
			}
			return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return centeredLabel(gtx, p.l.T(msg), token.TypestyleBodyMedium, scheme(gtx).SurfaceVariant.OnColor, 4)
			})
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					if l.result.Recording.URL() == "" && len(l.choices) == 0 {
						return layout.Dimensions{}
					}
					return textButton(gtx, &l.source, "LRC.RED")
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					if l.reply != nil {
						return layout.Dimensions{}
					}
					if l.online && l.result.Recording.URL() != "" || len(l.choices) > 0 && l.result.Err != nil {
						return textButton(gtx, &l.versions, p.l.T("lyrics.versions"))
					}
					if l.result.Err != nil && !errors.Is(l.result.Err, lyrics.ErrConsent) && !errors.Is(l.result.Err, lyrics.ErrMissing) {
						return textButton(gtx, &l.retry, p.l.T("history.retry"))
					}
					return layout.Dimensions{}
				}),
				layout.Flexed(1, layout.Spacer{}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					if len(l.result.Song.Lines) > 0 {
						return layout.Dimensions{}
					}
					k := "lyrics.enable"
					if l.online {
						k = "lyrics.disable"
					}
					return textButton(gtx, &l.consent, p.l.T(k))
				}))
		}))
}

func (l *musicLyrics) row(i int) *surface {
	if l.rows == nil {
		l.rows = make(map[int]*surface)
	}
	if l.rows[i] == nil {
		l.rows[i] = new(surface)
	}
	return l.rows[i]
}

func (p *musicWindow) lyricLines(gtx layout.Context, elapsed time.Duration) layout.Dimensions {
	l := &p.lyrics
	song := l.result.Song
	active := song.Active(elapsed)
	// Center the active line approximately, then let Gio clamp at either
	// end. Preserve the reader's scroll for three seconds after a gesture.
	pos := l.list.Position
	if l.list.Dragging() {
		l.manualUntil = gtx.Now.Add(3 * time.Second)
		l.scrolling = false
	}
	if !l.manualUntil.IsZero() && !gtx.Now.Before(l.manualUntil) {
		l.manualUntil = time.Time{}
		l.active = -2
	}
	if active != l.active && l.manualUntil.IsZero() {
		target := max(0, active-max(1, gtx.Constraints.Max.Y/(2*max(1, gtx.Dp(42)))))
		l.follow = wdk.FloatTween{Duration: token.DurationMedium3}
		if l.active >= 0 && active == l.active+1 {
			l.follow.Animate(gtx, float32(pos.First))
		}
		l.active = active
		l.scrolling = true
		l.destination = target
	}
	following := l.scrolling
	if l.scrolling {
		value := l.follow.Animate(gtx, float32(l.destination))
		l.list.ScrollTo(int(value))
		if frac := value - float32(int(value)); frac > 0 && pos.Length > 0 {
			l.list.ScrollBy(frac)
		}
		l.scrolling = value != float32(l.destination)
	}
	if l.highlight == nil {
		l.highlight = map[int]*wdk.FloatTween{}
	}

	dims := l.list.Layout(gtx, len(song.Lines), func(gtx layout.Context, i int) layout.Dimensions {
		sc := scheme(gtx)
		txt := song.Lines[i].Text
		style := token.TypestyleTitleMediumEmphasized
		if gtx.Constraints.Max.X >= gtx.Dp(340) {
			style = token.TypestyleTitleLargeEmphasized
		}
		return layout.Inset{Top: 7, Bottom: 7}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			if !song.Timed {
				return label(gtx, txt, style, sc.Surface.OnColor, 0)
			}
			return l.row(i).click.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				tween := l.highlight[i]
				if tween == nil {
					tween = &wdk.FloatTween{Duration: token.DurationMedium3}
					l.highlight[i] = tween
				}
				amount := tween.Animate(gtx, boolAmount(i == active))
				scale := 0.95 + 0.05*amount
				defer op.Affine(f32.Affine2D{}.Scale(f32.Pt(0, float32(gtx.Dp(12))), f32.Pt(scale, scale))).Push(gtx.Ops).Pop()
				muted := token.LerpColor(sc.Surface.Color, sc.Surface.OnColor, 0.57)
				color := token.LerpColor(muted, sc.Surface.OnColor, amount)
				if i != active {
					return label(gtx, txt, style, color, 0)
				}
				gtx.Constraints.Min.X = 0
				direction := p.visual.prefs.LineProgress
				if direction != "horizontal" && direction != "vertical" {
					return label(gtx, txt, style, color, 0)
				}
				dims := label(gtx, txt, style, token.LerpColor(muted, sc.Surface.OnColor, 0.35*amount), 0)
				extent := dims.Size
				progress := lineFraction(song, i, elapsed)
				if direction == "vertical" {
					extent.Y = int(float32(extent.Y) * progress)
				} else {
					extent.X = int(float32(extent.X) * progress)
				}
				defer clip.Rect(image.Rectangle{Max: extent}).Push(gtx.Ops).Pop()
				return label(gtx, txt, style, sc.Surface.OnColor, 0)
			})
		})
	})
	if now := l.list.Position; !following && pos.Count > 0 && (now.First != pos.First || now.Offset != pos.Offset) {
		l.manualUntil = gtx.Now.Add(3 * time.Second)
	}
	return dims
}

func (p *musicWindow) lyricChoices(gtx layout.Context) layout.Dimensions {
	l := &p.lyrics
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return label(gtx, p.l.T("lyrics.choose"), token.TypestyleTitleMedium, scheme(gtx).Surface.OnColor, 1)
		}),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return l.list.Layout(gtx, len(l.result.Choices), func(gtx layout.Context, i int) layout.Dimensions {
				r := l.result.Choices[i]
				return l.row(i).click.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.UniformInset(5).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return label(gtx, r.Title, token.TypestyleLabelLarge, scheme(gtx).Surface.OnColor, 2)
							}),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return label(gtx, fmt.Sprintf("%s · %s · %s", r.Artist, r.Album, playTime(time.Duration(r.Duration*float64(time.Second)))), token.TypestyleBodySmall, scheme(gtx).SurfaceVariant.OnColor, 2)
							}))
					})
				})
			})
		}))
}

// Line timestamps give no word boundaries. Cap long instrumental gaps by
// the line length, and never let a fill extend into the next line.
func lineFraction(song lyrics.Song, i int, elapsed time.Duration) float32 {
	line := song.Lines[i]
	duration := max(time.Second, time.Duration(utf8.RuneCountInString(line.Text))*120*time.Millisecond)
	if i+1 < len(song.Lines) {
		duration = min(duration, song.Lines[i+1].At-line.At)
	}
	if duration <= 0 {
		return 1
	}
	return min(1, max(0, float32(elapsed-line.At)/float32(duration)))
}
