// SPDX-License-Identifier: Unlicense OR MIT

package cli

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/schedule"
	"komarugram/internal/messenger/sendfiles"
	"komarugram/internal/terminal"
)

// chatView is where a chat's history is scrolled to. The place is held by
// the last message shown, not by a count of rows: the pages that come before
// it, and messages gone, do not move what is read.
type chatView struct {
	chat model.Chat
	// source is where it comes from, nil for the account's store: private is
	// that of a secret chat, and queue that of the messages sent later, over
	// the chat they are of.
	source  Store
	private *privateChat
	queue   *queueView
	// restored is set once the history had messages to open at, and target is
	// the message it was opened for, until it is there.
	restored bool
	target   model.MessageID
	// unread is set for the first message not read: it is only gone to.
	unread bool
	// bottom is the last message shown, and below how many of its rows are
	// under the edge. With following it is whatever is newest.
	bottom    model.MessageID
	below     int
	following bool
	// selected is the message chosen, of an album one of its parts, 0 for
	// none.
	selected model.MessageID
	// stop is the link or the reaction chosen in it, while it is of the message
	// chosen.
	stop stopPlace
	// revealed are the messages whose spoilers are uncovered, until another
	// chat is opened.
	revealed map[model.MessageID]bool
	// waves uncover the pictures of some of them.
	waves map[model.MessageID]*wave

	// What the last frame laid out: the messages, an album as one, the size
	// of the history, and the rows of the messages asked for.
	messages []model.Message
	history  model.History
	w, h     int
	rows     map[int][]line
	// media is where a message names and shows its media.
	media map[int][]mediaArea
	// areas is where its links and the reactions to it are.
	areas map[int][]stopArea
	// reacts tells whether the account may react to a message, and rank is the
	// order of the reactions, nil for none.
	reacts func(model.Message) bool
	rank   func(model.Reaction) (int, bool)
	// viewable tells whether the media of a message opens.
	viewable func(model.Message) bool
	// emoji is whether custom emoji are drawn.
	emoji  bool
	render func(i int) []line
}

