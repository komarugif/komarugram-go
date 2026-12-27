// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"image/png"
	"komarugram/internal/messenger/model"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func (h *columnHarness) manageChannel() *managePage {
	h.t.Helper()
	h.a.open(chatPick{ID: 8})
	waitFor(h.t, "channel", h.frame, func() bool { return h.a.history.chat == 8 })
	if !slices.Contains(h.a.history.chatMenuActions(), chatMenuManage) {
		h.t.Fatal("no menu entry")
	}
	c, _ := h.a.selectedChat()
	p := h.a.info
	p.Open(c)
	waitFor(h.t, "channel pencil", h.frame, func() bool { return h.shows("Управление каналом") && p.modal.Entered() })
	h.tap("Управление каналом")
	waitFor(h.t, "channel management", h.frame, func() bool { return p.manage != nil && p.manage.ready })
	return p.manage
}
func TestManageChannel(t *testing.T) {
	for _, size := range []image.Point{image.Pt(1000, 800), phoneSize} {
		h := newColumnHarness(t, size)
		m := h.manageChannel()
		if !m.draft.Creator || canManage(m.info.source, 8, model.KindGroup) || canManage(m.info.source, 3, model.KindChannel) {
			t.Fatal("management rights")
		}
		h.escape()
		waitFor(t, "back to profile", h.frame, func() bool { return m.info.manage == nil && m.info.visible })
		h.escape()
		waitFor(t, "closed", h.frame, func() bool { return !m.info.visible })
	}
}
func TestManageRecovery(t *testing.T) {
	h := newColumnHarness(t, phoneSize)
	m := h.manageChannel()
	m.top().body = nil
	panicked := false
	func() { defer func() { panicked = recover() != nil }(); h.frame() }()
	if !panicked || !h.a.RecoverFrame() || m.info.manage != nil || !m.info.visible {
		t.Fatal("management kept after a panic")
	}
}
func TestRenderChannelManage(t *testing.T) { rendering(t, renderManagement) }
func renderManagement(t *testing.T) {
	dir := os.Getenv("CHANNEL_MANAGE_PNG_DIR")
	if dir == "" {
		t.Skip("set CHANNEL_MANAGE_PNG_DIR")
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"light", "dark", "phone"} {
		size := image.Pt(1000, 800)
		if mode == "phone" {
			size = phoneSize
		}
		h := newColumnHarness(t, size)
		h.dark = mode == "dark"
		shoot := func(name string) {
			t.Helper()
			h.frame()
			img, err := renderSnapshot(&h.ops, h.size)
			if err != nil {
				t.Fatal(err)
			}
			f, err := os.Create(filepath.Join(dir, "manage-"+name+"-"+mode+".png"))
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			if err := png.Encode(f, img); err != nil {
				t.Fatal(err)
			}
		}
		m := h.manageChannel()
		shoot("home")
		h.escape()
		waitFor(t, "return to profile", h.frame, func() bool { return m.info.manage == nil && !m.info.loading })
		shoot("profile")
	}
}
