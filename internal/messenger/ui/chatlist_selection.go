// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"slices"
	"strconv"

	"gio-mw/token"
	"gio-mw/wdk"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/io/semantic"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

// chatSelection is independent of the conversation open in the other column.
// Range selection follows the folder's order, including rows off screen.
type chatSelection struct {
	section      section
	rows, picked []model.Chat
	ids          map[int64]bool
	anchor       int64
	dirty        bool
	focus        bool
	keyboard     byte

	bar      wdk.FloatTween
	progress float32
	count    int
	buttons  [chatRowActions]surface
	shown    []chatRowAction
	tips     tooltips
	menu     manageMenu
	menuAt   image.Point
	choice   chatRowAction
	chosen   bool

	confirm chatBatchConfirm
	result  chan chatBatchResult
	// take clears or deletes the chats answered about.
	take func([]chatTaken)
}

func selectableChat(c model.Chat) bool {
	return c.ID != 0 && c.Kind != model.KindCommunity && c.Kind != model.KindSecret
}

func (s *chatSelection) active() bool { return len(s.ids) != 0 }

func (s *chatSelection) clear() {
	s.ids, s.picked, s.anchor = nil, nil, 0
	s.menu = manageMenu{}
	s.chosen, s.focus = false, false
}

func (s *chatSelection) reset() {
	if s.rows == nil && !s.active() && !s.confirm.Shown() {
		return
	}
	s.clear()
	s.confirm.stop()
	s.rows, s.shown = nil, nil
	s.bar, s.progress = wdk.FloatTween{}, 0
}

func (s *chatSelection) sync(sec section, rows []model.Chat) {
	if sec != s.section {
		s.reset()
		s.section = sec
	}
	if !s.dirty && sameChatSnapshot(rows, s.rows) {
		return
	}
	s.rows, s.dirty = rows, false
	if !s.active() {
		return
	}
	s.picked = nil
	for _, c := range rows {
		if s.ids[c.ID] && selectableChat(c) {
			s.picked = append(s.picked, c)
		}
	}
	if len(s.picked) != len(s.ids) {
		// A folder can lose members as soon as a read or a mute lands.
		s.confirm.stop()
		s.menu.open = false
		clear(s.ids)
		for _, c := range s.picked {
			s.ids[c.ID] = true
		}
		if !s.active() {
			s.clear()
		}
	}
}

func (s *chatSelection) toggle(id int64, extend bool) {
	end := chatIndex(s.rows, id)
	if end < 0 || !selectableChat(s.rows[end]) {
		return
	}
	if s.ids == nil {
		s.ids = make(map[int64]bool)
	}
	start := -1
	if extend && s.anchor != 0 && s.anchor != id {
		start = chatIndex(s.rows, s.anchor)
	}
	if start >= 0 {
		for _, c := range s.rows[min(start, end) : max(start, end)+1] {
			if selectableChat(c) {
				s.ids[c.ID] = true
			}
		}
	} else {
		s.anchor = id
		if s.ids[id] {
			delete(s.ids, id)
		} else {
			s.ids[id] = true
		}
	}
	if !s.active() {
		s.clear()
	} else {
		s.focus = true
	}
	s.dirty = true
}

func (s *chatSelection) selectAll() {
	for _, c := range s.rows {
		if selectableChat(c) {
			s.ids[c.ID] = true
		}
	}
	s.dirty = true
}

func (s *chatSelection) update(gtx layout.Context, list *chatList, l localization.Catalog) bool {
	m := &list.menu
	if s.confirm.Shown() || m.folderChoice.modal.Shown() {
		return true
	}
	if s.menu.open {
		s.menu.update(gtx)
		if s.chosen {
			s.chosen = false
			s.perform(s.choice, m, &list.toast, l)
		}
		return true
	}
	if s.buttons[chatRowDeselect].Clicked(gtx) {
		s.clear()
		return true
	}
	for {
		ev, ok := gtx.Event(key.FocusFilter{Target: &s.keyboard}, key.Filter{Name: key.NameEscape})
		if !ok {
			break
		}
		if e, ok := ev.(key.Event); ok && e.State == key.Press {
			s.clear()
			return true
		}
	}
	if gtx.Focused(&s.keyboard) || gtx.Focused(nil) || list.holdsKeyboard(gtx) {
		for {
			ev, ok := gtx.Event(key.Filter{Name: "A", Required: key.ModShortcut}, key.Filter{Name: key.NameDeleteBackward}, key.Filter{Name: key.NameDeleteForward})
			if !ok {
				break
			}
			if e, ok := ev.(key.Event); ok && e.State == key.Press {
				if e.Name == "A" {
					s.selectAll()
				} else {
					s.perform(chatRowDelete, m, &list.toast, l)
				}
				return true
			}
		}
	}
	for _, action := range s.shown {
		if s.buttons[action].Clicked(gtx) {
			if action == chatRowMore {
				s.showMenu(m, l, false)
				s.menu.at = s.menuAt
			} else {
				s.perform(action, m, &list.toast, l)
			}
			return true
		}
	}
	return false
}

// The bar takes the most common actions. A short column moves the rest
// into the menu, which can extend over the adjacent conversation.
func (s *chatSelection) showMenu(m *chatRowMenu, l localization.Catalog, all bool) {
	var items []manageAction
	for _, action := range s.actions(m) {
		if !all && slices.Contains(s.shown, action) {
			continue
		}
		icon := chatRowIcon(action)
		switch action {
		case chatRowPin, chatRowUnpin, chatRowFolderPin, chatRowFolderUnpin:
			// A row gives its icon its whole height; the bar, a set size.
			icon = iconPinMenu
		}
		items = append(items, manageAction{icon, chatRowLabel(action, l), func() {
			s.choice, s.chosen = action, true
		}})
	}
	s.menu.show(items...)
}

