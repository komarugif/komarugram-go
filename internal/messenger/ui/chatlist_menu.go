// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"errors"
	"image"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"gio-mw/token"
	"gio-mw/wdk"

	"gioui.org/f32"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

// A right click on a chat of the list opens its menu, as Telegram Desktop's
// (window_peer_menu.cpp): pin it to the top of the list or unpin it, and
// mark it read when it has unread messages; a community shown as one chat
// can be shown apart (Ungroup), and a chat of one shown apart opens it. The
// chats a store pins are
// limited (dialogs_pinned_limit, which Premium raises): a pin over the limit
// is not asked of Telegram, the list tells the limit instead.

// chatRowAction is an item of the menu of a chat of the list.
type chatRowAction int

const (
	chatRowPin chatRowAction = iota
	chatRowUnpin
	chatRowRead
	// chatRowReadMentions and chatRowReadReactions read all of a kind, as the
	// menus of the buttons over the history do.
	chatRowReadMentions
	chatRowReadReactions
	chatRowUngroup
	chatRowCommunity
	chatRowFolderPin
	chatRowFolderUnpin
	chatRowAddFolder
	chatRowRemoveFolder
	chatRowArchive
	chatRowUnarchive
	chatRowBlock
	chatRowClear
	chatRowDelete
	chatRowLeave
	chatRowSelect
	chatRowUnread
	chatRowMute
	chatRowUnmute
	chatRowSelectAll
	chatRowDeselect
	chatRowMore
	chatRowActions
)

// iconPinChat is the thumbtack of the pin items.
var iconPinChat wdk.IconWidget = func(gtx layout.Context, color token.MatColor) layout.Dimensions {
	return drawPin(gtx, min(gtx.Constraints.Max.X, gtx.Constraints.Max.Y), color)
}

// chatRowMenu is the menu of a chat of the list, and what it asks of the
// store.
type chatRowMenu struct {
	menus     menuPreferences
	selection *chatSelection
	// store does what the menu offers; nil leaves the menu off.
	store        model.ChatListActions
	folderStore  model.FolderManager
	folderChoice chatFolderChoice
	folderSave   chan error
	folderNotice string
	// createFolder opens the editor on a new folder with chat in it, nil
	// where there is none.
	createFolder func(chat int64)
	archiveStore model.ChatArchiveActions
	archiveOn    func() bool
	archiveSave  chan error
	archiveMove  chatRowAction
	archivePins  pinsKept
	section      section
	// remover tells what of a chat can be taken away, and remove asks before
	// it is; blocker and block are the same of blocking its user.
	remover model.ChatRemover
	remove  func(chat model.Chat, clear bool)
	blocker model.Blocker
	block   func(chat model.Chat)
	// secrets are the secret chats, whose rows secretShown lists of the frame;
	// secret does what the menu asks of one.
	secrets     *secretPage
	secretShown []int64
	secret      *secretRemoval
	// marker reads the unread mentions and reactions, nil for a store without
	// them; calm is what the frame hides.
	marker model.UnreadMarker
	calm   calm
	// frozen is the account's, which changes nothing then.
	frozen *frozenView
	// premium tells the pin limit; nil skips the check.
	premium model.PremiumSource
	// invalidate redraws the window when a pin is answered.
	invalidate func()
	// pinnedOrder is the pinned chats now; unpinned and archived are told of
	// the chats changed, to offer to undo it. nil in a list without a window.
	pinnedOrder        func() []int64
	unpinned, archived func(pinsKept)
	// ungroup shows a community apart, openCommunity opens one; nil for a
	// store without communities.
	ungroup       func(community int64)
	openCommunity func(community int64)
	// all are the chats of the list before a community shown as one chat
	// took the place of its own: those a read of it marks read.
	all []model.Chat

	menu  contextMenu
	open  bool
	id    int64
	kind  model.ChatKind
	at    image.Point
	press f32.Point
	rect  image.Rectangle
	rows  map[int64]*byte
	holds map[int64]*menuPress
	touch *touchInput
	items [chatRowActions]surface
	area  byte
	// dismiss takes the presses around the open menu, and focus the keyboard
	// for its Escape on the frame after it opens.
	dismiss byte
	focus   bool
	// shown are the actions of the open menu.
	shown []chatRowAction
	// nest is the submenu of folders, of the item that adds to one; nested
	// says that it has room beside the menu, in window, where the list's rows
	// start at origin. folders are what it shows, folderRows and newFolder
	// its rows.
	nest           submenu
	nested         bool
	window, origin image.Point
	folders        []nestedFolder
	folderRows     map[int64]*surface
	newFolder      surface

	mu sync.Mutex
	// failed is what the last pin came to, for the list's toast, until it
	// is told.
	failed error
	// loose are the chats the last unpin took, for the list to offer to
	// undo it.
	loose *pinsKept
	// unread is what reading the mentions or the reactions came to, likewise.
	unread error
}

