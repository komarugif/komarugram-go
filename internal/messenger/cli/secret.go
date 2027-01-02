// SPDX-License-Identifier: Unlicense OR MIT

package cli

import (
	"context"
	"errors"
	"image"
	"io"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/gdamore/tcell/v2"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/schedule"
	"komarugram/internal/messenger/secretchat"
	"komarugram/internal/messenger/secretview"
	"komarugram/internal/terminal"
)

// Secret chats are in the list of all chats, and open as the others do. What is
// said in one is read from the protected database as a whole, kept while the
// chat is open, and dropped as it is left: no cache, no search and no ordinary
// method of the store is told of it (privateChat is the store of an open one).

// secrets are the secret chats of the account.
type secrets struct {
	// enabled is whether there can be any, online whether the other side can be
	// reached, and provisioned whether the account has the protected database.
	enabled, online, provisioned bool
	revision                     uint64
	// asking is set while they are read, and dirty once they are to be again.
	asking, dirty, listed bool
	states                []secretchat.Chat
	rows                  []model.Chat
}

// secretStore is the account's store of secret chats, false where there are none:
// it has none to offer in the demo of the windows, nor where nothing is sent.
func (a *App) secretStore() (secretview.Store, bool) {
	s, ok := storeAs[secretview.Store](a)
	return s, ok && !a.ReadOnly
}

// syncSecrets reads the secret chats again once they changed, and the history of
// the open one.
func (a *App) syncSecrets() {
	s := &a.secrets
	store, ok := a.secretStore()
	if !ok {
		return
	}
	available, online, revision := store.SecretStatus()
	if !available {
		if s.enabled {
			a.secrets = secrets{}
			a.leavePrivate()
		}
		return
	}
	s.dirty = s.dirty || !s.enabled || online != s.online || revision != s.revision
	s.enabled, s.online, s.provisioned = true, online, store.SecretHasInbox()
	p := (*privateChat)(nil)
	if a.chat != nil {
		p = a.chat.private
	}
	if p != nil {
		p.expire()
	}
	if s.asking || !s.dirty || !online && !s.provisioned {
		return
	}
	s.asking, s.dirty, s.revision = true, false, revision
	session := a.session
	var chats []secretchat.Chat
	var messages []secretchat.Message
	var draft *model.Draft
	var unread error
	a.sync("read the secret chats", func(ctx context.Context) error {
		var err error
		chats, err = store.SecretAction(ctx, secretchat.List, 0, 0)
		if err != nil && chats == nil {
			return err
		}
		// One that cannot go on tells so by its state: the others can.
		if i := slices.IndexFunc(chats, func(c secretchat.Chat) bool { return p != nil && model.SecretDialogID(c.ID) == p.id }); i >= 0 && chats[i].Readable {
			messages, unread = store.SecretMessages(ctx, p.id, secretchat.Operation{})
			if drafts, ok := store.(privateDrafts); ok && unread == nil && !p.known {
				draft, _ = drafts.SecretDraft(ctx, p.id)
			}
		}
		return nil
	}, func(err error) {
		if a.session != session {
			return
		}
		s.asking = false
		if err != nil {
			return
		}
		s.states, s.rows, s.listed = chats, s.rows[:0:0], true
		for _, c := range chats {
			if d := secretview.Dialog(store, c); d.ID != 0 {
				s.rows = append(s.rows, d)
			}
		}
		slices.SortStableFunc(s.rows, secretview.Order)
		if p == nil || a.chat == nil || a.chat.private != p {
			return
		}
		i := slices.IndexFunc(chats, func(c secretchat.Chat) bool { return model.SecretDialogID(c.ID) == p.id })
		if i < 0 {
			// It was deleted.
			a.chat, a.inChat = nil, false
			p.close()
			a.setFocus()
			return
		}
		p.take(chats[i], messages, draft, unread == nil)
	})
}

// secretRows are the secret chats as the list has them.
func (a *App) secretRows(l localization.Catalog) []model.Chat {
	rows := slices.Clone(a.secrets.rows)
	for i := range rows {
		state := a.secretState(rows[i].ID)
		rows[i].Title = secretview.Title(l, rows[i])
		rows[i].Last = model.Preview{Text: secretview.Status(l, state)}
	}
	return rows
}

