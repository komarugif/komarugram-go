// SPDX-License-Identifier: Unlicense OR MIT

package cli

import (
	"context"
	"errors"
	"slices"
	"time"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
	"komarugram/internal/terminal"
)

// chatView is where a chat's history is scrolled to. The place is held by
// the last message shown, not by a count of rows: the pages that come before
// it, and messages gone, do not move what is read.
type chatView struct {
	chat model.Chat
	// restored is set once the history had messages to open at.
	restored bool
	// bottom is the last message shown, and below how many of its rows are
	// under the edge. With following it is whatever is newest.
	bottom    model.MessageID
	below     int
	following bool
	// selected is the message chosen, 0 for none.
	selected model.MessageID
	// revealed are the messages whose spoilers are uncovered.
	revealed map[model.MessageID]bool

	// What the last frame laid out: the messages, the size of the history,
	// and the rows of the messages asked for.
	messages []model.Message
	history  model.History
	w, h     int
	rows     map[int][]terminal.Line
	render   func(i int) []terminal.Line
}

func (v *chatView) block(i int) []terminal.Line {
	if lines, ok := v.rows[i]; ok {
		return lines
	}
	lines := v.render(i)
	v.rows[i] = lines
	return lines
}

// indexOf is the place of message id; of the one before it when it is gone,
// the last for none.
func (v *chatView) indexOf(id model.MessageID) int {
	if i := slices.IndexFunc(v.messages, func(m model.Message) bool { return m.Key.MessageID == id }); i >= 0 {
		return i
	}
	if id > 0 {
		for i := len(v.messages) - 1; i >= 0; i-- {
			if at := v.messages[i].Key.MessageID; at > 0 && at < id {
				return i
			}
		}
		if len(v.messages) > 0 && v.messages[0].Key.MessageID > id {
			return 0
		}
	}
	return len(v.messages) - 1
}

// load takes the history the store has now.
func (v *chatView) load(a *App, l localization.Catalog, w, h int) {
	store := a.session.Store
	store.OpenChat(v.chat.ID)
	v.history = store.History(v.chat.ID)
	v.w, v.h, v.rows = w, h, map[int][]terminal.Line{}
	filter := a.messageFilter()
	v.messages = v.history.Messages
	if filter.Enabled() {
		var blocked func(int64) bool
		if b, ok := store.(model.BlockedSource); ok {
			blocked = b.Blocked
		}
		v.messages = nil
		for _, m := range v.history.Messages {
			if !filter.Hides(m, v.chat.ID, v.chat.Kind, blocked) {
				v.messages = append(v.messages, m)
			}
		}
	}
	v.render = func(i int) []terminal.Line { return a.messageLines(v, i, l) }
	if len(v.messages) == 0 {
		return
	}
	if !v.restored {
		v.restore(store)
	}
	last := len(v.messages) - 1
	if v.following {
		v.bottom, v.below = v.messages[last].Key.MessageID, 0
	}
	v.scroll(0)
}

// restore opens the history where the store says the chat was left, or at
// its first unread message, that one at the top; at its end otherwise.
func (v *chatView) restore(store Store) {
	view, ok := store.Viewport(v.chat.ID)
	if !ok || view.AtEnd {
		v.restored, v.following = true, true
		return
	}
	at := slices.IndexFunc(v.messages, func(m model.Message) bool { return m.Key.MessageID >= view.AnchorMessageID })
	if at < 0 {
		if v.history.LoadingOlder || v.history.LoadingNewer {
			// The page with it is on its way; the end shows meanwhile.
			v.bottom, v.below = v.messages[len(v.messages)-1].Key.MessageID, 0
			return
		}
		at = len(v.messages) - 1
	}
	v.restored = true
	v.showFrom(at)
}

// showFrom has message i start the history.
func (v *chatView) showFrom(i int) {
	left := v.h
	for ; i < len(v.messages); i++ {
		n := len(v.block(i))
		if n >= left || i == len(v.messages)-1 {
			v.bottom, v.below = v.messages[i].Key.MessageID, max(n-left, 0)
			break
		}
		left -= n
	}
	v.scroll(0)
}

// scroll moves the history by n rows, down when n is positive, and keeps it
// within what is loaded.
func (v *chatView) scroll(n int) {
	if len(v.messages) == 0 {
		return
	}
	i := v.indexOf(v.bottom)
	last := len(v.messages) - 1
	below := v.below - n
	for below < 0 && i < last {
		i++
		below += len(v.block(i))
	}
	for i > 0 && below >= len(v.block(i)) {
		below -= len(v.block(i))
		i--
	}
	below = max(min(below, len(v.block(i))-1), 0)
	// Above the first message there is nothing: the history fills the rows
	// it has.
	shown := len(v.block(i)) - below
	for j := i - 1; j >= 0 && shown < v.h; j-- {
		shown += len(v.block(j))
	}
	for shown < v.h && (below > 0 || i < last) {
		if below > 0 {
			step := min(below, v.h-shown)
			below, shown = below-step, shown+step
			continue
		}
		i++
		below = len(v.block(i))
	}
	v.bottom, v.below = v.messages[i].Key.MessageID, below
	v.following = v.restored && i == last && below == 0 && !v.history.HasNewer
}

