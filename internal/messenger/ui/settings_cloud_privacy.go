// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"image"
	"slices"
	"strconv"
	"strings"
	"time"

	"gio-mw/token"
	"gioui.org/layout"
	"gioui.org/op"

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

const globalPrivacyInterval = 5 * time.Second

type privacySummaryRequest struct {
	result <-chan privacyResult[model.PrivacyRule]
	cancel context.CancelFunc
}

type privacySettings struct {
	source         model.PrivacyStore
	sync           model.PrivacySync
	invalidate     func()
	dialogs        func() []model.Chat
	avatar         avatarLayout
	usernames      model.UsernameSource
	rows           [len(privacyKeys)]surface
	summaries      map[model.PrivacyKey]model.PrivacyRule
	summaryPending map[model.PrivacyKey]privacySummaryRequest
	ctx            context.Context
	stopSummaries  context.CancelFunc
	revision       uint64
	globalPending  <-chan privacyResult[struct{}]
	nextGlobal     time.Time
	pickerContacts []model.Chat
	dialog, p2p    *privacyDialog
	// blocked is the list of the blocked, nil for a store without one.
	blocked *blockedSettings
}

func newPrivacySettings(source model.PrivacyStore, invalidate func()) *privacySettings {
	live, _ := source.(model.PrivacySync)
	return &privacySettings{source: source, sync: live, invalidate: invalidate, summaries: make(map[model.PrivacyKey]model.PrivacyRule)}
}

func (v *privacySettings) refresh() {
	v.leave()
	v.ctx, v.stopSummaries = context.WithCancel(context.Background())
	v.summaryPending = make(map[model.PrivacyKey]privacySummaryRequest)
	if v.sync != nil {
		v.revision, _ = v.sync.PrivacyChanges(v.revision)
		v.nextGlobal = time.Now().Add(globalPrivacyInterval)
	}
	for _, key := range privacyKeys {
		v.requestSummary(key)
	}
	if v.blocked != nil {
		v.blocked.refresh()
	}
}

func (v *privacySettings) requestSummary(key model.PrivacyKey) {
	if v.ctx == nil || !slices.Contains(privacyKeys[:], key) {
		return
	}
	v.cancelSummary(key)
	ctx, cancel := context.WithTimeout(v.ctx, 10*time.Second)
	result := runPrivacyRequest(ctx, cancel, v.invalidate, func(ctx context.Context) (model.PrivacyRule, error) {
		return v.source.ReadPrivacySummary(ctx, key)
	})
	v.summaryPending[key] = privacySummaryRequest{result, cancel}
}

func (v *privacySettings) cancelSummary(key model.PrivacyKey) {
	if request, ok := v.summaryPending[key]; ok {
		request.cancel()
		delete(v.summaryPending, key)
	}
}

func (v *privacySettings) setSummaryFromDialog(key model.PrivacyKey, rule model.PrivacyRule) {
	// A pending list response may predate the dialog's read or save.
	v.cancelSummary(key)
	v.summaries[key] = rule
}

func (v *privacySettings) leave() {
	if v.stopSummaries != nil {
		v.stopSummaries()
		v.stopSummaries = nil
		v.ctx = nil
		v.summaryPending = nil
		v.globalPending = nil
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
	if v.blocked != nil {
		v.blocked.leave()
	}
	v.pickerContacts = nil
}

func (v *privacySettings) updateSync(gtx layout.Context) {
	if v.sync == nil || v.ctx == nil {
		return
	}
	revision, keys := v.sync.PrivacyChanges(v.revision)
	v.revision = revision
	for _, key := range keys {
		v.requestSummary(key)
		for _, d := range []*privacyDialog{v.dialog, v.p2p} {
			if d != nil && d.key == key && !d.modal.closing && d.save == nil {
				v.load(d)
			}
		}
	}
	select {
	case <-v.globalPending:
		v.globalPending = nil
		v.nextGlobal = gtx.Now.Add(globalPrivacyInterval)
	default:
	}
	if v.globalPending != nil {
		return
	}
	if !gtx.Now.Before(v.nextGlobal) {
		// Telegram pushes rule changes, but does not publish an update for global settings.
		ctx, cancel := context.WithTimeout(v.ctx, 10*time.Second)
		v.globalPending = runPrivacyRequest(ctx, cancel, v.invalidate, func(ctx context.Context) (struct{}, error) {
			return struct{}{}, v.sync.RefreshGlobalPrivacy(ctx)
		})
	} else {
		gtx.Execute(op.InvalidateCmd{At: v.nextGlobal})
	}
}

func (v *privacySettings) update(gtx layout.Context) {
	v.updateSync(gtx)
	for key, request := range v.summaryPending {
		select {
		case result := <-request.result:
			delete(v.summaryPending, key)
			if result.err == nil {
				v.summaries[key] = result.value
			}
		default:
		}
	}
	if v.blocked != nil && v.blocked.row.Clicked(gtx) {
		v.blocked.open()
	}
	if v.dialog == nil {
		for i, key := range privacyKeys {
			if v.rows[i].Clicked(gtx) {
				v.dialog = v.open(key)
				break
			}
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
	if v.blocked != nil {
		children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return privacyRow(gtx, &v.blocked.row, l.T("blocked.title"), v.blocked.summary(l))
		}))
	}
	for i, key := range privacyKeys {
		children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			var value string
			if rule, ok := v.summaries[key]; ok {
				value = privacySummaryText(l, rule)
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
		return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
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
	return runPrivacyRequest(ctx, cancel, wake, request), cancel
}

func runPrivacyRequest[T any](ctx context.Context, cancel context.CancelFunc, wake func(), request func(context.Context) (T, error)) <-chan privacyResult[T] {
	out := make(chan privacyResult[T], 1)
	go func() {
		defer cancel()
		defer wake()
		defer crash.Recover("account privacy", func(p *crash.Panic) { out <- privacyResult[T]{err: p} })
		value, err := request(ctx)
		out <- privacyResult[T]{value, err}
	}()
	return out
}