func (a *App) secretState(id int64) secretchat.Chat {
	for _, c := range a.secrets.states {
		if model.SecretDialogID(c.ID) == id {
			return c
		}
	}
	return secretchat.Chat{}
}

// secretDo asks for action on the secret chat id, or for op on its messages, and
// tells what went wrong. done, unless nil, is called once it was done.
func (a *App) secretDo(action secretchat.Action, op secretchat.Operation, id, peer int64, done func(changed []secretchat.Chat)) {
	store, ok := a.secretStore()
	if !ok {
		return
	}
	session := a.session
	var changed []secretchat.Chat
	a.request("secret chat", func(ctx context.Context) (err error) {
		if action == secretchat.List {
			_, err = store.SecretMessages(ctx, id, op)
		} else {
			changed, err = store.SecretAction(ctx, action, id, peer)
		}
		return err
	}, func(err error) {
		if a.session != session {
			return
		}
		a.secrets.dirty = true
		if err != nil {
			a.tell(a.catalog().T("secret_chat." + secretview.Problem(err)))
			return
		}
		if done != nil {
			done(changed)
		}
	})
}

// privateDrafts keeps what is begun in a secret chat in its database.
type privateDrafts interface {
	SecretDraft(context.Context, int64) (*model.Draft, error)
	SaveSecretDraft(context.Context, int64, *model.Draft) error
}

// privateChat is an open secret chat, the store of what it shows and of what is
// written there. It offers nothing of the cloud's: what the client asks of a
// store by another interface, an ordinary chat alone has.
type privateChat struct {
	// Store has the account's name and the like.
	model.Store
	a     *App
	store secretview.Store
	id    int64
	state secretchat.Chat
	// raw are its messages as the database has them, and history as they show.
	raw      []secretchat.Message
	history  model.History
	language localization.Language
	online   bool
	// known is set once they were read, and draft is what the database has of
	// the field.
	known bool
	draft string
	// readOutbox is the last message of the account's that was read, and readTo
	// the date the other side was told as read.
	readOutbox model.MessageID
	readTo     int
	// opening is the message whose file is on its way, to be opened.
	opening int64
}

var (
	_ Store                       = (*privateChat)(nil)
	_ model.SendPermissionsSource = (*privateChat)(nil)
)

func (p *privateChat) OpenChat(int64)                                 {}
func (p *privateChat) LoadOlder(int64)                                {}
func (p *privateChat) LoadNewer(int64)                                {}
func (p *privateChat) Viewport(int64) (model.Viewport, bool)          { return model.Viewport{}, false }
func (p *privateChat) SaveView(model.Viewport, []model.MessageLayout) {}
func (p *privateChat) Layouts(int64, model.RenderEnvironment) []model.MessageLayout {
	return nil
}
func (p *privateChat) History(int64) model.History { return p.history }

func (p *privateChat) Media(ctx context.Context, m model.Message) ([]byte, error) {
	files, ok := p.store.(secretview.MediaStore)
	if !ok || m.Key.ChatID != p.id && m.Key.ChatID != 0 {
		return nil, secretchat.ErrUnsupported
	}
	return files.SecretMedia(ctx, m)
}

func (p *privateChat) MediaStream(ctx context.Context, m model.Message) (io.ReaderAt, int64, func(), error) {
	if m.Key.ChatID != p.id {
		return nil, 0, nil, secretchat.ErrOperation
	}
	return secretview.MediaStream(ctx, p.store, m)
}

func (p *privateChat) Picker(ctx context.Context, req model.PickerRequest) (model.PickerPage, error) {
	return secretview.PickerPage(ctx, p.store, req)
}

func (p *privateChat) SendPermissions(int64) model.SendPermissions {
	return secretview.Permissions(p.state.Ready)
}

func (p *privateChat) Send(ctx context.Context, id int64, m model.OutgoingMessage) error {
	if id != p.id {
		return secretchat.ErrOperation
	}
	filter, _ := p.Store.(model.LocalEmojiFilter)
	return secretview.Send(ctx, p.store, id, m, func(document int64) bool {
		return filter != nil && filter.HidesCustomEmoji(id, document)
	})
}

