// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"io"
	"slices"
	"sync"
	"time"

	"gio-mw/widget/button"

	"gioui.org/layout"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

// editsView is the history of a message's edits, open over the page of its
// chat as the comments to a post are over their channel, and as AyuGram's
// MessageHistory section is: each version of the message (model.Versions) is
// a message of a page of its own, drawn as the chat draws it, whatever it is
// made of, oldest first, the message as it is now last.
//
// The page is made when first opened, and kept: closed, it holds no message
// and no decoded media.
type editsView struct {
	overlayView
	// shown is the message the history is of, as the chat has it.
	shown  model.Message
	source *editsHistory
	// revision is the chat's history the message was last looked for in.
	revision uint64
}

// overlayView owns a page over a chat. Only the visible page
// holds decoded media and an active history.
type overlayView struct {
	page   *chatPage
	back   *button.Button
	active bool
	clear  func()
	// layingOut is set for the length of the page's layout: see
	// recoverEdits.
	layingOut bool
}

// open reports whether the view is over its chat's page.
func (v *overlayView) open() bool { return v.active }

func (v *overlayView) start(p *chatPage, h overlaySource, empty, failed string) {
	if v.page == nil {
		v.page = p.newEditsPage(overlaySourceOf(p.source, h))
		if sender, ok := h.(model.MessageSender); ok {
			v.page.composer.source = sender
		} else {
			v.page.composer = nil
		}
		v.page.overChat = p
		v.page.overlayEmpty, v.page.overlayFailed = empty, failed
		v.back = button.Text()
		v.clear = h.clear
	}
	v.active = true
}

// openEdits shows the history of the edits of m, a message of the page.
func (p *chatPage) openEdits(m model.Message) {
	keep, ok := p.source.(model.KeepStore)
	if !ok || p.newEditsPage == nil {
		return
	}
	p.journal.close()
	v := &p.edits
	if v.page == nil {
		v.source = &editsHistory{keep: keep, changed: p.invalidate}
	}
	v.start(p, v.source, "edits.none", "edits.failed")
	v.shown, v.revision = m, 0
	if !v.follow(p) {
		// Not among what is loaded, or as it was given.
		v.source.show(m, p.threadRoot)
	}
	p.invalidate()
}

// closeEdits goes back from the history of edits to the chat.
func (p *chatPage) closeEdits() {
	p.scheduled.close()
	p.welcome.close()
	p.journal.close()
	p.pinnedList.close()
	v := &p.edits
	if !v.open() {
		return
	}
	v.shown = model.Message{}
	v.close()
}

func (v *overlayView) close() {
	if !v.active {
		return
	}
	v.active = false
	v.clear()
	// Opened again, the page starts afresh, at the end of its versions.
	v.page.abandon()
	v.page.messages, v.page.rows, v.page.overlayTold = nil, nil, ""
	v.page.media.Release()
}

// recoverEdits closes the history of edits whose layout panicked, and tells
// whether it did.
func (p *chatPage) recoverEdits() bool {
	if v := &p.pinnedList; v.layingOut {
		v.layingOut = false
		if !v.page.recoverEdits() {
			v.close()
		}
		return true
	}
	if p.welcome.layingOut {
		p.welcome.layingOut = false
		p.welcome.close()
		return true
	}
	if p.scheduled.layingOut {
		p.scheduled.layingOut = false
		p.scheduled.close()
		return true
	}
	if p.journal.layingOut {
		p.journal.layingOut = false
		p.journal.close()
		return true
	}
	if !p.edits.layingOut {
		return false
	}
	p.edits.layingOut = false
	p.closeEdits()
	return true
}

// top is the page seen where p is: the history of edits open over it, or p.
func (p *chatPage) top() *chatPage {
	for p != nil {
		over := p.pageOver()
		if over == nil {
			break
		}
		p = over
	}
	return p
}

// pageOver is the page open right over p, which may have one over it in its
// turn, as the list of pinned messages has the edits of one; nil for none.
func (p *chatPage) pageOver() *chatPage {
	switch {
	case p.welcome.open():
		return p.welcome.page
	case p.scheduled.open():
		return p.scheduled.page
	case p.journal.open():
		return p.journal.page
	case p.pinnedList.open():
		return p.pinnedList.page
	case p.edits.open():
		return p.edits.page
	}
	return nil
}

