// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"image"
	"strconv"
	"strings"

	"gio-mw/widget/radio"
	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/widget"
	"github.com/gotd/td/tgerr"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

func communityKey(kind model.ChatKind, key string) string {
	switch kind {
	case model.KindChannel:
		key += "Channel"
	case model.KindBot:
		key += "Bot"
	}
	return "community." + key
}

func (m *managePage) communityCard(l localization.Catalog) layout.Widget {
	s, ok := m.store.(model.CommunityManager)
	if !ok || !m.draft.CanLinkCommunity() {
		return nil
	}
	v, c := m.top(), m.info.chat
	c.ID = m.id
	id := s.LinkedCommunity(m.id)
	if id == 0 {
		v.item("community").wrapTitle = true
		return v.card(5, v.row("community", iconKindCommunity, l.T(communityKey(c.Kind, "add")), "", func() { m.pickCommunity(s, c) }), manageHint(l.T(communityKey(c.Kind, "about"))))
	}
	v.item("community").wrapTitle = false
	v.item("unlinkCommunity").wrapTitle = true
	title := s.Community(id).Title
	if title == "" {
		title = l.T("community.title")
	}
	return v.card(5, v.row("community", iconKindCommunity, title, l.T("community.view"), func() {
		m.leave(func() {
			p := m.info
			p.Close()
			p.manageOpen(model.Chat{ID: id, Title: title, Kind: model.KindCommunity}, false)
		})
	}), v.row("unlinkCommunity", iconBlock, l.T(communityKey(c.Kind, "remove")), "", func() { m.unlinkCommunity(s, id, c, l) }))
}

func (m *managePage) unlinkCommunity(s model.CommunityManager, id int64, c model.Chat, l localization.Catalog) {
	m.ask(l.Format("community.removeAsk", map[string]string{"group": c.Title}), l.T("community.unlink"), func() {
		manageWrite(m, func(ctx context.Context) error { return s.UnlinkCommunity(ctx, id, c.ID) }, func(err error, l localization.Catalog) {
			if err != nil {
				m.toast(err, l)
				return
			}
			m.info.modal.Toast(l.T("community.removed"))
		})
	})
}

func (m *managePage) pickCommunity(s model.CommunityManager, c model.Chat) {
	base := len(m.stack)
	v := m.push(communityKey(c.Kind, "add"))
	var list []model.Community
	v.reload = func() {
		manageJob(m, func(ctx context.Context) ([]model.Community, error) { return s.JoinedCommunities(ctx, c.ID) }, func(result []model.Community, err error, l localization.Catalog) {
			if err != nil {
				m.failed(err, l)
				return
			}
			list = result
		})
	}
	v.reload()
	v.body = func(gtx layout.Context, l localization.Catalog) layout.Dimensions {
		create := v.row("create", iconAddNews, l.T("community.create"), "", func() { m.newCommunity(s, c, base) })
		var rows []layout.Widget
		if len(list) > 0 {
			rows = append(rows, func(gtx layout.Context) layout.Dimensions { return layoutHeading(gtx, l.T("community.existing")) })
		}
		for _, item := range list {
			sub := l.T("community.title")
			if item.NeedsApproval() {
				sub = l.T("community.approval")
			}
			rows = append(rows, v.row(strconv.FormatInt(item.ID, 10), iconKindCommunity, item.Title, sub, func() { m.communityVisibility(s, c, item, nil, base) }))
		}
		return manageColumn(gtx, v.card(0, create), v.card(1, rows...))
	}
}

type communityForm struct {
	name  *textField
	photo photoChanged
}

