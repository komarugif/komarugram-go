// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strconv"
	"time"

	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/secretchat"
	"komarugram/internal/messenger/security"
)

// This interface deliberately has no cloud send, search or draft methods.
type secretStore interface {
	SecretHasInbox() bool
	SecretStatus() (available, online bool, revision uint64)
	SecretPeerName(int64) string
	SecretAction(context.Context, secretchat.Action, int64, int64) ([]secretchat.Chat, error)
	SecretMessages(context.Context, int64, secretchat.Operation) ([]secretchat.Message, error)
}

type secretDialog struct {
	model.Chat
	state secretchat.Chat
	row   surface
	line  previewLine
	slot  int // position among dialogs in All Chats, excluding stories and archive
}
type secretSnapshot struct {
	draft       *model.Draft
	loadedDraft bool
	chats       []secretchat.Chat
	messages    []secretchat.Message
	dialog      int64
	revision    uint64
	err         error
	readFailed  bool
	action      secretchat.Action
	op          secretchat.OperationKind
	listed      bool
}

type secretPage struct {
	store                               secretStore
	invalidate                          func()
	revision                            uint64
	enabled, online, dirty, provisioned bool
	cancel                              context.CancelFunc
	results                             chan secretSnapshot
	dialogs                             []*secretDialog
	// Only the open page holds a transcript, verification or editor.
	screen      string
	chat        model.Chat
	state       secretchat.Chat
	messages    []secretchat.Message
	problem     string
	page        *chatPage
	viewer      *mediaViewer
	opening     *secretOpening
	data        *secretConversation
	refresh     bool
	skipMotion  bool
	pauseMusic  func() // the window's own player
	setup       *securityView
	options     layout.List
	readThrough int
	draftLoaded bool
	keptDraft   *model.Draft
	saveAt      time.Time
	saving      <-chan draftSaved

	timerRows                   [len(secretTimers)]surface
	back, confirm, cancelButton surface
	menu, key, compare          surface
	timer, again, read          surface
	items                       map[string]*settingsItem
}

func (p *secretPage) clear() {
	p.closeHistory()
	if p.cancel != nil {
		p.cancel()
	}
	*p = secretPage{store: p.store, invalidate: p.invalidate, dirty: true}
}

func (p *secretPage) leave() {
	p.closeHistory()
	if p.cancel != nil {
		p.cancel()
	}
	*p = secretPage{store: p.store, invalidate: p.invalidate, dirty: true, dialogs: p.dialogs, enabled: p.enabled, online: p.online, provisioned: p.provisioned}
	if p.invalidate != nil {
		p.invalidate()
	}
}

func (p *secretPage) open(chat model.Chat, state secretchat.Chat, screen string) {
	p.leave()
	p.chat, p.state, p.screen = chat, state, screen
	p.options.Axis = layout.Vertical
	p.items = make(map[string]*settingsItem)
}