// row is the tag that takes the right clicks on the row of chat.
func (m *chatRowMenu) row(chat int64) *byte {
	if m.rows == nil {
		m.rows = map[int64]*byte{}
	}
	t := m.rows[chat]
	if t == nil {
		t = new(byte)
		m.rows[chat] = t
	}
	return t
}

// actions keeps folder pins separate from the main list's server or local pins.
func (m *chatRowMenu) actions(c model.Chat, sec section) []chatRowAction {
	if m.store == nil {
		return nil
	}
	if model.IsSecretDialog(c.ID) {
		return m.secretRowActions(c.ID)
	}
	var out []chatRowAction
	if sec.kind == sectionAll {
		if c.Pinned {
			out = append(out, chatRowUnpin)
		} else {
			out = append(out, chatRowPin)
		}
	}
	if m.archiveStore != nil && m.archiveOn != nil && m.archiveOn() && m.archiveSave == nil && c.Kind != model.KindSaved && c.Kind != model.KindCommunity {
		if c.Archived {
			out = append(out, chatRowUnarchive)
		} else {
			out = append(out, chatRowArchive)
		}
	}
	if m.folderStore != nil && (m.folderSave == nil || m.nest.open) && c.Kind != model.KindCommunity {
		var add, remove bool
		for _, f := range m.folderStore.Folders() {
			if f.ID == 0 {
				continue
			}
			if sec.kind == sectionArchive {
				f = f.ForArchive()
			}
			// The submenu shows the folders the chat is in too.
			add = add || m.nested
			if !f.Contains(c) {
				add = true
				continue
			}
			if f.ID == sec.folder {
				if slices.Contains(f.Pinned, c.ID) {
					out = append(out, chatRowFolderUnpin)
				} else {
					out = append(out, chatRowFolderPin)
				}
			}
			remove = remove || f.CanRemoveChat(c)
		}
		if add {
			out = append(out, chatRowAddFolder)
		}
		// The submenu takes the chat out of a folder too: the item is for the
		// dialog, or for who hid the one with the submenu.
		if remove && (!m.nested || slices.Contains(m.menus.layout(menuChatRow).Hidden, chatRowActionID(chatRowAddFolder))) {
			out = append(out, chatRowRemoveFolder)
		}
	}
	if c.Unread > 0 {
		out = append(out, chatRowRead)
	}
	if m.marker != nil {
		// What the settings hide is not offered either.
		if c.UnreadMentions > 0 && m.calm&calmMentions == 0 {
			out = append(out, chatRowReadMentions)
		}
		if c.UnreadReactions > 0 && m.calm&calmReactions == 0 {
			out = append(out, chatRowReadReactions)
		}
	}
	if c.Kind == model.KindCommunity && c.Collapsed && m.ungroup != nil {
		out = append(out, chatRowUngroup)
	}
	if c.Community != 0 && c.Kind != model.KindCommunity && m.openCommunity != nil {
		out = append(out, chatRowCommunity)
	}
	if m.selection != nil && sec.kind != sectionSearch && selectableChat(c) {
		out = append(out, chatRowSelect)
	}
	return arrangeMenu(m.menus, menuChatRow, append(out, m.removals(c)...), chatRowActionID)
}

