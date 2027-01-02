// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"strings"

	"gio-mw/widget/radio"
	"gioui.org/layout"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

func (m *managePage) historyLabel(l localization.Catalog, hidden bool) string {
	if hidden {
		return m.text(l, "historyHidden")
	}
	return m.text(l, "historyVisible")
}

func (m *managePage) historyVisibility() {
	v := m.push("historyVisibility")
	choice := radio.NewRadios([]bool{false, true}, m.draft.HiddenHistory, nil)
	v.apply = func() {
		m.draft.HiddenHistory = choice.GetValue()
		m.back()
	}
	v.body = func(gtx layout.Context, l localization.Catalog) layout.Dimensions {
		return v.card(0, func(gtx layout.Context) layout.Dimensions {
			choice.Update(gtx)
			hint := "historyHiddenHint"
			if m.draft.Kind == model.BasicGroup {
				hint = "historyBasicHint"
			}
			return choice.LayoutWithDescriptions(gtx, radio.LeadingKind,
				map[bool]string{false: m.historyLabel(l, false), true: m.historyLabel(l, true)},
				map[bool]string{false: m.text(l, "historyVisibleHint"), true: m.text(l, hint)})
		})(gtx)
	}
}

func (m *managePage) forumRows(l localization.Catalog) []layout.Widget {
	b := &m.draft
	title := m.text(l, "forumSwitch")
	if !b.EditorRules().CanEdit(model.ChannelForum) {
		why := m.text(l, "forumLinked")
		if !b.Linked {
			why = strings.ReplaceAll(l.Count("manage_group.forumMin", b.Limits.ForumMin, nil), "**", "")
		}
		return []layout.Widget{m.top().lockedToggle("forumLocked", title, false, why, m.tell), manageHint(why)}
	}
	row := m.top().toggle("forum", title, b.Forum, func(on bool) { b.Forum = on })
	if b.Forum && !m.original.Forum && m.original.HiddenHistory {
		return []layout.Widget{row, manageHint(strings.ReplaceAll(l.T("manage.history"), "**", ""))}
	}
	return []layout.Widget{row}
}