func (p *secretPage) begin(action secretchat.Action, op secretchat.Operation) {
	// Done on this device first, and sent once there is a connection.
	local := action == secretchat.Pin || action == secretchat.Unpin || action == secretchat.List || action == secretchat.Discard && p.state.State == secretchat.Closed
	if p.results != nil || !p.online && !(p.provisioned && local) {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	results := make(chan secretSnapshot, 1)
	p.results, p.cancel = results, cancel
	if action != secretchat.List || op.Kind != secretchat.History {
		// Asked for, it is done though the page is left meanwhile.
		p.cancel = func() {}
	}
	p.dirty = false
	loadDraft := !p.draftLoaded
	store, invalidate, id, peer := p.store, p.invalidate, p.chat.ID, p.chat.SecretPeer
	if action != secretchat.List || op.Kind != secretchat.History {
		p.problem = ""
	}
	go func() {
		defer crash.Recover("private conversation", func(e *crash.Panic) { results <- secretSnapshot{err: e}; invalidate() })
		defer cancel()
		r := secretSnapshot{action: action, op: op.Kind, dialog: id}
		if action != secretchat.List {
			var changed []secretchat.Chat
			changed, r.err = store.SecretAction(ctx, action, id, peer)
			if action == secretchat.Start && len(changed) > 0 {
				r.dialog = model.SecretDialogID(changed[0].ID)
			}
		} else if op.Kind != secretchat.History {
			_, r.err = store.SecretMessages(ctx, id, op)
		}
		_, online, rev := store.SecretStatus()
		r.revision = rev
		if (online || store.SecretHasInbox()) && ctx.Err() == nil {
			chats, err := store.SecretAction(ctx, secretchat.List, 0, 0)
			r.chats = chats
			r.listed = err == nil || chats != nil
			// An incompatible conversation carries its own state. The remaining
			// chats are still usable.
			if err != nil && chats == nil && r.err == nil {
				r.err = err
			}
			for _, c := range chats {
				if model.SecretDialogID(c.ID) == r.dialog && c.Readable {
					var readErr error
					r.messages, readErr = store.SecretMessages(ctx, r.dialog, secretchat.Operation{})
					if drafts, ok := store.(privateDraftStore); ok && loadDraft && readErr == nil {
						var draftErr error
						r.draft, draftErr = drafts.SecretDraft(ctx, r.dialog)
						r.loadedDraft = draftErr == nil
					}
					r.readFailed = readErr != nil
					if r.err == nil {
						r.err = readErr
					}
				}
			}
		}
		results <- r
		invalidate()
	}()
}

func (p *secretPage) apply(r secretSnapshot) {
	p.cancel()
	p.cancel, p.results = nil, nil
	if p.page != nil && p.page.deletion.busy {
		// begin serializes private operations. The notice in the chat
		// reports any failure, including a failed history refresh.
		p.page.deletion.busy = false
		p.page.deletion.modal.Close()
	}
	p.revision = r.revision
	if r.err != nil {
		switch {
		case errors.Is(r.err, secretchat.ErrRequestsDisabled):
			p.problem = "disabled"
		case errors.Is(r.err, secretchat.ErrUnsupported):
			p.problem = "unsupported"
		case errors.Is(r.err, secretchat.ErrNotReady):
			p.problem = "negotiating"
		case errors.Is(r.err, security.ErrNotProtected):
			p.problem = "protect"
		default:
			p.problem = "failed"
		}
	} else if r.action != secretchat.List || r.op != secretchat.History {
		p.problem = ""
	}
	if r.action == secretchat.Retire && r.err == nil {
		p.clear()
		return
	}
	if r.action == secretchat.Start && r.dialog != 0 {
		p.chat.ID = r.dialog
		p.screen = "chat"
	}
	if !r.listed {
		return
	}
	found := false
	previous := make(map[int64]*secretDialog, len(p.dialogs))
	for _, d := range p.dialogs {
		previous[d.ID] = d
	}
	rows := make([]*secretDialog, 0, len(r.chats))
	for _, c := range r.chats {
		id := model.SecretDialogID(c.ID)
		if id == 0 {
			continue
		}
		d := previous[id]
		if d == nil {
			d = new(secretDialog)
		}
		d.Chat = model.Chat{ID: id, Pinned: c.Pinned, Kind: model.KindSecret, SecretPeer: c.Peer, Title: p.store.SecretPeerName(c.Peer), Unread: c.Unread}
		if c.LastDate > 0 {
			d.LastTime = time.Unix(c.LastDate, 0)
		}
		d.state = c
		d.state.Verification = secretchat.Verification{}
		rows = append(rows, d)
		if p.chat.ID != id {
			continue
		}
		found = true
		changed := p.state.State != c.State || p.state.Unsupported != c.Unsupported
		p.refresh = p.refresh || p.state.Stuck != c.Stuck || p.state.Kept != c.Kept
		p.chat, p.state = d.Chat, c
		// input runs before layout. A visible date from the previous
		// transcript must not send another receipt for the new snapshot.
		p.readThrough = 0
		if !c.Readable {
			p.closeHistory()
			if changed {
				p.screen = "chat"
				p.setup = nil
			}
		} else if !r.readFailed {
			if changed {
				p.screen = "chat"
			}
			if !reflect.DeepEqual(p.messages, r.messages) {
				p.refresh = true
			}
			p.messages = r.messages
			if r.loadedDraft && !p.draftLoaded {
				p.draftLoaded = true
				p.keptDraft = r.draft
				p.refresh = true
			}
		}
	}
	slices.SortStableFunc(rows, func(a, b *secretDialog) int {
		if a.Pinned != b.Pinned {
			if a.Pinned {
				return -1
			}
			return 1
		}
		return b.SortTime().Compare(a.SortTime())
	})
	// A cancelled first exchange can leave an empty protected database.
	// Keep its retirement action reachable until the user removes it.
	if len(rows) == 0 && p.provisioned {
		rows = append(rows, &secretDialog{Chat: model.Chat{Kind: model.KindSecret}, state: secretchat.Chat{State: secretchat.Closed}})
	}
	p.dialogs = rows
	if !found && p.chat.ID != 0 && r.err == nil {
		p.leave()
	}
}

func (p *secretPage) item(name string) *settingsItem {
	if p.items[name] == nil {
		p.items[name] = new(settingsItem)
	}
	return p.items[name]
}

// Keep choices in the same order as All Chats. A closing chat has already
// lost its history, and the storage retirement row has no peer at all.
func (p *secretPage) existingChats() []*secretDialog {
	var chats []*secretDialog
	if p.screen == "start" && p.chat.SecretPeer != 0 {
		for _, d := range p.dialogs {
			if d.SecretPeer == p.chat.SecretPeer && d.state.State != secretchat.Closed && d.state.State != secretchat.Closing {
				chats = append(chats, d)
			}
		}
	}
	return chats
}

func (p *secretPage) choice(d *secretDialog) *settingsItem {
	// A refresh can move the row between a press and a release.
	return p.item(strconv.Itoa(d.state.ID))
}

func (p *secretPage) protect(a *App) bool {
	if a.security == nil || a.security.manager == nil {
		p.problem = "failed"
		return false
	}
	if a.security.manager.State().Enabled {
		return true
	}
	p.setup = newSecurityView(a.security.manager, p.invalidate)
	p.screen = "setup"
	return false
}

func (p *secretPage) backToChat() {
	switch p.screen {
	case "setup":
		if p.setup.running {
			return
		}
		p.setup = nil
		if p.chat.ID == 0 {
			p.screen = "start"
		} else {
			p.screen = "chat"
		}
	case "key", "timer", "discard", "flush", "retire", "remove":
		p.screen = "chat"
	default:
		p.leave()
	}
}

func (p *secretPage) update(a *App, gtx layout.Context) bool {
	if p.store == nil {
		return false
	}
	available, online, revision := p.store.SecretStatus()
	if !available {
		if p.enabled {
			p.clear()
		}
		return false
	}
	if online && !p.online && p.problem == "failed" {
		p.problem = ""
		p.dirty = true
	}
	p.refresh = p.refresh || online != p.online
	p.enabled, p.online, p.provisioned = true, online, p.store.SecretHasInbox()
	select {
	case r := <-p.results:
		p.apply(r)
	default:
	}
	p.updateOpening(a, gtx)
	// A timer can close the viewer. Reconcile the snapshot before deciding
	// whether this frame should disable the conversation behind it.
	if p.inChat() && p.viewer != nil && p.viewer.open {
		p.prepare(a, gtx, a.catalog())
	}
	if p.viewer != nil && p.viewer.open {
		gtx = gtx.Disabled()
	}
	if p.screen == "" || p.inChat() {
		for _, d := range p.dialogs {
			if d.row.click.Clicked(gtx) {
				if a.chats != nil && a.chats.selection.active() {
					break
				}
				if p.chat.ID != d.ID || p.screen == "" {
					p.open(d.Chat, d.state, "chat")
				}
				break
			}
		}
	}
	if p.screen != "" && (!p.inChat() || !p.busy(a)) {
		if p.back.Clicked(gtx) || p.cancelButton.Clicked(gtx) {
			p.backToChat()
		}
		if ev, ok := gtx.Event(key.Filter{Name: key.NameEscape}); ok && ev.(key.Event).State == key.Press {
			if p.inChat() && p.page != nil && p.page.selectionCount() > 0 {
				p.page.clearSelection()
			} else if p.inChat() && p.page != nil && p.page.composer.draft(p.chat.ID).reply != nil {
				p.page.composer.draft(p.chat.ID).reply = nil
			} else {
				p.backToChat()
			}
		}
	}
	if p.screen == "setup" {
		p.setup.UpdateSettings(gtx)
		p.setup.FocusSetup(gtx)
		if !p.setup.running && p.setup.manager.State().Enabled {
			p.backToChat()
			p.dirty = true
		}
	}
	if p.screen != "" && p.screen != "setup" {
		p.input(a, gtx)
	}
	if p.results == nil && (online || p.provisioned) && (p.dirty || p.revision != revision) {
		p.begin(secretchat.List, secretchat.Operation{})
	}
	if p.screen == "" {
		return false
	}
	if p.inChat() {
		p.selectPage(a)
		return false
	}
	p.hideEffects()
	a.shownChat.Store(p.chat.ID)
	// Never hand the private selection to cloud history, previews or drafts.
	return true
}

// hasKey is whether there is a key to compare: that of a chat closed is gone.
func (p *secretPage) hasKey() bool { return p.state.Verification != (secretchat.Verification{}) }

func (p *secretPage) showKey() {
	if p.hasKey() {
		p.screen = "key"
	}
}

func (p *secretPage) input(a *App, gtx layout.Context) {
	if p.again.Clicked(gtx) && p.online && p.results == nil {
		if p.chat.ID == 0 {
			p.problem = ""
			p.dirty = true
		} else {
			p.begin(secretchat.Retry, secretchat.Operation{})
		}
		return
	}
	if p.screen == "chat" && p.state.Readable {
		if p.page != nil && (p.page.header.Clicked(gtx) || p.page.headAvatar.Clicked(gtx)) {
			p.showProfile(a)
			return
		}
		if p.key.Clicked(gtx) || p.compare.Clicked(gtx) {
			p.showKey()
			return
		}
		if p.timer.Clicked(gtx) && p.state.Ready {
			p.screen = "timer"
			return
		}
		if p.readThrough > 0 && a.focused && !p.busy(a) && p.results == nil && p.online && p.problem == "" {
			ghost, ok := a.store.(model.GhostStore)
			if p.read.Clicked(gtx) || !ok || ghost.Ghost().SendRead {
				p.begin(secretchat.List, secretchat.Operation{Kind: secretchat.MarkRead, MaxDate: p.readThrough})
				p.readThrough = 0
			}
		}
		return
	}
	if p.results != nil {
		return
	}
	// Local histories can be opened even when a new chat cannot be created.
	for _, d := range p.existingChats() {
		if p.choice(d).click.Clicked(gtx) {
			p.open(d.Chat, d.state, "chat")
			return
		}
	}
	if !p.online && p.screen != "remove" && !(p.screen == "chat" && p.state.State == secretchat.Closed) {
		return
	}
	if p.screen == "timer" {
		for i, seconds := range secretTimers {
			if p.timerRows[i].Clicked(gtx) {
				if seconds != p.state.TTL {
					p.begin(secretchat.List, secretchat.Operation{Kind: secretchat.SetTTL, TTL: seconds})
				}
				p.screen = "chat"
				return
			}
		}
	}
	if p.screen == "chat" && p.menu.Clicked(gtx) {
		p.screen = "discard"
		return
	}
	if !p.confirm.Clicked(gtx) {
		return
	}
	switch p.screen {
	case "start":
		if p.protect(a) {
			p.begin(secretchat.Start, secretchat.Operation{})
		}
	case "chat":
		switch p.state.State {
		case secretchat.Invited:
			if p.protect(a) {
				p.begin(secretchat.Accept, secretchat.Operation{})
			}
		case secretchat.Closed:
			p.screen = "remove"
			if p.allClosed() {
				p.screen = "retire"
			}
		case secretchat.Requesting, secretchat.Accepting, secretchat.Closing:
			p.begin(secretchat.Retry, secretchat.Operation{})
		default:
			p.screen = "discard"
		}
	case "flush":
		p.begin(secretchat.List, secretchat.Operation{Kind: secretchat.ClearHistory})
		p.screen = "chat"
	case "discard", "remove":
		p.begin(secretchat.Discard, secretchat.Operation{})
		p.screen = "chat"
	case "retire":
		p.begin(secretchat.Retire, secretchat.Operation{})
	}
}

func (p *secretPage) expire(gtx layout.Context) {
	live := p.messages[:0]
	var next int64
	for _, m := range p.messages {
		if m.Expires > 0 {
			if m.Expires <= gtx.Now.Unix() {
				p.refresh = true
				continue
			}
			if next == 0 || m.Expires < next {
				next = m.Expires
			}
		}
		live = append(live, m)
	}
	clear(p.messages[len(live):])
	p.messages = live
	if next > 0 {
		gtx.Execute(op.InvalidateCmd{At: time.Unix(next, 0)})
	}
}

// allClosed is whether nothing needs the protected storage any more.
func (p *secretPage) allClosed() bool {
	for _, d := range p.dialogs {
		if d.state.State != secretchat.Closed || d.state.Kept {
			return false
		}
	}
	return p.provisioned
}

func (p *secretPage) togglePin() {
	action := secretchat.Pin
	if p.chat.Pinned {
		action = secretchat.Unpin
	}
	p.begin(action, secretchat.Operation{})
}
