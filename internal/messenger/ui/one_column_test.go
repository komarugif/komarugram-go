// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"gio-mw/defaults/schemes"
	"gio-mw/wdk"

	"gioui.org/f32"
	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"komarugram/internal/messenger/mockstore"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/preferences"
	"komarugram/pkg/audio"
)

// phoneSize is a phone's page in a browser, in dp.
var phoneSize = image.Pt(390, 844)

// columnHarness is the client's window on the demo's chats, at a size that
// can change, used with a finger and the keyboard.
type columnHarness struct {
	*settingsWindow
	t    *testing.T
	ops  op.Ops
	now  time.Time
	size image.Point
	dark bool
	// over is drawn over the window, which then takes no input, as a
	// content over it does; nil for none, and it tells whether it is there.
	over func(gtx layout.Context) bool
	// at is where the pointer was moved last (pictureAt).
	at f32.Point
	// animated leaves the animations on.
	animated bool
	// disabled are the animations the settings turn off.
	disabled wdk.AnimationKind
}

func newColumnHarness(t *testing.T, size image.Point) *columnHarness {
	return newColumnHarnessLanguage(t, size, "ru")
}

func newColumnHarnessLanguage(t *testing.T, size image.Point, lang string) *columnHarness {
	w := newSettingsWindow(t, lang, preferences.ThemeLight, size)
	t.Cleanup(w.close)
	w.a.section = section{kind: sectionAll}
	h := &columnHarness{settingsWindow: w, t: t, now: time.Unix(1000, 0), size: size}
	h.frames(2)
	return h
}

func (h *columnHarness) frame() {
	settleBubble()
	h.ops.Reset()
	h.now = h.now.Add(time.Second / 60)
	gtx := layout.Context{Ops: &h.ops, Source: h.router.Source(), Now: h.now, Constraints: layout.Exact(h.size), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Values: map[string]any{}}
	colors := schemes.SchemeBaselineLight()
	if h.dark {
		colors = schemes.SchemeBaselineDark()
	}
	wdk.InitMaterialThemeInContext(gtx, testTheme(gtx, colors))
	if !h.animated {
		wdk.SetAnimationsEnabled(gtx, false)
	}
	wdk.SetDisabledAnimations(gtx, h.disabled)
	call, covered := op.CallOp{}, false
	if h.over != nil {
		macro := op.Record(gtx.Ops)
		covered = h.over(gtx)
		call = macro.Stop()
	}
	main := gtx
	if covered {
		main = gtx.Disabled()
	}
	h.a.Update(main)
	h.a.Layout(main)
	if covered {
		call.Add(gtx.Ops)
	}
	h.router.Frame(&h.ops)
}

func (h *columnHarness) frames(n int) {
	for range n {
		h.frame()
	}
}

// idle lets d pass with the frames that are asked for alone, as a window with
// nothing moving over it does.
func (h *columnHarness) idle(d time.Duration) {
	// The router tells the time asked for once: it is kept till it comes.
	at, asked := h.router.WakeupTime()
	for end := h.now.Add(d); h.now.Before(end); {
		if asked && !at.After(h.now) {
			h.frame()
			at, asked = h.router.WakeupTime()
			continue
		}
		h.now = h.now.Add(time.Second / 60)
	}
}

func (h *columnHarness) finger() finger {
	return finger{id: 1, router: &h.router, now: &h.now, frame: h.frame}
}

// tap taps the last control drawn of those named label, where it starts.
func (h *columnHarness) tap(label string) {
	h.t.Helper()
	found := semanticsOf(&h.router).labeled(label)
	if len(found) == 0 {
		h.t.Fatalf("no %q on the screen", label)
	}
	r := found[len(found)-1].Desc.Bounds
	h.finger().tap(layout.FPt(r.Min).Add(f32.Pt(float32(min(24, r.Dx()/2)), float32(min(24, r.Dy()/2)))))
	h.frames(2)
}

func (h *columnHarness) escape() {
	h.router.Queue(key.Event{Name: key.NameEscape, State: key.Press}, key.Event{Name: key.NameEscape, State: key.Release})
	h.frames(2)
}

