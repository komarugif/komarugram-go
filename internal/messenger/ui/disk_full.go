// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"

	"gio-mw/token"

	"gioui.org/layout"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

// diskFullBar tells that the disk is full, and what comes is shown and not
// kept, over the chat list for as long as it is: a click opens Storage
// Usage. Where the list has no place for it a toast tells it once.
type diskFullBar struct {
	bar surface
	// told is set once the toast told of the disk being full now.
	told bool
}

// diskFull reports whether the account's cache finds no room on the disk.
func (a *App) diskFull() bool {
	s, ok := a.store.(model.DiskState)
	return ok && s.DiskFull()
}

// updateDiskFull opens Storage Usage from the bar.
func (a *App) updateDiskFull(gtx layout.Context) {
	if a.disk.bar.Clicked(gtx) && a.settings != nil {
		a.openSection(gtx, section{kind: sectionSettings})
		a.settings.show(settingsStorage)
	}
}

// tellDiskFull tells of the full disk by a toast, once, where the bar was
// not drawn.
func (a *App) tellDiskFull(drawn bool) {
	if !a.diskFull() {
		a.disk.told = false
		return
	}
	if !drawn && !a.disk.told {
		a.chats.toast.Show(a.catalog().T("disk.full") + " " + a.catalog().T("disk.full_details"))
	}
	a.disk.told = true
}

const diskFullBarHeight = 56

func (b *diskFullBar) Layout(gtx layout.Context, l localization.Catalog) layout.Dimensions {
	sc := scheme(gtx)
	size := image.Pt(gtx.Constraints.Max.X, gtx.Dp(diskFullBarHeight))
	fillRect(gtx, sc.SurfaceContainerLow, size)
	style := surfaceStyle{background: sc.Surface.OnColor.SetOpacity(0), content: sc.Surface.OnColor, button: l.T("disk.full") + " " + l.T("disk.full_details")}
	b.bar.Layout(gtx, size, style, func(gtx layout.Context) layout.Dimensions {
		return layoutNotice(gtx, l.T("disk.full"), l.T("disk.full_details"), size)
	})
	fillRect(gtx, sc.OutlineVariant, image.Pt(size.X, gtx.Dp(1)))
	return layout.Dimensions{Size: size}
}

// layoutNotice draws title in the error color over details, centered in size.
func layoutNotice(gtx layout.Context, title, details string, size image.Point) layout.Dimensions {
	sc := scheme(gtx)
	gtx.Constraints = layout.Exact(size)
	return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Min = image.Point{}
		return layout.Flex{Axis: layout.Vertical, Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return centeredLabel(gtx, title, token.TypestyleTitleSmall, sc.Error.Color, 1)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return centeredLabel(gtx, details, token.TypestyleBodySmall, sc.SurfaceVariant.OnColor, 1)
			}),
		)
	})
}
