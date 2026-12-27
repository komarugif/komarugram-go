// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"errors"
	"image"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"gioui.org/gpu/headless"
	"gioui.org/io/pointer"
	"gioui.org/io/semantic"

	"komarugram/internal/messenger/model"
)

// boostGate is the demo's store with what a test says of the account's boosts.
type boostGate struct {
	model.BoostStore
	mine    *model.MyBoosts
	perGift int
	// given are the slots each ApplyBoosts had; hold keeps it waiting.
	given [][]int
	fail  error
	hold  chan struct{}
	// status fails the reads of the chat after a boost.
	status error
}

func (g *boostGate) MyBoosts(ctx context.Context, chat int64) (model.MyBoosts, error) {
	if g.mine != nil {
		return *g.mine, nil
	}
	return g.BoostStore.MyBoosts(ctx, chat)
}

func (g *boostGate) BoostStatus(ctx context.Context, chat int64) (model.BoostStatus, error) {
	if len(g.given) > 0 && g.status != nil {
		return model.BoostStatus{}, g.status
	}
	s, err := g.BoostStore.BoostStatus(ctx, chat)
	s.PerGift = g.perGift
	return s, err
}

func (g *boostGate) ApplyBoosts(ctx context.Context, chat int64, slots []int) error {
	g.given = append(g.given, slots)
	if g.hold != nil {
		<-g.hold
	}
	if g.fail != nil {
		return g.fail
	}
	return g.BoostStore.ApplyBoosts(ctx, chat, slots)
}

// boostWindow is the demo's window with the dialog that boosts chat.
func boostWindow(t *testing.T, size image.Point, chat int64) (*columnHarness, *boostGate) {
	t.Helper()
	h := newColumnHarness(t, size)
	gate := &boostGate{BoostStore: h.a.boosts.store, perGift: 3}
	h.a.boosts.boost.store = gate
	h.a.open(chatPick{ID: chat})
	h.frames(2)
	h.a.boosts.give(h.a.history.chatShown())
	h.boosted()
	return h, gate
}

// boosted waits for the dialog's request to end.
func (h *columnHarness) boosted() {
	h.t.Helper()
	d := &h.a.boosts.boost
	waitFor(h.t, "the boost's request", h.frame, func() bool { return d.results == nil })
	h.frames(3)
}

func TestBoostMenu(t *testing.T) {
	h := newColumnHarness(t, image.Pt(1000, 820))
	p := h.a.history
	for id, want := range map[int64][2]bool{8: {true, true}, 3: {true, true}, 4: {true, false}, 2: {false, false}} {
		h.a.open(chatPick{ID: id})
		h.frames(2)
		menu := p.chatMenuActions()
		if got := [2]bool{slices.Contains(menu, chatMenuBoost), slices.Contains(menu, chatMenuBoosts)}; got != want {
			t.Errorf("chat %d: boost and its page %v, want %v", id, got, want)
		}
	}
	h.a.open(chatPick{ID: 4})
	h.frames(2)
	p.chatMenu.open = true
	h.frames(2)
	h.tap("Забустить канал")
	if !h.a.boosts.boost.shown() {
		t.Fatal("the menu opened no dialog")
	}
	h.boosted()
	h.escape()
	h.frames(3)
	if h.a.boosts.shown() || h.a.selected != 4 {
		t.Fatal("Escape did not close it over the chat")
	}
}

func TestBoostLink(t *testing.T) {
	h := newColumnHarness(t, image.Pt(1000, 820))
	h.a.open(chatPick{ID: 2})
	h.frames(2)
	p := h.a.history
	link := model.TelegramLink{Kind: model.LinkUsername, Name: "x", Boost: true}
	channel, _ := chatByID(h.a.store.Chats(), 8)
	p.takeTelegramLink(tgLinkResult{link: link, chat: channel}, h.a.catalog())
	h.boosted()
	if !h.a.boosts.boost.shown() || h.a.selected != 2 {
		t.Fatal("the link did not boost over the chat it is in")
	}
	h.escape()
	h.frames(3)
	// Nobody to boost: the chat opens.
	person, _ := chatByID(h.a.store.Chats(), 5)
	p.takeTelegramLink(tgLinkResult{link: link, chat: person}, h.a.catalog())
	h.frames(3)
	if h.a.boosts.shown() || h.a.selected != 5 {
		t.Fatal("a link to a user", h.a.selected)
	}
}