func (h *columnHarness) shows(label string) bool {
	return len(semanticsOf(&h.router).labeled(label)) > 0
}

// list fails unless the list of chats takes the window alone.
func (h *columnHarness) list(when string) {
	h.t.Helper()
	if h.a.chatOpen() || h.a.selected != 0 || !h.shows("Меню") || h.shows("Назад") {
		h.t.Fatalf("%s: the list of chats is not alone on the screen (chat %d)", when, h.a.selected)
	}
	if got := h.a.shownChat.Load(); got != 0 {
		h.t.Fatalf("%s: chat %d is told to be on the screen", when, got)
	}
}

// chat fails unless the chat takes the window alone.
func (h *columnHarness) chat(when string, id int64) {
	h.t.Helper()
	if !h.a.chatOpen() || h.a.selected != id || h.shows("Меню") || !h.shows("Назад") {
		h.t.Fatalf("%s: chat %d is not alone on the screen (chat %d)", when, id, h.a.selected)
	}
}

// On a phone the list and a chat take the window in turns: a tap opens the
// chat, its Back button and Escape, which the browser's Back sends, leave it.
func TestOneColumn(t *testing.T) {
	h := newColumnHarness(t, phoneSize)
	h.list("at first")
	for _, leave := range []struct {
		name string
		do   func()
	}{{"button", func() { h.tap("Назад") }}, {"Escape", h.escape}} {
		h.tap("Мама")
		h.chat("tapped", 5)
		leave.do()
		h.list(leave.name)
		if h.a.chats.row(5).click.Hovered() {
			t.Fatalf("%s: the row tapped still looks hovered", leave.name)
		}
	}
	if !h.a.section.showsChats() {
		t.Fatal("leaving a chat left the chats")
	}
	h.escape()
	h.list("Escape on the list")
}

// Escape closes what is open in the chat before it leaves the chat.
func TestOneColumnEscapeClosesOverlaysFirst(t *testing.T) {
	h := newColumnHarness(t, phoneSize)
	h.tap("Мама")
	p := h.a.history
	for _, tc := range []struct {
		name string
		open func()
		shut func() bool
	}{
		{"search", func() { p.openChatSearch(h.context()) }, func() bool { return !p.chatSearch.open }},
		{"menu", func() { p.chatMenu.open = true }, func() bool { return !p.chatMenu.open }},
		{"selection", func() {
			p.selection.selected = map[model.MessageID]bool{p.messages[0].Key.MessageID: true}
		}, func() bool { return p.selectionCount() == 0 }},
		{"info", func() {
			c, _ := h.a.selectedChat()
			h.a.info.Open(c)
		}, func() bool { return !h.a.info.visible || h.a.info.modal.closing }},
	} {
		tc.open()
		h.frames(2)
		if tc.shut() {
			t.Fatalf("%s did not open", tc.name)
		}
		h.escape()
		if !tc.shut() {
			t.Fatalf("Escape did not close the %s", tc.name)
		}
		h.frames(30)
		h.chat("after the "+tc.name, 5)
	}
	h.escape()
	h.list("nothing over the chat")
}

func (h *columnHarness) context() layout.Context {
	return layout.Context{Ops: new(op.Ops), Source: h.router.Source(), Now: h.now, Constraints: layout.Exact(h.size), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Values: map[string]any{}}
}

// Back goes a step at a time: from the comments to their channel, from a
// chat to the one it was opened from, and only then to the list.
func TestOneColumnStepsBack(t *testing.T) {
	h := newColumnHarness(t, phoneSize)
	a := h.a
	// The channel is in a community, whose row the list shows for it.
	a.open(chatPick{ID: 4})
	h.frames(2)
	h.chat("the channel", 4)
	a.openComments(a.history.messages[0])
	h.frames(2)
	h.escape()
	if a.thread != nil {
		t.Fatal("Escape did not close the comments")
	}
	h.chat("the comments closed", 4)
	from, _ := a.selectedChat()
	to, _ := chatByID(a.store.Chats(), 3)
	a.openReturning(to, from, nil)
	h.frames(2)
	h.chat("the chat opened from the channel", 3)
	h.escape()
	h.chat("a step back", 4)
	h.escape()
	h.list("the last step")

	// A forum's topics are a page of the chat, a topic is open over it.
	h.a.open(chatPick{ID: mockstore.DemoForum})
	h.frames(2)
	h.chat("the forum", mockstore.DemoForum)
	forum, _ := a.selectedChat()
	a.openTopic(forum, model.Topic{ID: 3, Title: "Вопросы новичков"})
	h.frames(2)
	h.tap("Назад")
	h.chat("the topic closed", mockstore.DemoForum)
	h.tap("Назад")
	h.list("the forum left")
}

