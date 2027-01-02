// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"image"
	"io"
	"regexp"
	"slices"
	"strings"
	"time"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/preferences"

	"gio-mw/token"
	"gio-mw/wdk"
	"gio-mw/widget/scroll"

	"gioui.org/f32"
	"gioui.org/io/clipboard"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
)

// menuAction is an item of a message's context menu.
type menuAction int

// The actions, in the order Telegram Desktop's menu has them
// (history/view/history_view_context_menu.cpp, FillContextMenuItems).
const (
	actionReply menuAction = iota
	actionEdit
	actionPin
	actionUnpin
	actionPinSelected
	actionUnpinSelected
	actionCopySelected
	actionCopyText
	actionCopyLink
	actionRetractVote
	actionStopPoll
	actionForward
	actionForwardSelected
	actionDelete
	actionDeleteSelected
	actionSelect
	actionClearSelection
	actionEmojiPacks
	actionReacted
	actionRead
	actionEdits
	actionStatistics
	actionJournalShow
	actionFilter
	actionTranslate
	actionRepeat
	actionSaveHTML
	actionSave
	actionSaveGIF
	actionSaveMusic
	actionRetryOutgoing
	actionCancelOutgoing
	actionSendNow
	actionReschedule
	actionAttachFile
	actionReplaceFile
	actionAddFiles
	actionDetachFile
	actionEphemeralAbout
	actionEphemeralReport
	actionRevert
	menuActions
)

// messageMenu is the context menu a right click opens on a message.
type messageMenu struct {
	menu contextMenu
	list scroll.List
	open bool
	// id is the message the menu is about, the first of an album; at is
	// where the menu opened, and top where the history starts, in the
	// chat page.
	id model.MessageID
	at image.Point
	// pressed is when the press that opened the menu came, and part the
	// part of an album pressed last, with when; the menu is of that part
	// when the two are of one press.
	pressed time.Duration
	part    albumPart
	top     int
	corner  menuCorner
	rect    image.Rectangle
	shown   []menuAction
	// cancels are the files on their way that saving would save, as the
	// open menu was drawn last: its item cancels them instead.
	cancels []model.MessageKey
	items   [menuActions]surface
	packs   emojiPackLookup
	kept    keptLookup
	// reactions is the strip at the top, when the chat allows reactions;
	// reactedOf, the reactions of the message, which its item counts.
	reactions reactionStrip
	reactedOf []model.Reaction
	// target takes right clicks and held fingers on the history; dismiss,
	// the clicks around the open menu; panel, those on it. Their sizes keep
	// their addresses, which tag input, apart.
	target, dismiss, panel byte
	hold                   menuPress
}

// Sizes of the menu, near Telegram Desktop's.
const (
	menuWidth      = 260
	menuItemHeight = 40
	menuPackHeight = 56
	menuPadding    = 6
)

// menuArea takes right clicks, and fingers held, on the history's messages. It is laid out
// over them, in the history's coordinates, and passes every input on.
func (p *chatPage) menuArea(gtx layout.Context, top int) {
	m := &p.messageMenu
	for {
		e, ok := m.hold.Update(gtx, &m.target)
		if !ok {
			break
		}
		p.openMenu(gtx, e.Position, e.Time, top)
	}
	pass := pointer.PassOp{}.Push(gtx.Ops)
	area := clip.Rect{Max: gtx.Constraints.Max}.Push(gtx.Ops)
	event.Op(gtx.Ops, &m.target)
	area.Pop()
	pass.Pop()
}

// setTouch has the page share what tells of fingers with the window.
func (p *chatPage) setTouch(t *touchInput) {
	p.messageMenu.hold.input = t
	if p.composer != nil {
		p.composer.setTouch(t)
	}
}

// openMenu opens the menu of the message at pos in the history, which
// starts at top in the chat page, pressed at time pressed.
func (p *chatPage) openMenu(gtx layout.Context, pos f32.Point, pressed time.Duration, top int) {
	m := &p.messageMenu
	m.open = false
	i := p.rowAt(pos.Y)
	if i < 0 || i >= len(p.messages) {
		return
	}
	msg := p.messages[i]
	if msg.Kind == model.MessageService || msg.Local() && p.secret == nil && msg.SendError == "" && !msg.LocalPremium && msg.VersionOf == 0 && msg.MigratedID == 0 && msg.Ephemeral == nil {
		return
	}
	m.open, m.id, m.top, m.pressed = true, msg.Key.MessageID, top, pressed
	m.menu = contextMenu{}
	m.list.Position = layout.Position{}
	m.reactions.expanded = false
	m.at = image.Pt(int(pos.X), int(pos.Y)+top)
	m.packs.start(p, msg)
	m.kept.start(p, msg)
	gtx.Execute(op.InvalidateCmd{})
}

func (p *chatPage) closeMenu() {
	p.messageMenu.open = false
	p.messageMenu.packs.stop()
	p.messageMenu.kept.stop()
	p.entityMenu.close()
}

// menuMessage is the message whose menu is open.
func (p *chatPage) menuMessage() (model.Message, bool) {
	for _, m := range p.messages {
		if m.Key.MessageID == p.messageMenu.id {
			return m, true
		}
	}
	return model.Message{}, false
}

// menuText is the text Copy Text copies: the message's, or an album's
// caption.
func menuText(m model.Message) string { return menuRich(m).Text }

// menuRich is menuText with the formatting a field keeps.
func menuRich(m model.Message) model.RichText {
	var out model.RichText
	for _, part := range messageParts(m) {
		if part.Text == "" {
			continue
		}
		if out.Text != "" {
			out.Text += "\n"
		}
		at := u16Len(out.Text)
		for _, e := range model.EditableEntities(part) {
			e.Offset += at
			out.Entities = append(out.Entities, e)
		}
		out.Text += part.Text
	}
	return out
}

