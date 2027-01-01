// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"image"

	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

// pinnedMenu is the menu of the pinned messages' bar, where the account may
// unpin them: the message the bar shows, all of them, or the bar alone hidden
// for the account, which is all the others may do.
type pinnedMenu struct {
	menu           contextMenu
	open           bool
	id             model.MessageID
	at             image.Point
	one, all, hide surface
	dismiss, panel byte
}

// unpinner is what unpins messages of the open chat; nil where the account
// may not, or there is nowhere to offer to undo it.
func (p *chatPage) unpinner() model.MessageUnpinner {
	u, ok := p.source.(model.MessageUnpinner)
	if !ok || p.undo == nil || p.thread || p.threadRoot != 0 || p.queue != nil || p.templates != nil || !u.CanUnpin(p.chat, 0) {
		return nil
	}
	return u
}

// pinnedParts are the pinned messages among parts that may be unpinned.
func (p *chatPage) pinnedParts(parts []model.Message) []model.MessageID {
	u := p.unpinner()
	if u == nil {
		return nil
	}
	var ids []model.MessageID
	for _, m := range parts {
		if !m.Local() && !m.Deleted && m.MigratedID == 0 && u.CanUnpin(p.chat, m.Key.MessageID) {
			ids = append(ids, m.Key.MessageID)
		}
	}
	return ids
}

// unpin unpins ids of the open chat, or all of its pinned messages, once it
// can no longer be undone, as Telegram Desktop's UnpinWithUndo and
// UnpinAllWithUndo: they are gone from the bar at once.
func (p *chatPage) unpin(ids []model.MessageID, l localization.Catalog) {
	u := p.unpinner()
	if u == nil {
		return
	}
	chat := p.chat
	text := l.T("undo.all_unpinned")
	switch {
	case len(ids) == 1:
		text = l.T("undo.message_unpinned")
	case len(ids) > 1:
		text = l.Count("undo.messages_unpinned", len(ids), nil)
	}
	release := u.WithholdPinned(chat, ids)
	p.undo.offer(undoAction{
		text: text,
		commit: func(ctx context.Context) error {
			// Refused, they show again.
			defer release()
			return u.UnpinMessages(ctx, chat, ids)
		},
		committed: func(err error) {
			if err != nil {
				p.undo.tell(l.Format("undo.unpin_failed", map[string]string{"error": mediaErrorText(err)}))
			}
		},
		undo: release,
	}, l)
}

// hidePinned hides the bar for the account alone.
func (p *chatPage) hidePinned(chat int64, l localization.Catalog) {
	s, ok := p.source.(model.PinnedSource)
	if !ok {
		return
	}
	if undo := s.HidePinned(chat); undo != nil && p.undo != nil {
		p.undo.offer(undoAction{text: l.T("undo.pinned_hidden"), undo: undo}, l)
	}
}

// layoutPinnedMenu draws the bar's menu over the page, the bar top from its
// top, and does what is chosen in it.
func (p *chatPage) layoutPinnedMenu(gtx layout.Context, top int, l localization.Catalog) {
	m := &p.pinned.menu
	ids := p.pinnedIDs(p.chat)
	if p.pinned.chat != p.chat || len(ids) == 0 || p.unpinner() == nil {
		m.open = false
	}
	for m.open {
		ev, ok := gtx.Event(pointer.Filter{Target: &m.dismiss, Kinds: pointer.Press}, key.Filter{Name: key.NameEscape})
		if !ok {
			break
		}
		if e, ok := ev.(key.Event); ok && e.State != key.Press {
			continue
		}
		m.open = false
	}
	if m.open {
		chosen := true
		switch {
		case m.one.Clicked(gtx):
			p.unpin([]model.MessageID{m.id}, l)
		case m.all.Clicked(gtx):
			p.unpin(nil, l)
		case m.hide.Clicked(gtx):
			p.hidePinned(p.chat, l)
		default:
			chosen = false
		}
		if chosen {
			m.open = false
			gtx.Execute(op.InvalidateCmd{})
		}
	}
	if !m.open && m.menu.bounds.Empty() {
		return
	}
	items := []infoMenuItem{{item: &m.one, icon: iconPinMenu, text: l.T("menu.unpin")}}
	if len(ids) > 1 {
		items = append(items, infoMenuItem{item: &m.all, icon: iconClearHistory, text: l.Count("pinned.unpin_all", len(ids), nil)})
	}
	items = append(items, infoMenuItem{item: &m.hide, icon: iconVisibilityOff, text: l.T("pinned.hide")})
	layoutActionMenu(gtx, &m.menu, m.open, m.at.Add(image.Pt(0, top)), &m.dismiss, &m.panel, items, nil, 0, p.menuBackdrop())
}
