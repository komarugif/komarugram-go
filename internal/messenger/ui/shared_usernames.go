// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"errors"
	"image"
	"slices"
	"time"

	"gio-mw/wdk"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"

	"github.com/gotd/td/tgerr"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

// linksEditor is the edit of the links of the chat whose info is open, or of
// the account itself — the order its usernames show in, and which of them are
// active — as Telegram Desktop's Links order has it in the channel's settings,
// and in the username's of the account. The chip list of
// the usernames gets an edit button at its end when the account may change
// them; while it edits, a tap on a chip activates or deactivates the link,
// a drag puts it in another place, and the done button saves what changed.
type linksEditor struct {
	// manager changes the links of a chat whose info the account may
	// edit; nil when the store does not, and the button never comes.
	manager model.ChatUsernameManager
	// editing is set while the links are edited, and bot when they are a
	// bot's, whose own username may be switched off too.
	editing, bot bool
	// links are the usernames as they are edited: the active ones in
	// their order first, the inactive ones after them.
	links []model.Username
	// was is the profile's usernames as the edit began, which the save
	// tells its changes from.
	was []model.Username
	// edit opens the edit, done saves it and closes.
	edit, done surface
	// drag is the chips' own order while one is taken.
	drag chipDrag
	// Each chip keeps its motion across slot changes and release.
	positions map[string]*linkMotion
	front     string
	// result tells what became of the saved changes, nil without a save
	// under way.
	result chan error
}

type linkMotion struct {
	x, y wdk.FloatTween
}

// linksShown includes inactive collectibles assigned to the account, or to a
// channel or a bot it owns.
func (p *chatInfo) linksShown() bool {
	return p.links.manager != nil && p.profile.ManageUsernames &&
		slices.ContainsFunc(p.profile.Usernames, func(u model.Username) bool { return u.Collectible })
}

// beginLinks opens the edit of the links, from the profile as it is.
func (p *chatInfo) beginLinks() {
	p.links.editing, p.links.bot = true, p.chat.Kind == model.KindBot
	p.links.positions = make(map[string]*linkMotion)
	p.links.front = ""
	p.links.links = slices.Clone(p.profile.Usernames)
	p.links.was = slices.Clone(p.profile.Usernames)
}

// resetLinks closes the edit, dropping what it had changed but not saved.
func (p *chatInfo) resetLinks() {
	p.links.editing = false
	p.links.links, p.links.was = nil, nil
	p.links.drag.cancel()
}

// updateLinks takes the clicks of the edit's buttons and what became of
// the changes it saved.
func (p *chatInfo) updateLinks(gtx layout.Context, l localization.Catalog) {
	e := &p.links
	if e.editing && !p.linksShown() {
		p.resetLinks()
	}
	select {
	case err := <-e.result:
		e.result = nil
		if err != nil {
			p.modal.Toast(linksErrorText(err, l))
		}
		p.loadProfile()
	default:
	}
	if e.editing {
		if e.done.Clicked(gtx) {
			p.saveLinks()
		}
		return
	}
	if e.edit.Clicked(gtx) && p.linksShown() {
		p.beginLinks()
	}
}

// saveLinks sends the changes of the edit to Telegram, as the done button
// does, and closes the edit: the first refusal is told as the save's, and
// the profile asked for again, which brings the links as they now are.
func (p *chatInfo) saveLinks() {
	e := &p.links
	var toggles []model.Username
	var order, was []string
	for _, u := range e.links {
		if u.Active {
			order = append(order, u.Name)
		}
	}
	for _, u := range e.was {
		if u.Active {
			was = append(was, u.Name)
		}
	}
	for _, u := range e.links {
		if w := slices.IndexFunc(e.was, func(w model.Username) bool { return w.Name == u.Name }); w >= 0 && e.was[w].Active != u.Active {
			toggles = append(toggles, u)
		}
	}
	changed := len(toggles) > 0 || !slices.Equal(order, was)
	p.resetLinks()
	if !changed {
		return
	}
	manager, chat, invalidate := e.manager, p.chat.ID, p.invalidate
	e.result = make(chan error, 1)
	result := e.result
	go func() {
		defer crash.Recover("links", func(p *crash.Panic) { result <- p })
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		var first error
		for _, u := range toggles {
			// The toggles go first: Telegram puts a link activated at
			// the end of the order, which the order after them puts
			// where the edit has it.
			if err := manager.ToggleChatUsername(ctx, chat, u.Name, u.Active); err != nil && first == nil {
				first = err
			}
		}
		if len(order) > 1 && !slices.Equal(order, was) {
			if err := manager.ReorderChatUsernames(ctx, chat, order); err != nil && first == nil {
				first = err
			}
		}
		result <- first
		invalidate()
	}()
}

