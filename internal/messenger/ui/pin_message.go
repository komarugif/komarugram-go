// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"time"

	"gio-mw/token"
	"gio-mw/widget/checkbox"

	"gioui.org/layout"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

// pinDialog asks before a message is pinned, as Telegram Desktop's
// PinMessageBox: whether the members of a group are notified, and whether the
// other one of a private chat sees it pinned too.
type pinDialog struct {
	modal modal
	// ids are the messages to pin, oldest first, and selected tells that they
	// are those selected.
	ids      []model.MessageID
	selected bool
	// old: a newer message is pinned, and the bar goes on showing that.
	old            bool
	notify, both   *checkbox.Checkboxes[string]
	cancel, accept surface
	// result is what Telegram answers; nil while nothing is asked of it.
	result chan error
	loader loadingIndicator
}

// pinnable is the message to pin of parts, a message or an album, whose first
// part stands for it; 0 for none.
func (p *chatPage) pinnable(parts []model.Message) model.MessageID {
	s, ok := p.source.(model.MessagePinner)
	if !ok || len(parts) == 0 || !p.showsPins() {
		return 0
	}
	m := parts[0]
	if m.Local() || m.Deleted || m.MigratedID != 0 || m.Ephemeral != nil || m.Kind == model.MessageService || !s.CanPin(p.chat, m.Key.MessageID) {
		return 0
	}
	return m.Key.MessageID
}

// maxPinSelection is how many messages are pinned at once, as in Telegram
// Desktop.
const maxPinSelection = 20

// pinSelection are the messages selected to pin and to unpin, oldest first.
// Of more than maxPinSelection, or with one among them that may not be
// pinned, none are to pin, as in Telegram Desktop.
func (p *chatPage) pinSelection() (pin, unpin []model.MessageID) {
	refused := len(p.selection.selected) > maxPinSelection
	for _, m := range p.messages {
		if !p.selection.selected[m.Key.MessageID] {
			continue
		}
		parts := appendSelectedParts(nil, m, p.selection.parts[m.Key.MessageID])
		if ids := p.pinnedParts(parts); len(ids) > 0 {
			unpin = append(unpin, ids...)
		} else if id := p.pinnable(parts); id != 0 {
			pin = append(pin, id)
		} else {
			refused = true
		}
	}
	if refused {
		pin = nil
	}
	return pin, unpin
}

// askPin opens the dialog that pins messages, oldest first; selected tells
// that they are those selected.
func (p *chatPage) askPin(ids []model.MessageID, selected bool) {
	d := &p.pinning
	if d.result != nil {
		return
	}
	pinned := p.pinnedIDs(p.chat)
	*d = pinDialog{ids: ids, selected: selected, old: len(pinned) > 0 && ids[len(ids)-1] < pinned[len(pinned)-1]}
	switch {
	case p.kind == model.KindUser || p.kind == model.KindBot:
		d.both = checkbox.NewCheckboxes([]string{"both"}, nil, nil)
	case p.kind == model.KindGroup && !d.old:
		d.notify = checkbox.NewCheckboxes([]string{"notify"}, []string{"notify"}, nil)
	}
	d.modal.Open()
}

// options are those chosen. Where there is nothing to choose, nobody is
// notified unasked: of an old message, as Telegram for Android has it, and in
// a channel.
func (d *pinDialog) options() model.PinOptions {
	if d.both != nil {
		return model.PinOptions{OnlyMe: !checked(d.both)}
	}
	return model.PinOptions{Silent: !checked(d.notify)}
}

func (d *pinDialog) send(p *chatPage) {
	s, ok := p.source.(model.MessagePinner)
	if !ok || d.result != nil {
		return
	}
	result := make(chan error, 1)
	d.result = result
	chat, ids, o, invalidate := p.chat, d.ids, d.options(), p.invalidate
	go func() {
		defer crash.Recover("pin a message", func(e *crash.Panic) { result <- e; invalidate() })
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		result <- s.PinMessages(ctx, chat, ids, o)
		invalidate()
	}()
}

func (d *pinDialog) layout(gtx layout.Context, p *chatPage, l localization.Catalog) {
	select {
	case err := <-d.result:
		d.result = nil
		failed := p.toast.Show
		if d.modal.Shown() {
			failed = d.modal.Toast
		}
		if err != nil {
			failed(l.Format("pinned.failed", map[string]string{"error": mediaErrorText(err)}))
		} else {
			d.modal.Close()
			if d.selected {
				p.clearSelection()
			}
		}
	default:
	}
	if !d.modal.Shown() {
		return
	}
	for _, b := range []*checkbox.Checkboxes[string]{d.notify, d.both} {
		if b != nil {
			b.Update(gtx)
		}
	}
	busy := d.result != nil
	if !d.modal.closing && !busy {
		if d.cancel.Clicked(gtx) {
			d.modal.Close()
		}
		if d.accept.Clicked(gtx) {
			d.send(p)
			busy = true
		}
	}
	d.modal.confirms(&d.accept.click)
	d.modal.Layout(gtx, busy, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(400))
		return d.modal.Card(gtx, func(gtx layout.Context) layout.Dimensions {
			sc := scheme(gtx)
			question := l.T("pinned.sure")
			switch {
			case len(d.ids) > 1:
				question = l.Count("pinned.sure_many", len(d.ids), nil)
			case d.old:
				question = l.T("pinned.sure_old")
			case p.kind == model.KindGroup:
				question = l.T("pinned.sure_group")
			}
			children := []layout.FlexChild{layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return label(gtx, question, token.TypestyleBodyLarge, sc.Surface.OnColor, 0)
			})}
			box := func(b *checkbox.Checkboxes[string], key, text string) {
				if b == nil {
					return
				}
				children = append(children, vspace(8), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					if busy {
						gtx = gtx.Disabled()
					}
					return b.Layout(gtx, map[string]string{key: text})
				}))
			}
			box(d.both, "both", l.Format("pinned.both", map[string]string{"user": p.title}))
			box(d.notify, "notify", l.T("pinned.notify"))
			children = append(children, vspace(16), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if busy {
					return d.loader.centered(gtx, l, 24)
				}
				return folderDialogActions(gtx, &d.cancel, l.T("history.cancel"), &d.accept, l.T("menu.pin"))
			}))
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
		}, defaultCardPadding)
	})
}