// newPrivate is the store of the secret chat c, which is opened.
func (a *App) newPrivate(c model.Chat) *privateChat {
	store, _ := a.secretStore()
	a.secrets.dirty = true
	return &privateChat{Store: a.session.Store, a: a, store: store, id: c.ID, state: a.secretState(c.ID)}
}

// row is the chat as the list has it.
func (p *privateChat) row(l localization.Catalog) model.Chat {
	c := secretview.Dialog(p.store, p.state)
	c.ID, c.Title = p.id, secretview.Title(l, c)
	c.ReadOutbox = p.readOutbox
	return c
}

// title is what is said after the lock, for name.
func (p *privateChat) title(name line, l localization.Catalog) line {
	out := line{}
	for _, s := range name {
		out = append(out, span{s.text, s.style.Foreground(tcell.ColorGreen)})
	}
	status := secretview.Status(l, p.state)
	if p.state.TTL > 0 {
		status += " · " + l.Format("secret_chat.timer_value", map[string]string{"time": secretview.Duration(l, p.state.TTL)})
	}
	return append(out, span{" · " + status, dim})
}

// refusal is why nothing can be written there, "" when it can.
func (p *privateChat) refusal(l localization.Catalog) string {
	switch {
	case p.state.Ready:
		return ""
	case p.state.State == secretchat.Closed && p.state.Kept:
		return l.T("secret_chat.closed_hint") + " · F3"
	}
	return secretview.Status(l, p.state) + " · F3"
}

// empty is what its history says while there is none.
func (p *privateChat) empty(l localization.Catalog) string {
	switch {
	case p.state.Ready && !p.known:
		return l.T("history.loading")
	case p.state.Ready:
		return l.T("secret_chat.about")
	case p.state.State == secretchat.Invited:
		return l.T("secret_chat.notice")
	}
	return l.T("secret_chat.device")
}

// take has the chat be as the database has it; read is unset when its messages
// could not be.
func (p *privateChat) take(state secretchat.Chat, messages []secretchat.Message, draft *model.Draft, read bool) {
	a := p.a
	first := !p.known && read && state.Readable
	changed := p.online != a.secrets.online || p.state.Kept != state.Kept || p.state.Stuck != state.Stuck
	p.state, p.online = state, a.secrets.online
	if !state.Readable {
		messages = nil
	} else if !read {
		return
	}
	p.known = p.known || state.Readable
	if changed || first || !reflect.DeepEqual(p.raw, messages) {
		p.show(messages)
	}
	if !first {
		return
	}
	if field := a.composers[p.id]; draft != nil && (field == nil || field.GetText() == "") && p.refusal(a.catalog()) == "" {
		p.draft = draft.Text
		a.composer().SetText(draft.Text, true)
	}
	// It opens at the first message not read.
	if i := slices.IndexFunc(messages, func(m secretchat.Message) bool { return !m.Outgoing && !m.Read }); i > 0 {
		v := a.chat
		v.restored, v.following, v.unread, v.target = false, false, true, model.MessageID(messages[i].LocalID)
	}
}

// show has the history be of raw. What is there no more is closed, and its
// pictures are let go.
func (p *privateChat) show(raw []secretchat.Message) {
	a, l := p.a, p.a.catalog()
	visible := make(map[int]bool, len(raw))
	for _, m := range raw {
		visible[m.LocalID] = true
	}
	gone := false
	for _, old := range p.history.Messages {
		if id := int(old.Key.MessageID); !visible[id] {
			gone = true
			a.pictures.dropMedia(old)
			if s := a.shown; s != nil && s.chat == p.id && s.message().Key.MessageID == old.Key.MessageID {
				a.shown = nil
				a.later(a.setFocus)
			}
		}
	}
	if gone {
		a.closeViews()
	}
	if s := a.shown; s != nil && s.chat == p.id {
		at := s.message().Key.MessageID
		s.items = slices.DeleteFunc(s.items, func(m model.Message) bool { return !visible[int(m.Key.MessageID)] })
		s.at = max(slices.IndexFunc(s.items, func(m model.Message) bool { return m.Key.MessageID == at }), 0)
	}
	if v := a.chat; v != nil && v.private == p && v.selected != 0 && !visible[int(v.selected)] {
		v.selected = 0
	}
	p.raw, p.readOutbox, p.language = raw, 0, l.Language()
	c := secretview.Conversation{Chat: p.state, Dialog: p.id, Visible: func(local int) bool { return visible[local] }, Online: p.online, Now: a.Now(), Revision: p.history.Revision + 1, Catalog: l}
	messages := make([]model.Message, len(raw))
	for i, m := range raw {
		messages[i] = c.Message(m)
		if m.Outgoing && m.Read && m.Timer == nil {
			p.readOutbox = max(p.readOutbox, model.MessageID(m.LocalID))
		}
	}
	p.history = model.History{Revision: c.Revision, Messages: messages}
}