// removals are the items that block c's user, clear its history, delete it and
// leave it, in Telegram Desktop's order: the list offers to block only users
// who are no contacts.
func (m *chatRowMenu) removals(c model.Chat) []chatRowAction {
	if c.Kind == model.KindCommunity || m.frozen.Frozen() {
		return nil
	}
	var out []chatRowAction
	if m.blocker != nil && m.block != nil {
		if r := m.blocker.BlockRights(c.ID); r.Can && !r.Contact {
			out = append(out, chatRowBlock)
		}
	}
	if m.remover == nil || m.remove == nil {
		return out
	}
	can := m.remover.Removals(c.ID)
	if can.Clear {
		out = append(out, chatRowClear)
	}
	if can.Delete {
		out = append(out, chatRowDelete)
	}
	if can.Leave {
		out = append(out, chatRowLeave)
	}
	return out
}

// label names a in the menu of c.
func (m *chatRowMenu) label(a chatRowAction, l localization.Catalog) string {
	if d := m.secrets.dialog(m.id); d != nil {
		switch a {
		case chatRowClear:
			return l.T("secret_chat.flush")
		case chatRowDelete:
			return l.T(secretDeleteKey(d.state.State))
		}
	}
	switch a {
	case chatRowBlock:
		return blockLabel(m.blocker.BlockRights(m.id), l)
	case chatRowDelete, chatRowLeave:
		return removalLabel(m.kind, a == chatRowLeave, l)
	}
	return chatRowLabel(a, l)
}

func chatRowLabel(a chatRowAction, l localization.Catalog) string {
	switch a {
	case chatRowSelect:
		return l.T("chat_row.select")
	case chatRowUnread:
		return l.T("chat_row.unread")
	case chatRowMute:
		return l.T("composer.mute")
	case chatRowUnmute:
		return l.T("composer.unmute")
	case chatRowSelectAll:
		return l.T("field.select_all")
	case chatRowDeselect:
		return l.T("menu.clear_selection")
	case chatRowMore:
		return l.T("chat_menu.more")
	case chatRowDelete:
		return l.T("menu.delete_selected")
	case chatRowBlock:
		return l.T("chat_selection.block")
	case chatRowFolderPin:
		return l.T("chat_row.folder_pin")
	case chatRowFolderUnpin:
		return l.T("chat_row.folder_unpin")
	case chatRowAddFolder:
		return l.T("chat_row.folder_add")
	case chatRowRemoveFolder:
		return l.T("chat_row.folder_remove")
	case chatRowArchive:
		return l.T("chat_row.archive")
	case chatRowUnarchive:
		return l.T("chat_row.unarchive")
	case chatRowPin:
		return l.T("chat_row.pin")
	case chatRowUnpin:
		return l.T("chat_row.unpin")
	case chatRowUngroup:
		return l.T("chat_row.ungroup")
	case chatRowCommunity:
		return l.T("chat_row.community")
	case chatRowClear:
		return l.T("removal.clear")
	case chatRowReadMentions:
		return l.T("marks.read_mentions")
	case chatRowReadReactions:
		return l.T("marks.read_reactions")
	}
	return l.T("chat_row.read")
}

