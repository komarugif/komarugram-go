// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"errors"
	"image"
	"strconv"
	"time"

	"gio-mw/token"
	"gio-mw/wdk"
	"gioui.org/layout"
	"gioui.org/op"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

type transcriptView struct {
	toggle    surface
	expanded  bool
	state     model.Transcription
	starting  <-chan struct{}
	loading   loadingIndicator
	good, bad surface
}

func (v *transcriptView) busy() bool { return v.starting != nil || v.state.Pending }

func (v *transcriptView) locked() bool {
	return v.state.Trial && v.state.Remaining == 0 && v.state.Result == nil && !v.busy()
}

func (v *transcriptView) canRate() bool {
	s := v.state
	return !v.busy() && s.ID != 0 && s.Result != nil && s.Result.Text != "" && !s.Rated && !s.Rating
}

// Keep the open/closed state local to the row. The server result belongs
// to the account, so collapsing or scrolling away cannot start a second RPC.
func (p *chatPage) updateTranscript(gtx layout.Context, r *messageRow, m model.Message, l localization.Catalog) {
	store := p.transcriber(m)
	state := model.Transcription{Available: m.Transcript != nil, Result: m.Transcript}
	if store != nil {
		state = store.Transcription(m)
	}
	if !state.Available {
		r.transcript = nil
		return
	}
	if r.transcript == nil {
		r.transcript = &transcriptView{}
	}
	v := r.transcript
	previous := v.state
	v.state = state
	if p.measuring || p.snapshotting {
		return
	}
	select {
	case <-v.starting:
		v.starting = nil
		// The RPC can finish between the state read and the receive.
		if store != nil && m.Transcript == nil {
			v.state = store.Transcription(m)
		}
	default:
	}
	if !v.state.Deadline.IsZero() {
		gtx.Execute(op.InvalidateCmd{At: v.state.Deadline})
	}
	if v.locked() && !v.state.ResetAt.IsZero() {
		gtx.Execute(op.InvalidateCmd{At: v.state.ResetAt})
	}
	if !v.busy() && v.state.Result == nil {
		v.expanded = false
		if previous.Pending && !previous.Deadline.IsZero() && !gtx.Now.Before(previous.Deadline) {
			p.toast.Show(l.T("history.transcript_timeout"))
		}
	}
	// Consume a search jump once so a user can collapse the hit again.
	if p.tint.expandTranscript && p.tint.chat == p.chat && p.tint.id == m.Key.MessageID && v.state.Result != nil {
		p.tint.expandTranscript = false
		v.expanded = true
	}
	if v.toggle.Clicked(gtx) && p.selectionCount() == 0 {
		switch {
		case v.locked():
			p.toast.Show(trialNotice(l, v.state))
		case v.busy() || v.state.Result != nil:
			v.expanded = !v.expanded
		case store != nil:
			done := make(chan struct{})
			v.starting, v.expanded = done, true
			go p.requestTranscript(store, m, l, done)
		}
		gtx.Execute(op.InvalidateCmd{})
	}
	good, bad := v.good.Clicked(gtx), v.bad.Clicked(gtx)
	if (good || bad) && v.expanded && v.canRate() && store != nil && p.selectionCount() == 0 {
		go p.rateTranscript(store, m, v.state.ID, good, l)
	}
}

func (p *chatPage) requestTranscript(store model.Transcriber, m model.Message, l localization.Catalog, done chan struct{}) {
	defer p.invalidate()
	defer close(done)
	defer crash.Recover("transcribe recording", func(*crash.Panic) { p.reportNotice(l.T("history.transcript_failed")) })
	ctx, cancel := context.WithTimeout(context.Background(), transcriptTimeout(store))
	defer cancel()
	state, err := store.TranscribeAudio(ctx, m)
	switch {
	case errors.Is(err, model.ErrTranscriptionLimit):
		p.reportNotice(trialNotice(l, state))
	case err != nil:
		p.reportNotice(l.T(transcriptionErrorKey(err)))
	case state.Trial:
		p.reportNotice(trialNotice(l, state))
	}
}

