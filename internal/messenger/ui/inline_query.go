// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"errors"
	"image"
	"strings"
	"time"

	"gio-mw/widget/scroll"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/model"
)

// Only a plain ASCII username at the very start is a query. Like Telegram
// Desktop, resolve a name ending in "bot" even before the first space.
func parseInline(text string, entities []model.Entity) (name, query string) {
	if !strings.HasPrefix(text, "@") {
		return "", ""
	}
	name, query, space := strings.Cut(text[1:], " ")
	if len(name) < 3 || len(name) > 32 || !space && !strings.HasSuffix(strings.ToLower(name), "bot") {
		return "", ""
	}
	for i, r := range name {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || i > 0 && (r >= '0' && r <= '9' || r == '_') {
			continue
		}
		return "", ""
	}
	for _, e := range entities {
		if e.Offset <= len(name) && e.Length > 0 {
			return "", ""
		}
	}
	return name, query
}

const inlineDelay = 400 * time.Millisecond

type inlinePanel struct {
	chat        int64
	name, query string
	// implicit is the query the user never typed: the field holds a track
	// link alone, and the panel asks musicLinkBot for it as if the link
	// were typed after its name. The field stays the user's message to be.
	implicit      bool
	bot           model.InlineBot
	restricted    bool
	afterCancel   bool
	due           time.Time
	cancel        context.CancelFunc
	pending       <-chan inlineReply
	err           error
	next          string
	seen          map[string]bool
	rows          []*inlineRow
	pages         []inlineResultPage
	revealAudio   bool
	voices        []model.Message
	songs         []model.Message
	audioPrefetch model.MessageKey
	list          scroll.List
	height        heightTransition
	loader        loadingIndicator
	switchTo      *model.InlineSwitch
	switchButton  surface
	gallery       bool
	grid          inlineGrid
	hover         hoverPlay
	menu          inlineMenu
	selected      int
	// entered is set while an Enter in the field chooses a result.
	entered bool
	tips    tooltips
	// area is where the results are in the window, of areaSize.
	area     viewerSource
	areaSize image.Point
}

type inlineReply struct {
	bot  model.InlineBot
	page model.InlineAnswer
	err  error
}

type inlineRow struct {
	result  model.InlineResult
	queryID int64
	button  surface
	preview *surface // separate thumbnail target on link rows
	audio   *inlineAudioRow
	line    int
	box     image.Rectangle // relative to the start of its line
	// source is where the viewer opens the picture from: shown is the one
	// drawn, shownSize large.
	source    viewerSource
	shown     image.Image
	shownSize image.Point
}

// Each request owns its reply channel. Dropping it also discards a late
// reply, even if the user has since typed the same query again.
func (b *inlinePanel) request(c *messageComposer, source model.InlineBotSource, q model.InlineQuery) {
	ctx, cancel := context.WithCancel(c.ctx)
	ch := make(chan inlineReply, 1)
	b.cancel, b.pending = cancel, ch
	name := b.name
	go func() {
		var reply inlineReply
		defer func() {
			ch <- reply
			c.invalidate()
		}()
		defer crash.Recover("inline bot", func(e *crash.Panic) { reply.err = e })
		if q.Bot == 0 {
			reply.bot, reply.err = source.InlineBot(ctx, q.Chat, name)
		} else {
			reply.page, reply.err = source.InlineResults(ctx, q)
		}
	}()
}

func (b *inlinePanel) reset() {
	if b.cancel != nil {
		b.cancel()
	}
	*b = inlinePanel{selected: -1, list: scroll.List{List: layout.List{Axis: layout.Vertical}}}
}

func (b *inlinePanel) active() bool {
	return b.name != "" && (b.bot.ID != 0 || b.pending != nil || errors.Is(b.err, model.ErrNotConnected))
}