func (s *chatSelection) layoutMenu(gtx layout.Context, origin image.Point) {
	if s.active() {
		s.menuAt = origin.Add(s.menuAt)
		if s.menu.open {
			s.menu.layout(gtx)
		}
	}
}

func (s *chatSelection) height(gtx layout.Context) int {
	s.bar.Duration = token.DurationShort4
	s.progress = s.bar.AnimateFor(gtx, wdk.AnimationSelection, boolFloat(s.active()))
	return int(float32(gtx.Dp(72))*s.progress + .5)
}

func (s *chatSelection) layout(gtx layout.Context, list *chatList, l localization.Catalog) {
	if s.active() {
		pass := pointer.PassOp{}.Push(gtx.Ops)
		event.Op(gtx.Ops, &s.keyboard)
		pass.Pop()
		if s.focus && gtx.Enabled() {
			gtx.Execute(key.FocusCmd{Tag: &s.keyboard})
			s.focus = false
		}
	}
	if s.progress == 0 {
		return
	}
	if !s.active() {
		gtx = gtx.Disabled()
	}
	width := min(gtx.Dp(368), max(0, gtx.Constraints.Max.X-gtx.Dp(16)))
	side := gtx.Dp(40)
	if width < gtx.Dp(336) {
		side = gtx.Dp(36)
	}
	h := gtx.Dp(48)
	pad := (h - side) / 2
	at := image.Pt((gtx.Constraints.Max.X-width)/2, gtx.Constraints.Max.Y-int(float32(h+gtx.Dp(12))*s.progress+.5))
	s.menuAt = image.Pt(at.X+max(0, width-gtx.Dp(menuWidth)), at.Y-gtx.Dp(6))
	compact := width < gtx.Dp(148)
	if s.active() {
		s.count = len(s.ids)
	}
	number := strconv.Itoa(s.count)
	chip := image.Pt(max(gtx.Dp(26), gtx.Sp(10)*len(number)+gtx.Dp(12)), gtx.Dp(26))
	if s.active() && !s.dirty {
		s.shown = s.shown[:0]
		room := max(0, (width-2*pad-chip.X-gtx.Dp(8))/max(1, side)-2)
		for _, action := range s.actions(&list.menu) {
			if len(s.shown) >= room || action == chatRowSelectAll || action == chatRowDeselect || action == chatRowBlock || action == chatRowClear || action == chatRowAddFolder || action == chatRowRemoveFolder {
				break
			}
			s.shown = append(s.shown, action)
		}
		s.shown = append(s.shown, chatRowMore)
	}
	if s.count == 0 {
		return
	}
	defer clip.Rect{Max: gtx.Constraints.Max}.Push(gtx.Ops).Pop()
	defer paint.PushOpacity(gtx.Ops, s.progress).Pop()
	sc := scheme(gtx)
	plate := image.Pt(width, h)
	drawShadow(gtx, image.Rectangle{Min: at, Max: at.Add(plate)}, h/2, composerShadowStyle)
	hit := clip.UniformRRect(image.Rectangle{Min: at, Max: at.Add(plate)}, h/2).Push(gtx.Ops)
	area := s.tips.begin(gtx)
	stack := op.Offset(at).Push(gtx.Ops)
	fillRounded(gtx, sc.SurfaceContainerHigh, plate, h/2)
	button := func(x int, action chatRowAction) {
		ink := sc.Surface.OnColor
		if action == chatRowDelete {
			ink = sc.Error.Color
		}
		style := surfaceStyle{radius: side / 2, content: ink, button: chatRowLabel(action, l), tips: &s.tips}
		offset(gtx, image.Pt(x, pad), func(gtx layout.Context) layout.Dimensions {
			return s.buttons[action].Layout(gtx, image.Pt(side, side), style, func(gtx layout.Context) layout.Dimensions {
				return walletCardIconLayout(gtx, chatRowIcon(action), ink, side, gtx.Dp(22))
			})
		})
	}
	count := l.Count("chat_selection.selected", s.count, nil)
	if compact {
		style := surfaceStyle{radius: h / 2, content: sc.Primary.Color, button: chatRowLabel(chatRowMore, l), tips: &s.tips}
		s.buttons[chatRowMore].Layout(gtx, plate, style, func(gtx layout.Context) layout.Dimensions {
			return layout.Center.Layout(withSize(gtx, plate), func(gtx layout.Context) layout.Dimensions {
				semantic.LabelOp(count).Add(gtx.Ops)
				return label(gtx, number+" ⋮", token.TypestyleTitleSmall, sc.Primary.Color, 1)
			})
		})
	} else {
		button(pad, chatRowDeselect)
		x := width - pad - len(s.shown)*side
		offset(gtx, image.Pt(pad+side+gtx.Dp(2), (h-chip.Y)/2), func(gtx layout.Context) layout.Dimensions {
			fillRounded(gtx, sc.Primary.Color, chip, chip.Y/2)
			defer clip.Rect{Max: chip}.Push(gtx.Ops).Pop()
			semantic.LabelOp(count).Add(gtx.Ops)
			return layout.Center.Layout(withSize(gtx, chip), func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Min = image.Point{}
				return label(gtx, number, token.TypestyleLabelLargeEmphasized, sc.Primary.OnColor, 1)
			})
		})
		for i, action := range s.shown {
			button(x+i*side, action)
		}
	}
	stack.Pop()
	area.Pop()
	hit.Pop()
	s.tips.layout(gtx)
}
