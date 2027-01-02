// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"

	"gio-mw/token"
	"gio-mw/wdk"
	"gioui.org/layout"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

// The offer leads to an explanation, then an explicit irreversible
// confirmation. Neither saving permissions nor saving the home draft
// can cause a conversion.
func (m *managePage) gigagroup(store model.GigagroupConverter) {
	v := m.push("gigagroup")
	v.action = "manage_group.convert"
	v.body = func(gtx layout.Context, l localization.Catalog) layout.Dimensions {
		feature := func(icon wdk.IconWidget, key string) layout.Widget {
			return func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: 12, Bottom: 12, Left: 16, Right: 16}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions { return icon(gtx, scheme(gtx).Primary.Color) }),
						layout.Rigid(layout.Spacer{Width: 16}.Layout),
						layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
							return label(gtx, m.text(l, key), token.TypestyleBodyLarge, scheme(gtx).Surface.OnColor, 0)
						}))
				})
			}
		}
		return manageColumn(gtx, v.card(0, feature(iconGroups, "gigaUnlimited"), feature(iconAdmins, "gigaAdmins"), feature(iconBlock, "gigaPermanent")), manageHint(m.text(l, "gigaHistory")))
	}
	v.apply = func() {
		l := v.catalog
		m.ask(m.text(l, "gigaWarning"), m.text(l, "convert"), func() {
			if m.busy() || m.top() != v || !m.original.CanConvertToGigagroup() {
				return
			}
			id := m.id
			manageWrite(m, func(ctx context.Context) error { return store.ConvertToGigagroup(ctx, id) }, func(err error, l localization.Catalog) {
				if err != nil {
					m.toast(err, l)
					return
				}
				// Leave the obsolete permissions editor even when refreshing
				// the peer fails. The home draft still belongs to this chat.
				m.original.Gigagroup, m.draft.Gigagroup = true, true
				m.draft.Forum = m.original.Forum
				m.back()
				m.back()
				m.info.modal.Toast(m.text(l, "gigaDone"))
				if !m.dirty() {
					m.read()
				}
			})
		})
	}
}