// menuSelectedText is the text selected in m, when some is.
func (p *chatPage) menuSelectedText(m model.Message) string {
	if r := p.menuSelectedRow(m); r != nil {
		return r.selectedText()
	}
	return ""
}

// menuSelectedRow is the row of m, or of a part of it, text is selected
// in, nil for none.
func (p *chatPage) menuSelectedRow(m model.Message) *messageRow {
	r := p.rows[m.Key.MessageID]
	if r == nil || p.activeText == nil {
		return nil
	}
	if p.activeText == r {
		return r
	}
	for _, child := range r.album {
		if p.activeText == child {
			return child
		}
	}
	return nil
}

// canReply reports whether what is sent to the open chat may reply to m.
func (p *chatPage) canReply(m model.Message) bool {
	if p.secret != nil {
		return p.composer != nil && !p.frozen.Frozen() && m.Key.ChatID == p.chat && m.Key.MessageID != 0 && !m.Sending && !m.Deleted && m.Kind != model.MessageService
	}
	if p.composer == nil || p.composer.source == nil || p.frozen.Frozen() || (m.Key.MessageID <= 0 && (m.Ephemeral == nil || !m.Ephemeral.CanReply || m.Ephemeral.Anchored)) || m.Deleted {
		return false
	}
	rights, ok := p.source.(model.RightsSource)
	return !ok || rights.CanSend(p.chat)
}

// menuLink is the link of m, when its chat has links.
func (p *chatPage) menuLink(m model.Message) (link string, public, ok bool) {
	if linker, is := p.source.(model.MessageLinker); is {
		return linker.MessageLink(p.chat, m.Key.MessageID)
	}
	return "", false, false
}

// secretMenuActions are those of a message of a secret chat: as in Telegram
// for Android, it can be copied and saved, unless a timer covers it, and not
// forwarded.
func (p *chatPage) secretMenuActions(m model.Message) []menuAction {
	var out []menuAction
	if p.canReply(m) && p.secret.state.Ready {
		out = append(out, actionReply)
	}
	if m.Sending && p.secret.state.Ready {
		out = append(out, actionRetryOutgoing)
	}
	if p.menuSelectedText(m) != "" {
		out = append(out, actionCopySelected)
	} else if m.Kind != model.MessageService && mayKeep(m) && menuText(m) != "" {
		out = append(out, actionCopyText)
	}
	if p.translate.device() && m.Kind != model.MessageService && mayKeep(m) && menuText(m) != "" {
		// Telegram is never given a text of a secret chat.
		out = append(out, actionTranslate)
	}
	if !m.Sending && p.canSave(m) {
		out = append(out, actionSave)
	}
	out = append(out, actionDelete)
	if p.canReply(m) {
		out = append(out, actionSelect)
	}
	if p.messageMenu.packs.id == m.Key.MessageID && len(p.messageMenu.packs.found.refs) > 0 {
		out = append(out, actionEmojiPacks)
	}
	return out
}