// play plays a voice message of the demo, without a sound.
func (h *columnHarness) play() {
	h.t.Helper()
	a := h.a
	a.history.audio.prepare = func(src audio.Source) (audioPlayback, error) { return &silentPlayback{src: src}, nil }
	for _, m := range a.store.(model.ConversationStore).History(2).Messages {
		if m.Kind != model.MessageVoice {
			continue
		}
		a.history.audio.toggle(a.history, m, -1)
		waitFor(h.t, "the voice message to play", h.frame, func() bool { return a.history.audio.state(m).playing })
		return
	}
	h.t.Fatal("no voice message in the demo")
}

// What plays has its bar over the list too, whose rows are under it: there is
// no page beside the list to show it.
func TestOneColumnAudioBarOverList(t *testing.T) {
	h := newColumnHarness(t, phoneSize)
	top := func() int { return semanticsOf(&h.router).labeled("Меню")[0].Desc.Bounds.Min.Y }
	before := top()
	h.play()
	h.frames(2)
	h.list("while it plays")
	if got := top() - before; got != int(audioBarHeight) {
		t.Fatalf("the list moved down by %d", got)
	}
	h.tap("Мама")
	h.chat("under the bar", 5)
	h.tap("Назад")
	h.list("back under the bar")
	h.tap("Закрыть")
	if h.a.history.audioBarLive() {
		t.Fatal("the bar over the list did not stop what plays")
	}
}

// Saved Messages are a section and a chat at once: leaving them must not
// open them again. A folder asked for while a chat is open shows its list.
func TestOneColumnSections(t *testing.T) {
	h := newColumnHarness(t, phoneSize)
	h.a.openSection(h.context(), section{kind: sectionSaved})
	h.frames(2)
	h.chat("Saved Messages", 1)
	h.escape()
	h.list("Saved Messages left")

	h.tap("Мама")
	h.a.openInviteFolder(2)
	h.frames(2)
	h.list("a folder opened over a chat")
	if h.a.section.folder != 2 {
		t.Fatalf("section %+v", h.a.section)
	}

	// Back from what was found is to the results.
	h.a.openSection(h.context(), section{kind: sectionSearch})
	h.frames(2)
	h.a.open(chatPick{ID: 3})
	h.frames(2)
	h.chat("a chat found", 3)
	h.escape()
	h.list("back to the search")
	h.a.open(chatPick{ID: 3})
	h.frames(2)
	h.a.openSection(h.context(), section{kind: sectionSearch})
	h.frames(2)
	h.list("the search asked for again")
	if h.a.section.kind != sectionSearch {
		t.Fatalf("section %+v", h.a.section)
	}
}

// Where both columns fit nothing changes: the chat stays beside the list,
// has no Back button, and Escape does not leave it. A window made narrow
// keeps the chat, and one made wide again has both.
func TestOneColumnOnlyWhereTwoDoNotFit(t *testing.T) {
	both := int(listMinWidth + pageMinWidth)
	h := newColumnHarness(t, image.Pt(both, 844))
	h.tap("Мама")
	beside := func(when string) {
		t.Helper()
		if h.a.oneColumn || h.a.selected != 5 || !h.shows("Меню") || h.shows("Назад") {
			t.Fatalf("%s: the chat is not beside the list", when)
		}
	}
	beside("wide")
	h.escape()
	beside("after Escape")
	h.size.X = both - 1
	h.frames(2)
	h.chat("made narrow", 5)
	h.size.X = both
	h.frames(2)
	beside("made wide again")
}