// follow has the view show the message as the chat has it now, when it
// changed since: edited again, or deleted, while its history is open. It
// tells whether it did.
func (v *editsView) follow(p *chatPage) bool {
	var h model.History
	if source, ok := p.source.(musicHistorySource); ok {
		fresh := false
		if h, fresh = source.HistorySince(p.chat, v.revision); !fresh {
			return false
		}
		v.revision = h.Revision
	} else {
		h = p.source.History(p.chat)
	}
	i := slices.IndexFunc(h.Messages, func(m model.Message) bool { return m.Key == v.shown.Key })
	if i < 0 {
		return false
	}
	end := i + 1
	for group := h.Messages[i].GroupedID; group != 0 && end < len(h.Messages) && h.Messages[end].GroupedID == group; {
		end++
	}
	m := model.GroupAlbums(h.Messages[i:end])[0]
	if v.source.shows(m) {
		return false
	}
	v.shown = m
	v.source.show(m, p.threadRoot)
	return true
}

// layoutEdits draws the history of edits in place of the page of chat c, whose
// header is head, when it is open; false when it is not, or was just closed.
func (p *chatPage) layoutEdits(gtx layout.Context, c model.Chat, l localization.Catalog) bool {
	v := &p.edits
	if !v.open() {
		return false
	}
	if p.chat != c.ID || clickedAway(gtx, v.back) {
		p.closeEdits()
		return false
	}
	v.follow(p)
	head := chatHead{back: v.back, title: l.T("edits.title"), subtitle: l.T("forum.loading")}
	if n := v.source.count(); n > 0 {
		head.subtitle = l.Count("edits.count", n, nil)
	}
	v.layingOut = true
	layoutChatPageHead(gtx, c, l, nil, nil, &head, nil, func(gtx layout.Context) layout.Dimensions {
		return v.page.Layout(gtx, c, l, p.animated)
	}, v.page, nil)
	v.layingOut = false
	return true
}

// editsNotice is what the history of edits says under the message when it
// has no other version of it.
func (p *chatPage) editsNotice(h model.History, l localization.Catalog) string {
	if p.overChat == nil || p.overlayEmpty != "edits.none" || h.LoadingOlder || h.Err != nil || len(p.messages) != 1 {
		return ""
	}
	return l.T(p.overlayEmpty)
}

// editsHistory is the history the page of a message's edits shows: its
// versions, all at once, read from what the cache kept.
type editsHistory struct {
	keep    model.KeepStore
	changed func()

	overlayHistory
	msg model.Message
}

type overlayHistory struct {
	mu     sync.Mutex
	h      model.History
	asked  int
	cancel context.CancelFunc
}

// shows reports whether the history is, or will be, of m as it is.
func (e *editsHistory) shows(m model.Message) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.msg.Key == m.Key && e.msg.ContentRevision == m.ContentRevision
}

// show makes the history that of m, in the thread of root. The versions shown
// stay until those of m come, when it is the same message.
func (e *editsHistory) show(m model.Message, root model.MessageID) {
	e.mu.Lock()
	if e.msg.Key != m.Key {
		e.h.Messages = nil
	}
	e.msg, e.h.ThreadRoot = m, root
	e.mu.Unlock()
	e.load()
}

// load reads the versions in the background.
func (e *editsHistory) load() {
	e.mu.Lock()
	if e.cancel != nil {
		e.cancel()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	e.asked++
	// Read again, the versions shown are replaced once the new ones come.
	e.cancel, e.h.Err, e.h.LoadingOlder = cancel, nil, len(e.h.Messages) == 0
	e.h.Revision++
	m, asked := e.msg, e.asked
	e.mu.Unlock()
	done := func(kept []model.Message, err error) {
		e.mu.Lock()
		if e.asked == asked {
			e.h.LoadingOlder, e.h.Err = false, err
			if err == nil {
				e.h.Messages = model.Versions(m, kept)
			}
			e.h.Revision++
		}
		e.mu.Unlock()
		e.changed()
	}
	go func() {
		defer cancel()
		defer crash.Recover("message edits", func(p *crash.Panic) { done(nil, p) })
		done(e.keep.MessageEdits(ctx, m))
	}()
}

func (e *editsHistory) clear() {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.cancel != nil {
		e.cancel()
	}
	e.asked++
	e.msg, e.cancel = model.Message{}, nil
	e.h = model.History{Revision: e.h.Revision + 1}
}

// count is how many versions the history has, 0 until they are read.
func (e *editsHistory) count() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return model.VersionCount(e.h.Messages)
}

func (e *overlayHistory) History(int64) model.History {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.h
}

func (e *overlayHistory) HistorySince(_ int64, revision uint64) (model.History, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.h, e.h.Revision != revision
}

