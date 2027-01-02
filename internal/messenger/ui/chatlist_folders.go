// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"errors"
	"image"
	"slices"
	"time"

	"gio-mw/token"
	"gio-mw/widget/scroll"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/widget"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

// folderChoiceRow is the height of a folder in the dialog.
const folderChoiceRow = 48

// chatFolderChoice belongs to the row which opened it, including when that
// chat is different from the conversation currently open.
type chatFolderChoice struct {
	modal     modal
	action    chatRowAction
	chat      model.Chat
	selection []model.Chat
	folders   []model.Folder
	list      scroll.List
	rows      map[int64]*surface
	cancel    surface
}

func (p *chatFolderChoice) open(chat model.Chat, action chatRowAction, folders []model.Folder, archive bool) {
	p.selection = nil
	p.chat, p.action = chat, action
	p.show(folders, archive)
}

func (p *chatFolderChoice) openSelection(chats []model.Chat, folders []model.Folder, archive bool) {
	p.selection, p.action = chats, chatRowAddFolder
	p.show(folders, archive)
}

func (p *chatFolderChoice) show(folders []model.Folder, archive bool) {
	p.list = scroll.List{List: layout.List{Axis: layout.Vertical}}
	p.rows = make(map[int64]*surface)
	p.refresh(folders, archive)
	if len(p.folders) > 0 {
		p.modal.Open()
	}
}

func (p *chatFolderChoice) refresh(folders []model.Folder, archive bool) {
	p.folders = p.folders[:0]
	for _, f := range folders {
		if f.ID == 0 {
			continue
		}
		rules := f
		if archive {
			rules = rules.ForArchive()
		}
		if len(p.selection) > 0 {
			if slices.ContainsFunc(p.selection, func(c model.Chat) bool { return !rules.Contains(c) }) {
				p.folders = append(p.folders, f)
			}
		} else if p.action == chatRowAddFolder && !rules.Contains(p.chat) || p.action == chatRowRemoveFolder && rules.CanRemoveChat(p.chat) {
			p.folders = append(p.folders, f)
		}
	}
}

func (p *chatFolderChoice) update(gtx layout.Context, m *chatRowMenu, chats []model.Chat, t *toast, l localization.Catalog) {
	if p.modal.closing {
		return
	}
	c, ok := chatByID(chats, p.chat.ID)
	if len(p.selection) > 0 {
		ok = m.selection != nil && len(m.selection.ids) == len(p.selection) &&
			!slices.ContainsFunc(p.selection, func(c model.Chat) bool { return !m.selection.ids[c.ID] })
	}
	if !ok || p.cancel.Clicked(gtx) {
		p.modal.Close()
		return
	}
	p.chat = c
	// Resolve clicks against the IDs and definitions that were actually shown.
	for _, f := range p.folders {
		if row := p.rows[f.ID]; row != nil && row.Clicked(gtx) {
			change := model.FolderAddChat
			if p.action == chatRowRemoveFolder {
				change = model.FolderRemoveChat
			}
			if len(p.selection) > 0 {
				m.selection.changeFolder(m, f, change)
			} else {
				m.changeFolder(f, c, change, t, l)
			}
			p.modal.Close()
			return
		}
	}
	p.refresh(m.folderStore.Folders(), m.section.kind == sectionArchive)
	if len(p.folders) == 0 {
		p.modal.Close()
	}
}

func (p *chatFolderChoice) layout(gtx layout.Context, l localization.Catalog) {
	if !p.modal.Shown() {
		return
	}
	shown := p.modal.Layout(gtx, false, func(gtx layout.Context) layout.Dimensions {
		// What the title and the button take, and the card around them.
		around := gtx.Dp(180)
		rows := min(len(p.folders)*gtx.Dp(folderChoiceRow), max(gtx.Dp(folderChoiceRow), min(gtx.Constraints.Max.Y, gtx.Dp(560))-around))
		gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(420))
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		return p.modal.Card(gtx, func(gtx layout.Context) layout.Dimensions {
			sc := scheme(gtx)
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return label(gtx, chatRowLabel(p.action, l), token.TypestyleTitleLarge, sc.Surface.OnColor, 1)
				}),
				vspace(4),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					title := l.ChatTitle(p.chat)
					if len(p.selection) > 0 {
						title = l.Count("chat_selection.selected", len(p.selection), nil)
					}
					return label(gtx, title, token.TypestyleBodyMedium, sc.SurfaceVariant.OnColor, 1)
				}),
				vspace(12),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints = layout.Exact(image.Pt(gtx.Constraints.Max.X, rows))
					return p.list.Layout(gtx, len(p.folders), func(gtx layout.Context, i int) layout.Dimensions {
						return p.row(gtx, &p.folders[i])
					})
				}),
				vspace(12),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.E.Layout(gtx, func(gtx layout.Context) layout.Dimensions { return textButton(gtx, &p.cancel, l.T("account.cancel")) })
				}))
		}, defaultCardPadding)
	})
	if !shown {
		p.clear()
	}
}