func chatRowIcon(a chatRowAction) wdk.IconWidget {
	switch a {
	case chatRowSelect, chatRowSelectAll:
		return iconSelect
	case chatRowDeselect:
		return iconClear
	case chatRowMore:
		return iconMore
	case chatRowMute:
		return iconNotificationsOff
	case chatRowUnmute:
		return iconNotificationsOn
	case chatRowUnread:
		return iconMarkUnread
	case chatRowAddFolder, chatRowRemoveFolder:
		return iconFolder
	case chatRowArchive:
		return iconArchive
	case chatRowUnarchive:
		return iconUnarchive
	case chatRowRead:
		return iconRead
	case chatRowReadMentions:
		return iconMention
	case chatRowReadReactions:
		return iconHeart
	case chatRowUngroup:
		return iconUngroup
	case chatRowCommunity:
		return iconKindCommunity
	case chatRowBlock:
		return iconBlock
	case chatRowClear:
		return iconClearHistory
	case chatRowDelete:
		return iconDelete
	case chatRowLeave:
		return iconLogOut
	}
	return iconPinChat
}

// show opens the menu of chat id where it was pressed, if it has one.
func (m *chatRowMenu) show(gtx layout.Context, sec section, chats []model.Chat, id int64) {
	c, ok := m.find(chats, id)
	if !ok || m.folderChoice.modal.Shown() {
		return
	}
	at := image.Pt(int(m.press.X), int(m.press.Y))
	if m.nested = m.hasRoom(gtx, at); len(m.actions(c, sec)) == 0 {
		return
	}
	m.open, m.id, m.kind, m.focus, m.section = true, id, c.Kind, true, sec
	m.menu, m.nest, m.at = contextMenu{}, submenu{}, at
	gtx.Execute(op.InvalidateCmd{})
}

// update opens the menu on a right click or a held finger and does what its items are
// clicked for. chats are the list, whose chat the menu is about.
func (m *chatRowMenu) update(gtx layout.Context, sec section, chats []model.Chat, shown []int64, toast *toast, l localization.Catalog) {
	if m.store == nil {
		return
	}
	m.calm = calmOf(gtx)
	m.tell(toast, l)
	m.folderResult(toast, l)
	m.archiveResult(toast, l)
	if (m.open || m.folderChoice.modal.Shown()) && m.section != sec {
		m.close()
	}

	// Where the right click was, in the list, and on which chat.
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: &m.area, Kinds: pointer.Press})
		if !ok {
			break
		}
		if e, ok := ev.(pointer.Event); ok {
			m.press = e.Position
			m.touch.press(e)
		}
	}
	for _, id := range slices.Concat(shown, m.secretShown) {
		for {
			if _, ok := menuHold(&m.holds, id).Update(gtx, m.row(id)); !ok {
				break
			}
			if s := m.selection; s != nil && s.active() {
				s.showMenu(m, l, true)
				s.menu.at = m.origin.Add(m.press.Round())
				gtx.Execute(op.InvalidateCmd{})
				continue
			}
			m.show(gtx, sec, chats, id)
		}
	}
	if m.folderChoice.modal.Shown() {
		m.folderChoice.update(gtx, m, chats, toast, l)
		return
	}
	if !m.open {
		return
	}
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: &m.dismiss, Kinds: pointer.Press}, key.FocusFilter{Target: &m.dismiss}, key.Filter{Focus: &m.dismiss, Name: key.NameEscape})
		if !ok {
			break
		}
		switch e := ev.(type) {
		case pointer.Event:
			m.open = false
		case key.Event:
			if e.State == key.Press && !m.nest.dismiss() {
				m.open = false
			}
		}
	}
	c, ok := m.find(chats, m.id)
	if !ok || !m.open {
		m.open = false
		return
	}
	if m.nested = m.hasRoom(gtx, m.at); !m.nested {
		m.nest.open = false
	}
	m.shown = m.actions(c, sec)
	if len(m.shown) == 0 {
		m.open = false
		return
	}
	if m.updateFolders(gtx, c, toast, l); !m.open {
		return
	}
	for _, a := range m.shown {
		if !m.items[a].Clicked(gtx) {
			continue
		}
		if m.nests(a) {
			m.nest.show(int(a))
			continue
		}
		m.open = false
		if model.IsSecretDialog(c.ID) {
			if a == chatRowPin || a == chatRowUnpin {
				m.secret.pin(c.ID, a == chatRowPin)
			} else {
				m.secret.open(c.ID, a == chatRowClear)
			}
			continue
		}
		switch a {
		case chatRowSelect:
			m.selection.toggle(c.ID, false)
			gtx.Execute(op.InvalidateCmd{})
		case chatRowFolderPin, chatRowFolderUnpin:
			for _, f := range m.folderStore.Folders() {
				if f.ID == sec.folder {
					change := model.FolderPinChat
					if a == chatRowFolderUnpin {
						change = model.FolderUnpinChat
					}
					m.changeFolder(f, c, change, toast, l)
					break
				}
			}
		case chatRowAddFolder, chatRowRemoveFolder:
			if m.folderSave == nil {
				m.folderChoice.open(c, a, m.folderStore.Folders(), sec.kind == sectionArchive)
			}
		case chatRowPin, chatRowUnpin:
			m.pin(c, a == chatRowPin, chats, toast, l)
		case chatRowArchive, chatRowUnarchive:
			m.moveArchive(c.ID, a)
		case chatRowRead:
			if c.Kind != model.KindCommunity {
				m.store.MarkChatRead(c.ID)
				break
			}
			// Every chat of it, as Telegram Desktop marks a community read.
			for _, member := range model.CommunityMembers(m.all, c.ID) {
				if member.Unread > 0 {
					m.store.MarkChatRead(member.ID)
				}
			}
		case chatRowBlock:
			m.block(c)
		case chatRowClear, chatRowDelete, chatRowLeave:
			m.remove(c, a == chatRowClear)
		case chatRowReadMentions:
			m.readMarks(c, model.UnreadMentions)
		case chatRowReadReactions:
			m.readMarks(c, model.UnreadReactions)
		case chatRowUngroup:
			m.ungroup(c.ID)
		case chatRowCommunity:
			m.openCommunity(c.Community)
		}
	}
}

