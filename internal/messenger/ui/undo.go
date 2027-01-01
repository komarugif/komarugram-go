// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"errors"
	"image"
	"math"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"gio-mw/token"

	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/widget"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

// undoDuration is how long what was done can be undone: kUndoDuration of
// Telegram Desktop.
const undoDuration = 5 * time.Second

// undoTimeout bounds what an action put off, or its undoing, asks of Telegram.
const undoTimeout = time.Minute

// undoAction is something done that a toast offers to undo.
type undoAction struct {
	text string
	// commit does what was put off until it can no longer be undone, away
	// from the window's goroutine: the window may be closed by then. nil for
	// what is done already. The toast counts the seconds to it.
	commit func(context.Context) error
	// committed is told on the window's goroutine what commit came to.
	committed func(error)
	// undo takes the action back, on the window's goroutine.
	undo func()
	// stands tells whether there is what to take back still; nil for always.
	stands func() bool
}

// undoOffer is an action shown; taken is set by the first of its ends, the
// commit or the undoing, which come from different goroutines.
type undoOffer struct {
	undoAction
	taken atomic.Bool
	timer *time.Timer
	// field is the field of the chat open when the action was offered, and
	// typed what it had: Ctrl+Z there is the toast's until it is typed in.
	field *widget.Editor
	typed string
}

// undoBar offers to undo the last action of the window, as Telegram Desktop's
// UndoToast: one at a time, the next one commits the one before. It is a toast
// over all the window shows, at the bottom of the page open, and other toasts
// show above it. A client that quits meanwhile does not do what was put off.
type undoBar struct {
	invalidate func()
	// tell shows what an action put off came to, when it failed.
	tell func(string)
	// editor is the field of the chat open, nil for none; held tells that the
	// window shows what has a Ctrl+Z of its own.
	editor  func() *widget.Editor
	held    func() bool
	plate   toast
	offered *undoOffer

	mu     sync.Mutex
	landed []func()
	closed bool
}

// offer shows what was done, l having the button's word.
func (u *undoBar) offer(act undoAction, l localization.Catalog) {
	u.settle()
	o := &undoOffer{undoAction: act}
	if u.editor != nil {
		if o.field = u.editor(); o.field != nil {
			o.typed = o.field.Text()
		}
	}
	u.offered = o
	u.plate.showUndo(act.text, l.T("undo.action"), act.commit != nil)
	if act.commit != nil {
		// Not the frames': a window that draws none, minimized or closed,
		// would never do it.
		o.timer = time.AfterFunc(undoDuration, func() { u.commit(o) })
	}
	u.redraw()
}

// settle ends the offer, doing at once what was put off.
func (u *undoBar) settle() {
	o := u.offered
	u.offered = nil
	u.plate.Hide()
	if o != nil && o.timer != nil && o.timer.Stop() {
		go u.commit(o)
	}
}

func (u *undoBar) commit(o *undoOffer) {
	if !o.taken.CompareAndSwap(false, true) {
		return
	}
	u.ask("commit an action", o.commit, o.committed)
}

// run does work away from the window's goroutine, and tells then there what
// it came to.
func (u *undoBar) run(where string, work func(context.Context) error, then func(error)) {
	go u.ask(where, work, then)
}

func (u *undoBar) ask(where string, work func(context.Context) error, then func(error)) {
	land := func(err error) {
		u.mu.Lock()
		if !u.closed && then != nil {
			u.landed = append(u.landed, func() { then(err) })
		}
		u.mu.Unlock()
		u.redraw()
	}
	defer crash.Recover(where, func(p *crash.Panic) { land(p) })
	ctx, cancel := context.WithTimeout(context.Background(), undoTimeout)
	defer cancel()
	land(work(ctx))
}

func (u *undoBar) redraw() {
	u.mu.Lock()
	closed := u.closed
	u.mu.Unlock()
	if !closed && u.invalidate != nil {
		u.invalidate()
	}
}

// close lets the window go. What was put off is still done in its time.
func (u *undoBar) close() {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.closed, u.landed = true, nil
}

// update takes the press of the button and what the requests came to.
func (u *undoBar) update(gtx layout.Context) {
	u.mu.Lock()
	landed := u.landed
	u.landed = nil
	u.mu.Unlock()
	for _, f := range landed {
		f()
	}
	o := u.offered
	if o == nil {
		return
	}
	if o.stands != nil && !o.stands() {
		u.settle()
		return
	}
	if u.plate.ActionClicked(gtx) || u.inField(gtx, o) {
		u.takeBack(gtx)
		return
	}
	if u.plate.Text() == "" || o.taken.Load() {
		u.offered = nil
		u.plate.Hide()
	}
}