// menuActions are the actions the menu of m shows, as Telegram Desktop's
// shows them: those for the selection when m is selected.
func (p *chatPage) menuActions(m model.Message) []menuAction {
	if p.secret != nil {
		if p.selection.selected[m.Key.MessageID] {
			if p.selectionRights().Delete {
				return []menuAction{actionDeleteSelected, actionClearSelection}
			}
			return []menuAction{actionClearSelection}
		}
		return p.secretMenuActions(m)
	}
	if p.queue != nil {
		return p.queue.actions(m)
	}
	if p.templates != nil {
		return p.templates.actions(m)
	}
	if e := m.Ephemeral; e != nil {
		var out []menuAction
		rights := p.rightsFor([]model.Message{m})
		if p.canReply(m) {
			out = append(out, actionReply)
		}
		if rights.Save && menuText(m) != "" {
			out = append(out, actionCopyText)
		}
		if rights.Save && p.canSave(m) {
			out = append(out, actionSave)
		}
		if rights.Forward && !e.Anchored {
			out = append(out, actionForward)
		}
		if _, ok := p.source.(model.EphemeralReporter); ok && !m.Outgoing && !p.frozen.Frozen() {
			out = append(out, actionEphemeralReport)
		}
		if rights.Delete {
			if e.Anchored {
				out = append(out, actionRevert)
			} else {
				out = append(out, actionDelete)
			}
		}
		return append(out, actionEphemeralAbout)
	}
	if m.LocalPremium && m.Key.MessageID < 0 && !m.Sending {
		return []menuAction{actionCancelOutgoing}
	}
	if m.Sending {
		if _, ok := p.source.(model.OutboxStore); ok && m.SendError != "" {
			return []menuAction{actionRetryOutgoing, actionCancelOutgoing}
		}
		return nil
	}
	if m.MigratedID != 0 {
		if p.menuSelectedText(m) != "" {
			return []menuAction{actionCopySelected}
		}
		if !slices.ContainsFunc(messageParts(m), func(part model.Message) bool { return part.NoForwards }) && menuText(m) != "" {
			return []menuAction{actionCopyText}
		}
		return nil
	}
	if m.VersionOf != 0 {
		return p.versionActions(m)
	}
	var out []menuAction
	parts := messageParts(m)
	if p.canReply(m) {
		out = append(out, actionReply)
	}
	selected := p.selection.selected[m.Key.MessageID]
	if _, ok := p.editablePart(m); ok && !selected {
		out = append(out, actionEdit)
	}
	if p.pins != nil && !selected {
		out = append(out, actionJournalShow)
	}
	if !selected || len(p.selection.selected) == 1 {
		if len(p.pinnedParts(parts)) > 0 {
			out = append(out, actionUnpin)
		} else if p.pinnable(parts) != 0 {
			out = append(out, actionPin)
		}
	} else {
		pin, unpin := p.pinSelection()
		if len(pin) > 0 {
			out = append(out, actionPinSelected)
		}
		if len(unpin) > 0 {
			out = append(out, actionUnpinSelected)
		}
	}
	if !selected {
		out = append(out, p.attachActions(m)...)
	}
	protected := false
	for _, part := range parts {
		protected = protected || part.NoForwards
	}
	if p.menuSelectedText(m) != "" {
		out = append(out, actionCopySelected)
	} else if !protected && !selected && menuText(m) != "" {
		out = append(out, actionCopyText)
	}
	if _, _, ok := p.menuLink(m); ok {
		out = append(out, actionCopyLink)
	}
	if _, ok := p.source.(model.PollStore); ok && m.Poll != nil && m.Key.MessageID > 0 && !m.Local() {
		if m.Poll.CanRetract() {
			out = append(out, actionRetractVote)
		}
		if model.CanClosePoll(m, p.kind) {
			out = append(out, actionStopPoll)
		}
	}
	if selected {
		rights := p.selectionRights()
		if rights.Forward {
			out = append(out, actionForwardSelected)
		}
		if rights.Delete {
			out = append(out, actionDeleteSelected)
		}
		out = append(out, actionClearSelection)
	} else {
		rights := p.rightsFor(parts)
		if rights.Forward {
			out = append(out, actionForward)
		}
		if rights.Delete {
			out = append(out, actionDelete)
		}
		out = append(out, actionSelect)
	}
	if !selected && p.canRepeat(m) {
		out = append(out, actionRepeat)
	}
	// Telegram Desktop offers it for the only message selected; it is
	// offered for a message alone too.
	if canSaveHTML(m) && (!selected || len(p.selection.selected) == 1) {
		out = append(out, actionSaveHTML)
	}
	if !selected && p.canSave(m) {
		out = append(out, actionSave)
	}
	// As Telegram Desktop's document actions add it, after Save As, unless
	// the chat keeps its media from being copied.
	if _, ok := p.source.(model.SavedGIFStore); ok && !selected && !protected && m.Kind == model.MessageGIF && m.Media != nil && len(m.Attachments) < 2 {
		out = append(out, actionSaveGIF)
	}
	if _, ok := p.menuSong(m); ok && !selected && !protected {
		out = append(out, actionSaveMusic)
	}
	if p.messageMenu.packs.id == m.Key.MessageID && len(p.messageMenu.packs.found.refs) > 0 {
		out = append(out, actionEmojiPacks)
	}
	if _, ok := p.source.(model.ReactionLister); ok && m.ReactionsListed {
		out = append(out, actionReacted)
	}
	if p.translates() && !m.Deleted && (menuText(m) != "" || p.menuSelectedText(m) != "") {
		out = append(out, actionTranslate)
	}
	if p.addFilter != nil && p.menuSelectedText(m) != "" {
		out = append(out, actionFilter)
	}
	if _, ok := p.source.(model.KeepStore); ok && p.newEditsPage != nil && !m.Outgoing && (edited(parts) || p.messageMenu.kept.has(m)) {
		out = append(out, actionEdits)
	}
	if p.stats != nil && p.kind == model.KindChannel && p.overChat == nil && !p.thread && p.threadRoot == 0 && len(p.selection.selected) == 0 && !m.Local() && p.stats.store.PostStatsAvailable(p.chat, m) {
		out = append(out, actionStatistics)
	}
	// Without read receipts, a message is read when asked, as AyuGram's
	// Read Message does.
	if g, ok := p.source.(model.GhostStore); ok && !g.Ghost().SendRead && !m.Outgoing && p.kind != model.KindSaved && p.threadRoot == 0 && m.Key.MessageID > 0 && p.pins == nil {
		out = append(out, actionRead)
	}
	return arrangeMenu(p.menus, menuMessage, out, p.messageActionID)
}

// versionActions are the actions of m, a version of an edited message in the
// history of its edits: what can be done with what it shows, and nothing that
// is done to the message on Telegram.
func (p *chatPage) versionActions(m model.Message) []menuAction {
	var out []menuAction
	if journalTarget(m) != 0 {
		out = append(out, actionJournalShow)
	}
	protected := false
	for _, part := range messageParts(m) {
		protected = protected || part.NoForwards
	}
	if p.menuSelectedText(m) != "" {
		out = append(out, actionCopySelected)
	} else if !protected && menuText(m) != "" {
		out = append(out, actionCopyText)
	}
	if canSaveHTML(m) {
		out = append(out, actionSaveHTML)
	}
	if p.canSave(m) {
		out = append(out, actionSave)
	}
	if p.messageMenu.packs.id == m.Key.MessageID && len(p.messageMenu.packs.found.refs) > 0 {
		out = append(out, actionEmojiPacks)
	}
	if p.translates() && (menuText(m) != "" || p.menuSelectedText(m) != "") {
		out = append(out, actionTranslate)
	}
	return arrangeMenu(p.menus, menuMessage, out, p.messageActionID)
}

// edited reports whether a message, or a part of an album, shows that it was
// edited.
func edited(parts []model.Message) bool {
	return slices.ContainsFunc(parts, func(m model.Message) bool { return !m.EditedAt.IsZero() })
}

