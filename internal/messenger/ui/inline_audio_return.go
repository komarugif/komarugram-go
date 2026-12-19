// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"

	"komarugram/internal/messenger/model"
)

// Keep the bot's answers, not the widgets or a live request. Rebuilding
// the panel assigns the same playback keys even to duplicate files.
type inlineResultPage struct {
	answer model.InlineAnswer
	base   model.MessageID
}

type inlineAudioSource struct {
	origin      chatReturn
	chat        int64
	name, query string
	bot         model.InlineBot
	pages       []inlineResultPage
}

type inlineAudioReturn struct {
	inlineAudioSource
	key model.MessageKey
}

func (v *audioPlayer) inlineReturn(k model.MessageKey) *inlineAudioReturn {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.key != k || v.pages == nil || v.pages.inline == nil || len(v.pages.inline.pages) == 0 {
		return nil
	}
	return &inlineAudioReturn{inlineAudioSource: *v.pages.inline, key: k}
}

func (p *chatPage) jumpToInlineAudio(gtx layout.Context, k model.MessageKey) {
	jump := p.audio.inlineReturn(k)
	if jump == nil {
		return
	}
	c := p.composer
	if p.openInlineAudio != nil {
		c = p.openInlineAudio(jump.origin)
	}
	if c != nil {
		// The destination composer takes its draft on the next frame.
		c.audioReturn = jump
		gtx.Execute(op.InvalidateCmd{})
	}
}

func (a *App) openInlineAudio(to chatReturn) *messageComposer {
	if to.from.ID == 0 || to.thread != nil && a.comments == nil {
		return nil
	}
	if a.info != nil && a.info.visible {
		a.info.Close()
	}
	if !a.section.showsChats() || a.selected != to.from.ID || a.thread != to.thread {
		a.openFromHere(chatPick{ID: to.from.ID, Chat: &to.from})
		a.thread = to.thread
	}
	if to.thread != nil {
		return a.comments.composer
	}
	return a.history.composer
}

func (c *messageComposer) showInlineAudio(gtx layout.Context, d *messageDraft, jump *inlineAudioReturn) {
	b := &c.inline
	c.pickerOpen, c.attachOpen, c.fieldMenu.open = false, false, false
	b.menu.open = false
	if len(b.pages) == 0 || b.pages[0].base != jump.pages[0].base {
		b.reset()
		b.chat, b.name, b.query, b.bot = jump.chat, jump.name, jump.query, jump.bot
		for _, page := range jump.pages {
			b.addPage(page)
		}
	}
	for i, row := range b.rows {
		if row.audio != nil && row.audio.message.Key == jump.key {
			b.selected, b.revealAudio = i, true
			break
		}
	}
	prefix := "@" + jump.name + " "
	text := prefix + jump.query
	if old := d.editor.Text(); old != text {
		if old != "" && old != prefix && d.inlineBefore == nil {
			d.inlineBefore = &draftBefore{text: old, entities: d.entities, reply: d.reply}
			d.reply = nil
		}
		d.text, d.entities, d.pending, d.err = text, nil, nil, nil
		d.editor.SetText(text)
		d.editor.SetCaret(d.editor.Len(), d.editor.Len())
	}
	gtx.Execute(key.FocusCmd{Tag: &d.editor})
}

// The player may have opened a query over a different, unsent draft.
func (d *messageDraft) restoreInlineDraft() {
	if before := d.inlineBefore; before != nil {
		d.inlineBefore = nil
		d.pending, d.err = nil, nil
		d.text, d.entities, d.reply = before.text, before.entities, before.reply
		d.editor.SetText(d.text)
		d.editor.SetCaret(d.editor.Len(), d.editor.Len())
	}
}
