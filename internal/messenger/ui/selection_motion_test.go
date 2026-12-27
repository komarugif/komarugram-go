// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"slices"
	"testing"
	"time"

	"gioui.org/layout"
	"gioui.org/op"

	"gio-mw/wdk"

	"komarugram/internal/messenger/mockstore"
	"komarugram/internal/messenger/model"
)

// openShared opens a section of the demo's profile.
func (h *columnHarness) openShared(kind model.SharedKind) *chatInfo {
	h.t.Helper()
	chat, _ := chatByID(h.a.store.Chats(), mockstore.LandmarkChat)
	p := h.a.info
	p.Open(chat)
	h.frames(5)
	p.selectSection(kind)
	waitFor(h.t, "the section", h.frame, func() bool { return len(p.messages) > 2 && !p.loading })
	h.frames(40)
	return p
}

// selectionMotion films what is selected: messages, a part of an album, the
// files of a profile, and the chats to forward to.
func selectionMotion(window func(size image.Point, chat int64) (*columnHarness, *filmstrip), dark string) {
	size := image.Pt(1100, 760)
	open := func(chat int64) (*columnHarness, *filmstrip) {
		h, f := window(size, chat)
		h.dark = dark != ""
		h.frames(5)
		return h, f
	}
	step := func(h *columnHarness, f *filmstrip, change func()) {
		change()
		h.frame()
		f.film(8, 2)
		h.frames(20)
	}

	h, f := open(5)
	p := h.a.history
	page := h.a.drop.area
	f.area, f.scale, f.cols = image.Rect(page.Min.X, page.Max.Y-330, page.Max.X, page.Max.Y-60), .5, 8
	last := func(i int) model.MessageID { return p.messages[len(p.messages)-1-i].Key.MessageID }
	step(h, f, func() { p.selection.setRow(last(1), true) })
	step(h, f, func() { p.selection.setRow(last(0), true) })
	step(h, f, func() { p.selection.setRow(last(1), false) })
	step(h, f, p.clearSelection)
	f.save("select-messages" + dark)

	h, f = open(0)
	p = h.a.history
	key, _ := h.a.store.(*mockstore.Store).Landmark("album")
	h.a.OpenMessage(key.ChatID, key.MessageID)
	h.frames(240)
	page = h.a.drop.area
	f.area, f.scale, f.cols = image.Rect(page.Min.X, 70, page.Max.X, page.Max.Y-60), .4, 8
	album := p.messages[slices.IndexFunc(p.messages, func(m model.Message) bool { return len(m.Attachments) > 1 })]
	step(h, f, func() { p.selection.toggleAlbumPart(album, album.Attachments[0].Key.MessageID) })
	step(h, f, func() { p.selection.toggleAlbumPart(album, album.Attachments[1].Key.MessageID) })
	step(h, f, func() { p.selection.toggleAlbumPart(album, 0) })
	step(h, f, p.clearSelection)
	f.save("select-album" + dark)

	for _, kind := range []model.SharedKind{model.SharedPhotos, model.SharedLinks} {
		h, f = open(0)
		info := h.openShared(kind)
		f.area, f.scale, f.cols = image.Rect(230, 10, 870, 400), .5, 8
		step(h, f, func() { info.toggleSelected(info.messages[1]) })
		step(h, f, func() { info.toggleSelected(info.messages[2]) })
		step(h, f, func() { info.toggleSelected(info.messages[1]) })
		step(h, f, info.renderer.clearSelection)
		f.save("select-" + string(kind) + dark)
	}

	h, f = open(0)
	picker := h.forwardOf(5, isText)
	h.frames(40)
	f.area, f.scale, f.cols = image.Rect(530, 100, 1030, 500), .5, 8
	step(h, f, func() { h.pickChats(picker, 1) })
	step(h, f, func() { h.pickChats(picker, 1) })
	f.save("select-chats" + dark)
}