// keptLookup finds, while the menu of a message is open, whether the cache
// kept versions of one that does not show it was edited: Telegram hides some
// edits, and an edit seen before under a reaction that came after it.
type keptLookup struct {
	id      model.MessageID
	kept    bool
	results chan bool
	cancel  context.CancelFunc
}

func (k *keptLookup) has(m model.Message) bool { return k.kept && k.id == m.Key.MessageID }

func (k *keptLookup) stop() {
	if k.cancel != nil {
		k.cancel()
	}
	*k = keptLookup{}
}

// start looks for the versions of m, if it was changed at all.
func (k *keptLookup) start(p *chatPage, m model.Message) {
	k.stop()
	store, ok := p.source.(model.KeepStore)
	parts := messageParts(m)
	if !ok || m.MigratedID != 0 || p.newEditsPage == nil || m.Outgoing || edited(parts) ||
		!slices.ContainsFunc(parts, func(m model.Message) bool { return !m.HiddenEditAt.IsZero() }) {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	results := make(chan bool, 1)
	k.id, k.results, k.cancel = m.Key.MessageID, results, cancel
	go func() {
		defer cancel()
		// A search that fails finds none.
		defer crash.Recover("kept versions of a message", func(*crash.Panic) { results <- false; p.invalidate() })
		kept, err := store.MessageEdits(ctx, m)
		results <- err == nil && len(kept) > 0
		p.invalidate()
	}()
}

// update takes a finished lookup.
func (k *keptLookup) update() {
	select {
	case k.kept = <-k.results:
		k.results = nil
	default:
	}
}

func (m *messageMenu) item(a menuAction) *surface {
	return &m.items[a]
}

// menuUpdate does what was chosen in the menu. It runs before the page is
// laid out, which the action may change.
func (p *chatPage) menuUpdate(gtx layout.Context, l localization.Catalog) {
	m := &p.messageMenu
	m.packs.update()
	m.kept.update()
	if !m.open {
		return
	}
	msg, ok := p.menuMessage()
	if !ok {
		p.closeMenu()
		return
	}
	if r, ok := m.reactions.update(gtx); ok {
		p.closeMenu()
		if reactor, ok := p.source.(model.Reactor); ok {
			reactor.ToggleReaction(msg, r, p.reportMedia)
		}
		gtx.Execute(op.InvalidateCmd{})
		return
	}
	// Re-evaluate availability and visibility before accepting queued clicks.
	available := p.menuActions(msg)
	for _, a := range m.shown {
		valid := false
		for _, current := range available {
			if current == a {
				valid = true
				break
			}
		}
		if valid && m.item(a).Clicked(gtx) {
			p.closeMenu()
			p.menuDo(gtx, a, msg, l)
			gtx.Execute(op.InvalidateCmd{})
			return
		}
	}
}

func (p *chatPage) menuDo(gtx layout.Context, a menuAction, m model.Message, l localization.Catalog) {
	if p.secret != nil {
		switch a {
		case actionSelect, actionClearSelection, actionDeleteSelected, actionCopySelected, actionCopyText, actionSave, actionEmojiPacks, actionTranslate:
			// The same as in cloud chats, and on this device: of the sets of its
			// emoji Telegram is asked by their names alone.
		case actionReply:
			if p.canReply(m) {
				p.composer.replyTo(gtx, p.chat, m)
			}
			return
		default:
			p.secret.messageAction(gtx, a, m)
			return
		}
	}
	parts := messageParts(m)
	if p.templates != nil && (a == actionDelete || a == actionDeleteSelected) {
		if p.selection.selected[m.Key.MessageID] || a == actionDeleteSelected {
			parts = p.selectedParts()
		}
		p.templates.ask(parts, false)
		return
	}
	if p.attachDo(gtx, a, m) {
		return
	}
	if p.queue != nil {
		switch a {
		case actionRetryOutgoing, actionCancelOutgoing:
			// The row ID is its position in the scheduled overlay. The
			// outbox needs the original key, owned by the parent chat.
			if _, ok := p.uploading(gtx, m); ok && a == actionCancelOutgoing {
				for _, part := range parts {
					p.cancelUpload(part)
				}
			} else if m.Scheduled != nil && m.Scheduled.ID < 0 {
				if a == actionCancelOutgoing {
					for _, part := range parts {
						p.queue.erase(true, part.Scheduled.ID)
					}
				}
				m.Key.MessageID = model.MessageID(m.Scheduled.ID)
				p.overChat.menuDo(gtx, a, m, l)
			}
			return
		case actionEdit:
			if part, ok := p.editablePart(m); ok {
				p.composer.startEdit(gtx, p.chat, part, p.kind)
			}
			return
		case actionSendNow, actionReschedule, actionDelete:
			if p.selection.selected[m.Key.MessageID] {
				parts = p.selectedParts()
			}
			if a == actionReschedule {
				// The date is that of the whole album, or of all a request
				// on this device sends.
				parts = parts[:1]
			}
			p.queue.ask(gtx, a, parts)
			return
		}
	}
	copyText := func(text string) {
		gtx.Execute(clipboard.WriteCmd{Type: "application/text", Data: io.NopCloser(strings.NewReader(text))})
	}
	switch a {
	case actionRetryOutgoing:
		if queue, ok := p.source.(model.OutboxStore); ok {
			go func() { defer crash.Recover("retry outgoing", nil); queue.RetryOutgoing(m.Key) }()
		}
	case actionCancelOutgoing:
		if queue, ok := p.source.(model.OutboxStore); ok {
			go func() { defer crash.Recover("cancel outgoing", nil); queue.CancelOutgoing(m.Key) }()
		}
	case actionReply:
		p.composer.replyTo(gtx, p.chat, m)
	case actionEdit:
		if part, ok := p.editablePart(m); ok {
			p.composer.startEdit(gtx, p.chat, part, p.kind)
		}
	case actionCopySelected:
		if r := p.menuSelectedRow(m); r != nil {
			copySelection(gtx, r)
		}
	case actionCopyText:
		copyRich(gtx, menuRich(m), nil)
	case actionCopyLink:
		if link, public, ok := p.menuLink(m); ok {
			copyText(link)
			if public {
				p.toast.Show(l.T("menu.link_copied"))
			} else {
				p.toast.Show(l.T("menu.private_link"))
			}
		}
	case actionRetractVote:
		if store, ok := p.source.(model.PollStore); ok {
			store.Vote(m, nil, p.reportMedia)
		}
	case actionStopPoll:
		p.pollStop.ask(m)
	case actionPin:
		if id := p.pinnable(parts); id != 0 {
			p.askPin([]model.MessageID{id}, p.selection.selected[m.Key.MessageID])
		}
	case actionUnpin:
		if ids := p.pinnedParts(parts); len(ids) > 0 {
			p.unpin(ids, l)
		}
	case actionPinSelected:
		if ids, _ := p.pinSelection(); len(ids) > 0 {
			p.askPin(ids, true)
		}
	case actionUnpinSelected:
		if _, ids := p.pinSelection(); len(ids) > 0 {
			p.clearSelection()
			p.unpin(ids, l)
		}
	case actionForward:
		p.openForwardParts(gtx, parts, false)
	case actionForwardSelected:
		p.openForward(gtx)
	case actionEphemeralReport:
		p.privateReport.open(m.Key)
	case actionEphemeralAbout:
		p.toast.Show(l.T("ephemeral.about"))
	case actionRevert:
		if store, ok := p.source.(model.MessageDeleter); ok {
			go func() {
				defer crash.Recover("restore message", nil)
				if err := store.DeleteMessages(context.Background(), m.Key.ChatID, []model.MessageID{m.Key.MessageID}, false); err != nil {
					p.reportMedia(err)
				}
			}()
		}
	case actionDelete:
		p.openDeleteParts(gtx, parts, p.rightsFor(parts))
	case actionDeleteSelected:
		p.openDelete(gtx, p.selectionRights())
	case actionSelect:
		if part, ok := p.menuAlbumMember(m); ok {
			p.selection.toggleAlbumPart(m, part.Key.MessageID)
		} else {
			p.selection.setRow(m.Key.MessageID, true)
		}
		p.activeText = nil
	case actionClearSelection:
		p.clearSelection()
	case actionReacted:
		p.reacted.open(p, m)
	case actionJournalShow:
		if p.pins != nil {
			p.pins.goTo = m.Key.MessageID
			p.invalidate()
		} else if id := journalTarget(m); id != 0 && p.showJournal != nil {
			p.showJournal(id)
		}
	case actionEdits:
		p.openEdits(m)
	case actionStatistics:
		p.stats.openPost(p.chatShown(), model.StatsPostID{ID: int(m.Key.MessageID)})
	case actionTranslate:
		if text := p.menuSelectedText(m); text != "" {
			p.translation.open(p, text, string(l.Language()))
		} else {
			p.translateInPlace(m, l)
		}
	case actionRepeat:
		p.repeat(m)
	case actionSaveHTML:
		p.saveHTML(m, l)
	case actionSave:
		if len(p.messageMenu.cancels) > 0 {
			p.cancelDownloads(p.messageMenu.cancels)
			return
		}
		switch part, ok := p.menuPart(m); {
		case ok:
			p.albumSave.open(m, part)
		case len(m.Attachments) > 1:
			p.saveAlbum(m.Attachments, l)
		default:
			p.saveMessage(m, p.saveWayOf(m), l)
		}
	case actionSaveGIF:
		p.saveGIF(m, l)
	case actionSaveMusic:
		if song, ok := p.menuSong(m); ok {
			p.saveMusic(song, l)
		}
	case actionFilter:
		// A filter of the words selected, in every chat, as AyuGram's
		// quick filter.
		p.addFilter(preferences.FilterPattern{Text: regexp.QuoteMeta(strings.TrimSpace(p.menuSelectedText(m))), CaseInsensitive: true})
		p.toast.Show(l.T("filters.added"))
	case actionRead:
		if g, ok := p.source.(model.GhostStore); ok {
			last := m.Key.MessageID
			for _, part := range parts {
				last = max(last, part.Key.MessageID)
			}
			g.MarkRead(p.chat, last, true)
		}
	case actionEmojiPacks:
		refs := p.messageMenu.packs.found.refs
		if len(refs) == 1 {
			p.stickers.open(p, refs[0])
		} else {
			p.emojiPacks.open(p, refs)
		}
	}
}

// menuSong is the song of m, or of the part of its album the menu is of,
// that may go on the account's profile, as Telegram Desktop's Save to...
// Profile offers it: one not on it yet.
func (p *chatPage) menuSong(m model.Message) (model.Message, bool) {
	store, ok := p.source.(model.SavedMusicStore)
	if !ok || m.Sending || m.Playlist {
		return model.Message{}, false
	}
	song := m
	if part, ok := p.menuPart(m); ok {
		song = part
	} else if parts := messageParts(m); len(parts) == 1 {
		song = parts[0]
	} else {
		return model.Message{}, false
	}
	if song.Kind != model.MessageMusic || song.Media == nil || song.NoForwards || store.SavedMusic(song) {
		return model.Message{}, false
	}
	return song, true
}

// saveMusic puts song on the account's profile, first on its playlist, and
// tells so as Telegram Desktop does.
func (p *chatPage) saveMusic(song model.Message, l localization.Catalog) {
	store, ok := p.source.(model.SavedMusicStore)
	if !ok {
		return
	}
	done := l.T("menu.music_saved")
	go func() {
		defer crash.Recover("save music", func(e *crash.Panic) { p.reportMedia(e) })
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err := store.SaveMusic(ctx, song); err != nil {
			p.reportMedia(err)
			return
		}
		p.reportNotice(done)
	}()
}

// menuLabel is the text of a, an action of m's menu.
func (p *chatPage) menuLabel(a menuAction, l localization.Catalog) string {
	switch a {
	case actionRetryOutgoing:
		return l.T("outbox.retry")
	case actionCancelOutgoing:
		return l.T("outbox.cancel")
	case actionSendNow:
		return l.T("schedule.send_now")
	case actionReschedule:
		return l.T("schedule.reschedule")
	case actionAttachFile:
		return l.T("attachment.attach")
	case actionReplaceFile:
		return l.T("editor.replace")
	case actionAddFiles:
		return l.T("attachment.add")
	case actionDetachFile:
		return l.T("attachment.detach")
	case actionEphemeralReport:
		return l.T("ephemeral.report")
	case actionEphemeralAbout:
		return l.T("ephemeral.private")
	case actionRevert:
		return l.T("ephemeral.revert")
	case actionReply:
		return l.T("menu.reply")
	case actionEdit:
		return l.T("menu.edit")
	case actionCopySelected:
		return l.T("menu.copy_selected")
	case actionCopyText:
		return l.T("menu.copy_text")
	case actionCopyLink:
		if p.kind == model.KindChannel {
			return l.T("menu.copy_post_link")
		}
		return l.T("menu.copy_message_link")
	case actionRetractVote:
		return l.T("poll.retract")
	case actionStopPoll:
		return l.T("poll.stop")
	case actionPin:
		return l.T("menu.pin")
	case actionUnpin:
		return l.T("menu.unpin")
	case actionPinSelected:
		return l.T("menu.pin_selected")
	case actionUnpinSelected:
		return l.T("menu.unpin_selected")
	case actionForward:
		return l.T("menu.forward")
	case actionForwardSelected:
		return l.T("menu.forward_selected")
	case actionDelete:
		return l.T("menu.delete")
	case actionDeleteSelected:
		return l.T("menu.delete_selected")
	case actionSelect:
		return l.T("menu.select")
	case actionClearSelection:
		return l.T("menu.clear_selection")
	case actionRead:
		return l.T("menu.read")
	case actionJournalShow:
		return l.T("journal.show")
	case actionStatistics:
		return l.T("stats.title")
	case actionEdits:
		return l.T("menu.edits")
	case actionFilter:
		return l.T("menu.filter")
	case actionRepeat:
		return l.T("menu.repeat")
	case actionSaveHTML:
		return l.T("rich.save_html")
	case actionSaveGIF:
		return l.T("composer.save_gif")
	case actionSaveMusic:
		return l.T("menu.save_music")
	case actionSave:
		if len(p.messageMenu.cancels) > 0 {
			return l.T("menu.cancel_download")
		}
		if m, ok := p.menuMessage(); ok {
			if _, ok := p.menuPart(m); ok {
				return l.T("menu.save")
			}
			if len(m.Attachments) > 1 {
				return l.T("menu.save_album")
			}
			return saveLabel(p.saveWayOf(m), l)
		}
		return l.T("menu.save_as")
	case actionTranslate:
		if m, ok := p.menuMessage(); ok && p.menuSelectedText(m) != "" {
			return l.T("menu.translate_selected")
		} else if ok && shownTranslated(m) {
			return l.T("translate.show_original")
		}
		return l.T("menu.translate")
	case actionReacted:
		total := 0
		for _, r := range p.messageMenu.reactedOf {
			total += r.Count
		}
		return l.Count("menu.reacted", total, nil)
	case actionEmojiPacks:
		found := p.messageMenu.packs.found
		text := l.Count("menu.emoji_packs", len(found.refs), nil)
		if len(found.refs) == 1 && found.title != "" {
			text = l.Format("menu.emoji_pack", map[string]string{"name": found.title})
		}
		// Telegram's texts mark the pack's name bold, which a label cannot.
		return strings.ReplaceAll(text, "**", "")
	}
	return ""
}

func menuIcon(a menuAction) wdk.IconWidget {
	switch a {
	case actionRetryOutgoing:
		return iconRepeat
	case actionCancelOutgoing:
		return iconDelete
	case actionSendNow:
		return iconSend
	case actionReschedule:
		return iconCalendar
	case actionAttachFile:
		return iconAttach
	case actionReplaceFile:
		return iconRefresh
	case actionAddFiles:
		return iconAttachPhoto
	case actionDetachFile:
		return iconClose
	case actionEphemeralReport:
		return iconBlock
	case actionEphemeralAbout:
		return iconInfo
	case actionRevert:
		return iconRefresh
	case actionReply:
		return iconReply
	case actionEdit:
		return iconEdit
	case actionCopySelected, actionCopyText:
		return iconCopy
	case actionCopyLink:
		return iconLink
	case actionRetractVote:
		return iconRetract
	case actionStopPoll:
		return iconStopPoll
	case actionPin, actionUnpin, actionPinSelected, actionUnpinSelected:
		return iconPinMenu
	case actionForward, actionForwardSelected:
		return iconForward
	case actionDelete, actionDeleteSelected:
		return iconDelete
	case actionSelect, actionClearSelection:
		return iconSelect
	case actionReacted:
		return iconReacted
	case actionRead:
		return iconRead
	case actionJournalShow:
		return iconViewInChat
	case actionStatistics:
		return iconStatistics
	case actionEdits:
		return iconHistory
	case actionFilter:
		return iconFilter
	case actionTranslate:
		return iconTranslate
	case actionRepeat:
		return iconRepeat
	case actionSaveHTML, actionSave:
		return iconDownload
	case actionSaveGIF:
		return iconGIF
	case actionSaveMusic:
		return iconMusic
	}
	return iconEmoji
}

// menuLayout draws the menu over the chat page, whose history starts at
// top, while it is open or closing.
func (p *chatPage) menuLayout(gtx layout.Context, l localization.Catalog) {
	m := &p.messageMenu
	size := gtx.Constraints.Max
	if m.open {
		for {
			ev, ok := gtx.Event(pointer.Filter{Target: &m.dismiss, Kinds: pointer.Press})
			if !ok {
				break
			}
			e, ok := ev.(pointer.Event)
			if !ok {
				continue
			}
			p.closeMenu()
			if secondaryPress(e) && e.Position.Y >= float32(m.top) {
				// A right click elsewhere opens the menu there; not on
				// an album, whose parts this press passes by: its menu
				// would not know whether a part or the album was meant.
				pos := e.Position.Sub(f32.Pt(0, float32(m.top)))
				if i := p.rowAt(pos.Y); i < 0 || i >= len(p.messages) || len(p.messages[i].Attachments) < 2 {
					p.openMenu(gtx, pos, e.Time, m.top)
				}
			}
			gtx.Execute(op.InvalidateCmd{})
		}
		for m.open {
			ev, ok := gtx.Event(key.Filter{Name: key.NameEscape})
			if !ok {
				break
			}
			if e, ok := ev.(key.Event); ok && e.State == key.Press {
				p.closeMenu()
			}
		}
	}
	if m.open {
		msg, ok := p.menuMessage()
		if !ok {
			p.closeMenu()
		} else {
			m.shown = p.menuActions(msg)
			m.cancels = p.menuDownloads(msg)
			m.reactions.shown = p.menuReactions(msg)
			m.reactedOf = msg.Reactions
			if len(m.shown) == 0 && len(m.reactions.shown) == 0 {
				p.closeMenu()
			}
			m.rect, m.corner = menuRect(gtx, &m.menu, m.at, size, m.shown, m.reactions.height(gtx))
		}
	}
	if m.open {
		// Clicks around the menu close it, and take nothing else.
		area := clip.Rect{Max: size}.Push(gtx.Ops)
		event.Op(gtx.Ops, &m.dismiss)
		area.Pop()
	}
	shown := m.shown
	radius := gtx.Dp(12)
	if !m.open {
		// A closing menu lets clicks through to the messages under it.
		defer pointer.PassOp{}.Push(gtx.Ops).Pop()
	}
	m.menu.quiet = p.messageMenu.hold.input.byFinger()
	m.menu.LayoutItems(gtx, m.open, m.rect, m.corner, radius, func(gtx layout.Context) layout.Dimensions {
		sc := scheme(gtx)
		menuSize := gtx.Constraints.Max
		defer clip.UniformRRect(image.Rectangle{Max: menuSize}, radius).Push(gtx.Ops).Pop()
		overlayFill(gtx, p.menuBackdrop(), menuSize, m.menu.bounds.Min, sc.SurfaceContainerHigh, radius)
		event.Op(gtx.Ops, &m.panel)
		y := gtx.Dp(menuPadding)
		if targetStrip := m.reactions.height(gtx); targetStrip > 0 {
			strip := max(0, targetStrip+menuSize.Y-m.rect.Dy())
			m.reactions.layoutHeight(gtx, p, menuSize.X, strip, p.animate)
			y = strip
		}
		draw := func(gtx layout.Context, a menuAction) layout.Dimensions {
			y := 0
			height := gtx.Dp(menuItemHeight)
			if a == actionEmojiPacks {
				// A separator sets the packs apart, as in Telegram Desktop.
				line := op.Offset(image.Pt(0, y+gtx.Dp(4))).Push(gtx.Ops)
				fillRect(gtx, sc.OutlineVariant, image.Pt(menuSize.X, gtx.Dp(1)))
				line.Pop()
				y += gtx.Dp(9)
				height = gtx.Dp(menuPackHeight)
			}
			inRect(gtx, image.Rect(0, y, menuSize.X, y+height), func(gtx layout.Context) layout.Dimensions {
				icon := menuIcon(a)
				if a == actionSave && len(m.cancels) > 0 {
					icon = iconClear
				}
				return menuRow(gtx, m.item(a), icon, p.menuLabel(a, l), a == actionEmojiPacks)
			})
			y += height
			return layout.Dimensions{Size: image.Pt(menuSize.X, y)}
		}
		offset(gtx, image.Pt(0, y), func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min.Y = 0
			gtx.Constraints.Max.Y = max(0, menuSize.Y-y-gtx.Dp(menuPadding))
			m.list.Axis = layout.Vertical
			return m.list.Layout(gtx, len(shown), func(gtx layout.Context, i int) layout.Dimensions { return draw(gtx, shown[i]) })
		})
		return layout.Dimensions{Size: menuSize}
	})
}