// A free boost goes at once and just once, however often the button is
// pressed, and the dialog waits for its answer.
func TestBoostFree(t *testing.T) {
	h, gate := boostWindow(t, image.Pt(1000, 820), 8)
	d := &h.a.boosts.boost
	gate.hold = make(chan struct{})
	was := d.status.BoostCounters
	h.tap("Забустить канал")
	waitFor(t, "the boost to go", h.frame, func() bool { return d.giving })
	h.escape()
	d.open(model.Chat{ID: 3, Kind: model.KindGroup})
	h.frames(3)
	if !d.shown() || d.modal.closing || d.chat.ID != 8 {
		t.Fatal("left a boost that was going")
	}
	close(gate.hold)
	h.boosted()
	if len(gate.given) != 1 || !slices.Equal(gate.given[0], []int{1}) {
		t.Fatal("given", gate.given)
	}
	if s := d.status; s.Mine != 1 || s.Boosts != was.Boosts+1 || !h.shows("Вы забустили Material Design!") {
		t.Fatalf("%+v", s)
	}
}

// With no free boost the dialog asks which to take from other chats: one that
// waits cannot be picked, and nothing goes until one is.
func TestBoostReassign(t *testing.T) {
	h, gate := boostWindow(t, image.Pt(1000, 820), 3)
	d := &h.a.boosts.boost
	h.tap("Забустить группу")
	h.boosted()
	h.tap("Забустить ещё раз")
	h.boosted()
	if d.ask.kind != askReassign || len(d.ask.slots) != 4 || !d.ask.modal.Shown() {
		t.Fatalf("%+v", d.ask)
	}
	h.tap("Перенести")
	h.tap("Книжный клуб")
	if len(d.ask.picked()) != 0 || !d.ask.modal.Shown() || len(gate.given) != 1 {
		t.Fatal("took a boost that waits, or none")
	}
	h.tap("Соседи по дому")
	h.tap("Фото природы")
	h.tap("Перенести")
	h.boosted()
	if last := gate.given[len(gate.given)-1]; len(gate.given) != 2 || !slices.Equal(last, []int{3, 4}) {
		t.Fatal("given", gate.given)
	}
	if d.ask.modal.Shown() || d.status.Mine != 3 || d.modal.toast.Text() != "2 буста перенесено из 2 групп и каналов." {
		t.Fatal(d.status.Mine, d.modal.toast.Text())
	}
}

// Why there is no boost to give, as Telegram Desktop tells it.
func TestBoostRefusals(t *testing.T) {
	h, gate := boostWindow(t, image.Pt(1000, 820), 4)
	d := &h.a.boosts.boost
	other := model.BoostSlot{ID: 7, Chat: model.Chat{ID: 7, Kind: model.KindGroup, Title: "Соседи"}}
	waiting := other
	waiting.Cooldown = time.Now().Add(90 * time.Minute)
	for name, c := range map[string]struct {
		mine    model.MyBoosts
		perGift int
		kind    boostAskKind
		says    string
	}{
		"no Premium":       {model.MyBoosts{}, 3, askPremium, "Нужен Premium"},
		"Premium gifted":   {model.MyBoosts{Premium: true}, 0, askTell, "С подаренным Premium бустить нельзя"},
		"more for a gift":  {model.MyBoosts{Premium: true}, 3, askTell, "Нужны ещё бусты"},
		"all of them here": {model.MyBoosts{Premium: true, Here: []int{1}}, 0, askTell, "Вы уже бустите"},
		"too often":        {model.MyBoosts{Premium: true, Other: []model.BoostSlot{waiting}}, 3, askTell, "Слишком часто"},
		"one elsewhere":    {model.MyBoosts{Premium: true, Other: []model.BoostSlot{other}}, 3, askReplace, "Перенести"},
	} {
		gate.mine, d.status.PerGift = &c.mine, c.perGift
		h.tap("Забустить канал")
		h.boosted()
		if !d.ask.modal.Shown() || d.ask.kind != c.kind || !h.shows(c.says) {
			t.Errorf("%s: %q, kind %d", name, d.ask.title, d.ask.kind)
		}
		h.escape()
		h.frames(3)
		if d.ask.modal.Shown() || !d.shown() || len(gate.given) > 0 {
			t.Fatalf("%s: Escape did not leave just the question", name)
		}
	}
}