// expire drops the messages whose time is out, before the database tells so, and
// words the rest again when the language is another.
func (p *privateChat) expire() {
	now := p.a.Now().Unix()
	over := func(m secretchat.Message) bool { return m.Expires > 0 && m.Expires <= now }
	if slices.ContainsFunc(p.raw, over) {
		p.show(slices.DeleteFunc(slices.Clone(p.raw), over))
		p.a.secrets.dirty = true
	} else if p.known && p.language != p.a.catalog().Language() {
		p.show(p.raw)
	}
}

// message is the message of the database by the id it shows under.
func (p *privateChat) message(id model.MessageID) (secretchat.Message, bool) {
	for _, m := range p.raw {
		if model.MessageID(m.LocalID) == id {
			return m, true
		}
	}
	return secretchat.Message{}, false
}

// typing tells the other side that something is being written.
func (p *privateChat) typing() {
	if t, ok := p.store.(interface{ SendSecretTyping(int64) }); ok && p.state.Ready {
		t.SendSecretTyping(p.id)
	}
}

// draftTime is how long keeping what is written may take, as a chat is left.
const draftTime = 2 * time.Second

// close keeps what is written in the chat, and drops what is known of it: its
// pictures, in the terminal too, and the windows that show them.
func (p *privateChat) close() {
	a := p.a
	if drafts, ok := p.store.(privateDrafts); ok && p.known && p.state.Ready {
		var d *model.Draft
		raw := ""
		if field := a.composers[p.id]; field != nil {
			raw = field.GetText()
		}
		if text, entities := a.written(raw); strings.TrimSpace(text) != "" {
			d = &model.Draft{Text: text, Entities: entities}
		}
		if raw != p.draft {
			ctx, cancel := context.WithTimeout(context.Background(), draftTime)
			if err := drafts.SaveSecretDraft(ctx, p.id, d); err != nil {
				a.tell(a.catalog().T("secret_chat.draft_failed"))
			}
			cancel()
		}
	}
	delete(a.composers, p.id)
	delete(a.attached, p.id)
	if s := a.shown; s != nil && s.chat == p.id {
		a.shown = nil
	}
	a.pictures.dropPrivate()
	a.closeViews()
	p.raw, p.history, p.known = nil, model.History{}, false
}

// closeViews closes the windows that show something of a secret chat.
func (a *App) closeViews() {
	if a.CloseViews != nil {
		a.aside("close the viewer", a.CloseViews)
	}
}

// leavePrivate closes the open secret chat, if it is one.
func (a *App) leavePrivate() {
	if a.chat == nil || a.chat.private == nil {
		return
	}
	p := a.chat.private
	a.chat, a.inChat = nil, false
	p.close()
}

// readPrivate tells the other side that the messages on the screen were read,
// which starts their timers, while the terminal has the keyboard and where Ghost
// Mode lets it.
func (a *App) readPrivate(v *chatView, seen []place) {
	p := v.private
	if !a.focused || !v.restored || !p.online || !p.state.Ready || a.hidesReading() {
		return
	}
	a.readThrough(p, func(id model.MessageID) bool {
		return slices.ContainsFunc(seen, func(s place) bool { return partOf(v.messages[s.index], id) >= 0 })
	})
}

// hidesReading reports whether Ghost Mode keeps what is read to itself.
func (a *App) hidesReading() bool {
	g, ok := storeAs[model.GhostStore](a)
	return ok && !g.Ghost().SendRead
}