func (c *messageComposer) updateInline(gtx layout.Context, d *messageDraft, allowed bool) {
	b := &c.inline
	source, ok := c.source.(model.InlineBotSource)
	var name, query string
	implicit := false
	if ok && allowed && d.editing == nil {
		name, query = parseInline(d.editor.Text(), d.entities)
		if name == "" {
			// A track link alone in the field is a query of the save bot
			// the user never named. A dismissed one stays closed until
			// the field changes (cancelInline).
			if link := parseMusicLink(d.editor.Text()); link != "" && link != c.inlineDismissed {
				name, query, implicit = musicLinkBot, link, true
			}
		}
	}
	if name == "" {
		if b.name != "" {
			b.reset()
		}
		return
	}
	restricted := !c.permissions(c.chat).Allows(model.SendInline)
	if b.chat != c.chat || b.name != name {
		// Resolve only once per name, including a negative answer.
		b.reset()
		b.chat, b.name, b.query, b.restricted, b.implicit = c.chat, name, query, restricted, implicit
		b.request(c, source, model.InlineQuery{Chat: c.chat})
		b.due = gtx.Now.Add(inlineDelay)
	}
	if b.bot.ID == 0 && errors.Is(b.err, model.ErrNotInlineBot) {
		return
	}
	if b.query != query || b.restricted != restricted || b.implicit != implicit {
		// Keep a lookup of the same username while the query changes.
		if b.bot.ID != 0 || b.pending == nil {
			bot, height := b.bot, b.height
			b.reset()
			b.height = height
			b.chat, b.name, b.bot = c.chat, name, bot
			if bot.ID == 0 {
				b.request(c, source, model.InlineQuery{Chat: c.chat})
			}
		}
		b.query, b.restricted, b.afterCancel, b.implicit = query, restricted, false, implicit
		b.due = gtx.Now.Add(inlineDelay)
	}
	select {
	case r := <-b.pending:
		b.cancel()
		b.pending, b.cancel = nil, nil
		if r.err != nil {
			b.err = r.err
			b.next = ""
			return
		}
		if b.bot.ID == 0 {
			b.bot = r.bot
		} else {
			b.appendPage(r.page)
		}
	default:
	}
	if b.bot.ID == 0 || restricted || b.pending != nil || b.err != nil || b.due.IsZero() {
		return
	}
	q := model.InlineQuery{Chat: c.chat, Bot: b.bot.ID, Query: query}
	if cache, ok := source.(interface {
		CachedInlineResults(model.InlineQuery) (model.InlineAnswer, bool)
	}); ok {
		if a, hit := cache.CachedInlineResults(q); hit {
			b.appendPage(a)
			return
		}
	}
	if gtx.Now.Before(b.due) {
		gtx.Execute(op.InvalidateCmd{At: b.due})
		return
	}
	b.due = time.Time{}
	b.request(c, source, q)
}

func (b *inlinePanel) appendPage(a model.InlineAnswer) {
	n := int64(len(a.Results))
	b.addPage(inlineResultPage{answer: a, base: model.MessageID(inlineAudioID.Add(n) - n)})
}

func (b *inlinePanel) addPage(page inlineResultPage) {
	b.pages = append(b.pages, page)
	a := page.answer
	b.due = time.Time{}
	if b.seen == nil {
		b.seen = make(map[string]bool)
		b.gallery = a.Gallery
		b.switchTo = a.Switch
	}
	b.seen[b.next] = true
	b.next = ""
	if len(a.Results) > 0 && !b.seen[a.Next] {
		b.next = a.Next
	}
	for i, r := range a.Results {
		row := &inlineRow{result: r, queryID: a.QueryID}
		b.addAudio(row, page.base+model.MessageID(i+1))
		if row.audio == nil && !b.gallery && row.link() && !row.disabled() && (r.Thumb != nil || r.Kind == model.InlinePhoto && r.Content != nil) {
			row.preview = new(surface)
		}
		b.rows = append(b.rows, row)
	}
}

func (c *messageComposer) nextInlinePage() {
	b := &c.inline
	if b.next != "" && b.pending == nil {
		b.request(c, c.source.(model.InlineBotSource), model.InlineQuery{Chat: b.chat, Bot: b.bot.ID, Query: b.query, Offset: b.next})
	}
}

func (c *messageComposer) inlineAvailable() bool {
	return c.inline.active() && !c.pickerOpen && !c.attachOpen && c.form == 0 && !c.fieldMenu.open
}

func (c *messageComposer) inlineVisible() bool {
	b := &c.inline
	// Clearing a query asks for defaults quietly. A switch button on its
	// own is still useful, even if the bot returned no rows.
	return c.inlineAvailable() && (!b.afterCancel || len(b.rows) > 0 || b.switchTo != nil)
}