func TestBoostPremiumPage(t *testing.T) {
	h, gate := boostWindow(t, image.Pt(1000, 820), 4)
	gate.mine = &model.MyBoosts{}
	h.tap("Забустить канал")
	h.boosted()
	h.tap("Да")
	h.frames(3)
	if h.a.boosts.shown() || h.a.section.kind != sectionSettings || h.a.settings.section != settingsPremium {
		t.Fatal("the page about Premium did not open")
	}
}

// A boost refused is told of and may be tried again; one given to a chat that
// does not answer after is not given twice by the button.
func TestBoostFailures(t *testing.T) {
	h, gate := boostWindow(t, image.Pt(1000, 820), 8)
	d := &h.a.boosts.boost
	gate.fail = model.StatsWait{Delay: 90 * time.Second}
	h.tap("Забустить канал")
	h.boosted()
	if d.status.Mine != 0 || d.modal.toast.Text() != "Повторите через 2 минуты." {
		t.Fatal(d.modal.toast.Text())
	}
	gate.fail, gate.status = nil, errors.New("gone")
	h.tap("Забустить канал")
	h.boosted()
	if h.shows("Забустить канал") || !h.shows("Повторить") {
		t.Fatal("offers to boost, not knowing whether it has")
	}
	gate.status = nil
	h.tap("Повторить")
	h.boosted()
	if d.status.Mine != 1 || len(gate.given) != 2 {
		t.Fatal(d.status.Mine, gate.given)
	}
}

func TestBoostShare(t *testing.T) {
	const width, name = 400, 90
	last := float32(-1)
	for n := 10; n <= 20; n++ {
		share := boostShare(model.BoostCounters{Boosts: n, This: 10, Next: 20}, width, name, name)
		if share <= last || share > 1 {
			t.Fatal(n, share, last)
		}
		// The name of a level is not cut by the edge of the fill.
		if n > 10 && n < 20 && (share*width < name || share*width > width-name) {
			t.Fatal("cuts a name", n, share)
		}
		last = share
	}
}

func boostsWindow(t *testing.T, size image.Point, chat int64) (*columnHarness, *boostsPage) {
	t.Helper()
	h := newColumnHarness(t, size)
	h.a.open(chatPick{ID: chat})
	h.frames(2)
	d := &h.a.boosts.page
	d.open(h.a.history.chatShown())
	h.boostsLoaded()
	return h, d
}

func (h *columnHarness) boostsLoaded() {
	h.t.Helper()
	d := &h.a.boosts.page
	waitFor(h.t, "the boosts", h.frame, func() bool {
		return (d.status != nil || d.err != nil) && !d.boosters[0].loading && !d.boosters[1].loading
	})
	h.frames(3)
}

func TestBoostsPage(t *testing.T) {
	h, d := boostsWindow(t, image.Pt(1000, 820), 8)
	for _, want := range []string{"Бусты", "101", "Бустов до уровня", "t.me/boost/materialdesign"} {
		if !h.shows(want) {
			t.Errorf("no %q", want)
		}
	}
	h.tap("Копировать ссылку")
	if d.modal.toast.Text() != "Ссылка скопирована." {
		t.Error("not copied:", d.modal.toast.Text())
	}
	for want := 20; want <= 40; want += 10 {
		d.list.ScrollTo(100)
		h.frames(2)
		h.tap("Показать ещё")
		h.boostsLoaded()
		if n := len(d.boosters[0].rows); n != min(want, 34) {
			t.Fatal("rows", n, want)
		}
	}
	d.list.ScrollTo(3)
	h.frames(2)
	h.tap("6 подарков")
	h.frames(2)
	h.tap("Ещё не распределён")
	if !d.shown() || d.modal.toast.Text() != "Получатель определится, когда розыгрыш закончится." {
		t.Error(d.modal.toast.Text())
	}
	h.tap("Дмитрий Козлов")
	h.frames(3)
	if d.shown() || !h.a.info.modal.Shown() {
		t.Error("the profile of who boosts did not open")
	}
}

