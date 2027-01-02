// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gioui.org/gpu/headless"

	"komarugram/internal/messenger/mockstore"
	"komarugram/internal/messenger/model"
)

func TestGroupLook(t *testing.T) {
	t.Chdir(assetsRoot)
	h := newColumnHarness(t, phoneSize)
	m := h.manageSupergroup(mockstore.DemoForum)
	l := h.a.catalog()
	p := m.look()
	waitFor(t, "profile palette", h.frame, func() bool { return p.job == nil && len(p.colors.Profile) > 0 })
	h.frames(5)
	if len(p.colors.Reply) > 0 || p.rows["replyIcon"] != nil || p.rows["level"] == nil || p.rows["emojiSet"] == nil || p.rows["wallpaper"] == nil {
		t.Fatal("wrong controls")
	}
	h.tap(l.Format("manage.color", map[string]string{"number": "3"}))
	if p.value.Profile.Index != 2 || !p.valid() {
		t.Fatal(p.value)
	}
	p.value.Profile.Pattern = 1
	p.value.Status = 3
	p.scroll.list.Position.Offset = 5000
	h.frames(4)
	h.tap(m.text(l, "emojiSet"))
	waitFor(t, "emoji list", h.frame, func() bool { return m.top().key == "emojiSet" && m.top().job == nil && h.shows("Demo Emoji") })
	h.tap("Demo Emoji")
	waitFor(t, "selection", h.frame, m.top().valid)
	h.tap(l.T("page.save"))
	waitFor(t, "saved emoji pack", h.frame, func() bool { return m.top() == p.manageSection && m.draft.EmojiSet.Ref.ID != 0 })
	store := m.store.(*mockstore.Store)
	if set, edit := store.GroupEmoji(m.id); !p.valid() || !edit || set != m.draft.EmojiSet || m.draft.Stickers.Ref.ID != 0 {
		t.Fatal("independent selection lost the profile draft or changed stickers")
	}
	if pack, err := store.StickerSet(t.Context(), m.draft.EmojiSet.Ref); err != nil || !pack.Emoji || pack.Installed {
		t.Fatal("changed personal catalogue", err)
	}
	old := store.FolderDialogs()
	h.tap(l.T("manage.apply"))
	waitFor(t, "saved profile", h.frame, func() bool { return len(m.stack) == 1 && !m.busy() })
	for _, chat := range old {
		if chat.ID == m.id && chat.Badges.EmojiStatus == p.value.Status {
			t.Fatal("status changed a previously published chat list")
		}
	}
	saved, err := store.ChannelManage(t.Context(), m.id)
	if err != nil || saved.Style != p.value || m.dirty() || m.info.chat.Badges.EmojiStatus != 3 {
		t.Fatal(saved.Style, err)
	}
	p = m.look()
	waitFor(t, "reopened profile", h.frame, func() bool { return p.job == nil })
	e := m.groupEmoji()
	waitFor(t, "current pack", h.frame, func() bool { return e.job == nil })
	for _, bad := range []string{"https://t.me/addstickers/Demo2", "Demo2"} {
		fillField(&e.field.editor, bad)
		h.frame()
		h.now = h.now.Add(time.Second)
		waitFor(t, "wrong type", h.frame, func() bool { return e.problem != "" })
		if e.valid() {
			t.Fatal("accepted regular stickers")
		}
	}
	fillField(&e.field.editor, "https://t.me/addemoji/DemoEmoji")
	h.frame()
	h.now = h.now.Add(time.Second)
	waitFor(t, "resolved emoji link", h.frame, func() bool { return e.problem == "" && e.job == nil && e.due.IsZero() && e.selected.Ref.ID != 0 })
	h.tap(m.text(l, "removeEmoji"))
	h.tap(l.T("page.save"))
	waitFor(t, "removed pack", h.frame, func() bool { set, _ := store.GroupEmoji(m.id); return m.top() == p.manageSection && set.Ref.ID == 0 })
	if p.valid() || m.dirty() {
		t.Fatal("independent change marked profile dirty")
	}
}

func TestGroupLookBoosts(t *testing.T) {
	h := newColumnHarness(t, phoneSize)
	m := h.manageGroup()
	l := h.a.catalog()
	h.tap(l.T("manage.look"))
	waitFor(t, "group appearance", h.frame, func() bool { return m.top().key == "look" && m.top().job == nil })
	m.top().scroll.list.Position.Offset = 5000
	h.frames(5)
	h.tap(m.text(l, "emojiSet"))
	h.boosted()
	d := &h.a.boosts.boost
	if !d.shown() || d.need == nil || *d.need != (boostNeed{needEmojiPack, m.draft.Limits.EmojiPack}) || strings.Contains(d.about(l), "канал") || d.title(l) != m.text(l, "emojiSet") {
		t.Fatal("wrong group boost prompt", d.need)
	}
}