// linksErrorText words a refusal of the links' save, as Telegram Desktop's
// does: the limit of the active ones, and a flood wait's time.
func linksErrorText(err error, l localization.Catalog) string {
	if errors.Is(err, model.ErrUsernamesTooMany) {
		return l.Count("info.links_too_many", model.MaxActiveUsernames, nil)
	}
	if wait, ok := tgerr.AsFloodWait(err); ok {
		return l.Format("history.flood_wait", map[string]string{"time": waitText(wait, l)})
	}
	return mediaErrorText(err)
}

// toggleLink turns the link named around: one that is not active goes after
// the active ones, one that is goes after every link. The username chosen by
// the owner stays as it is, as Telegram has it unchangeable here; but a bot's,
// which may give way to a collectible one.
func (e *linksEditor) toggleLink(name string) {
	links := e.links
	i := slices.IndexFunc(links, func(u model.Username) bool { return u.Name == name })
	if i < 0 {
		return
	}
	if !links[i].Collectible && !(e.bot && slices.ContainsFunc(links, func(u model.Username) bool { return u.Collectible && u.Active })) {
		return
	}
	u := links[i]
	u.Active = !u.Active
	links = slices.Delete(slices.Clone(links), i, i+1)
	if !u.Active {
		links = append(links, u)
	} else {
		at := 0
		for j, other := range links {
			if other.Active {
				at = j + 1
			}
		}
		links = slices.Insert(links, at, u)
	}
	e.links = links
}

// layoutLinkButton draws the button of the links' edit: the edit icon
// while the links are shown as they are, the done icon while they are
// edited, as high as the chips it follows.
func (p *chatInfo) layoutLinkButton(gtx layout.Context, l localization.Catalog, done bool) layout.Dimensions {
	s, icon, name := &p.links.edit, iconLinkEdit, l.T("info.links_edit")
	if done {
		s, icon, name = &p.links.done, iconLinkDone, l.T("info.links_done")
	}
	side := gtx.Dp(folderChipHeight)
	size := image.Pt(side, side)
	// Exact constraints, or the icon centers over the whole column, off
	// its circle.
	gtx.Constraints = layout.Exact(size)
	content := scheme(gtx).SurfaceVariant.OnColor
	style := surfaceStyle{radius: side / 2, background: content.SetOpacity(0), content: content, button: name}
	return s.Layout(gtx, size, style, func(gtx layout.Context) layout.Dimensions {
		return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints = layout.Exact(image.Pt(gtx.Dp(18), gtx.Dp(18)))
			return icon(gtx, content)
		})
	})
}