// The account's own boost is under its name, and opens its profile.
func TestBoostsPageSelf(t *testing.T) {
	h, d := boostsWindow(t, image.Pt(1000, 820), 8)
	d.list.ScrollTo(100)
	h.frames(2)
	h.tap(h.a.store.Me().Name())
	h.frames(3)
	if me := h.a.store.Me(); d.shown() || !h.a.info.visible || h.a.info.chat.ID != me.ID {
		t.Fatal("not the account's profile", h.a.info.chat)
	}
}

// boostsFault is a store that has failed its reads.
type boostsFault struct {
	model.BoostStore
	status, list error
}

func (f *boostsFault) BoostStatus(ctx context.Context, chat int64) (model.BoostStatus, error) {
	if f.status != nil {
		return model.BoostStatus{}, f.status
	}
	return f.BoostStore.BoostStatus(ctx, chat)
}

func (f *boostsFault) Boosters(ctx context.Context, chat int64, gifts bool, offset string) (model.BoostPage, error) {
	if f.list != nil {
		return model.BoostPage{}, f.list
	}
	return f.BoostStore.Boosters(ctx, chat, gifts, offset)
}

func TestBoostsPageErrors(t *testing.T) {
	h, d := boostsWindow(t, image.Pt(1000, 820), 8)
	fault := &boostsFault{BoostStore: d.store, status: errors.New("gone")}
	d.store = fault
	d.open(d.chat)
	h.boostsLoaded()
	if d.status != nil || !h.shows("Повторить") {
		t.Fatal("no error")
	}
	fault.status, fault.list = nil, errors.New("gone")
	h.tap("Повторить")
	h.boostsLoaded()
	d.list.ScrollTo(100)
	h.frames(2)
	fault.list = nil
	h.tap("Повторить")
	h.boostsLoaded()
	if len(d.boosters[0].rows) != 10 {
		t.Fatal("the list did not come", len(d.boosters[0].rows))
	}
}

func TestBoostRecovery(t *testing.T) {
	h, _ := boostWindow(t, phoneSize, 8)
	d := &h.a.boosts.boost
	perk := boostPerks[model.BoostStories]
	delete(boostPerks, model.BoostStories)
	var failure any
	func() { defer func() { failure = recover() }(); h.frame() }()
	boostPerks[model.BoostStories] = perk
	if failure == nil || !h.a.RecoverFrame() || d.shown() {
		t.Fatal("not recovered", failure)
	}
	h.frames(2)
	h.chat("after the panic", 8)
}

// A channel without the level for something is told so with the link to ask for
// boosts by, over the management, which keeps its edits all the way.
func TestBoostNeed(t *testing.T) {
	h := newColumnHarness(t, image.Pt(1000, 820))
	l := h.a.catalog()
	m := h.manageChannel()
	m.title.editor.SetText("New title")
	h.frames(2)
	m.wallpaper()
	h.frames(3)
	h.tap(l.T("manage.themes"))
	d := &h.a.boosts.boost
	h.boosted()
	if !d.shown() || d.need == nil || *d.need != (boostNeed{needWallpaper, 9}) || !h.shows("Обои канала") {
		t.Fatalf("%+v", d.need)
	}
	h.tap(l.T("info.copy_link"))
	if d.modal.toast.Text() != l.T("info.link_copied") || !d.shown() {
		t.Fatal("the link was not copied")
	}
	h.tap(l.T("boost.title"))
	h.boostsLoaded()
	page := &h.a.boosts.page
	if d.shown() || !page.shown() {
		t.Fatal("the page of boosts did not open")
	}
	page.list.ScrollTo(100)
	h.frames(2)
	h.tap("Мария Орлова")
	h.frames(3)
	if h.a.info.chat.Title != "Мария Орлова" {
		t.Fatal("no profile", h.a.info.chat.Title)
	}
	h.a.info.stepBack()
	h.frames(3)
	if h.a.info.manage != m || m.title.Text() != "New title" || m.top().key != "wallpaper" {
		t.Fatal("the management was left")
	}
}