func (p *chatPage) rateTranscript(store model.Transcriber, m model.Message, id int64, good bool, l localization.Catalog) {
	defer crash.Recover("rate transcription", func(*crash.Panic) { p.reportNotice(l.T("history.transcript_rating_failed")) })
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := store.RateTranscription(ctx, m, id, good); err != nil {
		p.reportNotice(l.T("history.transcript_rating_failed"))
		return
	}
	p.reportNotice(l.T("history.transcript_thanks"))
}

func transcriptionErrorKey(err error) string {
	switch {
	case errors.Is(err, model.ErrNotConnected):
		return "page.err_offline"
	case errors.Is(err, model.ErrTranscriptionUnavailable):
		return "history.transcript_unavailable"
	case errors.Is(err, model.ErrTranscriptionLong):
		return "history.transcript_long"
	case errors.Is(err, model.ErrTranscriptionPremium):
		return "history.transcript_premium"
	case errors.Is(err, model.ErrTranscriptionBusy):
		return "history.transcript_busy"
	}
	return "history.transcript_failed"
}

func trialNotice(l localization.Catalog, s model.Transcription) string {
	if s.ResetAt.IsZero() {
		if s.Remaining == 0 {
			return l.T("history.transcript_limit")
		}
		return l.Format("history.transcript_left", map[string]string{"count": strconv.Itoa(s.Remaining)})
	}
	date, _ := formattedDate(l, s.ResetAt, time.Now(), model.DateLongDate|model.DateShortTime)
	tags := map[string]string{"date": date}
	if s.Remaining == 0 {
		return l.Format("history.transcript_reset", tags)
	}
	return l.Count("history.transcript_trials", s.Remaining, tags)
}

func (p *chatPage) transcriptBody(gtx layout.Context, v *transcriptView, m model.Message, l localization.Catalog, ink token.MatColor) layout.Dimensions {
	var lines []layout.FlexChild
	if tr := v.state.Result; tr != nil && tr.Text != "" {
		lines = append(lines, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return p.transcriptText(gtx, m, tr, ink)
		}))
	} else if !v.busy() {
		return label(gtx, l.T("history.transcript_empty"), token.TypestyleBodyMedium, ink, 0)
	}
	switch {
	case v.busy() || v.state.Rating:
		if len(lines) > 0 {
			lines = append(lines, vspace(4))
		}
		lines = append(lines, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			key := "history.transcript_pending"
			if v.state.Rating {
				key = "history.transcript_rating"
			}
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions { return v.loading.sized(gtx, l, 18) }),
				layout.Rigid(layout.Spacer{Width: 6}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return label(gtx, l.T(key), token.TypestyleBodySmall, ink, 0)
				}))
		}))
	case v.state.OnDevice:
		lines = append(lines, vspace(4), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return label(gtx, l.T("speech.on_device"), token.TypestyleBodySmall, ink.SetOpacity(.7), 0)
		}))
	case v.canRate():
		lines = append(lines, vspace(4), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return v.ratingRow(gtx, l, ink)
		}))
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, lines...)
}

func (v *transcriptView) ratingRow(gtx layout.Context, l localization.Catalog, ink token.MatColor) layout.Dimensions {
	vote := func(button *surface, key string, icon wdk.IconWidget) layout.FlexChild {
		return layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			d := gtx.Dp(32)
			style := surfaceStyle{radius: d / 2, content: scheme(gtx).Primary.Color, button: l.T(key)}
			return button.Layout(gtx, image.Pt(d, d), style, func(gtx layout.Context) layout.Dimensions {
				side := gtx.Dp(18)
				defer op.Offset(image.Pt((d-side)/2, (d-side)/2)).Push(gtx.Ops).Pop()
				gtx.Constraints = layout.Exact(image.Pt(side, side))
				return icon(gtx, style.content)
			})
		})
	}
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min.X = 0
			return label(gtx, l.T("history.transcript_rate"), token.TypestyleBodySmall, ink, 0)
		}), vote(&v.good, "history.transcript_good", iconThumbUp), vote(&v.bad, "history.transcript_bad", iconThumbDown))
}