// menuRow draws an item of a context menu as the message menu's are: its
// icon, then its text, small on two lines when long, on s, which takes its
// clicks, filling the constraints.
func menuRow(gtx layout.Context, s *surface, icon wdk.IconWidget, text string, long bool) layout.Dimensions {
	return menuRowChosen(gtx, s, icon, text, long, false)
}

// menuRowChosen is menuRow, its icon and text in the primary color when
// chosen: the choice of a menu of choices.
func menuRowChosen(gtx layout.Context, s *surface, icon wdk.IconWidget, text string, long, chosen bool) layout.Dimensions {
	return menuRowTitle(gtx, s, icon, text, long, chosen, nil)
}

func menuRowTitle(gtx layout.Context, s *surface, icon wdk.IconWidget, text string, long, chosen bool, folder *model.Folder) layout.Dimensions {
	sc := scheme(gtx)
	row := gtx.Constraints.Max
	iconCol, textCol := sc.SurfaceVariant.OnColor, sc.Surface.OnColor
	if chosen {
		iconCol, textCol = sc.Primary.Color, sc.Primary.Color
	}
	style := surfaceStyle{background: textCol.SetOpacity(0), content: textCol, button: text}
	return s.Layout(gtx, row, style, func(gtx layout.Context) layout.Dimensions {
		return layout.Inset{Left: 16, Right: 16}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions { return icon(gtx, iconCol) }),
				layout.Rigid(layout.Spacer{Width: 12}.Layout),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return layout.W.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						gtx.Constraints.Min = image.Point{}
						if long {
							return label(gtx, text, token.TypestyleBodySmall, textCol, 2)
						}
						return folderTitleLabel(gtx, text, folder, token.TypestyleBodyMedium, textCol)
					})
				}),
			)
		})
	})
}

