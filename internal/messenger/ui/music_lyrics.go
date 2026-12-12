// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"time"

	"gio-mw/token"
	"gio-mw/widget/button"
	"gioui.org/layout"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/historycache"
	"komarugram/internal/messenger/lyrics"
	"komarugram/internal/messenger/model"
	"komarugram/pkg/audiotag"
)

type musicLyrics struct {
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
	toggle                           *button.Button
	consent, retry, source, versions surface
}

func (l *musicLyrics) reset() {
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
	if l.toggle == nil {
		l.toggle = button.Text()
	}
	if l.toggle.Clicked(gtx) {
		l.open = !l.open
		l.reset()
		if l.open {
			p.queuePanel.open = false
			p.queuePanel.cancelLoad()
			p.queuePanel.resetList(gtx)
		}
	}
	if !l.open {
		return
	}
	m, state, _, ok := p.player.current()
	if !ok || m.Kind != model.MessageMusic || m.Media == nil {
		return
	}
	online := p.prefs != nil && p.prefs.Global().OnlineLyrics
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
				msg = "history.loading"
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
					if !l.online && len(l.result.Song.Lines) > 0 && l.result.Recording.URL() == "" {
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
	if active != l.active {
		l.active = active
		l.list.ScrollTo(max(0, active-1))
	}
	return l.list.Layout(gtx, len(song.Lines), func(gtx layout.Context, i int) layout.Dimensions {
		ink, style := scheme(gtx).SurfaceVariant.OnColor, token.TypestyleTitleMedium
		if active == i {
			ink, style = scheme(gtx).Primary.Color, token.TypestyleTitleLarge
		}
		txt := song.Lines[i].Text
		return layout.Inset{Top: 4, Bottom: 4}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			if !song.Timed {
				return label(gtx, txt, style, ink, 0)
			}
			return l.row(i).click.Layout(gtx, func(gtx layout.Context) layout.Dimensions { return label(gtx, txt, style, ink, 0) })
		})
	})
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
