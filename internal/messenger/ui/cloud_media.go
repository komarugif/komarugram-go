// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"strconv"
	"time"

	"gio-mw/token"
	"gio-mw/wdk"
	"gioui.org/layout"

	"komarugram/internal/messenger/model"
)

// One viewer or player holds one view. Loading, thumbnails and navigation
// through the surrounding gallery do not count as opening the attachment.
type cloudView struct {
	store   model.MediaTimers
	key     model.MessageKey
	timer   secretCountdown
	refused bool
}

func (v *cloudView) begin(source model.ConversationStore, m model.Message) bool {
	if v.store != nil {
		return v.key == m.Key
	}
	store, ok := source.(model.MediaTimers)
	if ok {
		if until, accepted := store.OpenTimedMedia(m); accepted {
			v.store, v.key, v.timer = store, m.Key, secretCountdown{until: until, ttl: m.MediaTTL}
			return true
		}
	}
	v.refused = true
	return false
}

func (v *cloudView) expired(now time.Time) bool {
	return v.store != nil && !v.timer.until.IsZero() && !now.Before(v.timer.until)
}

func (v *cloudView) close() {
	if v.store != nil {
		v.store.CloseTimedMedia(v.key)
	}
	*v = cloudView{}
}

func (v *cloudView) badge(gtx layout.Context, animate bool) {
	if v.store == nil {
		return
	}
	layout.NE.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Inset{Top: viewerBar + 4, Right: 16}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			if v.timer.until.IsZero() {
				return cloudTimerLabel(gtx, gtx.Dp(44), model.ViewOnce)
			}
			return v.timer.badge(gtx, gtx.Dp(44), animate, wdk.AnimationViewer)
		})
	})
}

func cloudMediaBadge(gtx layout.Context, source model.ConversationStore, m model.Message, d int, animate bool) layout.Dimensions {
	if s, ok := source.(model.MediaTimers); ok {
		if until, active := s.MediaDeadline(m.Key); active && !until.IsZero() {
			return (secretCountdown{until: until, ttl: m.MediaTTL}).badge(gtx, d, animate, wdk.AnimationMessageContent)
		}
	}
	return cloudTimerLabel(gtx, d, m.MediaTTL)
}

func cloudTimerLabel(gtx layout.Context, d, ttl int) layout.Dimensions {
	size := image.Pt(d, d)
	fillRounded(gtx, token.NewMatColorFromHexRGBA(0x000000a0), size, d/2)
	gtx.Constraints = layout.Exact(size)
	return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		text := strconv.Itoa(ttl)
		if ttl == model.ViewOnce {
			text = "1×"
		}
		return label(gtx, text, token.TypestyleLabelLarge, token.NewMatColorFromHexRGB(0xffffff), 1)
	})
}