// Where boosts lift a group's restrictions, a button that gives them is in the
// place of the message field, which is back once enough are given.
func TestBoostToWrite(t *testing.T) {
	h := newColumnHarness(t, image.Pt(1000, 820))
	l := h.a.catalog()
	h.a.open(chatPick{ID: 14})
	h.frames(3)
	h.tap(l.T("boost.to_write"))
	h.boosted()
	d := &h.a.boosts.boost
	if d.chat.ID != 14 || d.lifting() != 2 || !h.shows("Забустите группу 2 раза, чтобы снять ограничения на отправку.") {
		t.Fatal(d.chat, d.lifting())
	}
	h.tap(l.T("boost.give_group"))
	h.boosted()
	if !d.shown() || d.lifting() != 1 {
		t.Fatal("one of two given", d.lifting())
	}
	h.tap(l.T("boost.again"))
	h.boosted()
	h.tap("Фото природы")
	h.tap(l.T("boost.reassign"))
	h.boosted()
	if d.shown() || h.shows(l.T("boost.to_write")) {
		t.Fatal("the account may write, and is not let", d.lifting())
	}
}

func TestBoostRules(t *testing.T) {
	h, d := boostsWindow(t, image.Pt(1000, 820), 3)
	waitFor(t, "the rules", h.frame, func() bool { return d.rules != nil })
	h.frames(3)
	lift := func() int {
		r, err := h.a.boosts.store.BoostRules(t.Context(), 3)
		if err != nil {
			t.Fatal(err)
		}
		return r.ToLift
	}
	h.tap("Не ограничивать бустеров")
	h.frames(3)
	if lift() != 0 {
		t.Fatal("asked before the choice rested")
	}
	waitFor(t, "saved", h.frame, func() bool { return d.rules.saved == 1 })
	if lift() != 1 {
		t.Fatal(lift())
	}
	// A choice still resting is saved as the page goes.
	d.rules.want = 4
	h.escape()
	waitFor(t, "closed", h.frame, func() bool { return !d.shown() })
	waitFor(t, "saved after", h.frame, func() bool { return lift() == 4 })
	// A channel has none.
	d.open(model.Chat{ID: 8, Kind: model.KindChannel})
	h.boostsLoaded()
	if d.rules != nil {
		t.Fatal("rules of a channel")
	}
}

type rulesFault struct{ model.BoostStore }

func (rulesFault) SetBoostsToLift(context.Context, int64, int) error { return errors.New("gone") }

func TestBoostRulesRefused(t *testing.T) {
	h, d := boostsWindow(t, image.Pt(1000, 820), 3)
	waitFor(t, "the rules", h.frame, func() bool { return d.rules != nil })
	d.rules.store = rulesFault{d.store}
	h.frames(3)
	h.tap("Не ограничивать бустеров")
	waitFor(t, "refused", h.frame, func() bool { return d.modal.toast.Text() != "" })
	if d.rules.want != 0 || len(d.rules.on.GetValues()) != 0 {
		t.Fatal("shows a choice Telegram does not have")
	}
}

// The boosts of a group's member are beside their name, and boost it too.
func TestBoostMark(t *testing.T) {
	h := newColumnHarness(t, image.Pt(1000, 820))
	h.a.open(chatPick{ID: 14})
	waitFor(t, "a member's boosts", h.frame, func() bool { return h.shows("2 буста") })
	// Out from under the bars over the history.
	h.a.history.jumpTo(312)
	h.frames(60)
	h.tap("2 буста")
	h.frames(3)
	if !h.a.boosts.boost.shown() || h.a.boosts.boost.chat.ID != 14 {
		t.Fatal("the mark opened nothing")
	}
}