// span is a message on the screen: the row it starts on, which is above the
// first when negative, and how many it takes.
type span struct{ index, start, rows int }

// visible are the messages on the screen, the first first.
func (v *chatView) visible() []span {
	var out []span
	if len(v.messages) == 0 {
		return nil
	}
	i := v.indexOf(v.bottom)
	end := v.h + v.below
	for ; i >= 0 && end > 0; i-- {
		n := len(v.block(i))
		end -= n
		out = append(out, span{index: i, start: end, rows: n})
	}
	slices.Reverse(out)
	return out
}

// move chooses the message before or after the chosen one, the last one
// shown at first; what of the chosen one is out of sight is scrolled to
// first.
func (v *chatView) move(dir int) {
	seen := v.visible()
	if len(seen) == 0 {
		return
	}
	step := max(v.h/3, 1)
	at := slices.IndexFunc(seen, func(s span) bool { return v.messages[s.index].Key.MessageID == v.selected })
	if v.selected == 0 || at < 0 {
		if dir < 0 {
			v.selected = v.messages[seen[len(seen)-1].index].Key.MessageID
		} else if !v.following {
			v.selected = v.messages[seen[0].index].Key.MessageID
		}
		return
	}
	s := seen[at]
	switch {
	case dir < 0 && s.start < 0:
		v.scroll(-min(-s.start, step))
		return
	case dir > 0 && s.start+s.rows > v.h:
		v.scroll(min(s.start+s.rows-v.h, step))
		return
	}
	next := s.index + dir
	if next < 0 {
		return
	}
	if next >= len(v.messages) {
		if !v.history.HasNewer {
			v.selected = 0
		}
		return
	}
	v.selected = v.messages[next].Key.MessageID
	n := len(v.block(next))
	if dir < 0 {
		if hidden := n - s.start; hidden > 0 {
			v.scroll(-min(hidden, max(v.h-1, 1)))
		}
	} else if hidden := s.start + s.rows + n - v.h; hidden > 0 {
		v.scroll(min(hidden, max(v.h-1, 1)))
	}
}

// page asks for more of the history as its loaded part runs out.
func (v *chatView) page(store Store) {
	h := v.history
	if h.LoadingOlder || h.LoadingNewer || h.Err != nil {
		return
	}
	if len(v.messages) == 0 {
		if len(h.Messages) > 0 && h.HasOlder {
			// The filters hide all that is loaded.
			store.LoadOlder(v.chat.ID)
		}
		return
	}
	seen := v.visible()
	if h.HasOlder && seen[0].index < 3 {
		store.LoadOlder(v.chat.ID)
	} else if h.HasNewer && seen[len(seen)-1].index >= len(v.messages)-3 {
		store.LoadNewer(v.chat.ID)
	}
}

// toEnd goes to the newest message, loading the end of the history when it
// is not there.
func (v *chatView) toEnd(store Store) {
	v.selected = 0
	if v.history.HasNewer && !v.history.Offline {
		if r, ok := store.(model.HistoryEnds); ok && r.RevealLast(v.chat.ID) {
			v.restored = false
			return
		}
	}
	if len(v.messages) > 0 {
		v.bottom, v.below = v.messages[len(v.messages)-1].Key.MessageID, 0
		v.scroll(0)
	}
}

func (v *chatView) retry(store Store) {
	if v.history.Err == nil {
		return
	}
	if r, ok := store.(interface{ Reload(int64) }); ok {
		r.Reload(v.chat.ID)
		return
	}
	store.LoadOlder(v.chat.ID)
}

func (a *App) editor() *editor {
	e := a.editors[a.chat.chat.ID]
	if e == nil {
		e = new(editor)
		a.editors[a.chat.chat.ID] = e
	}
	return e
}

