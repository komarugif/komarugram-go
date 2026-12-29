// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"image"
	"slices"
	"strconv"

	"gio-mw/widget/toggle"
	"gioui.org/layout"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

type privacyPeerPicker struct {
	chatPickerList
	modal                modal
	allow                bool
	ids                  []int64
	load                 <-chan privacyResult[[]model.Chat]
	stop                 context.CancelFunc
	failed               bool
	retry, cancel, apply surface
	special              *toggle.Toggle[string]
	specialKeys          []string
}

func (d *privacyDialog) openPicker(v *privacySettings, allow bool) {
	p := &privacyPeerPicker{allow: allow}
	p.reset()
	p.usernames = v.usernames
	r := d.draft.Rule
	p.ids = slices.Clone(r.Deny)
	if allow {
		p.ids = slices.Clone(r.Allow)
	}
	p.selection = make(map[int64]bool, len(p.ids))
	for _, id := range p.ids {
		p.selection[id] = true
	}
	var checked []string
	if allow && (d.key == model.PrivacyInvites || r.AllowPremium) {
		p.specialKeys = append(p.specialKeys, "premium_users")
		if r.AllowPremium {
			checked = append(checked, "premium_users")
		}
	}
	if d.key == model.PrivacyGifts || allow && r.AllowBots || !allow && r.DenyBots {
		p.specialKeys = append(p.specialKeys, "bots")
		if allow && r.AllowBots || !allow && r.DenyBots {
			checked = append(checked, "bots")
		}
	}
	if len(p.specialKeys) > 0 {
		p.special = toggle.NewToggle(p.specialKeys, checked, nil)
	}
	p.modal.field = &p.search
	p.modal.Open()
	p.fetch(v)
	d.picker = p
}

func (p *privacyPeerPicker) fetch(v *privacySettings) {
	p.failed = false
	p.load, p.stop = privacyRequest(v.invalidate, v.source.PrivacyContacts)
}

func (p *privacyPeerPicker) chats(d *privacyDialog, v *privacySettings, l localization.Catalog) []model.Chat {
	var out []model.Chat
	known := make(map[int64]bool)
	// Contacts can arrive after opening. Append them so already visible rows stay put.
	for _, chats := range [][]model.Chat{d.draft.Peers, v.dialogs(), v.pickerContacts} {
		for _, c := range chats {
			if c.ID == 0 || known[c.ID] || c.Title == "" {
				continue
			}
			if !p.selection[c.ID] && c.Kind != model.KindUser && c.Kind != model.KindBot && c.Kind != model.KindGroup {
				continue
			}
			out = append(out, c)
			known[c.ID] = true
		}
	}
	for _, id := range p.ids {
		if !known[id] {
			out = append(out, model.Chat{ID: id, Kind: unknownPickerKind,
				Title: l.Format("folders.unknown", map[string]string{"id": strconv.FormatInt(id, 10)})})
		}
	}
	return out
}

func (p *privacyPeerPicker) applyTo(d *privacyDialog) {
	r := &d.draft.Rule
	remove := func(ids []int64) []int64 {
		return slices.DeleteFunc(slices.Clone(ids), func(id int64) bool { return p.selection[id] })
	}
	var special []string
	if p.special != nil {
		special = p.special.GetValues()
	}
	if p.allow {
		r.Allow, r.Deny = slices.Clone(p.ids), remove(r.Deny)
		if slices.Contains(p.specialKeys, "premium_users") {
			r.AllowPremium = slices.Contains(special, "premium_users")
		}
		if slices.Contains(p.specialKeys, "bots") {
			r.AllowBots = slices.Contains(special, "bots")
			r.DenyBots = r.DenyBots && !r.AllowBots
		}
	} else {
		r.Deny, r.Allow = slices.Clone(p.ids), remove(r.Allow)
		if slices.Contains(p.specialKeys, "bots") {
			r.DenyBots = slices.Contains(special, "bots")
			r.AllowBots = r.AllowBots && !r.DenyBots
		}
	}
}

func (d *privacyDialog) layoutPicker(gtx layout.Context, v *privacySettings, l localization.Catalog) bool {
	p := d.picker
	select {
	case result := <-p.load:
		p.load, p.failed = nil, result.err != nil
		if result.err != nil {
			p.modal.Toast(l.T("privacy.rules.contacts_failed"))
		} else {
			v.pickerContacts = result.value
		}
	default:
	}
	targets := p.targets(gtx, p.chats(d, v, l), nil, l)
	if !p.modal.closing {
		if c, ok := p.clicked(gtx, targets); ok {
			if p.selection[c.ID] {
				delete(p.selection, c.ID)
				p.ids = slices.DeleteFunc(p.ids, func(id int64) bool { return id == c.ID })
			} else {
				p.selection[c.ID] = true
				p.ids = append(p.ids, c.ID)
			}
		}
		if p.failed && p.retry.Clicked(gtx) {
			p.fetch(v)
		}
		if p.apply.Clicked(gtx) {
			p.applyTo(d)
			p.modal.Close()
		} else if p.cancel.Clicked(gtx) {
			p.modal.Close()
		}
	}
	if p.confirmed() {
		p.modal.enter()
	}
	p.modal.confirms(&p.apply.click)
	return p.modal.Layout(gtx, false, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints = layout.Exact(image.Pt(min(gtx.Constraints.Max.X, gtx.Dp(430)), max(0, min(gtx.Constraints.Max.Y-gtx.Dp(32), gtx.Dp(560)))))
		return p.modal.Card(gtx, func(gtx layout.Context) layout.Dimensions {
			children := []layout.FlexChild{privacyHeading(privacyExceptionTitle(l, d, p.allow)), vspace(8),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions { return p.searchField(gtx, l) }), vspace(8)}
			if p.special != nil {
				children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					labels := make(map[string]string, len(p.specialKeys))
					for _, key := range p.specialKeys {
						labels[key] = l.T("privacy.rules." + key)
					}
					return p.special.Layout(gtx, labels)
				}))
			}
			if p.failed {
				children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return textButton(gtx, &p.retry, l.T("connection.retry"))
				}))
			}
			children = append(children, layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				if len(targets) == 0 && p.load != nil {
					return privacyDescription(l.T("composer.loading"))(gtx)
				}
				return p.layoutRows(gtx, l, targets, v.avatar)
			}), vspace(8), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return folderDialogActions(gtx, &p.cancel, l.T("account.cancel"), &p.apply, l.T("editor.done"))
			}))
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
		}, defaultCardPadding)
	})
}