// readThrough has the messages up to the last of those of has read.
func (a *App) readThrough(p *privateChat, of func(model.MessageID) bool) {
	date := p.readTo
	for _, m := range p.raw {
		if !m.Outgoing && !m.Read && m.Date > date && of(model.MessageID(m.LocalID)) {
			date = m.Date
		}
	}
	if date > p.readTo {
		p.readTo = date
		a.secretDo(secretchat.List, secretchat.Operation{Kind: secretchat.MarkRead, MaxDate: date}, p.id, p.state.Peer, nil)
	}
}

// openPrivate opens the media of m, of a secret chat, that counts down: once its
// file is here the other side is told, and the time it has begins.
func (a *App) openPrivate(m model.Message) {
	p := a.chat.private
	raw, ok := p.message(m.Key.MessageID)
	l := a.catalog()
	switch {
	case !ok || p.opening != 0:
		return
	case m.Outgoing || raw.Opened || raw.Expires > 0:
		a.showTimed(m)
		return
	case !p.online:
		a.tell(l.T("secret_chat.offline"))
		return
	case !raw.Read:
		a.tell(l.T("secret_chat.hidden"))
		return
	}
	p.opening = raw.RandomID
	a.tell(l.T("history.loading"))
	ctx, session := a.ctx, a.session
	ended := func(err error) {
		p.opening = 0
		if a.session == session && err != nil {
			a.tell(l.T("secret_chat." + secretview.Problem(err)))
		}
	}
	a.do("open a private attachment", ended, func() func() {
		ctx, cancel := context.WithTimeout(ctx, sendTimeout)
		defer cancel()
		r, n, done, err := p.MediaStream(ctx, m)
		if err == nil {
			_, err = io.Copy(io.Discard, io.NewSectionReader(r, 0, n))
			done()
		}
		// Left meanwhile, it stays closed for another time.
		shown := make(chan bool, 1)
		a.later(func() { shown <- a.chat != nil && a.chat.private == p && a.inChat })
		select {
		case still := <-shown:
			if !still || err != nil {
				return func() { ended(err) }
			}
		case <-ctx.Done():
			return func() { ended(ctx.Err()) }
		}
		if _, err = p.store.SecretMessages(ctx, p.id, secretchat.Operation{Kind: secretchat.OpenContent, RandomID: raw.RandomID}); err != nil {
			return func() { ended(err) }
		}
		messages, err := p.store.SecretMessages(ctx, p.id, secretchat.Operation{})
		return func() {
			ended(err)
			if err != nil || a.chat == nil || a.chat.private != p {
				return
			}
			a.toast = ""
			p.take(p.state, messages, nil, true)
			if now, ok := p.message(m.Key.MessageID); ok && now.Opened {
				a.showTimed(m)
				a.setFocus()
			}
		}
	})
}

// startSecret asks before a secret chat with the other one of the open chat is
// begun, and offers those there are.
func (a *App) startSecret(with model.Chat) {
	l := a.catalog()
	d := &dialog{title: l.T("secret_chat.start") + " · " + terminal.CleanLine(l.ChatTitle(with)), text: []line{styled(l.T("secret_chat.notice"), plain)}}
	for _, c := range a.secretRows(l) {
		state := a.secretState(c.ID)
		if c.SecretPeer != with.ID || state.State == secretchat.Closed || state.State == secretchat.Closing {
			continue
		}
		when := c.Last.Text
		if !c.LastTime.IsZero() {
			when = l.DayOfMonth(c.LastTime.Local(), a.Now(), true) + " " + c.LastTime.Local().Format("15:04") + " · " + when
		}
		d.rows = append(d.rows, choice{text: "🔒 " + when, act: func() { a.openChat(c) }})
	}
	key := "secret_chat.start"
	if len(d.rows) > 0 {
		d.title, key = l.T("secret_chat.choose"), "secret_chat.start_new"
	}
	d.rows = append(d.rows, choice{text: l.T(key), act: func() {
		if !a.protectsSecrets() {
			return
		}
		a.tell(l.T("secret_chat.working"))
		a.secretDo(secretchat.Start, secretchat.Operation{}, 0, with.ID, func(changed []secretchat.Chat) {
			store, ok := a.secretStore()
			if a.toast = ""; ok && len(changed) > 0 && a.screen == screenChats {
				a.secrets.states = append(slices.Clone(a.secrets.states), changed[0])
				a.openChat(secretview.Dialog(store, changed[0]))
				a.setFocus()
			}
		})
	}}, choice{text: l.T("history.cancel")})
	a.ask(d)
}

