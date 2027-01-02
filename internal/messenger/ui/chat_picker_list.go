// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"strings"

	"gio-mw/token"
	"gio-mw/wdk"
	"gio-mw/wdk/keynav"
	"gio-mw/widget/scroll"
	"gioui.org/f32"
	"gioui.org/io/semantic"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

const pickerRowHeight = 52

// chatPickerList supplies the searchable recipients list for forwarding and folder editing.
type chatPickerRow struct {
	surface
	selection wdk.FloatTween
	// shown is how much of the selection the last frame showed.
	shown float32
}

type chatPickerList struct {
	filters   []pickerFilter
	filterID  int64
	chips     *folderBar
	presence  model.PresenceSource
	usernames model.UsernameSource
	search    widget.Editor
	clear     searchClear
	list      scroll.List
	rows      map[int64]*chatPickerRow
	selection map[int64]bool // Non-nil for a multiple selection.
	// keys move the cursor over the rows while the search has the keyboard.
	// clears empties the search once the chat Enter picked is taken, to go
	// on to another; entered is Enter with nothing to pick.
	keys            keynav.Keys
	clears, entered bool
}

// confirmed reports whether Enter in the search is for the dialog's main
// button: nothing is searched, and no row chosen.
func (f *chatPickerList) confirmed() bool {
	entered := f.entered
	f.entered = false
	return entered
}

func (f *chatPickerList) reset() {
	f.search.SingleLine = true
	f.search.SetText("")
	f.keys, f.clears, f.entered = keynav.Keys{}, false, false
	f.list = scroll.List{List: layout.List{Axis: layout.Vertical}}
	f.rows = make(map[int64]*chatPickerRow)
	f.selection = nil
	f.filterID = 0
	f.chips = newFolderBar()
	f.filters = nil
}

type pickerFilter struct {
	folder *model.Folder
	id     int64
	title  string
	match  func(model.Chat) bool
}

// The selected chip and the query are independent. Neither changes checked peers.
func (f *chatPickerList) filterChats(gtx layout.Context) func(model.Chat) bool {
	var all func(model.Chat) bool
	for _, filter := range f.filters {
		if f.chips.chip(filter.id).Clicked(gtx) && filter.id != f.filterID {
			f.filterID = filter.id
			f.list.Position = layout.Position{}
		}
	}
	for _, filter := range f.filters {
		if filter.id == 0 {
			all = filter.match
		}
		if filter.id == f.filterID {
			return filter.match
		}
	}
	if f.filterID != 0 {
		f.filterID = 0
		f.list.Position = layout.Position{}
	}
	return all
}

func (f *chatPickerList) layoutFilters(gtx layout.Context) layout.Dimensions {
	if len(f.filters) < 2 {
		return layout.Dimensions{}
	}
	return layout.Inset{Bottom: 8}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Min.Y = gtx.Dp(folderChipHeight)
		gtx.Constraints.Max.Y = gtx.Constraints.Min.Y
		return f.chips.list.Layout(gtx, len(f.filters), func(gtx layout.Context, i int) layout.Dimensions {
			filter := f.filters[i]
			return layout.Inset{Right: folderChipGap}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return f.chips.chip(filter.id).layoutTitle(gtx, filter.title, filter.folder, filter.id == f.filterID, 0)
			})
		})
	})
}

func (f *chatPickerList) clicked(gtx layout.Context, targets []model.Chat) (model.Chat, bool) {
	for _, c := range targets {
		if r := f.rows[c.ID]; r != nil && r.Clicked(gtx) {
			if f.clears && f.selection != nil {
				f.search.SetText("")
				f.list.Position = layout.Position{}
			}
			f.clears = false
			return c, true
		}
	}
	return model.Chat{}, false
}

func (f *chatPickerList) searchField(gtx layout.Context, l localization.Catalog) layout.Dimensions {
	dims, cleared := layoutDialogSearch(gtx, &f.search, &f.clear, l)
	if cleared {
		f.list.Position = layout.Position{}
	}
	return dims
}