func (f *communityForm) fields(m *managePage, v *manageSection, l localization.Catalog) layout.Widget {
	var preview, choose layout.Widget
	if _, ok := m.store.(model.ProfilePhotoSetter); ok {
		choose = v.row("photo", iconAttachPhoto, l.T("community.photo"), "", func() {
			manageJob(m, func(ctx context.Context) (photoChanged, error) {
				file := chooseFile(ctx, &imageFiles)
				if file.err != nil || file.path == "" {
					return photoChanged{}, file.err
				}
				result := photoOf(file.path)
				return result, result.err
			}, func(p photoChanged, err error, l localization.Catalog) {
				if err != nil {
					m.toast(err, l)
				} else if p.preview != nil {
					f.photo = p
				}
			})
		})
	}
	if f.photo.preview != nil {
		preview = func(gtx layout.Context) layout.Dimensions {
			return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				side := gtx.Dp(80)
				gtx.Constraints = layout.Exact(image.Pt(side, side))
				defer clip.Ellipse{Max: gtx.Constraints.Max}.Push(gtx.Ops).Pop()
				return widget.Image{Src: m.info.renderer.images.Op(f.photo.preview), Fit: widget.Cover}.Layout(gtx)
			})
		}
		choose = v.row("resetPhoto", iconBlock, l.T("community.resetPhoto"), "", func() { f.photo = photoChanged{} })
	}
	return v.card(0, preview, choose, communityField(f.name, l.T("community.name")))
}

func communityField(f *textField, title string) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		return layout.UniformInset(12).Layout(gtx, func(gtx layout.Context) layout.Dimensions { return f.Layout(gtx, title, false) })
	}
}

func (m *managePage) newCommunity(s model.CommunityManager, c model.Chat, base int) {
	v := m.push("community.new")
	f := &communityForm{name: manageField("", 128)}
	v.update = func(gtx layout.Context, l localization.Catalog) { f.name.Submitted(gtx) }
	v.valid = func() bool { return strings.TrimSpace(f.name.Text()) != "" }
	v.action = "community.next"
	v.apply = func() { m.communityVisibility(s, c, model.Community{Title: strings.TrimSpace(f.name.Text())}, f, base) }
	v.body = func(gtx layout.Context, l localization.Catalog) layout.Dimensions {
		return manageColumn(gtx, f.fields(m, v, l))
	}
}

func (m *managePage) communityVisibility(s model.CommunityManager, c model.Chat, d model.Community, f *communityForm, base int) {
	v := m.push("community.visibility")
	choice := radio.NewRadios([]bool{true, false}, true, func(bool) {})
	v.action = "community.addTo"
	if f != nil {
		v.action = "community.create"
	}
	v.body = func(gtx layout.Context, l localization.Catalog) layout.Dimensions {
		choice.Update(gtx)
		return manageColumn(gtx, v.card(0, manageHint(c.Title+" → "+d.Title), func(gtx layout.Context) layout.Dimensions {
			return choice.LayoutWithDescriptions(gtx, radio.LeadingKind, map[bool]string{true: l.T("community.visible"), false: l.T("community.hidden")}, map[bool]string{true: l.T("community.visibleHint"), false: l.T("community.hiddenHint")})
		}, manageHint(l.T("community.permanent"))))
	}
	submit := func() {
		hidden := !choice.GetValue()
		var pending, photoFailed bool
		var photo string
		if f != nil {
			photo = f.photo.path
		}
		manageWrite(m, func(ctx context.Context) error {
			if f == nil {
				var err error
				pending, err = s.LinkCommunity(ctx, d.ID, c.ID, hidden)
				return err
			}
			id, err := s.CreateCommunity(ctx, c.ID, d.Title, hidden)
			if err == nil && photo != "" {
				photoFailed = s.(model.ProfilePhotoSetter).SetProfilePhoto(ctx, id, photo, nil) != nil
			}
			return err
		}, func(err error, l localization.Catalog) {
			if err != nil {
				if tgerr.Is(err, "COMMUNITY_PEERS_TOO_MUCH") {
					m.info.modal.Toast(l.T("community.limit"))
				} else {
					m.toast(err, l)
				}
				return
			}
			key := communityKey(c.Kind, "added")
			switch {
			case pending:
				key = "community.sent"
			case photoFailed:
				key = "community.photoFailed"
			case f != nil:
				key = "community.created"
			}
			m.communityReturn(base)
			if m.info.manage == nil && m.communityToast != nil {
				m.communityToast(l.T(key))
			} else {
				m.info.modal.Toast(l.T(key))
			}
		})
	}
	v.apply = func() {
		if d.ID != 0 && !d.Can(model.AdminLinked) {
			l := v.catalog
			m.ask(l.T(communityKey(c.Kind, "confirm")), l.T("community.accept"), submit)
		} else {
			submit()
		}
	}
}

