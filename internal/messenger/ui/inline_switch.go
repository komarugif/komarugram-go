// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"strings"
	"time"

	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/miniapps"
	"komarugram/internal/messenger/model"
)

// One account window owns the return paths, including topics and comments.
// A return is consumed only by a non-same-peer button in that bot's chat.
type inlineActions struct {
	returns  map[int64]chatReturn
	starting <-chan inlineStart
	dialog   *inlineDialog
}

type inlineStart struct {
	from chatReturn
	bot  model.Chat
	err  error
}

func (a *App) inlineOrigin() chatReturn {
	from, _ := a.selectedChat()
	return chatReturn{from: from, thread: a.thread}
}

func (a *App) startInline(id int64, param string) {
	store, ok := a.store.(model.InlineSwitchStore)
	if !ok || a.inline.starting != nil {
		return
	}
	from := a.inlineOrigin()
	done := make(chan inlineStart, 1)
	a.inline.starting = done
	ctx := a.history.composer.ctx
	go func() {
		result := inlineStart{from: from}
		defer func() { done <- result; a.window.Invalidate() }()
		defer crash.Recover("start inline bot", func(e *crash.Panic) { result.err = e })
		ctx, cancel := context.WithTimeout(ctx, time.Minute)
		defer cancel()
		result.bot, result.err = store.StartInlineBot(ctx, id, param)
	}()
}

func (a *App) updateInlineActions() {
	select {
	case r := <-a.inline.starting:
		a.inline.starting = nil
		if r.err != nil {
			a.toast.Show(mediaErrorText(r.err))
			return
		}
		if r.from.from.ID != a.selected || r.from.thread != a.thread || !a.section.showsChats() {
			return
		}
		if a.inline.returns == nil {
			a.inline.returns = make(map[int64]chatReturn)
		}
		a.inline.returns[r.bot.ID] = r.from
		a.openReturning(r.bot, r.from.from, r.from.thread)
	default:
	}
}

func (a *App) inlineName(bot int64) string {
	if source, ok := a.store.(model.BotUsernames); ok {
		return source.BotUsername(bot)
	}
	return ""
}

func (a *App) openViaBot(gtx layout.Context, bot int64, name string) {
	// A cached message may outlive the peer record or carry a display name.
	if username := a.inlineName(bot); username != "" {
		name = username
	}
	a.putInline(gtx, a.inlineOrigin(), name, "")
}

func (a *App) switchInline(gtx layout.Context, bot int64, sw model.InlineQueryButton) {
	origin := a.inlineOrigin()
	if sw.SamePeer {
		a.putInline(gtx, origin, a.inlineName(bot), sw.Query)
		return
	}
	if back, ok := a.inline.returns[bot]; ok && a.selected == bot && a.thread == nil {
		target := back.from
		if back.thread != nil {
			target = back.thread.chat
		}
		if sw.Peers.Allows(target, bot) {
			if a.putInline(gtx, back, a.inlineName(bot), sw.Query) {
				delete(a.inline.returns, bot)
				if n := len(a.returns); n > 0 && a.returns[n-1].chat == bot && a.returns[n-1].from.ID == back.from.ID {
					a.returns = a.returns[:n-1]
				}
			}
			return
		}
	}
	a.pickInline(gtx, bot, sw)
}

func (a *App) pickInline(gtx layout.Context, bot int64, sw model.InlineQueryButton) {
	if a.inline.dialog != nil || a.inlineName(bot) == "" {
		a.toast.Show(a.catalog().T("inline.switch_cant"))
		return
	}
	d := &inlineDialog{bot: bot, query: sw.Query, peers: sw.Peers}
	a.inline.dialog = d
	d.choose(gtx, a)
}

func (a *App) putInline(gtx layout.Context, to chatReturn, name, query string) bool {
	chat, p := to.from, a.history
	if to.thread != nil {
		chat, p = to.thread.chat, a.comments
	}
	name = strings.TrimPrefix(name, "@")
	// Never leave an unresolvable button as a sendable plain-text draft.
	if parsed, _ := parseInline("@"+name+" ", nil); parsed == "" || parsed != name || chat.ID == 0 || p == nil || p.composer == nil || p.frozen.Frozen() || !p.composer.permissions(chat.ID).Allows(model.SendInline|model.SendText) {
		a.toast.Show(a.catalog().T("inline.switch_cant"))
		return false
	}
	if to.thread == nil && a.listPage(chat) {
		if !chat.Forum || a.comments == nil {
			a.toast.Show(a.catalog().T("inline.switch_cant"))
			return false
		}
		a.open(chatPick{ID: chat.ID, Chat: &chat, End: true})
		a.openTopic(chat, model.Topic{ID: model.GeneralTopic, General: true, Title: a.catalog().T("forum.general")})
		if a.thread == nil {
			return false
		}
		to.thread, chat, p = a.thread, a.thread.chat, a.comments
	}
	c := p.composer
	d := c.draft(chat.ID)
	if d.editing != nil || d.sending || !c.permissions(chat.ID).Allows(model.SendInline|model.SendText) {
		a.toast.Show(a.catalog().T("inline.switch_cant"))
		return false
	}
	if a.selected != to.from.ID || a.thread != to.thread || !a.section.showsChats() {
		a.open(chatPick{ID: to.from.ID, Chat: &to.from, End: true})
		a.thread = to.thread
	}
	c.pickerOpen, c.attachOpen = false, false
	// An explicit invocation also reopens a dismissed query for the same bot.
	if c.inline.afterCancel {
		c.inline.reset()
	}
	d.text = "@" + name + " " + query
	d.entities, d.pending, d.err = nil, nil, nil
	d.editor.SetText(d.text)
	d.editor.SetCaret(d.editor.Len(), d.editor.Len())
	gtx.Execute(key.FocusCmd{Tag: &d.editor})
	gtx.Execute(op.InvalidateCmd{})
	return true
}

func (a *App) handleInlineApp(gtx layout.Context, r miniapps.InlineRequest) {
	if r.Context != nil && r.Context.Err() != nil {
		return
	}
	if a.inline.dialog != nil {
		if r.Result != nil {
			r.Result <- "USER_DECLINED"
		}
		return
	}
	if r.Result != nil {
		a.previewPrepared(gtx, r)
		return
	}
	if !r.Switch.SamePeer {
		a.pickInline(gtx, r.Launch.Bot, r.Switch)
		return
	}
	// The window may have changed chats while the Mini App was open.
	to := a.inlineOrigin()
	id := r.Launch.Chat
	if id == 0 {
		id = r.Launch.Bot
	}
	if to.thread == nil || to.thread.chat.ID != id {
		to.thread = nil
		if to.from.ID != id {
			to.from, _ = chatByID(a.store.Chats(), id)
		}
	}
	a.putInline(gtx, to, a.inlineName(r.Launch.Bot), r.Switch.Query)
}