// readMarks marks all of kind in c read, or in every chat of a community shown
// as one, in the background.
func (m *chatRowMenu) readMarks(c model.Chat, kind model.UnreadMark) {
	chats := []model.Chat{c}
	if c.Kind == model.KindCommunity {
		chats = model.CommunityMembers(m.all, c.ID)
	}
	var ids []int64
	for _, c := range chats {
		if c.Marks(kind) > 0 {
			ids = append(ids, c.ID)
		}
	}
	marker, invalidate := m.marker, m.invalidate
	done := func(err error) {
		m.mu.Lock()
		m.unread = err
		m.mu.Unlock()
		if invalidate != nil {
			invalidate()
		}
	}
	go func() {
		defer crash.Recover("read marks", func(p *crash.Panic) { done(p) })
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		var failed error
		for _, id := range ids {
			failed = errors.Join(failed, marker.ReadMarked(ctx, id, kind))
		}
		done(failed)
	}()
}

func (m *chatRowMenu) moveArchive(chat int64, action chatRowAction) {
	result := make(chan error, 1)
	m.archiveSave, m.archiveMove, m.archivePins = result, action, m.keepPins([]int64{chat})
	store, invalidate := m.archiveStore, m.invalidate
	go func() {
		if invalidate != nil {
			defer invalidate()
		}
		defer crash.Recover("move chat archive", func(p *crash.Panic) { result <- p })
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		result <- store.SetChatArchived(ctx, chat, action == chatRowArchive)
	}()
}

func (m *chatRowMenu) archiveResult(toast *toast, l localization.Catalog) {
	select {
	case err := <-m.archiveSave:
		m.archiveSave = nil
		key := "chat_row.archived"
		if err != nil {
			key = "chat_row.archive_failed"
		} else if m.archiveMove == chatRowUnarchive {
			key = "chat_row.unarchived"
		} else if m.archived != nil {
			m.archived(m.archivePins)
			return
		}
		toast.Show(l.T(key))
	default:
	}
}

