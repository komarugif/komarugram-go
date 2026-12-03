// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"image"
	"strconv"
	"strings"
	"time"

	"gio-mw/token"
	"gioui.org/layout"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

var privacyKeys = [...]model.PrivacyKey{
	model.PrivacyPhone, model.PrivacyLastSeen, model.PrivacyPhoto,
	model.PrivacyForwards, model.PrivacyCalls, model.PrivacyVoice,
	model.PrivacyMessages, model.PrivacyBirthday, model.PrivacyGifts,
	model.PrivacyBio, model.PrivacyMusic, model.PrivacyInvites,
}

type privacySummary struct {
	key  model.PrivacyKey
	rule model.PrivacySettings
}

type privacySettings struct {
	source         model.PrivacyStore
	invalidate     func()
	dialogs        func() []model.Chat
	avatar         avatarLayout
	usernames      model.UsernameSource
	rows           [len(privacyKeys)]surface
	summaries      map[model.PrivacyKey]model.PrivacySettings
	summaryPending <-chan privacySummary
	ignoreSummary  map[model.PrivacyKey]bool
	stopSummaries  context.CancelFunc
	dialog, p2p    *privacyDialog
}

func newPrivacySettings(source model.PrivacyStore, invalidate func()) *privacySettings {
	return &privacySettings{source: source, invalidate: invalidate, summaries: make(map[model.PrivacyKey]model.PrivacySettings)}
}

func (v *privacySettings) refresh() {
	v.leave()
	ctx, cancel := context.WithCancel(context.Background())
	v.stopSummaries = cancel
	out := make(chan privacySummary, len(privacyKeys))
	v.summaryPending = out
	v.ignoreSummary = make(map[model.PrivacyKey]bool)
	go func() {
		defer close(out)
		defer v.invalidate()
		defer crash.Recover("privacy summaries", nil)
		for _, key := range privacyKeys {
			if ctx.Err() != nil {
				return
			}
			call, stop := context.WithTimeout(ctx, 10*time.Second)
			settings, err := v.source.ReadPrivacy(call, key)
			stop()
			if err == nil {
				out <- privacySummary{key, settings}
				v.invalidate()
			}
		}
	}()
}

func (v *privacySettings) leave() {
	if v.stopSummaries != nil {
		v.stopSummaries()
		v.stopSummaries = nil
		v.summaryPending = nil
	}
	for _, d := range []*privacyDialog{v.dialog, v.p2p} {
		if d != nil {
			d.stopRead()
			if d.picker != nil {
				d.picker.stop()
			}
		}
	}
	v.dialog, v.p2p = nil, nil
}

func (v *privacySettings) update(gtx layout.Context) {
	for {
		select {
		case result, ok := <-v.summaryPending:
			if !ok {
				v.summaryPending = nil
				continue
			}
			if !v.ignoreSummary[result.key] {
				v.summaries[result.key] = result.rule
			}
		default:
			if v.dialog == nil {
				for i, key := range privacyKeys {
					if v.rows[i].Clicked(gtx) {
						v.dialog = v.open(key)
						break
					}
				}
			}
			return
		}
	}
}

func privacyTitle(l localization.Catalog, key model.PrivacyKey) string {
	return l.T("privacy.rules." + string(key))
}

func privacyAudienceLabel(l localization.Catalog, audience model.PrivacyAudience) string {
	return l.T("privacy.rules.audience." + string(audience))
}

func privacySummaryText(l localization.Catalog, r model.PrivacyRule) string {
	text := privacyAudienceLabel(l, r.Audience)
	var extras []string
	if n := len(r.Deny); n != 0 {
		extras = append(extras, "−"+strconv.Itoa(n))
	}
	if n := len(r.Allow); n != 0 {
		extras = append(extras, "+"+strconv.Itoa(n))
	}
	if len(extras) != 0 {
		text += " (" + strings.Join(extras, ", ") + ")"
	}
	return text
}

func (v *privacySettings) layout(gtx layout.Context, l localization.Catalog) layout.Dimensions {
	children := []layout.FlexChild{privacyHeading(l.T("privacy.rules.title")), vspace(16)}
	for i, key := range privacyKeys {
		children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			var value string
			if state, ok := v.summaries[key]; ok {
				value = privacySummaryText(l, state.Rule)
			}
			return privacyRow(gtx, &v.rows[i], privacyTitle(l, key), value)
		}))
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
}

func privacyHeading(text string) layout.FlexChild {
	return layout.Rigid(func(gtx layout.Context) layout.Dimensions {
		return label(gtx, text, token.TypestyleTitleMedium, scheme(gtx).Surface.OnColor, 0)
	})
}

func privacyNote(text string) layout.FlexChild {
	return layout.Rigid(func(gtx layout.Context) layout.Dimensions {
		return label(gtx, text, token.TypestyleBodyMedium, scheme(gtx).SurfaceVariant.OnColor, 0)
	})
}

func privacyRow(gtx layout.Context, row *surface, title, value string) layout.Dimensions {
	sc := scheme(gtx)
	size := image.Pt(gtx.Constraints.Max.X, gtx.Dp(44))
	style := surfaceStyle{radius: gtx.Dp(12), background: sc.Surface.OnColor.SetOpacity(0), content: sc.Surface.OnColor, button: title}
	return row.Layout(gtx, size, style, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints = layout.Exact(size)
		return layout.W.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Left: 12, Right: 12}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				width := gtx.Constraints.Max.X
				gtx.Constraints.Min.X = width
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return label(gtx, title, token.TypestyleBodyLarge, sc.Surface.OnColor, 1)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						if value == "" {
							return layout.Dimensions{}
						}
						gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, width*2/5)
						return layout.Inset{Left: 8}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return label(gtx, value, token.TypestyleBodyMedium, sc.Primary.Color, 1)
						})
					}))
			})
		})
	})
}

type privacyResult[T any] struct {
	value T
	err   error
}

func privacyRequest[T any](wake func(), request func(context.Context) (T, error)) (<-chan privacyResult[T], context.CancelFunc) {
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	out := make(chan privacyResult[T], 1)
	go func() {
		defer cancel()
		defer wake()
		defer crash.Recover("account privacy", func(p *crash.Panic) { out <- privacyResult[T]{err: p} })
		value, err := request(ctx)
		out <- privacyResult[T]{value, err}
	}()
	return out, cancel
}