// TestRenderOneColumn saves what a phone's window shows as PNGs in
// ONE_COLUMN_PNG_DIR.
func TestRenderOneColumn(t *testing.T) {
	dir := os.Getenv("ONE_COLUMN_PNG_DIR")
	if dir == "" {
		t.Skip("ONE_COLUMN_PNG_DIR is not set")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, v := range []struct {
		name string
		size image.Point
		dark bool
	}{
		{"phone", phoneSize, false}, {"phone-dark", phoneSize, true},
		{"narrowest", image.Pt(360, 640), false}, {"widest", image.Pt(579, 800), false}, {"two-columns", image.Pt(580, 800), false},
	} {
		t.Run(v.name, func(t *testing.T) {
			rendering(t, func(t *testing.T) {
				h := newColumnHarness(t, v.size)
				h.dark = v.dark
				a := h.a
				save := func(name string) {
					t.Helper()
					h.frames(40)
					for _, p := range []*chatPage{a.history, a.comments} {
						// The demo's sticker is a file of the repository's root.
						p.toast.Hide()
					}
					h.frame()
					img, err := renderSnapshot(&h.ops, h.size)
					if err != nil {
						t.Fatal(err)
					}
					f, err := os.Create(filepath.Join(dir, v.name+"-"+name+".png"))
					if err != nil {
						t.Fatal(err)
					}
					defer f.Close()
					if err := png.Encode(f, img); err != nil {
						t.Fatal(err)
					}
				}
				save("list")
				if v.size == phoneSize && !v.dark {
					h.play()
					save("list-playing")
					a.history.audio.stop()
				}
				a.open(chatPick{ID: 3})
				save("chat")
				if v.size != phoneSize || v.dark {
					return
				}
				p := a.history
				p.openChatSearch(h.context())
				save("chat-search")
				p.closeChatSearch()
				p.selection.selected = map[model.MessageID]bool{p.messages[0].Key.MessageID: true}
				save("selection")
				// After the frames that settle: the tooltip waits half a second.
				at := hoverLabel(t, &h.router, "Удалить")
				save("selection-hover")
				h.router.Queue(pointer.Event{Kind: pointer.Cancel, Source: pointer.Mouse, Position: at})
				p.clearSelection()
				c, _ := a.selectedChat()
				a.info.Open(c)
				save("info")
				a.info.Close()
				h.frames(40)
				a.open(chatPick{ID: 4})
				h.frames(2)
				a.openComments(p.messages[0])
				save("comments")
				a.closeComments()
				a.open(chatPick{ID: mockstore.DemoForum})
				save("forum")
				for _, s := range []struct {
					name string
					kind sectionKind
				}{{"search", sectionSearch}, {"news", sectionNews}, {"settings", sectionSettings}, {"downloads", sectionDownloads}} {
					a.openSection(h.context(), section{kind: s.kind})
					save(s.name)
				}
			})
		})
	}
}

// The bar over selected messages keeps every action inside a phone's window,
// and each does what its icon says.
func TestSelectionBarFitsPhone(t *testing.T) {
	h := newColumnHarness(t, image.Pt(360, 640))
	h.a.open(chatPick{ID: 3})
	h.frames(2)
	p := h.a.history
	pick := func() {
		p.selection.selected = map[model.MessageID]bool{p.messages[0].Key.MessageID: true}
		h.frames(2)
	}
	pick()
	window := image.Rectangle{Max: h.size}
	for _, name := range []string{"Отмена", "Снимок", "Переслать", "Удалить"} {
		if r := semanticsOf(&h.router).node(t, name).Desc.Bounds; !r.In(window) || r.Dx() < 40 {
			t.Errorf("%s is at %v in a window of %v", name, r, h.size)
		}
	}
	h.tap("Переслать")
	if !p.forwarding.modal.Shown() {
		t.Fatal("forward did not open the picker")
	}
	h.escape()
	h.frames(40)
	h.tap("Отмена")
	if p.selectionCount() != 0 {
		t.Fatal("the cross did not close the selection")
	}
}

// Back from a section other than the chats goes a step at a time to the list
// of all chats, where nothing takes it: Android leaves the client then.
func TestOneColumnSectionsBack(t *testing.T) {
	h := newColumnHarness(t, phoneSize)
	a := h.a
	taken := func() bool {
		return h.router.WantsKey(key.Event{Name: key.NameEscape, State: key.Press})
	}
	all := section{kind: sectionAll}
	for _, sec := range []section{
		{kind: sectionSettings}, {kind: sectionDownloads}, {kind: sectionProfile}, {kind: sectionMoney}, {kind: sectionMarket},
		{kind: sectionNews}, {kind: sectionArchive}, {kind: sectionFolder, folder: 2},
	} {
		a.openSection(h.context(), sec)
		h.frames(2)
		if a.section != sec || !taken() {
			t.Fatalf("section %+v: at %+v, Back taken: %v", sec, a.section, taken())
		}
		h.escape()
		if a.section != all {
			t.Fatalf("Back from %+v is to %+v", sec, a.section)
		}
	}
	h.list("the sections left")
	if taken() {
		t.Fatal("the list of all chats takes Back")
	}

	a.openSection(h.context(), section{kind: sectionSettings})
	a.settings.show(settingsData)
	a.settings.show(settingsNetwork)
	h.frames(2)
	for _, want := range []settingsSection{settingsData, settingsMain} {
		h.escape()
		if a.section.kind != sectionSettings || a.settings.section != want {
			t.Fatalf("section %+v, settings at %v, want %v", a.section, a.settings.section, want)
		}
	}
	// The search goes back to where it was opened.
	a.openSection(h.context(), section{kind: sectionSearch})
	h.frames(2)
	h.escape()
	if a.section.kind != sectionSettings {
		t.Fatalf("Back from the search is to %+v", a.section)
	}
	h.escape()
	h.list("the settings left")
}

// In a wide window Escape leaves neither a chat nor a section, but the
// system's Back does.
func TestTwoColumnsBack(t *testing.T) {
	old := systemBack
	t.Cleanup(func() { systemBack = old })
	for _, systemBack = range []bool{false, true} {
		h := newColumnHarness(t, image.Pt(1200, 800))
		a := h.a
		a.open(chatPick{ID: 5})
		h.frames(2)
		h.escape()
		if left := a.selected == 0; left != systemBack {
			t.Fatalf("system's Back %v: the chat left: %v", systemBack, left)
		}
		a.openSection(h.context(), section{kind: sectionSettings})
		h.frames(2)
		h.escape()
		if left := a.section.kind == sectionAll; left != systemBack {
			t.Fatalf("system's Back %v: the settings left: %v", systemBack, left)
		}
	}
}

// On a phone the message field takes the focus of an opened chat for a
// keyboard of keys, and leaves the one of the screen closed until the field
// is tapped or a reply is begun.
func TestQuietMessageField(t *testing.T) {
	old := quietFocus
	quietFocus = true
	t.Cleanup(func() { quietFocus = old })
	h := newColumnHarness(t, phoneSize)
	opened := func(do func()) bool {
		h.router.TextInputState()
		open := false
		do()
		for range 6 {
			h.frame()
			switch h.router.TextInputState() {
			case input.TextInputOpen:
				open = true
			case input.TextInputClose:
				open = false
			}
		}
		return open
	}
	// No frame but those of opened, which see what each asks for.
	if opened(func() { h.a.open(chatPick{ID: 5}) }) {
		t.Fatal("opening a chat opened the keyboard of the screen")
	}
	p := h.a.history
	d := p.composer.draft(5)
	if !h.router.Source().Focused(&d.editor) {
		t.Fatal("the message field of the chat opened has no focus")
	}
	before := d.editor.Text()
	h.router.Queue(key.EditEvent{Text: "ы"})
	h.frames(2)
	if d.editor.Text() == before {
		t.Fatal("a key typed nothing in the field")
	}
	if !opened(func() { p.composer.replyTo(h.context(), 5, p.messages[0]) }) {
		t.Fatal("a reply did not open the keyboard of the screen")
	}
}
