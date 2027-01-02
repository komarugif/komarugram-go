// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"image"
	"slices"
	"strings"
	"time"

	"gio-mw/token"
	"gio-mw/wdk"
	"gioui.org/layout"
	"gioui.org/op"
	"github.com/go-text/typesetting/segmenter"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

// The management row hands its snapshot (or the read still pending) to
// the section. A newer revision detaches any older reply.
type welcomeRead struct {
	chat     int64
	revision uint64
	pending  <-chan welcomeResult
	list     model.WelcomeList
	ready    bool
	snippet  string
	err      error
}

type welcomeResult struct {
	list model.WelcomeList
	err  error
}

func (r *welcomeRead) sync(store model.WelcomeMessagesStore, chat int64, invalidate func()) bool {
	revision := store.WelcomeRevision(chat)
	if chat != r.chat {
		*r = welcomeRead{chat: chat}
	}
	if r.revision != revision || r.pending == nil && !r.ready && r.err == nil {
		result := make(chan welcomeResult, 1)
		r.revision, r.pending = revision, result
		go func() {
			defer invalidate()
			defer crash.Recover("load welcome messages", func(e *crash.Panic) { result <- welcomeResult{err: e} })
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			list, err := store.WelcomeMessages(ctx, chat)
			result <- welcomeResult{list, err}
		}()
	}
	select {
	case got := <-r.pending:
		r.pending, r.err = nil, got.err
		if got.err == nil {
			r.list, r.ready, r.snippet = got.list, true, ""
		}
		return true
	default:
		return false
	}
}

func (r *welcomeRead) preview(l localization.Catalog) string {
	if !r.ready {
		return ""
	}
	if len(r.list.Messages) == 0 {
		return l.T("manage.off")
	}
	if r.snippet == "" {
		m := r.list.Messages[0]
		m.SenderName = ""
		r.snippet = welcomeSnippet(strings.TrimSpace(foundText(m, l)))
	}
	return r.snippet
}

// Desktop's ElidedPreview counts graphemes, keeping flags and joined emoji intact.
func welcomeSnippet(text string) string {
	chars := []rune(text)
	if len(chars) <= 8 {
		return text
	}
	var seg segmenter.Segmenter
	seg.Init(chars)
	it := seg.GraphemeIterator()
	for n := 0; it.Next(); n++ {
		if n == 8 {
			return strings.TrimSpace(string(chars[:it.Grapheme().Offset])) + "…"
		}
	}
	return text
}

// Only the picker and template RPCs cross this boundary. In particular
// there is no chat outbox, cloud draft, typing, scheduling or bot command.
type welcomeHistory struct {
	orderedHistory
	store   model.WelcomeMessagesStore
	picker  model.ComposerStore
	blocked bool
	retry   bool
}

func (h *welcomeHistory) Send(ctx context.Context, chat int64, msg model.OutgoingMessage) error {
	return h.store.SendWelcome(ctx, chat, msg)
}
func (h *welcomeHistory) Picker(ctx context.Context, req model.PickerRequest) (model.PickerPage, error) {
	if h.picker == nil {
		return model.PickerPage{}, model.ErrChatInaccessible
	}
	page, err := h.picker.Picker(ctx, req)
	if req.Tab == model.PickerGIF && req.Query != "" {
		// Desktop sends the document itself, never a bot result.
		page.Items = slices.DeleteFunc(slices.Clone(page.Items), func(i model.PickerItem) bool { return i.Inline != nil && i.DocumentID == 0 })
		for i := range page.Items {
			page.Items[i].Inline = nil
		}
	}
	return page, err
}
func (h *welcomeHistory) LoadOlder(int64) { h.retry = true }
func (h *welcomeHistory) set(next model.History) {
	h.mu.Lock()
	defer h.mu.Unlock()
	// Both snapshots are complete. An absent template was deleted, even
	// when another administrator made the change.
	previous := make(map[int]model.MessageID, len(h.h.Messages))
	for _, m := range h.h.Messages {
		previous[m.WelcomeID] = m.Key.MessageID
	}
	ids, kept := h.rowIDs(len(next.Messages), func(i int) model.MessageID {
		return previous[next.Messages[i].WelcomeID]
	})
	for i := range next.Messages {
		m := &next.Messages[i]
		m.Key.MessageID = ids[i]
		delete(previous, m.WelcomeID)
	}
	h.gone = nil
	if kept && len(previous) > 0 {
		h.gone = make(map[model.MessageID]bool, len(previous))
		for _, id := range previous {
			h.gone[id] = true
		}
	}
	next.Revision = h.h.Revision + 1
	h.h = next
}

type welcomeView struct {
	overlayView
	history welcomeHistory
	read    welcomeRead
	title   string
	remove  messageConfirmation
	ids     []int
	all     bool
}

func (p *chatPage) openWelcome(c model.Chat, read welcomeRead) {
	chat := c.ID
	store, ok := p.source.(model.WelcomeMessagesStore)
	if !ok || p.newEditsPage == nil {
		return
	}
	p.closeEdits()
	v := &p.welcome
	if v.page == nil {
		v.history.store = store
		v.history.picker, _ = p.source.(model.ComposerStore)
	}
	v.start(p, &v.history, "welcome.empty", "welcome.failed")
	v.page.templates = v
	if read.err != nil {
		read = welcomeRead{}
	}
	v.title = c.Title
	v.read = read
	v.read.sync(store, chat, p.invalidate)
	v.publish()
	p.invalidate()
}

