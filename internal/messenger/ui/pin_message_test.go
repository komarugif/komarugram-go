// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"errors"
	"slices"
	"testing"

	"gioui.org/io/pointer"

	"komarugram/internal/messenger/mockstore"
	"komarugram/internal/messenger/model"
)

// pinning is a store that notes how messages are pinned, and may refuse it.
type pinning struct {
	*mockstore.Store
	options []model.PinOptions
	left    model.PinsLeft
	refuse  error
}

func (s *pinning) PinMessages(ctx context.Context, chat int64, ids []model.MessageID, o model.PinOptions) error {
	if s.refuse != nil {
		return s.refuse
	}
	s.options = append(s.options, o)
	return s.Store.PinMessages(ctx, chat, ids, o)
}

func (s *pinning) PinsQueued(int64) model.PinsLeft { return s.left }

func TestPinMessage(t *testing.T) { renderingWith(t, "FOLDER_MENU_PNG_DIR", pinMessageFlow) }

// A message is pinned from its menu, after a question with what goes with it:
// in a private chat for the other one too, in a group with a notification.
func pinMessageFlow(t *testing.T) {
	c := newChatActions(t)
	p := c.app.history
	l := c.app.catalog()
	store := &pinning{Store: c.app.store.(*mockstore.Store)}
	p.source = store
	// ask opens the question about the newest message that may be pinned, or
	// one older than those pinned.
	ask := func(old bool) model.MessageID {
		t.Helper()
		c.wait("the history", func() bool { return len(p.messages) > 0 && len(p.pinnedIDs(p.chat)) > 0 })
		all := p.pinnedIDs(p.chat)
		for _, m := range slices.Backward(p.messages) {
			if old && m.Key.MessageID > all[len(all)-1] || !slices.Contains(p.menuActions(m), actionPin) {
				continue
			}
			p.menuDo(*c.gtx, actionPin, m, l)
			c.wait("the question", p.pinning.modal.Entered)
			return m.Key.MessageID
		}
		t.Fatal("no message to pin")
		return 0
	}
	accept := func() {
		t.Helper()
		c.click(l.T("menu.pin"), pointer.ButtonPrimary)
		c.wait("the pin", func() bool { return !p.pinning.modal.Shown() })
	}

	id := ask(false)
	hoverLabel(t, c.router, l.T("menu.pin"))
	c.shot("pin-private")
	store.refuse = errors.New("CHAT_ADMIN_REQUIRED")
	c.click(l.T("menu.pin"), pointer.ButtonPrimary)
	c.wait("the refusal", func() bool { return p.pinning.modal.toast.Text() != "" })
	if !p.pinning.modal.Shown() || slices.Contains(p.pinnedIDs(2), id) {
		t.Fatal("refused, the question is gone or the message pinned")
	}
	store.refuse = nil
	accept()
	if all := p.pinnedIDs(2); all[len(all)-1] != id || store.options[0] != (model.PinOptions{OnlyMe: true}) {
		t.Fatalf("pinned %v with %+v", all, store.options)
	}

	// Of an older one the bar goes on showing the newer.
	old := ask(true)
	if !p.pinning.old {
		t.Fatal("an older message is not told of")
	}
	c.click(l.Format("pinned.both", map[string]string{"user": p.title}), pointer.ButtonPrimary)
	accept()
	if all := p.pinnedIDs(2); all[len(all)-1] != id || !slices.Contains(all, old) || store.options[1] != (model.PinOptions{}) {
		t.Fatalf("pinned %v with %+v", all, store.options)
	}

	c.app.open(chatPick{ID: 3})
	c.wait("the group", func() bool { return p.chat == 3 })
	p.source = store
	ask(false)
	c.shot("pin-group")
	c.click(l.T("pinned.notify"), pointer.ButtonPrimary)
	accept()
	if store.options[2] != (model.PinOptions{Silent: true}) {
		t.Fatalf("pinned in the group with %+v", store.options[2])
	}

	// In a channel of others there is nothing to pin with.
	c.app.open(chatPick{ID: 4})
	c.wait("the channel", func() bool { return p.chat == 4 && len(p.messages) > 0 })
	if slices.ContainsFunc(p.messages, func(m model.Message) bool { return slices.Contains(p.menuActions(m), actionPin) }) {
		t.Fatal("messages of a channel of others can be pinned")
	}
}
