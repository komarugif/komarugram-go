// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"cmp"
	"image"
	"strings"
	"sync/atomic"
	"time"

	"gio-mw/token"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

type inlineAudioRow struct {
	message model.Message
	player  audioRow
	send    surface
}

// Playback can outlive a query. Neither row numbers nor file IDs are
// unique across queries, and even a single page may reuse a recording.
var inlineAudioID atomic.Int64

func inlineAudioMessage(m model.Message) bool {
	return m.Key.ChatID == 0 && m.ViaBotID != 0
}

func (b *inlinePanel) addAudio(row *inlineRow, id model.MessageID) {
	r := row.result
	if row.disabled() || r.Content == nil || r.Kind != model.InlineAudio && r.Kind != model.InlineFile {
		return
	}
	// Keep the bot's send payload intact, including text-only messages.
	media := *r.Content
	mime, _, _ := strings.Cut(media.MIMEType, ";")
	media.MIMEType = strings.ToLower(strings.TrimSpace(mime))
	kind := r.ContentKind
	if kind == model.MessageFile && strings.HasPrefix(media.MIMEType, "audio/") {
		// Some bots return a plain file without Telegram audio attributes.
		kind = model.MessageMusic
		if media.MIMEType == "audio/ogg" || media.MIMEType == "audio/opus" {
			kind = model.MessageVoice
		}
	}
	if kind != model.MessageMusic && kind != model.MessageVoice {
		return
	}
	media.Title = cmp.Or(r.Title, media.Title)
	media.Performer = cmp.Or(media.Performer, r.Description)
	media.Thumbnail = cmp.Or(media.Thumbnail, r.Thumb)
	m := model.Message{
		Key:  model.MessageKey{MessageID: id},
		Kind: kind, Media: &media, ViaBotID: b.bot.ID,
		SenderName: "@" + b.bot.Username, NoForwards: true,
	}
	row.audio = &inlineAudioRow{message: m}
	if !internalAudio(m) {
		return
	}
	if m.Kind == model.MessageMusic {
		b.songs = append(b.songs, m)
	} else {
		b.voices = append(b.voices, m)
	}
}

func (b *inlinePanel) audioList(kind model.MessageKind) []model.Message {
	if kind == model.MessageMusic {
		return b.songs
	}
	return b.voices
}

// Only the composer reads the panel. Publish its append-only list to
// the player and ask for another page near the end of this query.
func (v *audioPlayer) syncInline(b *inlinePanel) bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	a := v.pages
	if a == nil || a.inline == nil || len(a.items) == 0 {
		return false
	}
	items := b.audioList(v.msg.Kind)
	if len(items) == 0 || items[0].Key != a.items[0].Key {
		return false
	}
	a.inline.pages = b.pages
	if len(items) > len(a.items) {
		a.items = items
		if v.music != nil {
			v.music.sync(items, v.key)
			v.notifyMusicWindowLocked()
		}
	}
	// A later page may contain only unrelated results.
	if b.next == "" || b.audioPrefetch == v.key || !queued(items[max(0, len(items)-2):], v.key) {
		return false
	}
	b.audioPrefetch = v.key
	return true
}

func (r *inlineAudioRow) toggle(p *chatPage) {
	m := r.message
	switch {
	case !internalAudio(m):
		p.reportMedia(errFormat)
	case p.audio.state(m).loading:
		p.audio.stop()
	default:
		p.audio.toggleIn(p, 0, m, -1)
	}
}