// menuRect is where a menu with actions, under a strip of reactions strip
// high, opens from at in a page of size: below and after it, or on the sides
// where there is room.
func menuRect(gtx layout.Context, menu *contextMenu, at, size image.Point, actions []menuAction, strip int) (image.Rectangle, menuCorner) {
	margin := gtx.Dp(8)
	w := min(gtx.Dp(menuWidth), max(0, size.X-2*margin))
	h := 2*gtx.Dp(menuPadding) + strip
	if strip > 0 {
		// The strip replaces the padding at the top.
		h -= gtx.Dp(menuPadding)
	}
	for _, a := range actions {
		if a == actionEmojiPacks {
			h += gtx.Dp(9) + gtx.Dp(menuPackHeight)
		} else {
			h += gtx.Dp(menuItemHeight)
		}
	}
	h = min(h, max(0, size.Y-2*margin))
	return menu.Place(gtx, at, size, image.Pt(w, h))
}

// customEmojiSource is a store that finds custom emoji documents, and so
// their sets.
type customEmojiSource interface {
	CustomEmoji(context.Context, int64) (model.Message, error)
}

// emojiPacks are the sets of the custom emoji of a message; title is the
// only one's name.
type emojiPacks struct {
	refs  []model.StickerSetRef
	title string
}

