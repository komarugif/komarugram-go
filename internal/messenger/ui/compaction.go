// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"

	"gio-mw/token"

	"gioui.org/layout"
	"gioui.org/unit"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

// compactionView covers the window while the account's cache is compacted
// (model.CacheCompaction): the cache is held for seconds, and every page of
// the account reads it, so the window shows that it waits instead of
// laying them out and hanging on the first read.
type compactionView struct {
	height  heightTransition
	loading loadingIndicator
	// seen is set once the window showed a compaction running; done is the
	// count of compactions finished it last read.
	seen bool
	done int
}

// compacting tells whether the account's cache is compacted now, and tells
// of a compaction the window showed running, once it is finished, in the
// chat list's toast.
func (a *App) compacting() bool {
	cc, ok := a.store.(model.CacheCompaction)
	if !ok {
		return false
	}
	state := cc.Compaction()
	v := &a.compaction
	if state.Done != v.done {
		v.done = state.Done
		if v.seen && state.Freed > 0 {
			l := a.catalog()
			a.chats.toast.Show(l.Format("compaction.done", map[string]string{"size": sizeText(l, state.Freed)}))
		}
		v.seen = false
	}
	if state.Running {
		v.seen = true
	}
	return state.Running
}

func (v *compactionView) Layout(gtx layout.Context, l localization.Catalog) layout.Dimensions {
	sc := scheme(gtx)
	size := gtx.Constraints.Max
	fillRect(gtx, sc.SurfaceContainerLow, size)
	layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Min = image.Point{}
		return layout.UniformInset(16).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(unit.Dp(420)))
			return v.height.Card(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Vertical, Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return v.loading.Layout(gtx, l)
					}),
					vspace(16),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return centeredLabel(gtx, l.T("compaction.title"), token.TypestyleHeadlineSmall, sc.Surface.OnColor, 0)
					}),
					vspace(12),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return centeredLabel(gtx, l.T("compaction.body"), token.TypestyleBodyMedium, sc.SurfaceVariant.OnColor, 0)
					}),
				)
			}, defaultCardPadding)
		})
	})
	return layout.Dimensions{Size: size}
}
