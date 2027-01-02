// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"slices"

	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/unit"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

const (
	sidebarWidth        = unit.Dp(84)
	sidebarSectionLimit = 3
	sidebarPadding      = unit.Dp(8)
)

type sectionKind int

const (
	sectionAll sectionKind = iota
	sectionFolder
	sectionSearch
	sectionProfile
	sectionSaved
	sectionSettings
	sectionDownloads
	sectionJournal
	sectionMoney
	sectionArchive
	sectionNews
	sectionMarket
)

// section is what the sidebar has selected.
type section struct {
	kind   sectionKind
	folder int64 // Custom folder, or the folder filter within the archive.
}

func (s section) destination() section {
	if s.kind == sectionArchive {
		return folderSection(s.folder, false)
	}
	return s
}

func folderSection(id int64, archive bool) section {
	if archive {
		return section{kind: sectionArchive, folder: id}
	}
	if id == 0 {
		return section{kind: sectionAll}
	}
	return section{kind: sectionFolder, folder: id}
}

// showsChats reports whether the chat list is shown next to the page.
func (s section) showsChats() bool {
	return s.kind != sectionProfile && s.kind != sectionSettings && s.kind != sectionJournal && s.kind != sectionDownloads && s.kind != sectionMoney && s.kind != sectionNews && s.kind != sectionMarket
}

// sidebar is the always visible column of section buttons.
type sidebar struct {
	folderMenu             *folderContextMenu
	menus                  menuPreferences
	buttons                map[drawerKey]*navButton
	shown                  []drawerEntry
	overflow               []drawerEntry
	more                   navButton
	moreMenu               contextMenu
	moreOpen               bool
	moreFocus              bool
	moreDismiss, morePanel byte
	moreRows               map[drawerKey]*surface
}

func newSidebar() *sidebar {
	return &sidebar{
		buttons:  make(map[drawerKey]*navButton),
		moreRows: make(map[drawerKey]*surface),
	}
}

// sidebarEvents are what the user asked for through the sidebar.
type sidebarEvents struct {
	section     *section
	toggleTheme bool
	toggleGhost bool
}

func (s *sidebar) Update(gtx layout.Context, folders []model.Folder) sidebarEvents {
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: &s.moreDismiss, Kinds: pointer.Press}, key.FocusFilter{Target: &s.moreDismiss}, key.Filter{Focus: &s.moreDismiss, Name: key.NameEscape})
		if !ok {
			break
		}
		switch e := ev.(type) {
		case pointer.Event:
			s.moreOpen = false
		case key.Event:
			if e.State == key.Press {
				s.moreOpen = false
			}
		}
	}
	if len(s.overflow) > 0 && s.more.Clicked(gtx) {
		s.moreOpen = !s.moreOpen
		s.moreFocus = s.moreOpen
		return sidebarEvents{}
	}
	for i, entries := range [2][]drawerEntry{s.shown, s.overflow} {
		for _, e := range entries {
			if i == 0 {
				if !s.buttons[e.key].Clicked(gtx) {
					continue
				}
			} else if row := s.moreRows[e.key]; !s.moreOpen || row == nil || !row.Clicked(gtx) {
				continue
			}
			if slices.Contains(s.menus.layout(menuSidebar).Hidden, navigationID(e)) {
				continue
			}
			sec := e.key.section
			if sec.kind == sectionFolder && !slices.ContainsFunc(folders, func(f model.Folder) bool { return f.ID == sec.folder }) {
				continue
			}
			s.moreOpen = false
			if e.key.theme {
				return sidebarEvents{toggleTheme: true}
			}
			if e.key.ghost {
				return sidebarEvents{toggleGhost: true}
			}
			return sidebarEvents{section: &sec}
		}
	}
	return sidebarEvents{}
}

