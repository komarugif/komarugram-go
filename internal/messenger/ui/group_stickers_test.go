// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"os"
	"path/filepath"
	"testing"
	"time"

	"gioui.org/gpu/headless"

	"komarugram/internal/messenger/mockstore"
	"komarugram/internal/messenger/model"
)

func (h *columnHarness) groupStickerHome() *managePage {
	h.t.Helper()
	m := h.manageGroup()
	m.top().scroll.list.Position.Offset = 5000
	h.frames(3)
	return m
}

func (h *columnHarness) openStickerEditor(m *managePage) {
	h.t.Helper()
	h.tap(m.text(h.a.catalog(), "chooseStickers"))
	waitFor(h.t, "sticker list", h.frame, func() bool { return m.top().key == "stickerSet" && m.top().job == nil && h.shows("Demo 1") })
}

func (h *columnHarness) saveStickerEditor(m *managePage) {
	h.t.Helper()
	h.tap(h.a.catalog().T("page.save"))
	waitFor(h.t, "saved group sticker set", h.frame, func() bool { return len(m.stack) == 1 && m.top().job == nil })
}

func (h *columnHarness) groupStickerPanel() {
	h.t.Helper()
	c := h.a.history.composer
	c.tab, c.pickerOpen = model.PickerStickers, true
	c.request(h.a.catalog(), false)
	waitFor(h.t, "group stickers in picker", h.frame, func() bool { return !c.loading && len(c.groupPack.items) > 0 })
	h.frames(4)
}

func TestGroupStickers(t *testing.T) {
	t.Chdir(assetsRoot)
	h := newColumnHarness(t, phoneSize)
	m := h.groupStickerHome()
	l := h.a.catalog()
	store := m.store.(model.GroupStickerStore)
	if !h.shows("Стикеры группы") {
		t.Fatal("missing group sticker heading")
	}
	h.openStickerEditor(m)
	h.tap("Demo 2")
	waitFor(t, "selected pack", h.frame, func() bool { return m.top().job == nil && m.top().valid() })
	h.tap(m.text(l, "previewStickers"))
	dialog := &m.info.renderer.stickers
	waitFor(t, "pack preview", h.frame, func() bool { return dialog.modal.Entered() && dialog.pack != nil })
	if dialog.canChoose(m.info.renderer) || dialog.pack.Ref.ID != 2 {
		t.Fatal("preview can send")
	}
	h.tap(l.T("stickers.close"))
	waitFor(t, "preview closed", h.frame, func() bool { return !dialog.modal.Shown() })
	h.saveStickerEditor(m)
	if got, ok := store.GroupStickers(3); !ok || got.Ref.ID != 2 || m.dirty() {
		t.Fatal(got)
	}
	e := m.groupStickers()
	waitFor(t, "loaded selected pack", h.frame, func() bool { return e.job == nil })
	fillField(&e.field.editor, "https://t.me/addemoji/Example")
	h.frame()
	h.now = h.now.Add(time.Second)
	h.frames(2)
	if e.valid() || e.problem == "" {
		t.Fatal("accepted an emoji link")
	}
	fillField(&e.field.editor, "https://t.me/addstickers/Demo13")
	h.frame()
	h.now = h.now.Add(time.Second)
	waitFor(t, "resolved link", h.frame, e.valid)
	h.saveStickerEditor(m)
	set, _ := store.GroupStickers(3)
	if set.Ref.ID != 13 {
		t.Fatal(set)
	}
	if pack, err := store.StickerSet(t.Context(), set.Ref); err != nil || pack.Installed {
		t.Fatal("group selection installed a personal pack", err)
	}
	m.info.Close()
	h.frames(3)
	h.groupStickerPanel()
	h.tap(m.text(l, "changeStickers"))
	waitFor(t, "editor from picker", h.frame, func() bool {
		return h.a.info.manage != nil && h.a.info.manage.top().key == "stickerSet" && h.shows(m.text(l, "removeStickers"))
	})
	m = h.a.info.manage
	h.tap(m.text(l, "removeStickers"))
	h.saveStickerEditor(m)
	if got, _ := store.GroupStickers(3); got.Ref.ID != 0 {
		t.Fatal(got)
	}
	m.info.Close()
	h.a.open(chatPick{ID: 8})
	h.frames(3)
	if h.a.history.composer.showGroupPack() {
		t.Fatal("pack followed to another chat")
	}
}