// takeBack undoes what is offered.
func (u *undoBar) takeBack(gtx layout.Context) {
	o := u.offered
	u.offered = nil
	u.plate.Hide()
	if o.taken.CompareAndSwap(false, true) {
		if o.timer != nil {
			o.timer.Stop()
		}
		o.undo()
		gtx.Execute(op.InvalidateCmd{})
	}
}

// undoKey is Ctrl+Z, pressed in focus; nil for wherever nothing took it.
func undoKey(gtx layout.Context, focus event.Tag) bool {
	pressed := false
	for {
		ev, ok := gtx.Event(key.Filter{Focus: focus, Name: "Z", Required: key.ModShortcut})
		if !ok {
			return pressed
		}
		if e, ok := ev.(key.Event); ok && e.State == key.Press {
			pressed = true
		}
	}
}

// inField takes Ctrl+Z from the field of the chat open while it has nothing
// of its own to undo since o was offered, as Telegram Desktop's
// SetupUndoShortcut: the keyboard is there after most of what is undone.
func (u *undoBar) inField(gtx layout.Context, o *undoOffer) bool {
	if u.editor == nil || u.held != nil && u.held() {
		return false
	}
	e := u.editor()
	if e == nil || !gtx.Focused(e) {
		return false
	}
	if text := e.Text(); e == o.field && text != o.typed || e != o.field && text != "" {
		return false
	}
	return undoKey(gtx, e)
}

// shortcut takes Ctrl+Z where no field did: call it after the window's
// content, whose fields take theirs first.
func (u *undoBar) shortcut(gtx layout.Context) {
	if u.offered == nil || u.held != nil && u.held() {
		return
	}
	if undoKey(gtx, nil) {
		u.takeBack(gtx)
	}
}

// layout draws the toast at the bottom of area.
func (u *undoBar) layout(gtx layout.Context, area image.Rectangle, bd *blurBackdrop) {
	u.plate.bd = bd
	u.plate.Layout(gtx, area)
}

// height is what the toast takes from the bottom of its area, which the other
// toasts there leave to it.
func (u *undoBar) height() int { return u.plate.height }

// undoRing is what is left of the time to undo: a number of seconds in a
// ring that runs out, as Telegram Desktop's Undo button has it.
func undoRing(gtx layout.Context, left, total time.Duration, ink token.MatColor) layout.Dimensions {
	size := gtx.Dp(20)
	width := float32(gtx.Dp(1)) * 1.5
	share := min(1, max(0, float64(left)/float64(total)))
	if share > 0 {
		sweep := share * 2 * math.Pi
		arc(gtx, size, 0, width, -math.Pi/2-sweep, sweep, ink.AsNRGBA())
	}
	seconds := strconv.Itoa(int((left + time.Second - 1) / time.Second))
	dims := layout.Dimensions{Size: image.Pt(size, size)}
	gtx.Constraints = layout.Exact(dims.Size)
	layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Min = image.Point{}
		return label(gtx, seconds, token.TypestyleLabelSmall, ink, 1)
	})
	return dims
}

// chatTaken is a chat to clear, delete or leave, as was answered about it.
type chatTaken struct {
	chat   model.Chat
	plan   model.RemovalPlan
	choice model.RemovalChoice
}

// takeChats clears, deletes and leaves chats, once it can no longer be undone;
// they are gone from the window's lists at once.
func (a *App) takeChats(taken []chatTaken) {
	keeper, ok := a.store.(model.Withholder)
	if !ok || a.removal.store == nil || len(taken) == 0 {
		return
	}
	store, l := a.removal.store, a.catalog()
	taken = slices.Clone(taken)
	releases := make([]func(), len(taken))
	// What was begun in the fields of the chats deleted waits here: kept as a
	// draft, it would bring its chat back to the list.
	drafts := map[int64]*messageDraft{}
	for i := range taken {
		t := &taken[i]
		t.plan, releases[i] = keeper.WithholdRemoval(t.plan)
		if t.plan.Clear {
			continue
		}
		if a.history != nil && a.history.composer != nil {
			if d := a.history.composer.liftDraft(t.chat.ID); d != nil {
				drafts[t.chat.ID] = d
			}
		}
		if a.selected == t.chat.ID {
			a.leaveChat()
		}
	}
	release := func() {
		for _, f := range releases {
			f()
		}
	}
	done := 0
	a.undo.offer(undoAction{
		text: takenText(taken, l),
		commit: func(ctx context.Context) error {
			// Refused, the rest show again.
			defer release()
			for i, t := range taken {
				if err := store.RemoveChat(ctx, t.plan, t.choice); err != nil {
					return err
				}
				releases[i]()
				done++
			}
			return nil
		},
		committed: func(err error) {
			for _, t := range taken[:done] {
				a.chatTaken(t.chat, t.plan)
			}
			if err == nil {
				return
			}
			if len(taken) == 1 {
				a.chats.toast.Show(membershipError(err, taken[0].chat.Kind == model.KindChannel, a.catalog()))
				return
			}
			a.chats.toast.Show(a.catalog().Format("chat_selection.failed", map[string]string{"error": mediaErrorText(err)}))
		},
		undo: func() {
			release()
			for chat, d := range drafts {
				a.history.composer.putDraft(chat, d)
			}
		},
	}, l)
	a.window.Invalidate()
}

