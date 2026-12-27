// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"errors"
	"image"
	"image/color"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"gio-mw/wdk"
	"gioui.org/f32"
	"gioui.org/gpu/headless"
	"gioui.org/layout"

	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/preferences"
)

func statsWindow(t *testing.T, size image.Point) *columnHarness {
	h := newColumnHarness(t, size)
	h.a.open(chatPick{ID: 8})
	h.frames(2)
	return h
}

func statsLoaded(t *testing.T, h *columnHarness) {
	t.Helper()
	statsOverviewLoaded(t, h)
	waitFor(t, "statistics charts", h.frame, func() bool { return h.a.stats.page.graphResult == nil && h.a.stats.page.rows.result == nil })
}

func statsOverviewLoaded(t *testing.T, h *columnHarness) {
	t.Helper()
	waitFor(t, "statistics", h.frame, func() bool {
		p := h.a.stats.page
		return p != nil && p.results == nil
	})
	if err := h.a.stats.page.err; err != nil {
		t.Fatal(err)
	}
}

func TestChannelStatsMenu(t *testing.T) {
	h := statsWindow(t, image.Pt(1000, 820))
	p := h.a.history
	has := func() bool { return slices.Contains(p.chatMenuActions(), chatMenuStatistics) }
	if !has() {
		t.Fatal("missing channel statistics")
	}
	p.thread = true
	if has() {
		t.Fatal("comments")
	}
	p.thread = false
	p.threadRoot = 8
	if has() {
		t.Fatal("topic")
	}
	p.threadRoot = 0
	for _, id := range []int64{2, 4} {
		h.a.open(chatPick{ID: id})
		h.frames(2)
		if has() {
			t.Fatalf("offered statistics for %d", id)
		}
	}
	get := func() preferences.Menus {
		return preferences.Menus{menuChatHeader: {Order: []string{"theme", "info", "beginning"}, Hidden: []string{"beginning"}}}
	}
	items := arrangeMenu(get, menuChatHeader, []chatMenuAction{chatMenuInfo, chatMenuStatistics, chatMenuTheme, chatMenuBeginning}, chatHeaderActionID)
	if chatHeaderActionID(chatMenuStatistics) != "statistics" || !slices.Equal(items, []chatMenuAction{chatMenuTheme, chatMenuInfo, chatMenuStatistics}) {
		t.Fatal(items)
	}
}

func TestChannelStatsDialog(t *testing.T) {
	h := statsWindow(t, image.Pt(1000, 820))
	d := h.a.stats
	for _, close := range []func(){h.escape, func() { h.tap(h.a.catalog().T("viewer.close")) }, func() { queueClick(&h.router, f32.Pt(8, 8)); h.frames(3) }} {
		h.a.history.chatMenu.open = true
		h.frames(2)
		h.tap("Статистика")
		statsLoaded(t, h)
		if !h.shows("Обзор") {
			t.Fatal("no overview")
		}
		close()
		if d.shown() || d.page != nil || h.a.selected != 8 {
			t.Fatal("dialog did not close over the chat")
		}
	}
}

func TestChannelStatsOverviewPrecision(t *testing.T) {
	h := statsWindow(t, phoneSize)
	d := h.a.stats
	d.open(h.a.history.chatShown())
	statsLoaded(t, h)
	b := &d.page.data
	b.Followers = model.StatsValue{Current: 1234567, Previous: 1212345}
	b.Views = model.StatsValue{Current: 1357, Previous: 1567}
	b.StoryViews = model.StatsValue{Current: 12345.25}
	b.Notifications = 37.846
	h.frame()
	for _, want := range []string{"1234567", "+22222 (1,8%)", "1357", "12345,25", "37,85%"} {
		if !h.shows(want) {
			t.Errorf("missing overview value %q", want)
		}
	}
}

type heldStats struct {
	model.StatsStore
	started chan context.Context
	release chan struct{}
}

func (s heldStats) ChatStats(ctx context.Context, chat int64) (model.ChatStats, error) {
	s.started <- ctx
	<-s.release
	return model.ChatStats{}, errors.New("late")
}

func TestChannelStatsCancel(t *testing.T) {
	h := statsWindow(t, phoneSize)
	d := h.a.stats
	gate := heldStats{d.store, make(chan context.Context, 1), make(chan struct{})}
	d.store = gate
	d.open(h.a.history.chatShown())
	old := d.page.results
	ctx := <-gate.started
	h.frames(2)
	h.escape()
	d.store = gate.StatsStore
	d.open(h.a.history.chatShown())
	close(gate.release)
	if ctx.Err() == nil {
		t.Fatal("request not canceled")
	}
	<-old
	statsLoaded(t, h)
	if d.page.data.Followers.Current == 0 {
		t.Fatal("late result replaced overview")
	}
}

type statsFault struct{}

func (statsFault) Error() string { return "injected stats error" }
func (statsFault) Is(error) bool { panic("injected stats layout failure") }

func TestChannelStatsRecovery(t *testing.T) {
	h := statsWindow(t, phoneSize)
	d := h.a.stats
	d.open(h.a.history.chatShown())
	statsLoaded(t, h)
	d.page.err = statsFault{}
	var failure any
	func() { defer func() { failure = recover() }(); h.frame() }()
	if failure == nil || !h.a.RecoverFrame() || d.shown() {
		t.Fatal("statistics recovery failed", failure)
	}
	h.frames(2)
	h.chat("after statistics panic", 8)
}

func TestRenderChannelStats(t *testing.T) {
	dir := os.Getenv("STATS_PNG_DIR")
	if dir == "" {
		t.Skip("set STATS_PNG_DIR")
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	rendering(t, func(t *testing.T) {
		size := renderSize(image.Pt(980, 820), 1)
		h := statsWindow(t, size)
		save := func(name string) {
			t.Helper()
			h.frames(3)
			// One for each picture: renderFrames has its own, and with EGL
			// the end of one takes the other's context along.
			win, err := headless.NewWindow(size.X, size.Y)
			if err != nil {
				t.Fatal(err)
			}
			defer win.Release()
			saveInfoFrame(t, win, &h.ops, size, filepath.Join(dir, name+".png"))
		}
		h.a.history.chatMenu.open = true
		save("menu")
		h.a.history.chatMenu.open = false
		d := h.a.stats
		d.open(h.a.history.chatShown())
		statsLoaded(t, h)
		save("light")
		h.tap(h.a.catalog().T("nav.more"))
		save("export-menu")
		h.escape()
		h.dark = true
		save("dark")
		h.dark = false
		// Gains and losses must stay distinct even with a red system accent.
		red := appColors{accent: color.NRGBA{R: 255, A: 255}}
		for _, dark := range []bool{false, true} {
			colors := red.scheme(dark)
			name := "red-accent-light.png"
			if dark {
				name = "red-accent-dark.png"
			}
			renderFrames(t, image.Pt(800, 480), filepath.Join(dir, name), func(gtx layout.Context) {
				wdk.InitMaterialThemeInContext(gtx, testTheme(gtx, colors))
				d.layout(gtx, h.a.catalog())
			})
		}
		renderStatsLines(t, h, dir, save)
		renderStatsKinds(t, h, save)
		renderStatsZoom(t, h, dir, save)
		d.page.results = make(chan statsResult)
		save("loading")
		d.page.results = nil
		d.page.err = context.DeadlineExceeded
		save("retry")
		renderStatsPosts(t, h, save)
		renderStatsGroup(t, h, save)
	})
}