func chatByID(chats []model.Chat, id int64) (model.Chat, bool) {
	for _, c := range chats {
		if c.ID == id {
			return c, true
		}
	}
	return model.Chat{}, false
}

// pin pins or unpins c: past the limit the toast tells so, and otherwise the
// store is asked in the background.
func (m *chatRowMenu) pin(c model.Chat, pin bool, chats []model.Chat, toast *toast, l localization.Catalog) {
	local := false
	if source, ok := m.store.(model.LocalPremiumSource); ok {
		local = source.LocalPinsEnabled()
	}
	if pin && m.premium != nil && !local {
		p := m.premium.Premium()
		if limit := p.Limit("dialogs_pinned_limit"); limit > 0 && model.PinnedCount(chats) >= limit {
			toast.Show(pinLimitText(p, limit, l))
			return
		}
	}
	kept := m.keepPins([]int64{c.ID})
	go func() {
		defer crash.Recover("pin chat", func(e *crash.Panic) {
			m.mu.Lock()
			m.failed = e
			m.mu.Unlock()
			if m.invalidate != nil {
				m.invalidate()
			}
		})
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		err := m.store.PinChat(ctx, c.ID, pin)
		m.mu.Lock()
		m.failed = err
		if err == nil && !pin {
			m.loose = &kept
		}
		m.mu.Unlock()
		if m.invalidate != nil {
			m.invalidate()
		}
	}()
}

// keepPins is the order of the pinned chats before the chats of ids are
// unpinned or archived.
func (m *chatRowMenu) keepPins(ids []int64) pinsKept {
	k := pinsKept{back: ids}
	if m.pinnedOrder != nil {
		k.order = m.pinnedOrder()
	}
	return k
}

// pinLimitText tells the limit of pins, and what Premium would make it.
func pinLimitText(p model.Premium, limit int, l localization.Catalog) string {
	key := "chat_row.pin_limit"
	more := p
	more.Active = true
	if upper := more.Limit("dialogs_pinned_limit"); !p.Active && upper > limit {
		key = "chat_row.pin_limit_pro"
		return strings.NewReplacer("{limit}", strconv.Itoa(limit), "{premium}", strconv.Itoa(upper)).Replace(l.T(key))
	}
	return strings.NewReplacer("{limit}", strconv.Itoa(limit)).Replace(l.T(key))
}

// tell shows in the toast what the last pin came to, if it failed.
func (m *chatRowMenu) tell(toast *toast, l localization.Catalog) {
	m.mu.Lock()
	err, unread, loose := m.failed, m.unread, m.loose
	m.failed, m.unread, m.loose = nil, nil, nil
	m.mu.Unlock()
	if loose != nil && m.unpinned != nil {
		m.unpinned(*loose)
	}
	if unread != nil {
		toast.Show(l.T("marks.read_failed") + ": " + mediaErrorText(unread))
	}
	switch {
	case err == nil:
	case errors.Is(err, model.ErrPinnedTooMuch):
		limit := 0
		var p model.Premium
		if m.premium != nil {
			p = m.premium.Premium()
			limit = p.Limit("dialogs_pinned_limit")
		}
		toast.Show(pinLimitText(p, limit, l))
	default:
		toast.Show(l.T("chat_row.pin_failed"))
	}
}

// areaOp makes the list take presses for their position; they go on to the
// rows under it. It is laid out over them.
func (m *chatRowMenu) areaOp(gtx layout.Context) {
	if m.store == nil {
		return
	}
	defer pointer.PassOp{}.Push(gtx.Ops).Pop()
	defer clip.Rect{Max: gtx.Constraints.Max}.Push(gtx.Ops).Pop()
	event.Op(gtx.Ops, &m.area)
}