// takenText words what is done to the chats.
func takenText(taken []chatTaken, l localization.Catalog) string {
	if len(taken) > 1 {
		key := "undo.chats_deleted"
		if taken[0].plan.Clear {
			key = "undo.histories_cleared"
		}
		return l.Count(key, len(taken), nil)
	}
	t := taken[0]
	forAll := t.plan.OnlyForAll || t.plan.ForAll && t.choice.ForAll
	switch {
	case !t.plan.Clear && forAll && t.chat.Kind == model.KindChannel:
		return l.T("undo.channel_deleted")
	case !t.plan.Clear && forAll && t.chat.Kind == model.KindGroup:
		return l.T("undo.group_deleted")
	}
	return removalNotice(t.chat, t.plan, l)
}

// chatTaken follows a chat that is cleared, deleted or left by now.
func (a *App) chatTaken(c model.Chat, plan model.RemovalPlan) {
	if plan.Clear {
		if a.history != nil && a.history.chat == c.ID {
			a.history.forget()
		}
		return
	}
	if a.selected == c.ID {
		a.leaveChat()
	}
	if plan.Kind == model.KindChannel && a.history != nil && a.history.newsMembershipChanged != nil {
		a.history.newsMembershipChanged()
	}
}

// pinsKept is the order of the pinned chats, kept before some of them are
// unpinned or archived, for these to go back to their places.
type pinsKept struct {
	order []int64
	// back are the chats changed.
	back []int64
}

// restorePins pins the chats of k again, in the places they had.
func (a *App) restorePins(ctx context.Context, k pinsKept) error {
	store, ok := a.store.(model.ChatListActions)
	if !ok {
		return nil
	}
	pinned := model.PinnedOrder(a.folderDialogs())
	order := model.PinsRestored(pinned, k.order, k.back, a.pinLimit())
	if slices.Equal(order, pinned) {
		return nil
	}
	for _, id := range order {
		if slices.Contains(pinned, id) {
			continue
		}
		if err := store.PinChat(ctx, id, true); err != nil {
			return err
		}
	}
	if s, ok := a.store.(model.PinReorderer); ok && !slices.Equal(model.PinnedOrder(a.folderDialogs()), order) {
		return s.ReorderPinned(ctx, order)
	}
	return nil
}

// pinLimit is how many chats the account may pin, 0 for no limit.
func (a *App) pinLimit() int {
	if local, ok := a.store.(model.LocalPremiumSource); ok && local.LocalPinsEnabled() {
		return 0
	}
	if s, ok := a.store.(model.PremiumSource); ok {
		return s.Premium().Limit("dialogs_pinned_limit")
	}
	return 0
}

// pinnedOrder is the pinned chats, for a menu to keep before it changes them.
func (a *App) pinnedOrder() []int64 { return model.PinnedOrder(a.folderDialogs()) }

// chatsUnpinned offers to pin chats again, which were unpinned.
func (a *App) chatsUnpinned(k pinsKept) {
	if len(k.back) == 0 {
		return
	}
	l := a.catalog()
	a.undo.offer(undoAction{
		text: l.Count("undo.unpinned", len(k.back), nil),
		undo: func() {
			a.undo.run("pin chats again", func(ctx context.Context) error { return a.restorePins(ctx, k) }, a.undoFailed)
		},
	}, l)
}

// chatsArchived offers to bring chats back from the archive, to the places
// they had among the pinned too.
func (a *App) chatsArchived(k pinsKept) {
	store, ok := a.store.(model.ChatArchiveActions)
	if !ok || len(k.back) == 0 {
		return
	}
	l := a.catalog()
	text := l.T("chat_row.archived")
	if n := len(k.back); n > 1 {
		text = l.Count("undo.archived", n, nil)
	}
	a.undo.offer(undoAction{
		text: text,
		undo: func() {
			// Those brought back or gone meanwhile are let be.
			var ids []int64
			for _, c := range a.folderDialogs() {
				if c.Archived && slices.Contains(k.back, c.ID) {
					ids = append(ids, c.ID)
				}
			}
			if len(ids) == 0 {
				return
			}
			k := pinsKept{order: k.order, back: ids}
			a.undo.run("bring chats back from the archive", func(ctx context.Context) error {
				if batch, ok := store.(model.ChatArchiveBatch); ok {
					if err := batch.SetChatsArchived(ctx, ids, false); err != nil {
						return err
					}
				} else {
					for _, id := range ids {
						if err := store.SetChatArchived(ctx, id, false); err != nil {
							return err
						}
					}
				}
				return a.restorePins(ctx, k)
			}, a.undoFailed)
		},
	}, l)
}

