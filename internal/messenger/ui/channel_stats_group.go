// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"strings"

	"gio-mw/token"
	"gioui.org/layout"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

type statsMemberRow struct {
	section string
	member  model.StatsMember
	button  surface
}

func (r *statsRows) groupRows(g *model.GroupStats) {
	add := func(key string, list []model.StatsMember) {
		heading := false
		for _, m := range list {
			if m.User.ID == 0 {
				continue
			}
			if !heading {
				r.members = append(r.members, &statsMemberRow{section: key})
				heading = true
			}
			r.members = append(r.members, &statsMemberRow{section: key, member: m})
		}
	}
	add("top_posters", g.TopPosters)
	add("top_admins", g.TopAdmins)
	add("top_inviters", g.TopInviters)
}

func (r *statsMemberRow) description(l localization.Catalog) string {
	var parts []string
	add := func(key string, v int) {
		if v > 0 {
			parts = append(parts, l.Count("stats.member."+key, v, nil))
		}
	}
	m := r.member
	switch r.section {
	case "top_posters":
		add("messages", m.Messages)
		add("characters", m.AvgChars)
	case "top_admins":
		add("deletions", m.Deleted)
		add("bans", m.Kicked)
		add("restrictions", m.Banned)
	case "top_inviters":
		add("invitations", m.Invitations)
	}
	return strings.Join(parts, " · ")
}

func (d *channelStats) memberRow(gtx layout.Context, l localization.Catalog, r *statsMemberRow) layout.Dimensions {
	c := r.member.User
	if c.ID == 0 {
		return layout.Inset{Top: 20, Left: 28, Bottom: 8, Right: 20}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return label(gtx, l.T("stats."+r.section), token.TypestyleTitleMedium, scheme(gtx).Surface.OnColor, 2)
		})
	}
	if r.button.Clicked(gtx) {
		d.modal.Close()
		d.host.profile(c)
	}
	return layout.Inset{Left: 16, Right: 16, Bottom: 4}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return d.peerRow(gtx, l, &r.button, c, r.description(l))
	})
}
