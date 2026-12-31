// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"gioui.org/layout"
	"gioui.org/op"
	"github.com/gotd/td/tgerr"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

type groupStickerEditor struct {
	*manageSection
	m             *managePage
	store         model.StickerSetStore
	emoji         bool
	write         func(context.Context, int64, model.GroupStickerSet) error
	field         *textField
	last, problem string
	due           time.Time
	selected      model.GroupStickerSet
	cover         model.PickerItem
	packs         []model.PickerPack
	featured      bool
	remove        surface
}

func (m *managePage) canSetStickers() bool {
	_, ok := m.store.(model.GroupStickerStore)
	_, picker := m.store.(model.ComposerStore)
	return ok && picker && m.draft.Kind == model.Supergroup && m.draft.CanSetStickers
}

func (m *managePage) groupStickers() *groupStickerEditor {
	if !m.canSetStickers() {
		return nil
	}
	store := m.store.(model.GroupStickerStore)
	return m.groupPack(false, store, store.SetGroupStickers)
}

func (m *managePage) canSetGroupEmoji() bool {
	_, ok := m.store.(model.GroupEmojiStore)
	_, picker := m.store.(model.ComposerStore)
	return ok && picker && m.draft.Kind == model.Supergroup && m.draft.CanEditLook()
}

func (m *managePage) groupEmoji() *groupStickerEditor {
	if !m.canSetGroupEmoji() {
		return nil
	}
	store := m.store.(model.GroupEmojiStore)
	return m.groupPack(true, store, store.SetGroupEmoji)
}

func (m *managePage) groupPack(emoji bool, store model.StickerSetStore, write func(context.Context, int64, model.GroupStickerSet) error) *groupStickerEditor {
	key, current, tab := "stickerSet", m.draft.Stickers, model.PickerStickers
	if emoji {
		key, current, tab = "emojiSet", m.draft.EmojiSet, model.PickerEmoji
	}
	v := m.push(key)
	p := &groupStickerEditor{manageSection: v, m: m, store: store, emoji: emoji, write: write, field: manageField("", 256)}
	v.listBody = true
	v.scroll.list.Axis = layout.Vertical
	v.body, v.update, v.apply = p.layout, p.edit, p.save
	v.valid = func() bool {
		return p.job == nil && p.due.IsZero() && p.problem == "" && p.selected.Ref.ID != current.Ref.ID
	}
	pick := m.store.(model.ComposerStore)
	req := model.PickerRequest{Tab: tab, ChatID: m.id}
	v.reload = func() {
		manageJob(m, func(ctx context.Context) (model.PickerPage, error) {
			return pick.Picker(ctx, req)
		}, func(page model.PickerPage, err error, l localization.Catalog) {
			p.packs, p.featured = page.Packs, len(page.Packs) == 0
			if p.featured {
				p.packs = page.Featured
			}
			p.selectSet(current, model.PickerItem{})
			if err != nil {
				m.info.modal.Toast(l.T("stickers.failed"))
			}
			if current.Ref.ID == 0 {
				return
			}
			for _, pack := range p.packs {
				if pack.ID == current.Ref.ID && len(pack.Items) > 0 {
					p.cover = pack.Items[0]
					return
				}
			}
			p.lookup(current.Ref)
		})
	}
	v.reload()
	return p
}

func (p *groupStickerEditor) selectSet(set model.GroupStickerSet, cover model.PickerItem) {
	p.stop()
	p.problem, p.due = "", time.Time{}
	p.selected, p.cover = set, cover
	p.last = set.Ref.ShortName
	setManageField(p.field, p.last)
	p.scroll.list.Position = layout.Position{}
}

// Only accept links of the requested kind or a short name. An invalid replacement must
// never turn Save into an accidental removal of the group's existing set.
func (p *groupStickerEditor) stickerAddress(raw string) string {
	kind := model.LinkStickers
	if p.emoji {
		kind = model.LinkEmoji
	}
	text := strings.TrimSpace(raw)
	if link, ok := model.ParseTelegramLink(text); ok && link.Kind == kind {
		text = link.Name
	}
	for _, c := range text {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_') {
			return ""
		}
	}
	return text
}

func (p *groupStickerEditor) lookup(ref model.StickerSetRef) {
	p.due = time.Time{}
	if ref.Type == "short_name" && ref.ShortName == "" {
		p.problem = "stickers.failed"
		return
	}
	requested := p.field.Text()
	manageJob(p.m, func(ctx context.Context) (model.StickerSet, error) { return p.store.StickerSet(ctx, ref) }, func(set model.StickerSet, err error, l localization.Catalog) {
		if p.field.Text() != requested {
			return
		}
		switch {
		case err != nil || set.Ref.ID == 0:
			if ref.ID != 0 && ref.ID == p.selected.Ref.ID {
				// The full chat still identifies the current pack even when
				// the cover cannot be fetched. Allow removing it.
				p.m.info.modal.Toast(l.T("stickers.failed"))
				return
			}
			p.problem = "stickers.failed"
		case set.Emoji != p.emoji || set.Masks:
			p.problem = "manage_group.stickerKind"
			if p.emoji {
				p.problem = "manage_group.emojiKind"
			}
		default:
			var cover model.PickerItem
			if len(set.Items) > 0 {
				cover = set.Items[0]
			}
			p.selectSet(model.GroupStickerSet{Ref: set.Ref, Title: set.Title, Count: set.Count}, cover)
		}
	})
	p.soft = true
}