func TestGroupEmojiTopic(t *testing.T) {
	t.Chdir(assetsRoot)
	h := newColumnHarness(t, phoneSize)
	store := h.a.store.(*mockstore.Store)
	ctx := t.Context()
	m, err := store.ChannelManage(ctx, mockstore.DemoForum)
	if err != nil {
		t.Fatal(err)
	}
	pack, err := store.StickerSet(ctx, model.StickerSetRef{Type: "short_name", ShortName: "DemoEmoji"})
	if err != nil {
		t.Fatal(err)
	}
	if err = store.SetGroupEmoji(ctx, mockstore.DemoForum, model.GroupStickerSet{Title: pack.Title, Ref: pack.Ref, Count: pack.Count}); err != nil {
		t.Fatal(err)
	}
	choice := model.WallpaperChoice{Paper: &model.ChatWallpaper{ID: 31, Colors: []uint32{0x5ca7a1}}}
	if err = store.SetChannelWallpaper(ctx, mockstore.DemoForum, choice); err != nil {
		t.Fatal(err)
	}
	if other, err := store.ChatAppearance(ctx, 8); err != nil || other.Wallpaper != nil {
		t.Fatal("forum wallpaper leaked to channel", err)
	}
	h.a.open(chatPick{ID: mockstore.DemoForum})
	h.frames(3)
	forum, _ := h.a.selectedChat()
	h.a.openTopic(forum, store.Topics(forum.ID).Topics[2])
	h.frames(3)
	waitFor(t, "forum wallpaper in topic", h.frame, func() bool {
		a := h.a.themes
		return a.chat == forum.ID && a.appearance.Wallpaper != nil && a.appearance.Wallpaper.ID == 31
	})
	c := h.a.comments.composer
	c.tab, c.pickerOpen = model.PickerEmoji, true
	c.request(h.a.catalog(), false)
	waitFor(t, "topic emoji", h.frame, func() bool { return !c.loading && len(c.groupPack.items) > 0 })
	if !c.groupPack.edit || !m.CanEditLook() {
		t.Fatal("missing shortcut")
	}
	c.selectedPack = groupStickerTab
	h.frames(4)
	h.tap(h.a.catalog().T("manage_group.changeEmoji"))
	waitFor(t, "emoji editor from topic", h.frame, func() bool {
		editor := h.a.info.manage
		return editor != nil && editor.id == forum.ID && editor.top().key == "emojiSet" && editor.top().job == nil
	})
}

func TestGroupEmojiPicker(t *testing.T) {
	t.Chdir(assetsRoot)
	h := newColumnHarness(t, phoneSize)
	h.a.open(chatPick{ID: 3})
	waitFor(t, "group", h.frame, func() bool { return h.a.history.chat == 3 })
	c := h.a.history.composer
	s := h.a.store.(*mockstore.Store)
	pack, err := s.StickerSet(t.Context(), model.StickerSetRef{Type: "short_name", ShortName: "DemoEmoji"})
	if err != nil || pack.Installed {
		t.Fatal(err)
	}
	c.source = groupEmojiMember{s, model.GroupStickerSet{Ref: pack.Ref, Title: pack.Title, Count: pack.Count}}
	c.tab, c.pickerOpen, c.hidingPaid = model.PickerEmoji, true, true
	c.request(h.a.catalog(), false)
	waitFor(t, "group emoji", h.frame, func() bool { return !c.loading && len(c.groupPack.items) > 0 })
	if c.groupPack.edit || !c.showGroupPack() || !c.groupPack.items[0].Custom {
		t.Fatal("shared emoji unavailable")
	}
	c.tab = model.PickerStickers
	c.request(h.a.catalog(), false)
	h.frames(4)
	if c.groupPack.emoji || len(c.groupPack.items) != 0 {
		t.Fatal("group emoji in stickers tab")
	}
}

type groupEmojiMember struct {
	*mockstore.Store
	set model.GroupStickerSet
}

func (s groupEmojiMember) GroupEmoji(chat int64) (model.GroupStickerSet, bool) {
	if chat == 3 {
		return s.set, false
	}
	return model.GroupStickerSet{}, false
}

func TestRenderGroupLook(t *testing.T) {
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
				size, lang, id := image.Pt(1000, 800), "ru", int64(mockstore.DemoForum)
				if mode == "phone" || mode == "english" {
					size = phoneSize
				}
				if mode == "english" {
					lang = "en"
				}
				if mode == "light" || mode == "phone" {
					id = 3
				}
				h := newColumnHarnessLanguage(t, size, lang)
				h.dark = mode == "dark"
				win, err := headless.NewWindow(size.X, size.Y)
				if err != nil {
					t.Fatal(err)
				}
				defer win.Release()
				shot := func(name string) {
					h.frames(6)
					saveInfoFrame(t, win, &h.ops, size, filepath.Join(dir, "group-look-"+name+"-"+mode+".png"))
				}
				m := h.manageSupergroup(id)
				p := m.look()
				waitFor(t, "profile colors", h.frame, func() bool { return p.job == nil })
				if id != 3 {
					p.value.Profile = model.ChannelColor{Index: 2, Pattern: 1}
					p.value.Status = 3
				}
				shot("profile")
				p.scroll.list.Position.Offset = 5000
				shot("options")
				h.tap(m.text(h.a.catalog(), "emojiSet"))
				if id == 3 {
					h.boosted()
					shot("boosts")
				} else {
					waitFor(t, "emoji packs", h.frame, func() bool { return m.top().job == nil && h.shows("Demo Emoji") })
					h.tap("Demo Emoji")
					shot("emoji")
				}
			})
		})
	}
}