// emojiPackLookup finds the sets of a message's custom emoji while its
// menu is open, as Telegram Desktop's menu names them.
type emojiPackLookup struct {
	id      model.MessageID
	found   emojiPacks
	results chan emojiPacks
	cancel  context.CancelFunc
	// titles are the names of the sets already looked up.
	titles map[model.StickerSetRef]string
}

func (e *emojiPackLookup) stop() {
	if e.cancel != nil {
		e.cancel()
		e.cancel = nil
	}
	e.results = nil
}

// start looks up the sets of m's custom emoji.
func (e *emojiPackLookup) start(p *chatPage, m model.Message) {
	e.stop()
	e.id, e.found = m.Key.MessageID, emojiPacks{}
	source, ok := p.source.(customEmojiSource)
	if !ok {
		return
	}
	var ids []int64
	seen := map[int64]bool{}
	for _, part := range messageParts(m) {
		for _, entity := range part.Entities {
			if entity.Kind == "emoji" && entity.DocumentID != 0 && !seen[entity.DocumentID] && len(ids) < 100 {
				seen[entity.DocumentID] = true
				ids = append(ids, entity.DocumentID)
			}
		}
	}
	if len(ids) == 0 {
		return
	}
	sets, _ := p.source.(model.StickerSetStore)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	e.cancel = cancel
	e.results = make(chan emojiPacks, 1)
	results, known := e.results, map[model.StickerSetRef]string{}
	for ref, title := range e.titles {
		known[ref] = title
	}
	go func() {
		defer cancel()
		// A search that panics finds no set.
		defer crash.Recover("emoji sets of a message", func(*crash.Panic) { results <- emojiPacks{}; p.invalidate() })
		var found emojiPacks
		for _, id := range ids {
			doc, err := source.CustomEmoji(ctx, id)
			if err != nil || doc.Media == nil || doc.Media.StickerSet == nil {
				continue
			}
			ref := *doc.Media.StickerSet
			duplicate := false
			for _, r := range found.refs {
				duplicate = duplicate || r == ref
			}
			if !duplicate {
				found.refs = append(found.refs, ref)
			}
		}
		if len(found.refs) == 1 {
			found.title = known[found.refs[0]]
			if found.title == "" && sets != nil {
				// Read only: the set's name, which Telegram Desktop shows
				// when it knows the set.
				if set, err := sets.StickerSet(ctx, found.refs[0]); err == nil {
					found.title = set.Title
				}
			}
		}
		results <- found
		p.invalidate()
	}()
}

// update takes a finished lookup.
func (e *emojiPackLookup) update() {
	if e.results == nil {
		return
	}
	select {
	case found := <-e.results:
		e.found, e.results = found, nil
		if len(found.refs) == 1 && found.title != "" {
			if e.titles == nil {
				e.titles = map[model.StickerSetRef]string{}
			}
			e.titles[found.refs[0]] = found.title
		}
	default:
	}
}