func (v *chatView) block(i int) []line {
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
	if i := slices.IndexFunc(v.messages, func(m model.Message) bool { return partOf(m, id) >= 0 }); i >= 0 {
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
	store := a.shownStore()
	store.OpenChat(v.chat.ID)
	v.history = store.History(v.chat.ID)
	v.w, v.h = w, h
	clear(v.rows)
	clear(v.media)
	clear(v.areas)
	v.viewable, v.emoji, v.reacts, v.rank = a.opens, a.drawsEmoji(), a.canReact, nil
	if o, ok := store.(model.ReactionOrderer); ok {
		v.rank = o.ReactionRank
	}
	filter := a.messageFilter()
	v.messages = model.GroupAlbums(v.history.Messages)
	if filter.Enabled() {
		var blocked func(int64) bool
		if b, ok := store.(model.BlockedSource); ok {
			blocked = b.Blocked
		}
		v.messages = slices.DeleteFunc(v.messages, func(m model.Message) bool {
			return filter.Hides(m, v.chat.ID, v.chat.Kind, blocked)
		})
	}
	v.render = func(i int) []line { return a.messageLines(v, i, l) }
	if len(v.messages) == 0 {
		return
	}
	if !v.restored && (v.target == 0 || !v.reach() && !v.restored) {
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
	at := slices.IndexFunc(v.messages, func(m model.Message) bool { return lastID(m) >= view.AnchorMessageID })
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

// place is a message on the screen: the row it starts on, which is above the
// first when negative, and how many it takes.
type place struct{ index, start, rows int }

// visible are the messages on the screen, the first first.
func (v *chatView) visible() []place {
	var out []place
	if len(v.messages) == 0 {
		return nil
	}
	i := v.indexOf(v.bottom)
	end := v.h + v.below
	for ; i >= 0 && end > 0; i-- {
		n := len(v.block(i))
		end -= n
		out = append(out, place{index: i, start: end, rows: n})
	}
	slices.Reverse(out)
	return out
}

// move chooses the message before or after the chosen one, the last one
// shown at first; what of the chosen one is out of sight is scrolled to
// first. An album is entered at the part next to where it is come from.
func (v *chatView) move(dir int) {
	seen := v.visible()
	if len(seen) == 0 {
		return
	}
	step := max(v.h/3, 1)
	at := slices.IndexFunc(seen, func(s place) bool { return partOf(v.messages[s.index], v.selected) >= 0 })
	if v.selected == 0 || at < 0 {
		if dir < 0 {
			v.enter(seen[len(seen)-1].index, dir)
		} else if !v.following {
			v.enter(seen[0].index, dir)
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
	v.enter(next, dir)
	n := len(v.block(next))
	if dir < 0 {
		if hidden := n - s.start; hidden > 0 {
			v.scroll(-min(hidden, max(v.h-1, 1)))
		}
	} else if hidden := s.start + s.rows + n - v.h; hidden > 0 {
		v.scroll(min(hidden, max(v.h-1, 1)))
	}
}

// choose has message id chosen and on the screen, when it is loaded.
func (v *chatView) choose(id model.MessageID) {
	at := slices.IndexFunc(v.messages, func(m model.Message) bool { return partOf(m, id) >= 0 })
	if at < 0 {
		return
	}
	v.pick(id)
	if !slices.ContainsFunc(v.visible(), func(s place) bool { return s.index == at && s.start >= 0 }) {
		v.showFrom(at)
	}
	if isAlbum(v.messages[at]) {
		v.showStop(at)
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

// history is the open chat's name and messages. It is not a TextView of
// tview's, which holds one text by its rows: pages come above what is read,
// and messages are chosen.
type history struct {
	*tview.Box
	a *App
}

func (p *history) InputHandler() func(*tcell.EventKey, func(tview.Primitive)) {
	return p.WrapInputHandler(func(k *tcell.EventKey, _ func(tview.Primitive)) { p.a.chatKey(k) })
}

// buildChat makes the widgets of the open chat, but for the field: each chat
// has its own.
func (a *App) buildChat() {
	a.history = &history{Box: tview.NewBox(), a: a}
	a.picture = newPictureView(a)
	a.stickerSet = newSetView(a)
	a.asked = newDialogView(a)
	a.pickerView = newPickerView(a)
	a.reading = tview.NewPages().AddPage("history", a.history, true, true).AddPage("picker", a.pickerView, true, false).AddPage("picture", a.picture, true, false).AddPage("set", a.stickerSet, true, false).AddPage("dialog", a.asked, true, false)
	a.prompt = newBar(plain, func(int) []line { return []line{styled("> ", accent)} })
	a.refused = newBar(plain, func(w int) []line {
		var out []line
		for _, row := range terminal.Wrap(a.refusal(a.catalog()), w-2) {
			out = append(out, styled(" "+row, dim))
		}
		return out
	})
	a.files = newBar(plain, func(int) []line { return a.filesLines() })
	a.waiting = newBar(plain, func(int) []line { return a.queueLine() })
	a.opened = tview.NewFlex().SetDirection(tview.FlexRow)
}

// composer is the field of the open chat, with what was written in it.
func (a *App) composer() *tview.TextArea {
	id := a.chat.chat.ID
	field := a.composers[id]
	if field == nil {
		field = tview.NewTextArea().SetPlaceholderStyle(dim).SetSelectedStyle(inverse)
		field.SetInputCapture(func(k *tcell.EventKey) *tcell.EventKey { return a.composerKey(field, k) })
		a.composers[id] = field
	}
	return field
}

// maxFieldRows is how many rows the field takes at most.
const maxFieldRows = 6

// refreshComposer returns the field of the open chat and how many of h rows
// it takes in a chat w wide; nil, and the rows that say why, where nothing
// can be written.
func (a *App) refreshComposer(w, h int, l localization.Catalog) (*tview.TextArea, int) {
	most := max(min(maxFieldRows, h/3), 1)
	if why := a.refusal(l); why != "" {
		return nil, min(len(terminal.Wrap(why, w-2)), most)
	}
	field := a.composer().SetPlaceholder(l.T("composer.message"))
	rows := 0
	for _, part := range strings.Split(field.GetText(), "\n") {
		// A row less wide than the field's: the cursor needs a place after
		// the last character.
		rows += len(terminal.Wrap(terminal.Clean(part), w-3))
	}
	if rows <= most {
		// It scrolled to its cursor before there was room for the row.
		field.SetOffset(0, 0)
	}
	return field, min(rows, most)
}

// newLine is the key of a new line in a field.
var newLine = tcell.NewEventKey(tcell.KeyEnter, '\r', tcell.ModNone)

// composerKey takes a key of the open chat with a field: those of writing go
// on to field, the others to the history.
func (a *App) composerKey(field *tview.TextArea, k *tcell.EventKey) *tcell.EventKey {
	if a.chat == nil {
		return k
	}
	written, files := field.GetText(), a.attachedTo()
	if files.keys && files.key(k) {
		return nil
	}
	switch k.Key() {
	case tcell.KeyCtrlJ:
		return newLine
	case tcell.KeyEnter:
		if k.Modifiers()&(tcell.ModAlt|tcell.ModShift|tcell.ModCtrl) != 0 {
			return newLine
		}
		if strings.TrimSpace(written) != "" || len(files.files) > 0 {
			a.send()
			return nil
		}
	case tcell.KeyEscape, tcell.KeyTab, tcell.KeyBacktab, tcell.KeyPgUp, tcell.KeyPgDn,
		tcell.KeyCtrlE, tcell.KeyCtrlO, tcell.KeyCtrlP:
	case tcell.KeyUp:
		// Within a text of more rows the cursor moves first.
		if row, _, _, _ := field.GetCursor(); k.Modifiers() == 0 && a.chat.selected == 0 && row > 0 {
			return k
		}
	case tcell.KeyDown:
		if k.Modifiers() == 0 && a.chat.selected == 0 && a.chat.following && written != "" {
			return k
		}
	case tcell.KeyLeft, tcell.KeyRight:
		if _, stops, stop := a.chat.chosenStops(); !manyStops(stops, stop) || k.Modifiers() != 0 {
			if _, from, to := field.GetSelection(); k.Key() == tcell.KeyLeft && k.Modifiers() == 0 && from == 0 && to == 0 && len(files.files) > 0 {
				a.chat.selected = 0
				files.enter()
				return nil
			}
			return k
		}
	case tcell.KeyEnd:
		if written != "" {
			return k
		}
	case tcell.KeyCtrlT:
		a.sendLater()
		return nil
	case tcell.KeyRune:
		if p := a.chat.private; p != nil {
			p.typing()
			return k
		}
		if g, ok := a.session.Store.(model.GhostStore); ok && a.chat.queue == nil && k.Modifiers()&(tcell.ModAlt|tcell.ModCtrl) == 0 {
			g.SendAction(a.chat.chat.ID, model.ActionTyping)
		}
		return k
	default:
		return k
	}
	a.chatKey(k)
	return nil
}

// chatKey takes a key of the open chat's history.
func (a *App) chatKey(k *tcell.EventKey) {
	v := a.chat
	switch k.Key() {
	case tcell.KeyUp, tcell.KeyDown, tcell.KeyPgUp, tcell.KeyPgDn:
		// Moved by hand, the history does not wait for where it was to open.
		v.byHand()
	}
	switch k.Key() {
	case tcell.KeyEscape:
		if v.selected != 0 {
			v.selected = 0
			return
		}
		if v.queue != nil {
			a.closeQueue()
			return
		}
		a.inChat = false
	case tcell.KeyTab, tcell.KeyBacktab:
		a.inChat = false
	case tcell.KeyEnter:
		if k, ok := v.chosenLink(); ok {
			a.openLink(k.url)
		} else if m, r, ok := v.chosenReaction(); ok {
			a.react(m, r)
		} else if v.queue != nil && v.selected != 0 {
			a.askScheduled()
		} else if v.selected != 0 {
			a.openViewer()
		}
	case tcell.KeyUp:
		if k.Modifiers()&tcell.ModCtrl != 0 {
			v.scroll(-1)
		} else {
			v.move(-1)
		}
	case tcell.KeyDown:
		if k.Modifiers()&tcell.ModCtrl != 0 {
			v.scroll(1)
		} else {
			v.move(1)
		}
	case tcell.KeyLeft:
		v.stepStop(-1)
	case tcell.KeyRight:
		v.stepStop(1)
	case tcell.KeyPgUp:
		v.selected = 0
		v.scroll(-max(v.h-1, 1))
	case tcell.KeyPgDn:
		v.selected = 0
		v.scroll(max(v.h-1, 1))
	case tcell.KeyCtrlE, tcell.KeyEnd:
		v.toEnd(a.shownStore())
	case tcell.KeyCtrlO:
		a.openViewer()
	case tcell.KeyCtrlT:
		a.sendLater()
	case tcell.KeyCtrlP:
		if m, ok := v.part(v.selected); ok {
			on := !v.revealed[m.Key.MessageID]
			for _, part := range partsOf(v.messages[v.indexOf(v.selected)]) {
				if on {
					a.reveal(v, part, nil)
				} else {
					v.conceal(part.Key.MessageID)
				}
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
	if p := a.chat.private; p != nil {
		if why := p.refusal(l); why != "" {
			return why
		}
	}
	p := a.permissions()
	if !p.Allows(model.SendText) {
		return l.SendRestriction(p, model.SendText)
	}
	return ""
}

// sendTimeout is how long a message may take to be kept for sending, or, by
// a store without an outbox, to be sent.
const sendTimeout = 10 * time.Minute

// prepared is what is written, as the caption of the files when there are any,
// false when it cannot be sent, which is told. take empties the field of it, and
// returns what puts it back.
func (a *App) prepared() (msg model.OutgoingMessage, take func() (back func()), ok bool) {
	l := a.catalog()
	if why := a.refusal(l); why != "" {
		a.tell(why)
		return msg, nil, false
	}
	field := a.composer()
	raw := field.GetText()
	msg = model.OutgoingMessage{RandomID: model.RandomID()}
	msg.Text, msg.Entities = a.written(raw)
	files := a.attachedTo()
	sent := files.files
	if len(sent) > 0 {
		msg.Files = &model.OutgoingFiles{Documents: files.documents, Group: true, SilentAsVideo: a.Preferences.Global().SilentVideoAsVideo}
		p := a.permissions()
		for _, f := range files.inOrder() {
			if kind := sendfiles.Permission(f.info, files.documents); f.looked && !p.Allows(kind) {
				a.tell(l.SendRestriction(p, kind))
				return msg, nil, false
			}
			msg.Files.Paths = append(msg.Files.Paths, f.path)
		}
		if strings.TrimSpace(msg.Text) == "" {
			msg.Text, msg.Entities = "", nil
		}
		if over := sendfiles.CaptionLength(msg.Text) - sendfiles.CaptionLimit(a.session.Store); over > 0 {
			a.tell(l.Count("files.caption_limit", over, nil))
			return msg, nil, false
		}
	}
	if err := msg.Validate(); err != nil {
		a.tell(l.T("composer.send_failed") + ": " + err.Error())
		return msg, nil, false
	}
	return msg, func() func() {
		field.SetText("", false)
		documents := files.documents
		*files = attached{}
		store := a.session.Store
		return func() {
			// It comes back, unless another was begun.
			if a.session != nil && a.session.Store == store && field.GetText() == "" && len(files.files) == 0 {
				field.SetText(raw, true)
				files.files, files.documents = sent, documents
			}
		}
	}, true
}

// send sends what is written. Over the messages sent later it is one of them.
func (a *App) send() {
	if msg, take, ok := a.prepared(); ok {
		a.dispatch(msg, take)
	}
}

// dispatch sends msg to the open chat, at once or, over the messages sent later,
// when the user says. take, unless nil, is called as it goes, and returns what
// is done if it does not.
func (a *App) dispatch(msg model.OutgoingMessage, take func() func()) {
	if a.chat.queue != nil {
		a.askLater(msg, take)
		return
	}
	if p := a.permissions(); !p.Unavailable && (p.SlowModePending || p.SlowModeUntil.After(a.Now())) {
		l := a.catalog()
		if p.SlowModePending {
			a.tell(l.T("composer.slowmode_pending"))
		} else {
			a.tell(l.Format("composer.slowmode", map[string]string{"left": playLength(p.SlowModeUntil.Sub(a.Now()).Round(time.Second))}))
		}
		return
	}
	var failed func()
	if take != nil {
		failed = take()
	}
	a.deliver(msg, failed)
}

// deliver sends msg to the open chat, and shows its end. failed, unless nil, is
// called once it is told that it was not.
func (a *App) deliver(msg model.OutgoingMessage, failed func()) {
	l, v, store := a.catalog(), a.chat, a.writtenStore()
	later := !msg.Schedule.IsZero()
	if later == (v.queue != nil) {
		v.toEnd(a.shownStore())
	}
	msg.FFmpeg = a.Preferences.Global().FFmpegPath
	chat, ctx := v.chat.ID, a.ctx
	refused := func(err error) {
		why := l.T("composer.send_failed") + ": " + err.Error()
		var ban *model.SendRestriction
		switch {
		case errors.As(err, &ban):
			why = l.SendRestriction(ban.Permissions, ban.Kind)
		case errors.Is(err, model.ErrScheduleTooSoon):
			why = l.T("schedule.invalid")
		}
		a.tell(why)
		if failed != nil {
			failed()
		}
	}
	a.do("send", refused, func() func() {
		ctx, cancel := context.WithTimeout(ctx, sendTimeout)
		defer cancel()
		var err error
		if queue, ok := store.(model.OutboxStore); ok {
			err = queue.QueueMessage(ctx, chat, msg)
		} else {
			err = store.Send(ctx, chat, msg)
		}
		switch {
		case err != nil:
			return func() { refused(err) }
		case later:
			return func() { a.tell(a.scheduleText(msg.Schedule, l)) }
		}
		return a.Changed
	})
}

// openViewer opens the chosen message in the viewer, or without one the last on
// the screen that has something to view.
func (a *App) openViewer() {
	l, v := a.catalog(), a.chat
	var m model.Message
	found := false
	if v.selected != 0 {
		m, found = v.part(v.selected)
		found = found && a.opens(m)
	} else {
		seen := v.visible()
		for i := len(seen) - 1; i >= 0 && !found; i-- {
			parts := partsOf(v.messages[seen[i].index])
			for j := len(parts) - 1; j >= 0 && !found; j-- {
				m = parts[j]
				found = a.Viewable(m)
			}
		}
	}
	if !found {
		a.tell(l.T("cli.no_media"))
		return
	}
	a.openMedia(m)
}

// openMedia opens m, a message of the open chat with something to view.
func (a *App) openMedia(m model.Message) {
	if isTimed(m) {
		a.openTimed(m)
		return
	}
	a.openShown(m)
}

// openShown is openMedia for what may be looked at now.
func (a *App) openShown(m model.Message) {
	v := a.chat
	if set := a.setOf(m); set != nil {
		a.openSet(*set, m.Media.ID)
		return
	}
	// A picture opens over the chat, unless the settings send it to the
	// window, and so does a GIF where it plays; a video plays in the window,
	// and is a still without one, or in the external player.
	picture := m.Kind == model.MessagePhoto || a.plays(m) || m.StoryOf != nil && !m.StoryOf.Video
	if picture && (a.View == nil || !a.Preferences.Global().Terminal.PicturesInWindow) && a.showPicture(m) {
		return
	}
	if a.playsOutside(m) {
		a.playOutside(m)
		return
	}
	known := slices.DeleteFunc(v.each(), isTimed)
	if isTimed(m) {
		known = []model.Message{m}
	}
	if !a.openWindow(m, known) && a.showPicture(m) {
		a.toast = ""
	}
}

// openWindow opens m, among the known messages of its chat, in the viewer's
// window. It tells what comes of it, and reports whether the window opens.
func (a *App) openWindow(m model.Message, known []model.Message) bool {
	l := a.catalog()
	if a.View == nil {
		a.tell(l.T("cli.no_media"))
		return false
	}
	err := a.View(a.shownStore(), m, known)
	switch {
	case errors.Is(err, ErrNotPlayed):
		a.playOutside(m)
		return true
	case errors.Is(err, ErrNoDisplay):
		a.tell(l.T("cli.no_display"))
	case err != nil:
		a.tell(err.Error())
	default:
		a.tell(l.T("cli.opening"))
	}
	return err == nil
}

// Draw draws the chat's name, its messages and the line under them.
func (p *history) Draw(screen tcell.Screen) {
	a := p.a
	x, top, w, h := p.GetRect()
	if a.session == nil || a.chat == nil || w <= 0 || h < 3 {
		return
	}
	l, v, store := a.catalog(), a.chat, a.shownStore()
	end := top + h - 1
	if v.private != nil {
		v.chat = v.private.row(l)
	} else {
		for _, c := range model.DialogsOf(a.session.Store) {
			if c.ID == v.chat.ID {
				v.chat = c
				break
			}
		}
	}
	name := terminal.CleanLine(l.ChatTitle(v.chat))
	title := styled(" "+name, bold)
	if a.drawsAvatars() {
		title = append(append(line{{" ", plain}}, a.avatar(faceOf(v.chat, name), lineAvatar)[0]...), title...)
	}
	switch {
	case v.private != nil:
		title = append(styled(" 🔒", plain), v.private.title(title, l)...)
	case v.queue != nil:
		title = append(styled(" ‹ "+l.T(schedule.Title(v.chat.Kind))+" ·", accent.Bold(true)), title...)
	case v.chat.Members > 0:
		title = append(title, span{" · " + l.Count(membersKey(v.chat.Kind), v.chat.Members, nil), dim})
	}
	put(screen, x, top, w, title, plain)
	top++

	v.load(a, l, w, end-top)
	if v.private == nil {
		a.watch(v.chat.ID)
	} else {
		a.watch(0)
	}
	rule, under := dim, ""
	if a.inChat {
		rule = accent
	}
	if v.history.HasNewer || !v.following && v.restored && len(v.messages) > 0 {
		under = terminal.Cut("── "+l.T("cli.newer")+" ", w)
	}
	put(screen, x, end, w, styled(under+repeat("─", w-terminal.Width(under)), rule), plain)

	seen := v.visible()
	unloaded := ""
	if v.history.Err != nil {
		unloaded = terminal.CleanLine(l.Format("history.load_failed", map[string]string{"error": v.history.Err.Error()})) + " · Ctrl+R"
	}
	for y := top; y < end; y++ {
		put(screen, x, y, w, nil, plain)
	}
	if len(seen) == 0 {
		words := l.T("history.empty")
		switch {
		case v.private != nil:
			words = v.private.empty(l)
		case v.queue != nil:
			words = l.T("schedule.empty")
		case unloaded != "":
			words = unloaded
		case v.history.LoadingOlder || v.history.LoadingNewer || v.history.HasOlder:
			words = l.T("history.loading")
		}
		for i, row := range terminal.Wrap(words, w-2) {
			if top+i < end {
				put(screen, x+1, top+i, w-1, styled(row, dim), plain)
			}
		}
	}
	for _, s := range seen {
		mark := " "
		if v.selected != 0 && partOf(v.messages[s.index], v.selected) >= 0 {
			mark = "▌"
		}
		for i, row := range v.block(s.index) {
			if y := top + s.start + i; y >= top && y < end {
				put(screen, x, y, 1, styled(mark, accent), plain)
				put(screen, x+1, y, w-1, row, plain)
			}
		}
	}
	if len(seen) > 0 {
		if unloaded == "" && v.history.LoadingOlder && seen[0].index == 0 && seen[0].start <= 0 {
			unloaded = l.T("history.loading")
		}
		if unloaded != "" {
			put(screen, x, top, w, styled(" "+unloaded, warning), plain)
		}
	}
	v.page(store)
	a.read(v, seen)
}

// read tells the store what was read: the messages on the screen, while the
// terminal has the keyboard. Whether Telegram is told is the store's to
// say, by Ghost Mode.
func (a *App) read(v *chatView, seen []place) {
	if v.private != nil {
		a.readPrivate(v, seen)
		return
	}
	if v.queue != nil {
		return
	}
	g, ok := a.session.Store.(model.GhostStore)
	if !ok || !a.focused || a.ReadOnly || !v.restored || len(seen) == 0 {
		return
	}
	id := lastID(v.messages[seen[len(seen)-1].index])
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