// rowOp makes the row of chat, of size, take right clicks.
func (m *chatRowMenu) rowOp(gtx layout.Context, chat int64, size image.Point) {
	if m.store == nil {
		return
	}
	defer pointer.PassOp{}.Push(gtx.Ops).Pop()
	defer clip.Rect{Max: size}.Push(gtx.Ops).Pop()
	event.Op(gtx.Ops, m.row(chat))
}

// layout draws the menu over the window of size, in which the rows the menu
// is of start at origin, while it is open or closing.
func (m *chatRowMenu) layout(gtx layout.Context, origin image.Point, bd *blurBackdrop, l localization.Catalog) {
	if m.store == nil {
		return
	}
	size := gtx.Constraints.Max
	m.window, m.origin = size, origin
	if m.open {
		// Clicks around the menu close it, and take nothing else.
		area := clip.Rect{Max: size}.Push(gtx.Ops)
		event.Op(gtx.Ops, &m.dismiss)
		area.Pop()
		if m.focus {
			gtx.Execute(key.FocusCmd{Tag: &m.dismiss})
			m.focus = false
		}
	} else {
		defer pointer.PassOp{}.Push(gtx.Ops).Pop()
	}
	actions := m.shown
	if len(actions) == 0 {
		return
	}
	h := 2*gtx.Dp(menuPadding) + len(actions)*gtx.Dp(menuItemHeight)
	rect, corner := m.menu.Place(gtx, m.at.Add(origin), size, image.Pt(gtx.Dp(menuWidth), h))
	m.rect = rect
	radius := gtx.Dp(12)
	m.menu.holder = &m.dismiss
	m.menu.keys.Nested = m.nestedItem
	m.menu.LayoutItems(gtx, m.open, m.rect, corner, radius, func(gtx layout.Context) layout.Dimensions {
		sc := scheme(gtx)
		menuSize := gtx.Constraints.Max
		defer clip.UniformRRect(image.Rectangle{Max: menuSize}, radius).Push(gtx.Ops).Pop()
		overlayFill(gtx, bd, menuSize, m.menu.bounds.Min, sc.SurfaceContainerHigh, radius)
		// The menu takes its own clicks from the dismissing area under it.
		event.Op(gtx.Ops, &m.menu)
		y := gtx.Dp(menuPadding)
		for _, a := range actions {
			height := gtx.Dp(menuItemHeight)
			text := m.label(a, l)
			content, iconColor := sc.Surface.OnColor, sc.SurfaceVariant.OnColor
			if a == chatRowDelete || a == chatRowLeave {
				content, iconColor = sc.Error.Color, sc.Error.Color
			}
			inRect(gtx, image.Rect(0, y, menuSize.X, y+height), func(gtx layout.Context) layout.Dimensions {
				row := gtx.Constraints.Max
				style := surfaceStyle{background: content.SetOpacity(0), content: content, button: text}
				if m.nest.open && m.nest.row == int(a) && !m.items[a].click.Hovered() {
					style.background = content.SetOpacity(token.OpacityLevel2)
				}
				return m.items[a].Layout(gtx, row, style, func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Left: 16, Right: 16}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						gtx.Constraints.Min.Y = row.Y
						return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								px := gtx.Dp(20)
								return exact(gtx, image.Pt(px, px), func(gtx layout.Context) layout.Dimensions {
									return chatRowIcon(a)(gtx, iconColor)
								})
							}),
							layout.Rigid(layout.Spacer{Width: 12}.Layout),
							layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
								return layout.W.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
									gtx.Constraints.Min = image.Point{}
									return label(gtx, text, token.TypestyleBodyMedium, content, 1)
								})
							}),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								if !m.nests(a) {
									return layout.Dimensions{}
								}
								return submenuArrow(gtx, iconColor)
							}),
						)
					})
				})
			})
			y += height
		}
		return layout.Dimensions{Size: menuSize}
	})
	m.layoutFolders(gtx, bd, l)
}