// LoadOlder is asked by the button that tries again.
func (e *editsHistory) LoadOlder(int64) { e.load() }

func (e *overlayHistory) OpenChat(int64)                                               {}
func (e *overlayHistory) LoadNewer(int64)                                              {}
func (e *overlayHistory) Viewport(int64) (model.Viewport, bool)                        { return model.Viewport{}, false }
func (e *overlayHistory) SaveView(model.Viewport, []model.MessageLayout)               {}
func (e *overlayHistory) Layouts(int64, model.RenderEnvironment) []model.MessageLayout { return nil }

// The page of edits asks its store for what a message is drawn with and
// what its links open, and for nothing that changes the message or tells
// of it on Telegram: what the page may not ask is not among these, and the
// page does without, as it does over a store that lacks it.
type (
	editsMedia interface {
		Media(context.Context, model.Message) ([]byte, error)
	}
	editsParts interface {
		editsMedia
		customEmojiSource
		model.MessageLookup
		model.PeerColorSource
		model.StickerSetStore
		model.InstantViewStore
		model.PhoneResolver
		model.BankCardSource
		model.Downloader
		model.ContactSource
		model.SavedGIFStore
		MediaStream(context.Context, model.Message) (io.ReaderAt, int64, func(), error)
	}
	// editsOnline is what only the store of an account has, not the demo's.
	editsOnline interface {
		editsParts
		model.MediaActivitySource
		model.AutoRevision
		model.TelegramLinkSource
		model.StickerSetAuthorSource
		model.StickerSetCache
		model.Translator
		MediaProgress(context.Context, model.Message, func(int64, int64)) ([]byte, error)
	}
)

type overlaySource interface {
	musicHistorySource
	History(int64) model.History
	LoadOlder(int64)
	clear()
	OpenChat(int64)
	LoadNewer(int64)
	Viewport(int64) (model.Viewport, bool)
	SaveView(model.Viewport, []model.MessageLayout)
	Layouts(int64, model.RenderEnvironment) []model.MessageLayout
}

// overlaySourceOf is source with h for its history.
func overlaySourceOf(source model.ConversationStore, h overlaySource) model.ConversationStore {
	switch s := source.(type) {
	case editsOnline:
		return struct {
			overlaySource
			editsOnline
		}{h, s}
	case editsParts:
		return struct {
			overlaySource
			editsParts
		}{h, s}
	}
	return struct {
		overlaySource
		editsMedia
	}{h, source}
}

// orderedHistory is a complete list over a chat, with its own negative
// display IDs and deletion effects for rows removed between snapshots.
type orderedHistory struct {
	overlayHistory
	// New messages go after the last assigned row, even if its bubble is
	// still fading out after a deletion.
	last model.MessageID
	// gone are the rows erased since the messages before.
	gone map[model.MessageID]bool
}

// MessageErased implements model.ErasedMessages, for the page's own IDs.
func (h *orderedHistory) MessageErased(key model.MessageKey) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.gone[key.MessageID]
}

func (h *orderedHistory) LoadOlder(int64) {}
func (h *orderedHistory) clear() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.h = model.History{Revision: h.h.Revision + 1}
	h.gone, h.last = nil, 0
}

// Display IDs start from overlayRowBase, overlayRowStep apart, for what
// comes between two messages to find room. They are above those of the
// photos of profiles and of versions, which the viewer goes by.
const (
	overlayRowBase = -1 << 28
	overlayRowStep = 1 << 16
)

// rowIDs assigns display IDs to the items. Each keeps its own while the
// others come and go around it. Out of order, as after a message was given
// another date, or out of room, all get new ones, and kept is false.
func (h *orderedHistory) rowIDs(n int, previous func(int) model.MessageID) (ids []model.MessageID, kept bool) {
	ids = make([]model.MessageID, n)
	before, from := model.MessageID(overlayRowBase), 0
	fits := func(to int, step model.MessageID) bool {
		for i := from; i < to; i++ {
			before += step
			ids[i] = before
		}
		return step > 0 && before < 0
	}
	kept = true
	for i := range n {
		id := previous(i)
		if id == 0 {
			continue
		}
		if id <= before || !fits(i, (id-before)/model.MessageID(i-from+1)) {
			kept = false
			break
		}
		ids[i], before, from = id, id, i+1
	}
	if h.last < 0 {
		before = max(before, h.last)
	}
	if kept && fits(len(ids), overlayRowStep) {
		h.last = before
		return ids, true
	}
	before, from = overlayRowBase, 0
	fits(len(ids), overlayRowStep)
	h.last = before
	return ids, false
}