// row draws a folder of the list, as the rows of the other dialogs with a
// list: rounded, a click on it chooses.
func (p *chatFolderChoice) row(gtx layout.Context, f *model.Folder) layout.Dimensions {
	r := p.rows[f.ID]
	if r == nil {
		r = new(surface)
		p.rows[f.ID] = r
	}
	sc := scheme(gtx)
	size := image.Pt(gtx.Constraints.Max.X, gtx.Dp(folderChoiceRow))
	style := surfaceStyle{radius: gtx.Dp(10), background: sc.Surface.OnColor.SetOpacity(0), content: sc.Surface.OnColor, button: f.Title}
	return r.Layout(gtx, size, style, func(gtx layout.Context) layout.Dimensions {
		pad, icon := gtx.Dp(12), gtx.Dp(24)
		offset(gtx, image.Pt(pad, (size.Y-icon)/2), func(gtx layout.Context) layout.Dimensions {
			return exact(gtx, image.Pt(icon, icon), func(gtx layout.Context) layout.Dimensions {
				return folderIcon(*f)(gtx, sc.SurfaceVariant.OnColor)
			})
		})
		x := 2*pad + icon
		inRect(gtx, image.Rect(x, 0, max(x, size.X-pad), size.Y), func(gtx layout.Context) layout.Dimensions {
			return layout.W.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Min = image.Point{}
				return folderTitleLabel(gtx, f.Title, f, token.TypestyleBodyLarge, sc.Surface.OnColor)
			})
		})
		return layout.Dimensions{Size: size}
	})
}

func (p *chatFolderChoice) clear() {
	p.modal.Hide()
	p.chat = model.Chat{}
	p.selection = nil
	p.folders = nil
	p.rows = nil
}

// nests reports whether a opens the submenu of folders, as Telegram Desktop's
// Add to folder: one for all of them, those the chat is in checked, where a
// click adds the chat or takes it out. Without room for it the items that add
// and that remove open the dialog of chatFolderChoice.
func (m *chatRowMenu) nests(a chatRowAction) bool { return m.nested && a == chatRowAddFolder }

// nestedItem is nests of the item clicked with c.
func (m *chatRowMenu) nestedItem(c *widget.Clickable) bool {
	return m.nested && c == &m.items[chatRowAddFolder].click
}

// hasRoom reports whether the menu opened at has room for a submenu beside it.
func (m *chatRowMenu) hasRoom(gtx layout.Context, at image.Point) bool {
	width := gtx.Dp(menuWidth)
	parent, _ := new(contextMenu).Place(gtx, at.Add(m.origin), m.window, image.Pt(width, 0))
	_, ok := submenuSide(gtx, parent, width, m.window)
	return ok
}

// nestedFolders are the folders of the submenu for c.
func (m *chatRowMenu) nestedFolders(c model.Chat) (folders []nestedFolder) {
	for _, f := range m.folderStore.Folders() {
		if f.ID == 0 {
			continue
		}
		rules := f
		if m.section.kind == sectionArchive {
			rules = rules.ForArchive()
		}
		folders = append(folders, nestedFolder{Folder: f, in: rules.Contains(c), removable: rules.CanRemoveChat(c)})
	}
	return folders
}

type nestedFolder struct {
	model.Folder
	// in tells that the chat is in the folder; removable, that it can be
	// taken out: not the last one of a folder without rules.
	in, removable bool
}

// canCreateFolder reports whether the submenu offers a new folder: within the
// account's limit, as Telegram Desktop.
func (m *chatRowMenu) canCreateFolder() bool {
	if m.createFolder == nil {
		return false
	}
	if m.premium == nil {
		return true
	}
	limit := m.premium.Premium().Limit("dialog_filters_limit")
	return limit <= 0 || len(m.folderStore.Folders())-1 < limit
}