func (f *chatPickerList) layoutRows(gtx layout.Context, l localization.Catalog, targets []model.Chat, avatar avatarLayout) layout.Dimensions {
	sc := scheme(gtx)
	if len(targets) == 0 {
		return layout.N.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: 24}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return label(gtx, l.T("chat.not_found"), token.TypestyleBodyMedium, sc.SurfaceVariant.OnColor, 1)
			})
		})
	}
	row := func(gtx layout.Context, i int) layout.Dimensions {
		c := targets[i]
		var detail string
		if f.usernames != nil && strings.TrimSpace(f.search.Text()) != "" {
			if name := f.usernames.Username(c.ID); name != "" {
				detail = "@" + name
			}
		}
		if isSecret(c) {
			detail = l.T("secret_chat.title")
		}
		return f.row(gtx, c, recipientTitle(l, c), detail, avatar, f.selection[c.ID], false)
	}
	return f.keys.Field(gtx, &f.search, func(gtx layout.Context) layout.Dimensions {
		return f.list.Layout(gtx, len(targets), row)
	})
}

func (f *chatPickerList) targets(gtx layout.Context, chats []model.Chat, rights model.RightsSource, l localization.Catalog) []model.Chat {
	submitted := false
	for {
		ev, ok := f.search.Update(gtx)
		if !ok {
			break
		}
		if _, ok := ev.(widget.SubmitEvent); ok {
			submitted = true
		}
		if _, changed := ev.(widget.ChangeEvent); changed {
			f.list.Position = layout.Position{}
		}
	}
	query := strings.ToLower(strings.TrimSpace(f.search.Text()))
	if f.keys.Entered(submitted) {
		// Enter with no row chosen takes the first found.
		if query != "" {
			f.keys.EnterFirst()
			f.clears = true
		} else {
			f.entered = true
		}
	}
	handle := strings.TrimPrefix(query, "@")
	match := f.filterChats(gtx)
	var saved, out []model.Chat
	for _, c := range chats {
		if (match != nil && !match(c)) || (rights != nil && !isSecret(c) && !rights.CanSend(c.ID)) {
			continue
		}
		if query != "" && !strings.Contains(strings.ToLower(recipientTitle(l, c)), query) {
			if f.usernames == nil || handle == "" || !strings.Contains(strings.ToLower(f.usernames.Username(c.ID)), handle) {
				continue
			}
		}
		if c.Kind == model.KindSaved {
			saved = append(saved, c)
		} else {
			out = append(out, c)
		}
	}
	return append(saved, out...)
}

// pickerAvatar leaves room for an outline around a selected photo, with the
// check on its lower right. Existing members use the theme's neutral colors.
func pickerAvatar(gtx layout.Context, c model.Chat, title string, draw avatarLayout, progress float32, locked bool) layout.Dimensions {
	id, kind := recipientAvatar(c)
	return selectableAvatar(gtx, id, kind, title, draw, 40, progress, locked, dialogSurface(gtx))
}

func avatarSelection(gtx layout.Context, selection *wdk.FloatTween, checked bool) float32 {
	selection.Duration = token.DurationShort3
	return selection.AnimateFor(gtx, wdk.AnimationSelection, boolFloat(checked))
}

// selectableAvatar shares the shrinking photo, ring and growing check
// between recipient pickers and the larger avatars of the chat list.
func selectableAvatar(gtx layout.Context, id int64, kind model.ChatKind, title string, draw avatarLayout, size unit.Dp, progress float32, locked bool, background token.MatColor) layout.Dimensions {
	if draw == nil {
		draw = avatar
	}
	if progress == 0 {
		return draw(gtx, id, kind, title, size)
	}
	sc := scheme(gtx)
	tone, on := sc.Primary.Color, sc.Primary.OnColor
	if locked {
		tone, on = sc.SurfaceVariant.OnColor, sc.Surface.Color
	}
	d := gtx.Dp(size)
	paint.FillShape(gtx.Ops, tone.AsNRGBA(), avatarShape(gtx, image.Pt(d, d)).Op(gtx.Ops))
	gap := gtx.Dp(1.5)
	ring := op.Offset(image.Pt(gap, gap)).Push(gtx.Ops)
	inner := d - 2*gap
	paint.FillShape(gtx.Ops, background.AsNRGBA(), avatarShape(gtx, image.Pt(inner, inner)).Op(gtx.Ops))
	ring.Pop()
	side := size - unit.Dp(6*progress)
	inset := (d - gtx.Dp(side)) / 2
	photo := op.Offset(image.Pt(inset, inset)).Push(gtx.Ops)
	draw(gtx, id, kind, title, side)
	photo.Pop()
	badge, border := gtx.Dp(18), gtx.Dp(2)
	corner := d - badge
	defer op.Offset(image.Pt(corner, corner)).Push(gtx.Ops).Pop()
	outer := badge + 2*border
	pivot := float32(outer) / 2
	defer op.Affine(f32.Affine2D{}.Scale(f32.Pt(pivot, pivot), f32.Pt(progress, progress))).Push(gtx.Ops).Pop()
	fillRounded(gtx, background, image.Pt(outer, outer), outer/2)
	defer op.Offset(image.Pt(border, border)).Push(gtx.Ops).Pop()
	fillRounded(gtx, tone, image.Pt(badge, badge), badge/2)
	icon := gtx.Dp(13)
	padding := (badge - icon) / 2
	defer op.Offset(image.Pt(padding, padding)).Push(gtx.Ops).Pop()
	gtx.Constraints = layout.Exact(image.Pt(icon, icon))
	iconDone(gtx, on)
	return layout.Dimensions{Size: image.Pt(d, d)}
}