func (a *App) chatKey(k terminal.Key) {
	v, e := a.chat, a.editor()
	switch {
	case k.Code == terminal.Escape:
		if v.selected != 0 {
			v.selected = 0
			return
		}
		a.inChat = false
	case k.Code == terminal.Tab, k.Code == terminal.BackTab:
		a.inChat = false
	case k.Code == terminal.Enter && (k.Alt || k.Shift || k.Ctrl), k.Ctrl && k.Rune == 'j':
		if a.refusal(a.catalog()) == "" {
			e.insert("\n")
		}
	case k.Code == terminal.Enter:
		if e.blank() {
			if v.selected != 0 {
				a.view()
			}
			return
		}
		a.send()
	case k.Code == terminal.Up && k.Ctrl:
		v.scroll(-1)
	case k.Code == terminal.Down && k.Ctrl:
		v.scroll(1)
	case k.Code == terminal.Up:
		v.move(-1)
	case k.Code == terminal.Down:
		v.move(1)
	case k.Code == terminal.PageUp:
		v.selected = 0
		v.scroll(-max(v.h-1, 1))
	case k.Code == terminal.PageDown:
		v.selected = 0
		v.scroll(max(v.h-1, 1))
	case k.Ctrl && k.Rune == 'e', k.Code == terminal.End && e.text == "":
		v.toEnd(a.session.Store)
	case k.Ctrl && k.Rune == 'o':
		a.view()
	case k.Ctrl && k.Rune == 'p':
		if v.selected != 0 {
			v.revealed[v.selected] = !v.revealed[v.selected]
		}
	default:
		if a.refusal(a.catalog()) != "" {
			// There is no field to write in.
			return
		}
		was := e.text
		if e.edit(k) && len(e.text) > len(was) {
			if g, ok := a.session.Store.(model.GhostStore); ok && !a.ReadOnly {
				g.SendAction(v.chat.ID, model.ActionTyping)
			}
		}
	}
}

// refusal is why nothing can be written to the open chat, "" when it can.
func (a *App) refusal(l localization.Catalog) string {
	if a.ReadOnly {
		return l.T("cli.read_only_send")
	}
	if a.chat.chat.Forum {
		return l.T("cli.forum_send")
	}
	p := model.SendPermissionsOf(a.session.Store, a.chat.chat.ID)
	if !p.Allows(model.SendText) {
		return l.SendRestriction(p, model.SendText)
	}
	return ""
}

// sendTimeout is how long a message may take to be kept for sending, or, by
// a store without an outbox, to be sent.
const sendTimeout = 10 * time.Minute

// send sends what is written.
func (a *App) send() {
	l := a.catalog()
	if why := a.refusal(l); why != "" {
		a.tell(why)
		return
	}
	v, e, store := a.chat, a.editor(), a.session.Store
	msg := model.OutgoingMessage{RandomID: model.RandomID(), Text: e.text}
	if err := msg.Validate(); err != nil {
		a.tell(l.T("composer.send_failed") + ": " + err.Error())
		return
	}
	*e = editor{}
	v.toEnd(store)
	chat, ctx := v.chat.ID, a.ctx
	failed := func(err error) {
		a.tell(l.T("composer.send_failed") + ": " + err.Error())
		// The text comes back, unless another was begun.
		if now := a.editors[chat]; a.session != nil && a.session.Store == store && now != nil && now.text == "" {
			*now = editor{text: msg.Text, at: len(msg.Text)}
		}
	}
	a.do("send", failed, func() func() {
		ctx, cancel := context.WithTimeout(ctx, sendTimeout)
		defer cancel()
		var err error
		if queue, ok := store.(model.OutboxStore); ok {
			err = queue.QueueMessage(ctx, chat, msg)
		} else {
			err = store.Send(ctx, chat, msg)
		}
		if err == nil {
			return a.Changed
		}
		return func() { failed(err) }
	})
}

// view opens the chosen message in the viewer, or without one the last on
// the screen that has something to view.
func (a *App) view() {
	l, v := a.catalog(), a.chat
	var m model.Message
	found := false
	if v.selected != 0 {
		m = v.messages[v.indexOf(v.selected)]
		found = m.Key.MessageID == v.selected && a.Viewable(m)
	} else {
		seen := v.visible()
		for i := len(seen) - 1; i >= 0 && !found; i-- {
			m = v.messages[seen[i].index]
			found = a.Viewable(m)
		}
	}
	if !found || a.View == nil {
		a.tell(l.T("cli.no_media"))
		return
	}
	switch err := a.View(a.session.Store, m, v.messages); {
	case errors.Is(err, ErrNoDisplay):
		a.tell(l.T("cli.no_display"))
	case err != nil:
		a.tell(err.Error())
	default:
		a.tell(l.T("cli.opening"))
	}
}

// maxFieldRows is how many rows the field takes at most.
const maxFieldRows = 6