// layoutLinks draws the links of the open chat in the edit: every username
// a chip, the active ones filled, in the order a drag puts them in, the
// inactive ones outlined after them, which a tap activates; a tap on an
// active chip deactivates the link. The done button follows the chips.
func (p *chatInfo) layoutLinks(gtx layout.Context, l localization.Catalog) layout.Dimensions {
	return p.layoutNames(gtx, l, &p.links, true)
}
func (p *chatInfo) layoutNames(gtx layout.Context, l localization.Catalog, e *linksEditor, showDone bool) layout.Dimensions {
	ids := e.linkIDs()
	active := activeLinks(e.links)
	tap, dropped := e.drag.update(gtx, ids, active)
	if tap != "" {
		e.toggleLink(tap)
		active = activeLinks(e.links)
	}
	if dropped != nil {
		rank := make(map[string]int, len(dropped))
		for i, id := range dropped {
			rank[id] = i
		}
		slices.SortStableFunc(e.links, func(a, b model.Username) int { return rank[a.Name] - rank[b.Name] })
	}
	shown := e.drag.shown(e.linkIDs())
	gtx.Constraints.Min = image.Point{}
	width, gap := gtx.Constraints.Max.X, gtx.Dp(8)
	x, y, line := 0, 0, 0
	// All chips, including the one being moved, stay in the flow.
	next := func(size image.Point) image.Rectangle {
		if x > 0 && x+size.X > width {
			x, y, line = 0, y+line+gap, 0
		}
		rect := image.Rectangle{Min: image.Pt(x, y), Max: image.Pt(x+size.X, y+size.Y)}
		x += size.X + gap
		line = max(line, size.Y)
		return rect
	}
	type chip struct {
		name    string
		call    op.CallOp
		slot    image.Rectangle
		movable bool
	}
	chips := make([]chip, 0, len(shown))
	e.drag.beginDraw()
	if e.drag.pressed != "" {
		e.front = e.drag.pressed
	}
	var front chip
	for i, name := range shown {
		if p.chips == nil {
			p.chips = map[string]*folderChip{}
		}
		c := p.chips[name]
		if c == nil {
			c = new(folderChip)
			p.chips[name] = c
		}
		macro := op.Record(gtx.Ops)
		dims := c.Layout(gtx, "@"+name, i < active, 0)
		item := chip{name, macro.Stop(), next(dims.Size), active > 1 && i < active}
		if e.drag.dragging == "" {
			e.drag.place(name, item.slot)
		}
		if name == e.front {
			front = item
		} else {
			chips = append(chips, item)
		}
	}
	if front.name != "" {
		chips = append(chips, front)
	}
	macro := op.Record(gtx.Ops)
	var doneSlot image.Rectangle
	if showDone {
		doneSlot = next(p.layoutLinkButton(gtx, l, true).Size)
	}
	call := macro.Stop()
	bounds := image.Rect(0, 0, width, y+line)
	defer clip.Rect(bounds).Push(gtx.Ops).Pop()
	for _, c := range chips {
		m := e.positions[c.name]
		if m == nil {
			m = new(linkMotion)
			e.positions[c.name] = m
		}
		pos := layout.FPt(c.slot.Min)
		pos.X = m.x.AnimateFor(gtx, wdk.AnimationMenu, pos.X)
		pos.Y = m.y.AnimateFor(gtx, wdk.AnimationMenu, pos.Y)
		pt := pos.Round()
		// A resize or rewrap can shrink the list during the transition.
		pt.X = min(pt.X, max(0, bounds.Dx()-c.slot.Dx()))
		pt.Y = min(pt.Y, max(0, bounds.Dy()-c.slot.Dy()))
		at := op.Offset(pt).Push(gtx.Ops)
		c.call.Add(gtx.Ops)
		at.Pop()
		e.drag.area(gtx, c.name, image.Rectangle{Max: c.slot.Size()}.Add(pt), c.movable)
	}
	at := op.Offset(doneSlot.Min).Push(gtx.Ops)
	call.Add(gtx.Ops)
	at.Pop()
	return layout.Dimensions{Size: image.Pt(width, y+line+gtx.Dp(12))}
}

// activeLinks counts the leading active usernames in Telegram's order.
func activeLinks(links []model.Username) int {
	for i, u := range links {
		if !u.Active {
			return i
		}
	}
	return len(links)
}

// linkIDs are the names of the links as they are edited.
func (e *linksEditor) linkIDs() []string {
	out := make([]string, len(e.links))
	for i, u := range e.links {
		out[i] = u.Name
	}
	return out
}