func TestGroupStickersAvailability(t *testing.T) {
	h := newColumnHarness(t, phoneSize)
	m := h.manageGroup()
	m.draft.CanSetStickers = false
	if m.groupStickers() != nil {
		t.Fatal("group without can_set_stickers")
	}
	for _, id := range []int64{8, mockstore.DemoBasicGroup} {
		m.info.Close()
		if id == 8 {
			m = h.manageChannel()
		} else {
			m = h.manageSupergroup(id)
		}
		if m.groupStickers() != nil {
			t.Fatal("not a supergroup", id)
		}
	}
}

type groupStickerMember struct {
	*mockstore.Store
	set model.GroupStickerSet
}

func (s groupStickerMember) GroupStickers(chat int64) (model.GroupStickerSet, bool) {
	if chat == 3 {
		return s.set, false
	}
	return model.GroupStickerSet{}, false
}

func TestGroupStickerMember(t *testing.T) {
	t.Chdir(assetsRoot)
	h := newColumnHarness(t, phoneSize)
	h.a.open(chatPick{ID: 3})
	waitFor(t, "group", h.frame, func() bool { return h.a.history.chat == 3 })
	c := h.a.history.composer
	s := h.a.store.(*mockstore.Store)
	pack, err := s.StickerSet(t.Context(), model.StickerSetRef{Type: "short_name", ShortName: "Demo13"})
	if err != nil || pack.Installed {
		t.Fatal("expected an uninstalled demo pack", err)
	}
	c.source = groupStickerMember{s, model.GroupStickerSet{Ref: pack.Ref, Title: pack.Title, Count: pack.Count}}
	h.groupStickerPanel()
	if c.groupPack.edit || !c.showGroupPack() || c.groupPack.items[0].ID != pack.Items[0].ID {
		t.Fatal("member cannot use the group pack")
	}
	c.selectedPack = groupStickerTab
	h.frames(2)
	h.a.open(chatPick{ID: 8})
	h.frames(3)
	if c.selectedPack != 0 || len(c.groupPack.items) != 0 {
		t.Fatal("selection leaked to another chat")
	}
}

func TestRenderGroupStickers(t *testing.T) {
	dir := os.Getenv("GROUP_MANAGE_PNG_DIR")
	if dir == "" {
		t.Skip("set GROUP_MANAGE_PNG_DIR")
	}
	dir, err := filepath.Abs(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(assetsRoot)
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"light", "dark", "phone", "english"} {
		t.Run(mode, func(t *testing.T) {
			rendering(t, func(t *testing.T) {
				size, lang := image.Pt(1000, 800), "ru"
				if mode == "phone" || mode == "english" {
					size = phoneSize
				}
				if mode == "english" {
					lang = "en"
				}
				h := newColumnHarnessLanguage(t, size, lang)
				h.dark = mode == "dark"
				win, err := headless.NewWindow(size.X, size.Y)
				if err != nil {
					t.Fatal(err)
				}
				defer win.Release()
				shot := func(name, hover string) {
					h.frames(4)
					if hover != "" {
						hoverLabel(t, &h.router, hover)
						h.frames(12)
					}
					saveInfoFrame(t, win, &h.ops, size, filepath.Join(dir, "stickers-group-"+name+"-"+mode+".png"))
				}
				m := h.groupStickerHome()
				l := h.a.catalog()
				shot("home", m.text(l, "chooseStickers"))
				h.openStickerEditor(m)
				shot("list", "Demo 2")
				h.tap("Demo 2")
				waitFor(t, "selected pack", h.frame, func() bool { return m.top().job == nil && m.top().valid() })
				shot("selected", m.text(l, "removeStickers"))
				shot("hover-preview", m.text(l, "previewStickers"))
				h.tap(m.text(l, "previewStickers"))
				d := &m.info.renderer.stickers
				waitFor(t, "pack preview", h.frame, func() bool { return d.modal.Entered() && d.pack != nil })
				shot("preview", "")
				h.tap(l.T("stickers.close"))
				waitFor(t, "preview closed", h.frame, func() bool { return !d.modal.Shown() })
				h.saveStickerEditor(m)
				shot("saved", "")
				m.info.Close()
				h.frames(3)
				h.groupStickerPanel()
				shot("picker", m.text(l, "changeStickers"))
				shot("hover-title", m.text(l, "groupStickers"))
				h.a.history.composer.selectedPack = groupStickerTab
				shot("tab", "")
			})
		})
	}
}