func (c *messageComposer) cancelInline(gtx layout.Context, d *messageDraft) {
	b := &c.inline
	if d.inlineBefore != nil {
		b.reset()
		d.restoreInlineDraft()
		gtx.Execute(key.FocusCmd{Tag: &d.editor})
		gtx.Execute(op.InvalidateCmd{})
		return
	}
	if b.implicit {
		// The link stays as the user pasted it, and the same text does
		// not reopen the panel until the field changes.
		c.inlineDismissed = d.editor.Text()
		b.reset()
		gtx.Execute(key.FocusCmd{Tag: &d.editor})
		gtx.Execute(op.InvalidateCmd{})
		return
	}
	text := ""
	if b.query != "" {
		text = "@" + b.name + " "
	}
	d.editor.SetText(text)
	d.editor.SetCaret(len(text), len(text))
	d.entities = nil
	c.textChanged(d)
	c.updateInline(gtx, d, true)
	b.afterCancel = text != ""
	gtx.Execute(key.FocusCmd{Tag: &d.editor})
	gtx.Execute(op.InvalidateCmd{})
}

func (c *messageComposer) inlineKeys(gtx layout.Context, d *messageDraft) {
	if !c.inlineAvailable() || !gtx.Focused(&d.editor) {
		return
	}
	b := &c.inline
	for {
		filters := []event.Filter{key.Filter{Focus: &d.editor, Name: key.NameEscape}}
		if c.inlineVisible() {
			filters = append(filters,
				key.Filter{Focus: &d.editor, Name: key.NameUpArrow},
				key.Filter{Focus: &d.editor, Name: key.NameDownArrow})
		}
		// Down and Right may arrive in the same frame. Until a tile is
		// selected, horizontal arrows still move the editor's caret.
		if b.gallery && b.selected >= 0 {
			filters = append(filters,
				key.Filter{Focus: &d.editor, Name: key.NameLeftArrow},
				key.Filter{Focus: &d.editor, Name: key.NameRightArrow})
		}
		ev, ok := gtx.Event(filters...)
		if !ok {
			return
		}
		e, ok := ev.(key.Event)
		if !ok || e.State != key.Press {
			continue
		}
		if b.menu.open {
			b.menu.open = false
			if e.Name == key.NameEscape {
				gtx.Execute(op.InvalidateCmd{})
				return
			}
		}
		if e.Name == key.NameEscape {
			c.cancelInline(gtx, d)
			return
		}
		b.move(e.Name)
		gtx.Execute(op.InvalidateCmd{})
	}
}

func (r *inlineRow) link() bool {
	// @vid supplies a text/html page and leaves the optional URL field
	// empty. The store keeps the poster but no playable document.
	return r.result.URL != "" || r.result.Kind == model.InlineVideo && r.result.Content == nil
}

func (r *inlineRow) mediaResult() bool {
	switch r.result.Kind {
	case model.InlinePhoto, model.InlineGIF, model.InlineVideo:
		return r.result.Content != nil || r.result.Thumb != nil
	}
	return false
}

func (r *inlineRow) disabled() bool {
	switch r.result.Kind {
	case model.InlineGame, model.InlineWidget:
		return true
	case model.InlineVideo:
		if r.result.Content == nil && r.result.Thumb == nil && r.result.URL == "" {
			return true
		}
	}
	return r.result.Invoice
}

func (c *messageComposer) chooseInline(p *chatPage, i int) {
	b := &c.inline
	if i < 0 || i >= len(b.rows) {
		return
	}
	row := b.rows[i]
	if row.audio != nil {
		if c.chat == b.chat && !c.draft(c.chat).sending {
			row.audio.toggle(p)
		}
		return
	}
	c.actInline(p, i, row.mediaResult() && (b.gallery || !row.link()))
}

func (c *messageComposer) actInline(p *chatPage, i int, preview bool) {
	if !preview {
		c.sendInline(i)
		return
	}
	b := &c.inline
	if i < 0 || i >= len(b.rows) || p.previewInline == nil || c.draft(c.chat).sending {
		return
	}
	if m, ok := b.previewMessage(i); ok {
		p.previewInline(&inlinePreview{composer: c, first: b.rows[0], opened: m, entered: b.entered})
	}
}

func (c *messageComposer) inlineChoice(i int) *model.InlineChoice {
	b := &c.inline
	if c.chat != b.chat || i < 0 || i >= len(b.rows) || b.rows[i].disabled() || c.draft(c.chat).sending {
		return nil
	}
	row := b.rows[i]
	return (model.InlineAnswer{Bot: b.bot.ID, QueryID: row.queryID}).Choose(row.result, b.bot.Username)
}

func (c *messageComposer) sendInline(i int) {
	if choice := c.inlineChoice(i); choice != nil {
		c.submit(c.chat, model.OutgoingMessage{Inline: choice})
	}
}