// Return to the page that opened the workflow, keeping any unsaved chat edits.
func (m *managePage) communityReturn(depth int) {
	for len(m.stack) > depth && m.info.manage == m {
		m.back()
	}
}

func (m *managePage) communityCandidates(s model.CommunityManager, d model.Community) {
	base := len(m.stack)
	v := m.push("community.addChat")
	var chats []model.Chat
	var picker chatPickerList
	picker.reset()
	v.reload = func() {
		manageJob(m, func(ctx context.Context) ([]model.Chat, error) { return s.CommunityCandidates(ctx, d.ID) }, func(list []model.Chat, err error, l localization.Catalog) {
			if err != nil {
				m.failed(err, l)
				return
			}
			chats = list
		})
	}
	v.reload()
	v.body = func(gtx layout.Context, l localization.Catalog) layout.Dimensions {
		var rows []layout.Widget
		if len(chats) >= 10 {
			rows = append(rows, func(gtx layout.Context) layout.Dimensions { return manageSearch(gtx, &picker.search, &picker.clear, l) })
		}
		q := strings.ToLower(strings.TrimSpace(picker.search.Text()))
		for _, c := range chats {
			if !strings.Contains(strings.ToLower(c.Title), q) {
				continue
			}
			icon := iconGroups
			if c.Kind == model.KindChannel {
				icon = iconKindChannel
			} else if c.Kind == model.KindBot {
				icon = iconMessages
			}
			rows = append(rows, v.row(strconv.FormatInt(c.ID, 10), icon, c.Title, "", func() { m.communityVisibility(s, c, d, nil, base) }))
		}
		return manageColumn(gtx, v.card(0, v.row("group", iconGroups, l.T("community.newGroup"), "", func() { m.newCommunityChat(s, d, true, base) }), v.row("channel", iconKindChannel, l.T("community.newChannel"), "", func() { m.newCommunityChat(s, d, false, base) })), v.card(1, rows...))
	}
}

func (m *managePage) newCommunityChat(s model.CommunityManager, d model.Community, group bool, base int) {
	key, kind := "community.newChannel", model.KindChannel
	if group {
		key, kind = "community.newGroup", model.KindGroup
	}
	v := m.push(key)
	name, about := manageField("", 128), manageField("", 255)
	about.editor.SingleLine, about.editor.Submit = false, false
	v.body = func(gtx layout.Context, l localization.Catalog) layout.Dimensions {
		return manageColumn(gtx, v.card(0, communityField(name, manageText(l, kind, "name")), communityField(about, l.T("info.description")), manageHint(l.T("community.chatHint"))))
	}
	v.update = func(gtx layout.Context, l localization.Catalog) { name.Submitted(gtx); about.Submitted(gtx) }
	v.valid = func() bool { return strings.TrimSpace(name.Text()) != "" }
	v.action = "community.createChat"
	v.apply = func() {
		title, description := strings.TrimSpace(name.Text()), about.Text()
		var c model.Chat
		manageWrite(m, func(ctx context.Context) error {
			var err error
			c, err = s.CreateCommunityChat(ctx, d.ID, group, title, description)
			return err
		}, func(err error, l localization.Catalog) {
			if err != nil {
				m.toast(err, l)
				return
			}
			// Back from visibility must never resubmit a successful create.
			m.back()
			m.top().reload()
			m.communityVisibility(s, c, d, nil, base)
		})
	}
}