// updateFolders opens and closes the submenu of folders as the pointer goes
// over the menu, and does what its rows are clicked for. With Shift or Ctrl
// the menus stay open, for another folder, as Telegram Desktop's.
func (m *chatRowMenu) updateFolders(gtx layout.Context, c model.Chat, t *toast, l localization.Catalog) {
	rowAt := func(at image.Point) int {
		top := m.rect.Min.Y + gtx.Dp(menuPadding)
		i := (at.Y - top) / gtx.Dp(menuItemHeight)
		if !at.In(m.rect) || at.Y < top || i >= len(m.shown) {
			return -1
		}
		return int(m.shown[i])
	}
	m.nest.follow(gtx, rowAt, func(row int) bool { return m.nests(chatRowAction(row)) })
	if !m.nest.open {
		return
	}
	m.folders = m.nestedFolders(c)
	if len(m.folders) == 0 {
		m.nest.open = false
		return
	}
	if m.newFolder.Clicked(gtx) && m.canCreateFolder() {
		m.open = false
		m.createFolder(c.ID)
		return
	}
	for _, f := range m.folders {
		row := m.folderRow(f.ID)
		click, ok := row.click.Update(gtx)
		if !ok || m.folderSave != nil || f.in && !f.removable {
			continue
		}
		change := model.FolderAddChat
		if f.in {
			change = model.FolderRemoveChat
		}
		m.open = click.Modifiers&(key.ModShift|key.ModShortcut) != 0
		m.changeFolder(f.Folder, c, change, t, l)
		return
	}
}

func (m *chatRowMenu) folderRow(id int64) *surface {
	if m.folderRows == nil {
		m.folderRows = map[int64]*surface{}
	}
	row := m.folderRows[id]
	if row == nil {
		row = new(surface)
		m.folderRows[id] = row
	}
	return row
}

// layoutFolders draws the submenu of folders beside the menu.
func (m *chatRowMenu) layoutFolders(gtx layout.Context, bd *blurBackdrop, l localization.Catalog) {
	defer m.nest.track(gtx, m.open)
	m.nest.holder = &m.dismiss
	at := slices.Index(m.shown, chatRowAction(m.nest.row))
	if at < 0 || len(m.folders) == 0 {
		return
	}
	height := gtx.Dp(menuItemHeight)
	top := m.rect.Min.Y + gtx.Dp(menuPadding) + at*height
	rows := len(m.folders)
	create := m.canCreateFolder()
	if create {
		rows++
	}
	m.nest.layout(gtx, m.open, m.rect, top, rows, bd, func(gtx layout.Context, i int) layout.Dimensions {
		if i == len(m.folders) {
			return menuCheckRow(gtx, &m.newFolder, iconAddNews, l.T("folders.create"), nil, false, false, m.folderSave == nil)
		}
		f := &m.folders[i]
		return menuCheckRow(gtx, m.folderRow(f.ID), folderIcon(f.Folder), f.Title, &f.Folder, true, f.in, m.folderSave == nil && (!f.in || f.removable))
	})
}

func (m *chatRowMenu) close() {
	m.open, m.nest.open = false, false
	m.folderChoice.clear()
}

func (m *chatRowMenu) changeFolder(base model.Folder, c model.Chat, change model.FolderChatAction, t *toast, l localization.Catalog) {
	if m.folderSave != nil {
		return
	}
	rules := base
	if m.section.kind == sectionArchive {
		rules = rules.ForArchive()
	}
	draft, err := rules.WithChat(c, change)
	if err != nil {
		t.Show(l.T(folderChangeError(err)))
		return
	}
	draft.ExcludeArchived = base.ExcludeArchived
	done := make(chan error, 1)
	m.folderSave = done
	m.folderNotice = ""
	key := ""
	switch change {
	case model.FolderAddChat:
		key = "chat_row.folder_added"
	case model.FolderRemoveChat:
		key = "chat_row.folder_removed"
	}
	if key != "" {
		m.folderNotice = l.Format(key, map[string]string{"chat": l.ChatTitle(c), "folder": base.Title})
	}
	store := m.folderStore
	go func() {
		defer crash.Recover("chat folder action", func(e *crash.Panic) {
			done <- e
			if m.invalidate != nil {
				m.invalidate()
			}
		})
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		done <- store.SaveFolder(ctx, &base, draft)
		if m.invalidate != nil {
			m.invalidate()
		}
	}()
}

func folderChangeError(err error) string {
	switch {
	case errors.Is(err, model.ErrFolderCache):
		return "folders.cache_failed"
	case errors.Is(err, model.ErrFolderPeerLimit):
		return "folders.peer_limit"
	case errors.Is(err, model.ErrFolderDefault):
		return "folders.default"
	case errors.Is(err, model.ErrFolderConflict):
		return "folders.action_changed"
	case errors.Is(err, model.ErrFolderTypes):
		return "folders.types_required"
	default:
		return "folders.action_failed"
	}
}

func (m *chatRowMenu) folderResult(t *toast, l localization.Catalog) {
	select {
	case err := <-m.folderSave:
		m.folderSave = nil
		if err != nil {
			t.Show(l.T(folderChangeError(err)))
		} else if m.folderNotice != "" {
			t.Show(m.folderNotice)
		}
		m.folderNotice = ""
	default:
	}
}
