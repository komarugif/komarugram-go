// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"time"

	"gio-mw/token"
	"gioui.org/layout"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

// The group's section belongs to the chat, never to the account catalogue.
const groupStickerTab int64 = -1 << 63

type groupStickerPicker struct {
	set                   model.GroupStickerSet
	edit, hidePaid, emoji bool
	items                 []model.PickerItem
	read                  <-chan stickerSetResult
	cancel                context.CancelFunc
	failed, loaded        bool
	open, change          surface
}

func (c *messageComposer) resetGroupPack() {
	g := &c.groupPack
	if g.cancel != nil {
		g.cancel()
	}
	*g = groupStickerPicker{}
	if c.selectedPack == groupStickerTab {
		c.selectedPack = 0
		c.list.Position = layout.Position{}
		c.strip.Position = layout.Position{}
	}
}

func (c *messageComposer) showGroupPack() bool {
	g := &c.groupPack
	return c.tab == model.PickerStickers && !g.emoji && (g.edit || g.set.Ref.ID != 0) ||
		c.tab == model.PickerEmoji && g.emoji && g.set.Ref.ID != 0
}

func (c *messageComposer) syncGroupPack(p *chatPage) {
	if c.pick != nil || p.kind != model.KindGroup || c.chat == 0 {
		return
	}
	var store model.StickerSetStore
	var set model.GroupStickerSet
	var edit bool
	emoji := c.tab == model.PickerEmoji
	switch c.tab {
	case model.PickerEmoji:
		s, ok := c.source.(model.GroupEmojiStore)
		if !ok {
			return
		}
		store = s
		set, edit = s.GroupEmoji(c.chat)
	case model.PickerStickers:
		s, ok := c.source.(model.GroupStickerStore)
		if !ok {
			return
		}
		store = s
		set, edit = s.GroupStickers(c.chat)
	default:
		return
	}
	edit = edit && p.editGroupPack != nil && (!p.thread || p.topic) && !p.frozen.Frozen()
	g := &c.groupPack
	// A member who has already installed it sees it in its usual place.
	var installed []model.PickerItem
	if set.Ref.ID != 0 {
		for _, pack := range c.page.Packs {
			if pack.ID == set.Ref.ID && len(pack.Items) > 0 {
				installed = pack.Items
				if !edit && !emoji {
					set = model.GroupStickerSet{}
				}
				break
			}
		}
	}
	// A shared emoji pack is available without Premium, even if the
	// personal catalogue hides paid documents from that same pack.
	if g.set != set || g.edit != edit || g.hidePaid != c.hidingPaid || g.emoji != emoji {
		c.resetGroupPack()
		g.set, g.edit, g.hidePaid, g.emoji = set, edit, c.hidingPaid, emoji
	}
	if set.Ref.ID == 0 {
		return
	}
	if c.selectedPack == set.Ref.ID {
		c.selectedPack = groupStickerTab
	}
	if len(installed) > 0 && !(emoji && c.hidingPaid) {
		if g.cancel != nil {
			g.cancel()
			g.cancel = nil
		}
		g.read, g.failed, g.items, g.loaded = nil, false, installed, true
		return
	}
	select {
	case result := <-g.read:
		g.read, g.cancel = nil, nil
		g.failed = result.err != nil
		if !g.failed {
			g.items, g.loaded = result.pack.Items, true
			if c.hidingPaid && !emoji {
				g.items = model.WithoutPaid(g.items)
			}
		}
	default:
	}
	if g.read != nil || g.failed || g.loaded {
		return
	}
	read := make(chan stickerSetResult, 1)
	ctx, cancel := context.WithTimeout(c.ctx, 30*time.Second)
	g.read, g.cancel = read, cancel
	go func() {
		defer cancel()
		defer c.invalidate()
		defer crash.Recover("group sticker set", func(e *crash.Panic) { read <- stickerSetResult{err: e} })
		pack, err := store.StickerSet(ctx, set.Ref)
		if err != nil && ctx.Err() == nil {
			if cache, ok := store.(model.StickerSetCache); ok {
				if saved, found := cache.CachedStickerSet(ctx, set.Ref); found {
					pack, err = saved, nil
				}
			}
		}
		if err == nil && (pack.Ref.ID != set.Ref.ID || pack.Emoji != emoji || pack.Masks || len(pack.Items) == 0) {
			err = model.ErrChatInaccessible
		}
		read <- stickerSetResult{pack: &pack, err: err}
	}()
}

func (g *groupStickerPicker) title(l localization.Catalog) string {
	if g.emoji {
		return l.T("manage_group.emojiSet")
	}
	return l.T("manage_group.groupStickers")
}

func (g *groupStickerPicker) header(gtx layout.Context, c *messageComposer, p *chatPage, l localization.Catalog) layout.Dimensions {
	if g.change.Clicked(gtx) && g.edit {
		c.pickerOpen = false
		p.editGroupPack(g.emoji)
		p.invalidate()
	}
	if g.set.Ref.ID == 0 {
		return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return textButton(gtx, &g.change, l.T("manage_group.chooseStickers"))
		})
	}
	if g.open.Clicked(gtx) {
		if g.failed {
			g.failed = false
			p.invalidate()
		} else {
			p.stickers.open(p, g.set.Ref)
			c.pickerOpen = false
		}
	}
	sc := scheme(gtx)
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			title := g.title(l)
			if g.failed {
				title = l.T("composer.retry")
			}
			size := gtx.Constraints.Max
			size.Y = gtx.Dp(44)
			gtx.Constraints = layout.Exact(size)
			return g.open.Layout(gtx, size, surfaceStyle{radius: gtx.Dp(8), button: title, content: sc.Primary.Color}, func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Left: 6, Right: 6}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.W.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						gtx.Constraints.Min.Y = 0
						return label(gtx, title, token.TypestyleLabelLarge, sc.Primary.Color, 1)
					})
				})
			})
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if g.edit {
				key := "manage_group.changeStickers"
				if g.emoji {
					key = "manage_group.changeEmoji"
				}
				return navigationButton(gtx, &g.change, iconEdit, l.T(key))
			}
			return layout.Dimensions{}
		}))
}