func (a *App) drawChat(f *terminal.Frame, x, top, w, bottom int, l localization.Catalog) {
	v, store := a.chat, a.session.Store
	for _, c := range model.DialogsOf(store) {
		if c.ID == v.chat.ID {
			v.chat = c
			break
		}
	}
	dim := terminal.Style{Dim: true}
	title := terminal.Line{{Text: " " + terminal.CleanLine(l.ChatTitle(v.chat)), Style: terminal.Style{Bold: true}}}
	if v.chat.Members > 0 {
		key := "status.members"
		if v.chat.Kind == model.KindChannel {
			key = "status.subscribers"
		}
		title = append(title, terminal.Span{Text: " · " + l.Count(key, v.chat.Members, nil), Style: dim})
	}
	f.Put(x, top, w, title, terminal.Style{})
	top++

	// The field, or why there is none.
	var field []string
	cx, cy, first := 0, 0, 0
	refusal := a.refusal(l)
	if refusal != "" {
		field = terminal.Wrap(refusal, w-2)
	} else {
		field, cx, cy = a.editor().layout(w - 3)
	}
	rows := min(len(field), maxFieldRows, max((bottom-top)/2, 1))
	if cy >= rows {
		first = cy - rows + 1
	}
	end := bottom - rows
	for i := range rows {
		y := end + i
		switch {
		case refusal != "":
			f.Put(x, y, w, terminal.Text(" "+field[i], dim), terminal.Style{})
		case len(field) == 1 && field[0] == "":
			f.Put(x, y, w, terminal.Line{{Text: "> ", Style: terminal.Style{Color: terminal.Cyan}}, {Text: l.T("composer.message"), Style: dim}}, terminal.Style{})
		default:
			prompt := "  "
			if first+i == 0 {
				prompt = "> "
			}
			f.Put(x, y, w, terminal.Line{{Text: prompt, Style: terminal.Style{Color: terminal.Cyan}}, {Text: field[first+i]}}, terminal.Style{})
		}
	}
	if refusal == "" && a.inChat {
		f.Cursor, f.CursorX, f.CursorY = true, min(x+2+cx, x+w-1), end+cy-first
	}
	end--
	rule := dim
	if a.inChat {
		rule = terminal.Style{Color: terminal.Cyan}
	}
	line := terminal.Text(repeat("─", w), rule)

	v.load(a, l, w, max(end-top, 1))
	a.watch(v.chat.ID)
	if v.history.HasNewer || !v.following && v.restored && len(v.messages) > 0 {
		note := terminal.Cut("── "+l.T("cli.newer")+" ", w)
		line = terminal.Text(note+repeat("─", w-terminal.Width(note)), rule)
	}
	f.Put(x, end, w, line, terminal.Style{})

	seen := v.visible()
	if len(seen) == 0 {
		text := l.T("history.empty")
		switch {
		case v.history.Err != nil:
			text = l.Format("history.load_failed", map[string]string{"error": v.history.Err.Error()}) + " · Ctrl+R"
		case v.history.LoadingOlder || v.history.LoadingNewer || v.history.HasOlder:
			text = l.T("history.loading")
		}
		for i, row := range terminal.Wrap(terminal.CleanLine(text), w-2) {
			if top+i < end {
				f.Put(x+1, top+i, w-1, terminal.Text(row, dim), terminal.Style{})
			}
		}
	}
	for _, s := range seen {
		chosen := v.messages[s.index].Key.MessageID == v.selected && v.selected != 0
		for i, row := range v.block(s.index) {
			y := top + s.start + i
			if y < top || y >= end {
				continue
			}
			mark := " "
			if chosen {
				mark = "▌"
			}
			f.Put(x, y, 1, terminal.Text(mark, terminal.Style{Color: terminal.Cyan}), terminal.Style{})
			f.Put(x+1, y, w-1, row, terminal.Style{})
		}
	}
	if len(seen) > 0 && seen[0].start <= 0 && seen[0].index == 0 || v.history.Err != nil && len(seen) > 0 {
		note := ""
		switch {
		case v.history.Err != nil:
			note = l.Format("history.load_failed", map[string]string{"error": v.history.Err.Error()}) + " · Ctrl+R"
		case v.history.LoadingOlder:
			note = l.T("history.loading")
		}
		if note != "" {
			f.Put(x, top, w, terminal.Text(" "+terminal.CleanLine(note), terminal.Style{Color: terminal.Yellow}), terminal.Style{})
		}
	}
	v.page(store)
	a.read(v, seen)
}

// read tells the store what was read: the messages on the screen, while the
// terminal has the keyboard. Whether Telegram is told is the store's to
// say, by Ghost Mode.
func (a *App) read(v *chatView, seen []span) {
	g, ok := a.session.Store.(model.GhostStore)
	if !ok || !a.focused || a.ReadOnly || !v.restored || len(seen) == 0 {
		return
	}
	id := v.messages[seen[len(seen)-1].index].Key.MessageID
	if v.following {
		// The messages a filter hides after the last one shown too.
		for _, m := range v.history.Messages {
			if !m.Local() {
				id = max(id, m.Key.MessageID)
			}
		}
	}
	if id > 0 {
		g.MarkRead(v.chat.ID, id, false)
	}
}