// protectsSecrets reports whether the local data are protected, which secret chats
// need, and offers to go and do it when they are not.
func (a *App) protectsSecrets() bool {
	if a.Protection == nil || a.Protection.State().Enabled {
		return true
	}
	l := a.catalog()
	a.ask(&dialog{title: l.T("security.local_title"), text: []line{styled(l.T("secret_chat.protect"), plain)}, rows: []choice{
		{text: l.T("security.enable"), act: func() {
			a.leaveFor(screenSettings)
			a.settings.open(a.protectionPage())
		}}, {text: l.T("history.cancel")}}})
	return false
}

// sure asks before act, which cannot be undone.
func (a *App) sure(title, about, yes string, act func()) {
	l := a.catalog()
	a.ask(&dialog{title: l.T(title), at: 1, text: []line{styled(l.T(about), plain)}, rows: []choice{{text: l.T(yes), act: act}, {text: l.T("history.cancel")}}})
}

// secretActions are what can be done with the open secret chat, and with the
// message chosen in it.
func (a *App) secretActions(l localization.Catalog) (out []choice) {
	v := a.chat
	p := v.private
	state, peer := p.state, p.state.Peer
	add := func(text string, act func()) { out = append(out, choice{text: text, act: act}) }
	do := func(action secretchat.Action) func() {
		return func() { a.secretDo(action, secretchat.Operation{}, p.id, peer, nil) }
	}
	discard := func(title, about, yes string) func() {
		return func() { a.sure(title, about, yes, do(secretchat.Discard)) }
	}
	switch state.State {
	case secretchat.Invited:
		add(l.T("secret_chat.accept"), func() {
			if a.protectsSecrets() {
				do(secretchat.Accept)()
			}
		})
		add(l.T("secret_chat.decline"), discard("secret_chat.invited", "secret_chat.decline_hint", "secret_chat.decline"))
		return out
	case secretchat.Closed:
		// What is left of it is only here.
		add(l.T("secret_chat.remove"), discard("secret_chat.remove", "secret_chat.remove_hint", "secret_chat.remove"))
		return out
	case secretchat.Requesting, secretchat.Accepting, secretchat.Closing:
		add(l.T("secret_chat.retry"), do(secretchat.Retry))
		if state.State == secretchat.Closing {
			return out
		}
	}
	if state.Stuck {
		add(l.T("secret_chat.retry"), do(secretchat.Retry))
	}
	if state.Ready {
		if a.hidesReading() && slices.ContainsFunc(p.raw, func(m secretchat.Message) bool { return !m.Outgoing && !m.Read }) {
			add(l.T("secret_chat.read"), func() { a.readThrough(p, func(model.MessageID) bool { return true }) })
		}
		if state.Verification != (secretchat.Verification{}) {
			add(l.T("secret_chat.key"), func() { a.showKey(state.Verification) })
		}
		add(l.T("secret_chat.timer")+": "+secretview.Duration(l, state.TTL), func() { a.askTimer(p) })
	}
	if state.State == secretchat.Established {
		if state.Pinned {
			add(l.T("chat_row.unpin"), do(secretchat.Unpin))
		} else {
			add(l.T("chat_row.pin"), do(secretchat.Pin))
		}
	}
	if raw, ok := p.message(v.selected); ok {
		if whole := v.messages[v.indexOf(v.selected)]; state.Ready {
			ids := []int64{raw.RandomID}
			if isAlbum(whole) {
				ids = ids[:0]
				for _, part := range partsOf(whole) {
					if m, ok := p.message(part.Key.MessageID); ok {
						ids = append(ids, m.RandomID)
					}
				}
			}
			add(l.T("secret_chat.delete"), func() {
				a.sure("secret_chat.delete", "secret_chat.delete_hint", "menu.delete", func() {
					a.secretDo(secretchat.List, secretchat.Operation{Kind: secretchat.Delete, RandomIDs: ids}, p.id, peer, nil)
				})
			})
		}
	}
	if state.Ready {
		add(l.T("secret_chat.flush"), func() {
			a.sure("secret_chat.flush", "secret_chat.flush_hint", "secret_chat.flush", func() {
				a.secretDo(secretchat.List, secretchat.Operation{Kind: secretchat.ClearHistory}, p.id, peer, nil)
			})
		})
	}
	add(l.T("secret_chat.discard"), discard("secret_chat.discard", "secret_chat.discard_hint", "secret_chat.discard"))
	return out
}