// The mark of a tile comes with the first thing selected, and leaves as it
// was once nothing is; what comes into sight has its selection at once.
func TestTileSelectionMotion(t *testing.T) {
	gtx := layout.Context{Ops: new(op.Ops), Now: time.Unix(1000, 0), Values: map[string]any{}}
	number := uint64(1)
	gtx.Values[frameNumberKey] = &number
	var s tileSelection
	var row selectionFade
	step := func(selecting, picked bool) (shown, check, tint float32) {
		number++
		gtx.Now = gtx.Now.Add(50 * time.Millisecond)
		shown, check = s.step(gtx, selecting, picked)
		return shown, check, row.step(gtx, picked, selectionFading)
	}
	between := func(what string, v float32) {
		t.Helper()
		if v <= 0 || v >= 1 {
			t.Errorf("%s: %v, want it on its way", what, v)
		}
	}
	step(false, false)
	step(true, true)
	shown, check, tint := step(true, true)
	between("the mark comes", shown)
	between("its check comes", check)
	between("the row's color comes", tint)
	for range 8 {
		shown, check, tint = step(true, true)
	}
	if shown != 1 || check != 1 || tint != 1 {
		t.Fatalf("selected: %v, %v, %v", shown, check, tint)
	}
	step(false, false)
	shown, check, tint = step(false, false)
	between("the mark leaves", shown)
	between("the row's color leaves", tint)
	if check != 1 {
		t.Errorf("the mark leaves with its check at %v", check)
	}
	for range 8 {
		shown, _, tint = step(false, false)
	}
	if shown != 0 || tint != 0 {
		t.Fatalf("cleared: %v, %v", shown, tint)
	}
	if shown, check, _ = step(true, false); shown != 0 || check != 0 {
		t.Errorf("the next selection starts with %v, %v", shown, check)
	}
	number += 10
	if shown, check, tint = step(true, true); shown != 1 || check != 1 || tint != 1 {
		t.Errorf("scrolled into sight: %v, %v, %v", shown, check, tint)
	}
	wdk.SetDisabledAnimations(gtx, wdk.AnimationSelection)
	if shown, _, tint = step(false, false); shown != 0 || tint != 0 {
		t.Errorf("with its animations off: %v, %v", shown, tint)
	}
}

// Selecting takes the switch of selections alone, wherever things are
// selected, and a link selected in a profile shows it.
func TestSelectionSwitch(t *testing.T) {
	for _, off := range []bool{false, true} {
		h := newColumnHarness(t, image.Pt(1000, 700))
		h.a.open(chatPick{ID: 5})
		h.animated, h.disabled = true, ^wdk.AnimationSelection
		if off {
			h.disabled = wdk.AnimationSelection
		}
		h.frames(20)
		check := func(what string, shown func() float32) {
			t.Helper()
			h.frames(3)
			if moving := shown() > 0 && shown() < 1; moving == off {
				t.Errorf("%s, off %t: shown %v", what, off, shown())
			}
			h.frames(20)
			if shown() != 1 {
				t.Errorf("%s, off %t: it ends at %v", what, off, shown())
			}
		}
		p := h.a.history
		id := p.messages[len(p.messages)-1].Key.MessageID
		p.selection.setRow(id, true)
		check("a message", func() float32 { return p.rows[id].tint.value })
		p.clearSelection()

		info := h.openShared(model.SharedPhotos)
		photo := info.messages[1]
		info.toggleSelected(photo)
		check("a photo", func() float32 { return info.renderer.rows[photo.Key.MessageID].pick.value })
		info = h.openShared(model.SharedLinks)
		link := info.messages[1]
		info.toggleSelected(link)
		check("a link", func() float32 { return info.linkRows[link.Key].tint.value })
		info.Close()

		f := h.forwardOf(5, isText)
		h.frames(20)
		chat := h.pickChats(f, 1)[0]
		check("a chat", func() float32 { return f.rows[chat].shown })
	}
}