func (p *groupStickerEditor) edit(gtx layout.Context, l localization.Catalog) {
	submit := p.field.Submitted(gtx)
	if p.remove.Clicked(gtx) {
		p.selectSet(model.GroupStickerSet{}, model.PickerItem{})
		return
	}
	raw := p.field.Text()
	if raw != p.last {
		p.stop()
		p.last, p.problem = raw, ""
		if strings.TrimSpace(raw) == "" {
			p.selectSet(model.GroupStickerSet{}, model.PickerItem{})
			return
		}
		p.due = gtx.Now.Add(time.Second)
	}
	if !p.due.IsZero() && !submit && gtx.Now.Before(p.due) {
		gtx.Execute(op.InvalidateCmd{At: p.due})
		return
	}
	if !p.due.IsZero() || submit && raw != "" && p.job == nil {
		p.lookup(model.StickerSetRef{Type: "short_name", ShortName: p.stickerAddress(raw)})
	}
}

func (p *groupStickerEditor) save() {
	if !p.valid() {
		return
	}
	m, set := p.m, p.selected
	if p.emoji && set.Ref.ID != 0 && m.locked(p.catalog, needEmojiPack, m.draft.Limits.EmojiPack) {
		return
	}
	chat := m.id
	manageWrite(m, func(ctx context.Context) error { return p.write(ctx, chat, set) }, func(err error, l localization.Catalog) {
		if err != nil {
			if p.emoji || errors.Is(err, model.ErrChatInaccessible) || tgerr.Is(err, "CHAT_ADMIN_REQUIRED", "CHANNEL_INVALID", "CHANNEL_PRIVATE") {
				m.toast(err, l)
			} else {
				m.info.modal.Toast(l.T("stickers.action_failed"))
			}
			return
		}
		if p.emoji {
			m.original.EmojiSet, m.draft.EmojiSet = set, set
		} else {
			m.original.Stickers, m.draft.Stickers = set, set
		}
		m.back()
	})
}

func (p *groupStickerEditor) text(l localization.Catalog, sticker, emoji string) string {
	if p.emoji {
		return p.m.text(l, emoji)
	}
	return p.m.text(l, sticker)
}

func (p *groupStickerEditor) row(gtx layout.Context, l localization.Catalog, pack model.PickerPack, selected bool) layout.Dimensions {
	key := strconv.FormatInt(pack.ID, 10)
	if selected {
		key = "selected"
	}
	it := p.item(key)
	if it.click.Clicked(gtx) {
		if selected {
			renderer := p.m.info.renderer
			renderer.stickers.open(renderer, pack.Ref)
			renderer.stickers.previewOnly = true
		} else if pack.Complete && len(pack.Items) > 0 && pack.Ref.ID != 0 {
			p.selectSet(model.GroupStickerSet{Ref: pack.Ref, Title: pack.Title, Count: len(pack.Items)}, pack.Items[0])
			gtx.Execute(op.InvalidateCmd{})
		} else {
			p.last = pack.Ref.ShortName
			setManageField(p.field, p.last)
			p.lookup(pack.Ref)
		}
	}
	count := len(pack.Items)
	if selected {
		count = p.selected.Count
		it.label = p.text(l, "previewStickers", "previewEmoji")
		it.trailingPx = gtx.Dp(40)
		it.trailing = func(gtx layout.Context) layout.Dimensions {
			return navigationButton(gtx, &p.remove, iconClose, p.text(l, "removeStickers", "removeEmoji"))
		}
	}
	sub := ""
	if count > 0 && (selected || !p.featured || pack.Complete) {
		key := "stickers.count"
		if p.emoji {
			key = "stickers.emoji_count"
		}
		sub = l.Count(key, count, nil)
	}
	return it.layout(gtx, func(gtx layout.Context) layout.Dimensions {
		if len(pack.Items) == 0 || pack.Items[0].Media.Media == nil {
			return iconEditSticker(gtx, scheme(gtx).Primary.Color)
		}
		r := p.m.info.renderer
		return r.composer.drawItem(gtx, pack.Items[0], r, mediaHover(gtx, it, false, it.click.Hovered()))
	}, gtx.Dp(40), pack.Title, sub)
}

func (p *groupStickerEditor) layout(gtx layout.Context, l localization.Catalog) layout.Dimensions {
	return layout.UniformInset(12).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return p.field.Layout(gtx, p.text(l, "stickerLink", "emojiLink"), p.problem != "")
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if p.problem != "" {
					return manageHint(l.T(p.problem))(gtx)
				}
				if p.job != nil || !p.due.IsZero() {
					return manageHint(l.T("composer.loading"))(gtx)
				}
				if s := p.selected; s.Ref.ID != 0 {
					return p.row(gtx, l, model.PickerPack{ID: s.Ref.ID, Ref: s.Ref, Title: s.Title, Items: []model.PickerItem{p.cover}}, true)
				}
				return layout.Dimensions{}
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if len(p.packs) == 0 {
					return manageHint(p.m.text(l, "emptyStickers"))(gtx)
				}
				if p.featured {
					return layoutHeading(gtx, p.text(l, "featuredStickers", "featuredEmoji"))
				}
				return layoutHeading(gtx, p.text(l, "ownStickers", "ownEmoji"))
			}),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				return p.scroll.list.Layout(gtx, len(p.packs), func(gtx layout.Context, i int) layout.Dimensions { return p.row(gtx, l, p.packs[i], false) })
			}))
	})
}