// askTimer asks how long the messages to come stay after they are read.
func (a *App) askTimer(p *privateChat) {
	l, n := a.catalog(), len(secretview.Timers)
	at := max(slices.Index(secretview.Timers[:], p.state.TTL), 0)
	a.ask(&dialog{title: l.T("secret_chat.timer"), main: 1, rows: []choice{
		{text: l.T("cli.later_time"), value: func() string { return secretview.Duration(l, secretview.Timers[at]) }, step: func(by int) { at = (at + by + n) % n }},
		{text: l.T("composer.save"), act: func() {
			if ttl := secretview.Timers[at]; ttl != p.state.TTL {
				a.secretDo(secretchat.List, secretchat.Operation{Kind: secretchat.SetTTL, TTL: ttl}, p.id, p.state.Peer, nil)
			}
		}}, {text: l.T("history.cancel")}}})
}

// showKey shows the picture of the key and its code, for both sides to compare.
func (a *App) showKey(v secretchat.Verification) {
	l := a.catalog()
	var code []line
	for _, row := range strings.Split(v.Code(), "\n") {
		code = append(code, styled(row, bold))
	}
	a.ask(&dialog{title: l.T("secret_chat.key_title"), picture: append(keyRows(v.Image()), code...),
		text: []line{styled(l.T("secret_chat.key_hint"), plain)}, rows: []choice{{text: l.T("cli.close")}}})
}

// keyRows are the squares of im two to a cell, one over the other.
func keyRows(im *image.Paletted) []line {
	rows := make([]line, im.Rect.Dy()/2)
	color := func(x, y int) tcell.Color {
		r, g, b, _ := im.At(x, y).RGBA()
		return tcell.NewRGBColor(int32(r>>8), int32(g>>8), int32(b>>8))
	}
	for y := range rows {
		for x := range im.Rect.Dx() {
			rows[y] = append(rows[y], span{"▀", plain.Foreground(color(x, 2*y)).Background(color(x, 2*y+1))})
		}
	}
	return rows
}

// openChatMenu asks what to do with the open chat.
func (a *App) openChatMenu() {
	if a.chat == nil || a.session == nil || a.screen != screenChats || a.help || a.locked || a.dialog != nil {
		return
	}
	l := a.catalog()
	rows := a.chatActions(l)
	if len(rows) == 0 {
		a.tell(l.T("cli.chat_menu_none"))
		return
	}
	a.shown, a.set, a.panel, a.inChat = nil, nil, nil, true
	a.closePicker()
	a.ask(&dialog{title: terminal.CleanLine(l.ChatTitle(a.chat.chat)), rows: append(rows, choice{text: l.T("history.cancel")})})
}

// chatActions are what can be done with the open chat, beside reading it and
// writing there.
func (a *App) chatActions(l localization.Catalog) (out []choice) {
	if a.chat == nil {
		return nil
	}
	if a.chat.private != nil {
		return a.secretActions(l)
	}
	c := a.chat.chat
	if _, ok := a.schedules(); ok && a.chat.queue == nil {
		if a.hasDraft() {
			out = append(out, choice{text: l.T(schedule.Action(c.Kind)), act: a.sendLater})
		}
		if len(a.queue.items) > 0 {
			out = append(out, choice{text: l.T(schedule.Title(c.Kind)), act: a.openQueue})
		}
	}
	if c.Kind == model.KindUser && a.secrets.enabled && a.chat.queue == nil && c.ID != a.session.Store.Me().ID && c.ID != 777000 {
		out = append(out, choice{text: l.T("secret_chat.start"), act: func() { a.startSecret(c) }})
	}
	return out
}

// retireSecrets removes the protected database once none of the secret chats
// needs it.
func (a *App) retireSecrets() {
	a.sure("secret_chat.retire", "secret_chat.retire_hint", "secret_chat.retire", func() {
		a.leavePrivate()
		a.secretDo(secretchat.Retire, secretchat.Operation{}, 0, 0, nil)
	})
}

var errMediaGone = errors.New("the attachment is there no more")