func (v *welcomeView) close() {
	if !v.open() {
		return
	}
	c := v.page.composer
	c.endEdit(v.read.chat)
	c.cancelRecording()
	c.files.close()
	c.sendMenu, c.form, c.pickerOpen, c.attachOpen = sendMenu{}, 0, false, false
	c.askDelete = nil
	v.history.retry = false
	c.sendConfirm.modal.Hide()
	v.page.chatMenu.open = false
	v.page.closeMenu()
	v.page.clearSelection()
	v.page.dropLeaving()
	v.overlayView.close()
	v.read, v.remove, v.ids, v.title = welcomeRead{}, messageConfirmation{}, nil, ""
}

func (p *chatPage) layoutWelcome(gtx layout.Context, c model.Chat, l localization.Catalog) bool {
	v := &p.welcome
	if !v.open() {
		return false
	}
	if c.ID != v.read.chat {
		v.close()
		gtx.Execute(op.InvalidateCmd{})
		return false
	}
	v.layingOut = true
	if v.history.retry {
		v.history.retry = false
		v.read.err = nil
		v.read.ready = false
		v.publish()
	}
	if v.read.sync(v.history.store, c.ID, p.invalidate) {
		v.publish()
		if v.read.err != nil && len(v.read.list.Messages) != 0 {
			v.page.toast.Show(l.T("welcome.failed"))
		}
	}
	head := chatHead{back: v.back, title: l.T("welcome.title"), subtitle: l.ChatTitle(c)}
	layoutChatPageHead(gtx, c, l, nil, nil, &head, nil, func(gtx layout.Context) layout.Dimensions {
		// A forum opens this page without ever laying out the parent history.
		return v.page.Layout(gtx, c, l, wdk.AnimationsEnabled(gtx))
	}, v.page, nil)
	v.layingOut = false
	return true
}

func (v *welcomeView) publish() {
	r := &v.read
	messages := slices.Clone(r.list.Messages)
	if !slices.EqualFunc(v.page.messages, messages, func(a, b model.Message) bool { return a.WelcomeID == b.WelcomeID }) {
		v.page.closeMenu()
		v.page.clearSelection()
		v.page.activeText = nil
	}
	for i := range messages {
		m := &messages[i]
		// Preview the incoming message as a new member sees it.
		m.Outgoing, m.SenderID, m.SenderName = false, r.chat, v.title
		m.Key.ChatID = r.chat
		m.ContentRevision = (m.ContentRevision ^ uint64(m.WelcomeID)) * 1099511628211
	}
	v.history.blocked = !r.ready || r.err != nil || len(messages) >= r.list.Limit
	v.history.set(model.History{Messages: messages, LoadingOlder: !r.ready && r.err == nil, Err: r.err})
}

func (v *welcomeView) actions(m model.Message) []menuAction {
	p := v.page
	selected := p.selection.selected[m.Key.MessageID]
	var actions []menuAction
	if !selected {
		if _, ok := p.editablePart(m); ok {
			actions = append(actions, actionEdit)
		}
		if !m.NoForwards {
			if p.menuSelectedText(m) != "" {
				actions = append(actions, actionCopySelected)
			} else if menuText(m) != "" {
				actions = append(actions, actionCopyText)
			}
		}
	}
	if !p.frozen.Frozen() {
		actions = append(actions, actionDelete)
	}
	if selected {
		return append(actions, actionClearSelection)
	}
	return append(actions, actionSelect)
}

func (v *welcomeView) ask(parts []model.Message, all bool) {
	if v.remove.done != nil || v.page.frozen.Frozen() || all != (len(parts) == 0) {
		return
	}
	var ids []int
	for _, m := range parts {
		if m.WelcomeID <= 0 || m.Key.ChatID != v.read.chat {
			return
		}
		ids = append(ids, m.WelcomeID)
	}
	v.ids, v.all = ids, all
	v.remove.modal.Open()
	v.page.invalidate()
}

func (v *welcomeView) dialogs(gtx layout.Context, l localization.Catalog) {
	d := &v.remove
	select {
	case err := <-d.done:
		d.done = nil
		if err != nil {
			d.modal.Toast(l.T("delete.failed"))
		} else {
			v.page.clearSelection()
			d.modal.Close()
		}
	default:
	}
	if !d.modal.Shown() {
		return
	}
	title := l.Count("delete.sure", len(v.ids), nil)
	if v.all {
		title = l.T("welcome.confirm")
	}
	d.layout(gtx, l, title, "menu.delete", func() {
		done := make(chan error, 1)
		d.done = done
		chat, ids, all, store := v.read.chat, v.ids, v.all, v.history.store
		go func() {
			defer v.page.invalidate()
			defer crash.Recover("delete welcome messages", func(e *crash.Panic) { done <- e })
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			done <- store.DeleteWelcome(ctx, chat, ids, all)
		}()
	})
}

func welcomeEmpty(gtx layout.Context, l localization.Catalog) layout.Dimensions {
	sc := scheme(gtx).SecondaryContainer
	gtx.Constraints.Max.X = min(gtx.Dp(310), max(0, gtx.Constraints.Max.X-gtx.Dp(32)))
	record := op.Record(gtx.Ops)
	dims := layout.UniformInset(20).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical, Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				side := gtx.Dp(40)
				return exact(gtx, image.Pt(side, side), func(gtx layout.Context) layout.Dimensions { return iconMessages(gtx, sc.OnColor) })
			}), vspace(12),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return centeredLabel(gtx, l.T("welcome.empty"), token.TypestyleTitleMediumEmphasized, sc.OnColor, 0)
			}), vspace(6),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return centeredLabel(gtx, l.T("welcome.about"), token.TypestyleBodyMedium, sc.OnColor, 0)
			}))
	})
	call := record.Stop()
	fillRounded(gtx, sc.Color, dims.Size, gtx.Dp(20))
	call.Add(gtx.Ops)
	return dims
}