func (r *inlineAudioRow) layout(gtx layout.Context, p *chatPage, b *inlinePanel, play *surface, style surfaceStyle, title string, l localization.Catalog) layout.Dimensions {
	size := gtx.Constraints.Max
	m := r.message
	if internalAudio(m) {
		r.player.updateSeek(gtx, p, 0, m)
	}
	state := p.audio.state(m)
	action := l.T("audio.play")
	if state.loading {
		action = l.T("audio.close")
	} else if state.playing {
		action = l.T("audio.pause")
		gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(50 * time.Millisecond)})
	}
	style.button = action + " " + title
	d := min(gtx.Dp(48), size.Y, size.X)
	face := func(gtx layout.Context) layout.Dimensions {
		return p.audioButtonFace(gtx, &r.player, state, p.songCover(&r.player, m, image.Pt(d, d)), d)
	}
	send := l.T("composer.send") + " " + title
	if b.gallery {
		defer clip.UniformRRect(image.Rectangle{Max: size}, style.radius).Push(gtx.Ops).Pop()
		style.tips = &b.tips
		play.Layout(gtx, size, style, nil)
		layout.Center.Layout(gtx, face)
		layout.S.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			if state.active && size.X >= gtx.Dp(56) {
				return layout.Inset{Left: 6, Right: 6, Bottom: 2}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return r.seekBar(gtx, p, state)
				})
			}
			return label(gtx, title, token.TypestyleLabelMedium, style.content, 1)
		})
		layout.NE.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return boxIconButton(gtx, &b.tips, &r.send, min(gtx.Dp(32), size.X/3, size.Y/3), send, iconSend)
		})
		return layout.Dimensions{Size: size}
	}
	right := size.X - min(size.X/3, gtx.Dp(56))
	inRect(gtx, image.Rect(0, 0, right, size.Y), func(gtx layout.Context) layout.Dimensions {
		// Register the seek area above the row so release cannot toggle
		// playback as well as seeking.
		play.Layout(gtx, gtx.Constraints.Max, style, nil)
		return layout.Inset{Left: 14, Right: 8}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(face), layout.Rigid(layout.Spacer{Width: 14}.Layout),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints.Min.Y = 0
					return r.labels(gtx, p, title, state)
				}))
		})
	})
	inRect(gtx, image.Rect(right, 0, size.X, size.Y), func(gtx layout.Context) layout.Dimensions {
		return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			d := min(gtx.Dp(48), gtx.Constraints.Max.X)
			ink := scheme(gtx).Primary.Color
			gtx.Constraints = layout.Exact(image.Pt(d, d))
			return r.send.Layout(gtx, gtx.Constraints.Max, surfaceStyle{radius: d / 2, content: ink, button: send, tips: &b.tips}, func(gtx layout.Context) layout.Dimensions {
				return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints = layout.Exact(image.Pt(d/2, d/2))
					return iconSend(gtx, ink)
				})
			})
		})
	})
	return layout.Dimensions{Size: size}
}

func (r *inlineAudioRow) labels(gtx layout.Context, p *chatPage, title string, state audioState) layout.Dimensions {
	m := r.message
	sc := scheme(gtx)
	desc := m.Media.Performer
	if length := cmp.Or(state.duration, m.Media.Duration); length > 0 {
		if r.player.pressed {
			state.elapsed = time.Duration(float64(length) * float64(r.player.drag))
		}
		desc = strings.TrimSpace(desc + "  " + audioTime(state, length))
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return label(gtx, title, token.TypestyleBodyLargeEmphasized, sc.Surface.OnColor, 1)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return r.seekBar(gtx, p, state)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return label(gtx, desc, token.TypestyleBodyMedium, sc.SurfaceVariant.OnColor, 1)
		}))
}

func (r *inlineAudioRow) seekBar(gtx layout.Context, p *chatPage, state audioState) layout.Dimensions {
	if !internalAudio(r.message) || gtx.Constraints.Max.X < gtx.Dp(20) {
		return layout.Dimensions{}
	}
	progress := r.player.progress(state)
	if r.message.Kind == model.MessageMusic {
		return r.player.musicSeekBar(gtx, state, progress)
	}
	sc := scheme(gtx)
	size := image.Pt(gtx.Constraints.Max.X, gtx.Dp(18))
	bars := r.player.waveformBars(p.audio.waveform(r.message))
	drawWaveform(gtx, bars, size, progress, sc.Primary.Color, audioRest(sc))
	r.player.seekArea(gtx, size)
	return layout.Dimensions{Size: size}
}