// row is shared by forwarding, the folder editor and folder invites.
func (f *chatPickerList) row(gtx layout.Context, c model.Chat, title, detail string, avatarOf avatarLayout, checked, locked bool) layout.Dimensions {
	r := f.rows[c.ID]
	if r == nil {
		r = new(chatPickerRow)
		f.rows[c.ID] = r
	}
	return r.layout(gtx, c, title, detail, f.presence, avatarOf, checked, locked)
}

func (r *chatPickerRow) layout(gtx layout.Context, c model.Chat, title, detail string, presence model.PresenceSource, avatarOf avatarLayout, checked, locked bool) layout.Dimensions {
	sc := scheme(gtx)
	size := image.Pt(gtx.Constraints.Max.X, gtx.Dp(pickerRowHeight))
	// A check box to accessibility, named by the chat's title.
	name := title
	if isSecret(c) {
		// The peer has an ordinary chat of the same name.
		name = detail + ", " + title
	}
	style := surfaceStyle{radius: gtx.Dp(10), background: sc.Surface.OnColor.SetOpacity(0), content: sc.Surface.OnColor,
		button: name, role: semantic.CheckBox, checkable: true, selected: checked}
	content := func(gtx layout.Context) layout.Dimensions {
		avatarPx := gtx.Dp(40)
		avatarAt := image.Pt(gtx.Dp(6), (size.Y-avatarPx)/2)
		offset(gtx, avatarAt, func(gtx layout.Context) layout.Dimensions {
			progress := avatarSelection(gtx, &r.selection, checked)
			r.shown = progress
			return pickerAvatar(gtx, c, title, avatarOf, progress, locked)
		})
		if !checked && chatOnline(gtx, c, presence) {
			drawOnlineDot(gtx, avatarAt, avatarPx, dialogSurface(gtx))
		}
		textX := gtx.Dp(6) + avatarPx + gtx.Dp(12)
		right := gtx.Dp(6)
		titleColor := sc.Surface.OnColor
		if locked && !checked {
			titleColor = sc.SurfaceVariant.OnColor
		} else if checked && !locked {
			titleColor = sc.Primary.Color
		}
		text := gtx
		text.Constraints = layout.Constraints{Max: image.Pt(max(size.X-textX-right, 0), size.Y)}
		macro := op.Record(gtx.Ops)
		dims := layout.Flex{Axis: layout.Vertical}.Layout(text, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if !isSecret(c) {
				return label(gtx, title, token.TypestyleBodyLarge, titleColor, 1)
			}
			// The lock is right after the name, however short it is.
			px, gap := gtx.Dp(16), gtx.Dp(6)
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Max.X = max(0, gtx.Constraints.Max.X-px-gap)
				return label(gtx, title, token.TypestyleBodyLarge, titleColor, 1)
			}), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				offset(gtx, image.Pt(gap, 0), func(gtx layout.Context) layout.Dimensions {
					return exact(gtx, image.Pt(px, px), func(gtx layout.Context) layout.Dimensions { return iconPrivacy(gtx, secretAccent(gtx)) })
				})
				return layout.Dimensions{Size: image.Pt(px+gap, px)}
			}))
		}), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if detail == "" {
				return layout.Dimensions{}
			}
			return label(gtx, detail, token.TypestyleBodySmall, sc.SurfaceVariant.OnColor, 1)
		}))
		call := macro.Stop()
		offset(gtx, image.Pt(textX, (size.Y-dims.Size.Y)/2), func(gtx layout.Context) layout.Dimensions {
			call.Add(gtx.Ops)
			return dims
		})
		return layout.Dimensions{Size: size}
	}
	if locked {
		return content(gtx)
	}
	return r.Layout(gtx, size, style, content)
}
