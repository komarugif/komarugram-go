// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"gioui.org/gpu/headless"
	"gioui.org/unit"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/mockstore"
	"komarugram/internal/messenger/model"
)

func (h *columnHarness) groupPricePage(m *managePage, offset unit.Dp) *permissionEditor {
	h.t.Helper()
	e := m.permissions()
	e.scroll.list.Position.Offset = h.context().Dp(offset)
	h.frames(5)
	if e.price == nil || !h.shows(m.text(h.a.catalog(), "chargeStars")) {
		h.t.Fatal("missing price switch")
	}
	return e
}

func TestGroupMessagePrice(t *testing.T) {
	h := newColumnHarness(t, phoneSize)
	m := h.manageGroup()
	l := h.a.catalog()
	charge := m.text(l, "chargeStars")
	m.title.editor.SetText("Unsaved")
	h.frames(2)
	store := &failingPermissionStore{ChannelManager: m.store}
	m.store = store
	e := h.groupPricePage(m, 290)
	if e.price.enabled || e.valid() {
		t.Fatal("price already enabled")
	}
	h.tap(charge)
	h.frames(4)
	if !e.valid() || e.draft().StarsPerMessage != 10 {
		t.Fatal("initial price", e.price.value())
	}
	h.tap(m.text(l, "messagePrice"))
	h.frames(3)
	if e.price.value() == 10 || e.price.value() != e.price.scale.GetValue() {
		t.Fatal("slider and amount disagree", e.price.value(), e.price.scale.GetValue())
	}
	for _, bad := range []string{"", "0", "10001"} {
		fillField(&e.price.amount.editor, bad)
		h.frames(2)
		if e.valid() {
			t.Fatal("accepted invalid price", bad)
		}
	}
	fillField(&e.price.amount.editor, "119")
	h.frames(3)
	if !e.valid() || e.price.scale.GetValue() != 119 {
		t.Fatal("custom price lost")
	}
	h.tap(charge)
	if e.price.enabled || e.valid() {
		t.Fatal("switch off should restore free messages")
	}
	h.tap(charge)
	if e.draft().StarsPerMessage != 119 || len(store.sent) != 0 {
		t.Fatal("draft lost or sent early")
	}
	e.slow.SetValue(30)
	h.tap(l.T("page.save"))
	waitFor(t, "price refused", h.frame, func() bool { return e.job == nil })
	if !slices.Equal(store.sent, []model.ChannelEdit{model.ChannelSlowMode, model.ChannelGroupPrice}) || m.original.SlowMode != 30 || m.original.StarsPerMessage != 0 || !e.valid() {
		t.Fatal("wrong partial save", store.sent)
	}
	h.tap(l.T("page.save"))
	waitFor(t, "price saved", h.frame, func() bool { return len(m.stack) == 1 })
	if !slices.Equal(store.sent, []model.ChannelEdit{model.ChannelSlowMode, model.ChannelGroupPrice, model.ChannelGroupPrice}) || !m.dirty() || m.draft.StarsPerMessage != 119 {
		t.Fatal(store.sent)
	}
	saved, err := store.ChannelManage(t.Context(), m.id)
	if err != nil || saved.StarsPerMessage != 119 || saved.Title == "Unsaved" {
		t.Fatal(saved, err)
	}
	e = h.groupPricePage(m, 290)
	if !e.price.enabled || e.price.value() != 119 || e.valid() {
		t.Fatal("reopened price")
	}
	h.tap(charge)
	if e.price.enabled || !e.valid() {
		t.Fatal("cannot disable saved price")
	}
	h.tap(l.T("page.save"))
	waitFor(t, "price disabled", h.frame, func() bool { return len(m.stack) == 1 })
	saved, err = store.ChannelManage(t.Context(), m.id)
	if err != nil || saved.StarsPerMessage != 0 || saved.SlowMode != 30 {
		t.Fatal(saved, err)
	}
}

func TestGroupMessagePriceLimits(t *testing.T) {
	b := model.ChannelManage{Kind: model.Supergroup, Creator: true, PaidMessagesAvailable: true, Limits: model.DefaultChannelLimits()}
	for _, n := range []int{1, 2, 7, 10, 119, 10000} {
		b.Limits.PriceMax = n
		p := newGroupMessagePrice(b)
		p.enabled = true
		if !p.valid() || p.value() != min(n, 10) {
			t.Fatal(n, p.value())
		}
		fillField(&p.amount.editor, strconv.Itoa(n+1))
		if p.valid() {
			t.Fatal(n)
		}
	}
	b.Limits.Commission = 855
	if hint := groupPriceHint(localization.For("ru"), b.Limits, 100); !strings.Contains(hint, "85,5%") || !strings.Contains(hint, "1,11") {
		t.Fatal(hint)
	}
	for _, c := range []model.ChannelManage{
		{Kind: model.Supergroup, Creator: true},
		{Kind: model.Supergroup, Creator: true, PaidMessagesAvailable: true, Gigagroup: true},
		{Kind: model.Supergroup, Rights: model.AdminInfo, PaidMessagesAvailable: true},
		{Kind: model.BasicGroup, Creator: true, PaidMessagesAvailable: true},
		{Kind: model.Broadcast, Creator: true, PaidMessagesAvailable: true},
	} {
		if newGroupMessagePrice(c) != nil {
			t.Fatal("unexpected price control", c)
		}
	}
}

func TestRenderGroupMessagePrice(t *testing.T) {
	dir := os.Getenv("GROUP_MANAGE_PNG_DIR")
	if dir == "" {
		t.Skip("set GROUP_MANAGE_PNG_DIR")
	}
	dir, err := filepath.Abs(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(assetsRoot)
	if err = os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	rendering(t, func(t *testing.T) {
		win, err := headless.NewWindow(phoneSize.X, phoneSize.Y)
		if err != nil {
			t.Fatal(err)
		}
		defer win.Release()
		for _, lang := range []string{"ru", "en"} {
			h := newColumnHarnessLanguage(t, phoneSize, lang)
			h.dark = lang == "en"
			m := h.manageSupergroup(mockstore.DemoForum)
			e := h.groupPricePage(m, 390)
			if !e.price.enabled {
				t.Fatal("forum should already charge")
			}
			h.frames(6)
			saveInfoFrame(t, win, &h.ops, phoneSize, filepath.Join(dir, "group-message-price-"+lang+".png"))
			h.tap(m.text(h.a.catalog(), "chargeStars"))
			h.frames(6)
			saveInfoFrame(t, win, &h.ops, phoneSize, filepath.Join(dir, "group-message-free-"+lang+".png"))
		}
	})
}
