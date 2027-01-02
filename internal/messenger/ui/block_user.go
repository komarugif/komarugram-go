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

// userBlocking blocks and unblocks users as Telegram Desktop does
// (Filler::addBlockUser): a person is blocked after a question, a bot at once,
// and unblocking asks nothing; a bot unblocked is started again.
type userBlocking struct {
	store           model.Blocker
	invalidate      func()
	modal           modal
	chat            model.Chat
	cancel, confirm surface
	// busy are the users whose request is on its way.
	busy    map[int64]bool
	results chan blockResult
}

type blockResult struct {
	chat    model.Chat
	blocked bool
	bot     bool
	err     error
}

func newUserBlocking(store model.Blocker, invalidate func()) *userBlocking {
	return &userBlocking{store: store, invalidate: invalidate, busy: map[int64]bool{}, results: make(chan blockResult, 16)}
}

// blockLabel names what may be done about a user in a menu.
func blockLabel(r model.BlockRights, l localization.Catalog) string {
	switch {
	case r.Bot && r.Blocked:
		return l.T("block.restart_bot")
	case r.Bot:
		return l.T("block.bot")
	case r.Blocked:
		return l.T("block.unblock_user")
	}
	return l.T("block.user")
}

// ask blocks the user of chat, a person after a question, or unblocks.
func (b *userBlocking) ask(chat model.Chat) {
	r := b.store.BlockRights(chat.ID)
	switch {
	case !r.Can || b.busy[chat.ID]:
	case r.Blocked, r.Bot:
		b.set(chat, !r.Blocked)
	default:
		b.chat = chat
		b.modal.Open()
	}
}

// set asks Telegram to block the user of chat, or to unblock.
func (b *userBlocking) set(chat model.Chat, blocked bool) {
	if b.busy[chat.ID] {
		return
	}
	b.busy[chat.ID] = true
	store, results, invalidate := b.store, b.results, b.invalidate
	result := blockResult{chat: chat, blocked: blocked, bot: store.BlockRights(chat.ID).Bot}
	go func() {
		defer invalidate()
		defer crash.Recover("block a user", func(e *crash.Panic) { result.err = e; results <- result })
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		result.err = store.SetBlocked(ctx, chat.ID, blocked)
		results <- result
	}()
}

// update takes the answers, telling done of each, and the clicks. It runs
// before what the dialog is over, which would take its Escape.
func (b *userBlocking) update(gtx layout.Context, done func(blockResult)) {
	for more := true; more; {
		select {
		case r := <-b.results:
			delete(b.busy, r.chat.ID)
			done(r)
		default:
			more = false
		}
	}
	if !b.modal.Shown() {
		return
	}
	b.modal.Update(gtx, false)
	if b.modal.closing {
		return
	}
	if b.cancel.Clicked(gtx) {
		b.modal.Close()
	} else if b.confirm.Clicked(gtx) {
		b.modal.Close()
		b.set(b.chat, true)
	}
}

func (b *userBlocking) layout(gtx layout.Context, l localization.Catalog) {
	if !b.modal.Shown() {
		return
	}
	b.modal.confirms(&b.confirm.click)
	b.modal.Layout(gtx, false, func(gtx layout.Context) layout.Dimensions {
		sc := scheme(gtx)
		gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(440))
		name := map[string]string{"name": l.ChatTitle(b.chat)}
		return b.modal.Card(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return label(gtx, l.Format("block.title", name), token.TypestyleTitleMedium, sc.Surface.OnColor, 2)
				}),
				vspace(12),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return label(gtx, l.Format("block.sure", name), token.TypestyleBodyMedium, sc.Surface.OnColor, 0)
				}),
				vspace(16),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints.Min.X = gtx.Constraints.Max.X
					return layout.Flex{Spacing: layout.SpaceStart}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions { return textButton(gtx, &b.cancel, l.T("history.cancel")) }),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return textButtonColor(gtx, &b.confirm, l.T("block.confirm"), sc.Error.Color)
						}),
					)
				}),
			)
		}, defaultCardPadding)
	})
}

// blockNotice words what came of blocking or unblocking.
func blockNotice(r blockResult, l localization.Catalog) string {
	name := l.ChatTitle(r.chat)
	switch {
	case r.err != nil:
		return l.T("block.failed") + ": " + mediaErrorText(r.err)
	case r.blocked:
		return l.Format("block.done", map[string]string{"user": name})
	}
	return l.Format("block.undone", map[string]string{"user": name})
}

// askBlock blocks the user of chat, or unblocks, as userBlocking does.
func (a *App) askBlock(chat model.Chat) {
	if a.blocking != nil && !a.frozen.Frozen() {
		a.blocking.ask(chat)
		a.window.Invalidate()
	}
}

// updateChatDialogs takes the input of the dialogs about a chat: its removal
// and its user's blocking.
func (a *App) updateChatDialogs(gtx layout.Context) {
	if a.chats != nil {
		a.chats.selection.confirm.Update(gtx, false)
	}
	a.removal.update(gtx, a.catalog())
	if a.secretRemoval.page != nil {
		a.secretRemoval.update(gtx, a.catalog())
	}
	if a.blocking == nil {
		return
	}
	a.blocking.update(gtx, func(r blockResult) {
		if r.err == nil && !r.blocked && r.bot && a.history != nil && a.history.composer != nil {
			// Unblocked, a bot is started again.
			a.history.composer.submit(r.chat.ID, model.OutgoingMessage{Text: "/start"})
		}
		text := blockNotice(r, a.catalog())
		switch v := a.blockedView(); {
		case v != nil && v.modal.Shown():
			v.modal.Toast(text)
		case a.info != nil && a.info.visible:
			a.info.modal.Toast(text)
		default:
			// Told where the open chat, or the section, tells things.
			a.chats.toast.Show(text)
		}
	})
}

// chatDialogShown reports whether a dialog about a chat lies over the window.
func (a *App) chatDialogShown() bool {
	return a.removal.modal.Shown() || a.secretRemoval.modal.Shown() || a.blocking != nil && a.blocking.modal.Shown() ||
		a.chats != nil && a.chats.selection.confirm.Shown()
}

// blockedView is the settings' dialog of the blocked, nil for none.
func (a *App) blockedView() *blockedSettings {
	if a.settings == nil || a.settings.cloudPrivacy == nil {
		return nil
	}
	return a.settings.cloudPrivacy.blocked
}

// blockedChat reports whether the open chat is with a user the account
// blocked, whose field an Unblock button takes the place of.
func (p *chatPage) blockedChat() bool {
	b, ok := p.source.(model.Blocker)
	if !ok || p.blockUser == nil || p.threadRoot != 0 || p.kind != model.KindUser && p.kind != model.KindBot {
		return false
	}
	r := b.BlockRights(p.chat)
	return r.Can && r.Blocked
}

// layoutUnblock draws the button that unblocks the user of the open chat, in
// the place of the message field.
func (c *messageComposer) layoutUnblock(gtx layout.Context, p *chatPage, l localization.Catalog) layout.Dimensions {
	if c.unblock.Clicked(gtx) {
		p.blockUser(p.chatShown())
	}
	return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return textButton(gtx, &c.unblock, blockLabel(model.BlockRights{Blocked: true, Bot: p.kind == model.KindBot}, l))
	})
}

// chatShown is the open chat as the dialogs about it need it.
func (p *chatPage) chatShown() model.Chat {
	return model.Chat{ID: p.chat, Kind: p.kind, Title: p.title}
}