// splitSidebarEntries keeps the expanded Chat Folders group in the sidebar.
func splitSidebarEntries(entries []drawerEntry) (shown, overflow []drawerEntry) {
	shown = make([]drawerEntry, 0, len(entries))
	sections := 0
	for _, e := range entries {
		if e.folder != nil {
			shown = append(shown, e)
		} else if sections < sidebarSectionLimit {
			shown = append(shown, e)
			sections++
		} else {
			overflow = append(overflow, e)
		}
	}
	return shown, overflow
}

func sidebarNeededHeight(rows int, more bool) unit.Dp {
	if more {
		rows++
	}
	return 2*sidebarPadding + unit.Dp(rows)*(navButtonHeight+4)
}

// Layout draws the sidebar in the full height of the constraints.
func (s *sidebar) Layout(gtx layout.Context, current section, shown, overflow []drawerEntry, l localization.Catalog) layout.Dimensions {
	sc := scheme(gtx)
	size := image.Pt(gtx.Dp(sidebarWidth), gtx.Constraints.Max.Y)
	fillWindowSurface(gtx, sc.SurfaceContainer, size)

	s.shown, s.overflow = shown, overflow
	pad := gtx.Dp(sidebarPadding)
	step := gtx.Dp(navButtonHeight) + gtx.Dp(4)
	x := (size.X - gtx.Dp(navButtonWidth)) / 2
	// Keep the spare space after the folders, above the bottom group.
	split := 0
	for i, e := range slices.Backward(shown) {
		if e.folder != nil {
			split = i + 1
			break
		}
	}
	moreY := size.Y - pad - gtx.Dp(navButtonHeight)
	bottomY := moreY - (len(shown)-split-1)*step
	if len(overflow) > 0 {
		bottomY -= step
	}
	for i, e := range shown {
		if s.buttons[e.key] == nil {
			s.buttons[e.key] = new(navButton)
		}
		y := pad + i*step
		if i >= split {
			y = bottomY + (i-split)*step
		}
		offset(gtx, image.Pt(x, y), func(gtx layout.Context) layout.Dimensions {
			title := e.title
			if e.short != "" {
				title = e.short
			}
			dims := s.buttons[e.key].Layout(gtx, e.icon, title, e.folder, e.active(current), e.on, e.unread)
			if e.folder != nil {
				s.folderMenu.hit(gtx, e.key.section.folder, dims.Size)
			}
			return dims
		})
	}
	if len(overflow) > 0 {
		active := s.moreOpen || slices.ContainsFunc(overflow, func(e drawerEntry) bool { return e.active(current) })
		offset(gtx, image.Pt(x, moreY), func(gtx layout.Context) layout.Dimensions {
			return s.more.Layout(gtx, iconMoreHoriz, l.T("nav.more"), nil, active, false, 0)
		})
	}
	return layout.Dimensions{Size: size}
}

func (s *sidebar) layoutMore(gtx layout.Context, current section, bd *blurBackdrop) {
	if len(s.overflow) == 0 {
		s.moreOpen, s.moreFocus = false, false
		s.moreMenu = contextMenu{}
		return
	}
	if !s.moreOpen && s.moreMenu.bounds.Empty() {
		return
	}
	if s.moreFocus {
		gtx.Execute(key.FocusCmd{Tag: &s.moreDismiss})
		s.moreFocus = false
	}
	items := make([]infoMenuItem, 0, len(s.overflow))
	for _, e := range s.overflow {
		if s.moreRows[e.key] == nil {
			s.moreRows[e.key] = new(surface)
		}
		items = append(items, infoMenuItem{item: s.moreRows[e.key], icon: e.icon, text: e.title, chosen: e.active(current) || e.on})
	}
	at := image.Pt(gtx.Dp(sidebarWidth), gtx.Constraints.Max.Y-gtx.Dp(sidebarPadding))
	s.moreMenu.holder = &s.moreDismiss
	layoutActionMenu(gtx, &s.moreMenu, s.moreOpen, at, &s.moreDismiss, &s.morePanel, items, nil, 0, bd)
}