// removeFolder removes f, and leaves the chats of it chosen, by remove once it
// can no longer be undone, as Telegram Desktop's RemoveFolderWithUndo; false
// where that cannot be put off.
func (a *App) removeFolder(f model.Folder, leave []int64, remove func(context.Context) error) bool {
	folders, ok := a.store.(model.FolderWithholder)
	if !ok {
		return false
	}
	releases := []func(){folders.WithholdFolder(f.ID)}
	if keeper, ok := a.store.(model.Withholder); ok {
		for _, id := range leave {
			_, release := keeper.WithholdRemoval(model.RemovalPlan{ChatID: id})
			releases = append(releases, release)
			if a.selected == id {
				a.leaveChat()
			}
		}
	}
	release := func() {
		for _, r := range releases {
			r()
		}
	}
	l, after := a.catalog(), a.afterFolderRemoval()
	a.undo.offer(undoAction{
		text: l.Format("undo.folder_removed", map[string]string{"folder": f.Title}),
		commit: func(ctx context.Context) error {
			// Refused, it shows again.
			defer release()
			return after(f.ID, remove(ctx))
		},
		committed: func(err error) {
			if err != nil {
				a.tellOver(folderActionError(err, a.catalog()))
			}
		},
		undo: release,
	}, l)
	return true
}

// chatField is the field of the chat open where the keyboard is after most
// actions: its message field, or the caption of the files to send; nil for
// none.
func (a *App) chatField() *widget.Editor {
	page := a.history
	if a.thread != nil {
		page = a.comments
	}
	if page == nil || page.composer == nil {
		return nil
	}
	c := page.composer
	if c.files.modal.Shown() {
		return &c.files.caption
	}
	if d := c.drafts[c.chat]; d != nil {
		return &d.editor
	}
	return nil
}

// viewerShown tells whether the viewer is over the window, whose editor of
// pictures has a Ctrl+Z of its own.
func (a *App) viewerShown() bool {
	return a.viewer != nil && a.viewer.open || a.boxViewer != nil || a.secrets.viewer != nil && a.secrets.viewer.open
}

// undoFailed tells that an action could not be taken back.
func (a *App) undoFailed(err error) {
	if err != nil {
		a.tellOver(a.catalog().Format("undo.failed", map[string]string{"error": mediaErrorText(err)}))
	}
}

// tellOver tells text where it is seen: in the info when it is open over the
// window, elsewhere as the list of chats does.
func (a *App) tellOver(text string) {
	if a.info != nil && a.info.visible {
		a.info.modal.Toast(text)
		return
	}
	a.chats.toast.Show(text)
}

// restrictionGiven is a ban or a restriction given to person, as they were.
type restrictionGiven struct {
	person  model.ChannelPerson
	applied model.GroupRestrictions
}

func (r restrictionGiven) ban() bool { return r.applied.Flags&model.RestrictView != 0 }

// restrictionsGiven offers to take back what was given to people of chat,
// where it can be; restored is told when it was.
func (a *App) restrictionsGiven(chat int64, given []restrictionGiven, restored func()) {
	store, ok := a.store.(model.RestrictionRestorer)
	given = slices.DeleteFunc(slices.Clone(given), func(r restrictionGiven) bool { return !r.person.Restorable(r.applied) })
	if !ok || len(given) == 0 {
		return
	}
	l := a.catalog()
	ban := given[0].ban()
	key := "undo.restrictions"
	if ban {
		key = "undo.ban"
	}
	a.undo.offer(undoAction{
		text: l.T(key),
		undo: func() {
			a.undo.run("take restrictions back", func(ctx context.Context) error {
				var failed error
				for _, r := range given {
					if err := store.RestoreRestrictions(ctx, chat, r.person, r.applied); err != nil {
						failed = err
					}
				}
				return failed
			}, func(err error) {
				if err == nil && restored != nil {
					restored()
				}
				switch {
				case err == nil && ban:
					// Telegram does not bring them back by itself.
					a.tellOver(a.catalog().T("undo.ban_lifted"))
				case errors.Is(err, model.ErrRestrictionsChanged):
					a.tellOver(a.catalog().T("undo.restrictions_changed"))
				default:
					a.undoFailed(err)
				}
			})
		},
	}, l)
}