func TestRenderBoosts(t *testing.T) {
	dir := os.Getenv("BOOST_PNG_DIR")
	if dir == "" {
		t.Skip("set BOOST_PNG_DIR")
	}
	dir, err := filepath.Abs(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	t.Chdir(assetsRoot)
	rendering(t, func(t *testing.T) {
		size := renderSize(image.Pt(900, 820), 1)
		h, gate := boostWindow(t, size, 8)
		save := func(name string) {
			t.Helper()
			h.frames(3)
			// One for each picture: with EGL two at once break each other.
			win, err := headless.NewWindow(size.X, size.Y)
			if err != nil {
				t.Fatal(err)
			}
			defer win.Release()
			saveInfoFrame(t, win, &h.ops, size, filepath.Join(dir, name+".png"))
		}
		hover := func(label string) {
			at := center(semanticsOf(&h.router).control(t, semantic.Button, label).Desc.Bounds)
			h.router.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: at})
			h.frames(20)
		}
		away := func() {
			h.router.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse})
			h.frames(20)
		}
		both := func(name string) {
			save(name)
			h.dark = true
			save(name + "-dark")
			h.dark = false
		}
		d, page := &h.a.boosts.boost, &h.a.boosts.page
		both("boost")
		hover("Забустить канал")
		save("boost-hover")
		away()
		h.tap("Забустить канал")
		h.boosted()
		d.modal.toast.Hide()
		both("boosted")
		d.list.ScrollTo(3)
		save("levels")
		h.tap("Забустить ещё раз")
		h.boosted()
		save("reassign")
		h.tap("Соседи по дому")
		h.tap("Фото природы")
		h.frames(20)
		both("reassign-picked")
		h.escape()
		h.frames(20)
		away()
		one := model.BoostSlot{ID: 7, Chat: model.Chat{ID: 7, Kind: model.KindGroup, Title: "Соседи по дому"}}
		for name, mine := range map[string]model.MyBoosts{
			"replace": {Premium: true, Other: []model.BoostSlot{one}}, "premium": {}, "more": {Premium: true, Here: []int{1}},
		} {
			gate.mine = &mine
			d.choose(mine, h.a.catalog())
			h.frames(20)
			save(name)
			h.escape()
			h.frames(20)
		}
		gate.mine = nil
		d.loaded = false
		save("loading")
		d.err = context.DeadlineExceeded
		save("error")
		h.escape()
		h.frames(20)
		h.a.open(chatPick{ID: 3})
		h.frames(2)
		h.a.boosts.give(h.a.history.chatShown())
		h.boosted()
		save("group")
		h.escape()
		h.frames(20)

		h.a.history.chatMenu.open = true
		save("menu")
		h.a.history.chatMenu.open = false
		page.open(h.a.history.chatShown())
		h.boostsLoaded()
		save("page-group")
		waitFor(t, "the rules", h.frame, func() bool { return page.rules != nil })
		page.list.ScrollTo(1)
		h.tap("Не ограничивать бустеров")
		page.rules.boosts.SetValue(3)
		page.rules.want = 3
		h.frames(30)
		both("rules")
		h.escape()
		h.frames(20)
		h.a.open(chatPick{ID: 14})
		h.frames(10)
		both("write")
		h.a.history.jumpTo(312)
		h.frames(60)
		both("mark")
		hover(h.a.catalog().Count("boost.boosts", 2, nil))
		save("mark-hover")
		away()
		h.a.boosts.lift(h.a.history.chatShown(), 2)
		h.boosted()
		save("lift")
		h.escape()
		h.frames(20)
		h.a.boosts.ask(model.Chat{ID: 8, Kind: model.KindChannel, Title: "Material Design"}, boostNeed{needWallpaper, 9})
		h.boosted()
		both("need")
		hover(h.a.catalog().T("boost.title"))
		save("need-hover")
		h.escape()
		h.frames(20)
		away()
		h.a.open(chatPick{ID: 8})
		h.frames(2)
		page.open(h.a.history.chatShown())
		h.boostsLoaded()
		both("page")
		hover("t.me/boost/materialdesign")
		save("page-hover")
		away()
		page.list.ScrollTo(3)
		both("page-list")
		hover("Мария Орлова")
		save("page-row-hover")
		away()
		h.tap("6 подарков")
		h.frames(20)
		both("page-gifts")
	})
}
