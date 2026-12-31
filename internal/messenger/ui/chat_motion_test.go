// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"bytes"
	"context"
	"image"
	"image/draw"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"gioui.org/f32"
	"gioui.org/io/pointer"

	xdraw "golang.org/x/image/draw"

	"komarugram/internal/messenger/mockstore"
	"komarugram/internal/messenger/model"
)

// filmstrip is frames of an animation, one after another on a sheet.
type filmstrip struct {
	h      *columnHarness
	dir    string
	frames []*image.RGBA
	// area is what of the window it shows, scale of its pixels.
	area  image.Rectangle
	scale float32
	// cols is how many frames are in a row.
	cols int
}

func (f *filmstrip) take() {
	f.h.t.Helper()
	img, err := renderSnapshot(&f.h.ops, f.h.size)
	if err != nil {
		f.h.t.Fatal(err)
	}
	area := f.area
	if area.Empty() {
		area = img.Bounds()
	}
	size := image.Pt(int(float32(area.Dx())*f.scale), int(float32(area.Dy())*f.scale))
	out := image.NewRGBA(image.Rectangle{Max: size})
	xdraw.ApproxBiLinear.Scale(out, out.Bounds(), img, area, draw.Src, nil)
	f.frames = append(f.frames, out)
}

// film takes n frames, every apart.
func (f *filmstrip) film(n, every int) {
	f.h.t.Helper()
	for range n {
		f.take()
		f.h.frames(every)
	}
}

func (f *filmstrip) save(name string) {
	f.h.t.Helper()
	const gap = 6
	size := f.frames[0].Bounds().Size().Add(image.Pt(gap, gap))
	rows := (len(f.frames) + f.cols - 1) / f.cols
	sheet := image.NewRGBA(image.Rect(0, 0, size.X*f.cols+gap, size.Y*rows+gap))
	draw.Draw(sheet, sheet.Bounds(), image.Black, image.Point{}, draw.Src)
	for i, frame := range f.frames {
		at := image.Pt(gap+i%f.cols*size.X, gap+i/f.cols*size.Y)
		draw.Draw(sheet, frame.Bounds().Add(at), frame, image.Point{}, draw.Src)
	}
	f.frames = nil
	var b bytes.Buffer
	if err := png.Encode(&b, sheet); err != nil {
		f.h.t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.dir, name+".png"), b.Bytes(), 0o644); err != nil {
		f.h.t.Fatal(err)
	}
}

// countedStore is the demo with counters of the test's own.
type countedStore struct {
	*mockstore.Store
	change func(*model.Chat)
	marks  map[model.UnreadMark][]model.MessageID
}

func (s *countedStore) Chats() []model.Chat {
	chats := append([]model.Chat(nil), s.Store.FolderDialogs()...)
	for i := range chats {
		s.change(&chats[i])
	}
	return chats
}

func (s *countedStore) FolderDialogs() []model.Chat { return s.Chats() }

func (s *countedStore) Marked(_ int64, kind model.UnreadMark) (int, []model.MessageID) {
	return len(s.marks[kind]), s.marks[kind]
}
func (s *countedStore) SeeMarked(int64, model.UnreadMark, []model.MessageID) {}
func (s *countedStore) ReadMarked(context.Context, int64, model.UnreadMark) error {
	return nil
}

// TestRenderChatMotion saves the animations of a chat's window, each a sheet
// of its frames: the bars of the header, the pages that slide over the chat,
// the history as a message is sent and on
// its way to a message, what is selected, the counters.
//
//	CHAT_MOTION_PNG_DIR=/tmp/motion go test ./internal/messenger/ui -run RenderChatMotion
//
// CHAT_MOTION names one of them: header, page, send, jump,
// select, collectible or counter.
func TestRenderChatMotion(t *testing.T) { rendering(t, chatMotionRender) }

func chatMotionRender(t *testing.T) {
	scene := os.Getenv("CHAT_MOTION")
	shows := func(name string) bool { return scene == "" || scene == name }
	dir := os.Getenv("CHAT_MOTION_PNG_DIR")
	if dir == "" {
		t.Skip("set CHAT_MOTION_PNG_DIR to a directory")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	window := func(size image.Point, chat int64) (*columnHarness, *filmstrip) {
		h := newColumnHarness(t, size)
		if chat != 0 {
			h.a.open(chatPick{ID: chat})
		}
		h.frames(30)
		h.animated = true
		h.frames(30)
		return h, &filmstrip{h: h, dir: dir, scale: .5, cols: 3}
	}
	wide := image.Pt(1100, 760)
	if shows("header") {
		headerMotion(window(wide, mockstore.LandmarkChat))
		forumHeaderMotion(window(wide, mockstore.DemoForum))
	}
	// The pages over a chat, in both themes and on a phone.
	for _, screen := range []motionScreen{{"", wide, false}, {"-dark", wide, true}, {"-phone", phoneSize, false}} {
		if shows("page") {
			pageMotion(t, screen, window)
		}
	}
	if shows("send") {
		sendMotion(t, func() (*columnHarness, *filmstrip) { return window(wide, 5) })
	}
	if shows("jump") {
		at := func() (*columnHarness, *filmstrip) { return window(wide, 5) }
		jumpMotion(at, "")
		jumpMotion(at, "-dark")
	}
	if shows("select") {
		selectionMotion(window, "")
		selectionMotion(window, "-dark")
	}
	if shows("collectible") {
		for _, dark := range []string{"", "-dark"} {
			h, f := window(wide, 0)
			h.dark = dark != ""
			p, let := openHeldCollectible(h)
			f.area, f.scale, f.cols = image.Rect(330, 120, 770, 640), .6, 7
			f.take()
			let <- nil
			waitFor(t, "the answer", h.frame, func() bool { return h.a.info.collectible.info != nil })
			f.film(13, 2)
			f.save("collectible" + dark)
			// A second opening starts with the cached cover, before
			// Telegram answers, and keeps it through the refresh.
			p.closeCollectible()
			p.openCollectible("anna")
			waitFor(t, "the cached cover", h.frame, func() bool { return p.collectible.background != nil })
			f.film(7, 3)
			let <- nil
			waitFor(t, "the refresh", h.frame, func() bool { return p.collectible.info != nil })
			f.film(7, 3)
			f.save("collectible-cached" + dark)
		}
	}
	if shows("counter") {
		counterMotion(window(wide, 5))
	}
}

// motionScreen is a window to film in.
type motionScreen struct {
	name string
	size image.Point
	dark bool
}

// headerMotion films the bars of the header.
func headerMotion(h *columnHarness, f *filmstrip) {
	p := h.a.history
	page := h.a.drop.area
	f.area, f.scale, f.cols = image.Rect(page.Min.X, 0, page.Max.X, 90), 1, 1
	p.selection.setRow(p.messages[len(p.messages)-1].Key.MessageID, true)
	h.frame()
	f.film(7, 2)
	f.save("header-select")
	p.clearSelection()
	h.frame()
	f.film(7, 2)
	f.save("header-unselect")
	h.tap("Поиск сообщений")
	f.film(6, 2)
	p.chatSearch.field.SetText("привет")
	h.frames(60)
	f.take()
	f.save("header-search")
	p.selection.setRow(p.messages[len(p.messages)-1].Key.MessageID, true)
	h.frame()
	f.film(7, 2)
	f.save("header-select-over-search")
	p.clearSelection()
	h.frames(30)
	p.closeChatSearch()
	h.frame()
	f.film(7, 2)
	f.save("header-search-close")

}

// forumHeaderMotion films the search over the header of a forum's topics.
func forumHeaderMotion(h *columnHarness, f *filmstrip) {
	page := h.a.drop.area
	f.area, f.scale, f.cols = image.Rect(page.Min.X, 0, page.Max.X, 90), 1, 1
	h.tap("Поиск сообщений")
	h.frame()
	f.film(6, 2)
	h.a.forum.search.reset()
	h.frame()
	f.film(6, 2)
	f.save("header-forum-search")
}

// pageMotion films the pages that slide over a chat.
func pageMotion(t *testing.T, screen motionScreen, window func(image.Point, int64) (*columnHarness, *filmstrip)) {
	slide := func(name string, h *columnHarness, f *filmstrip, open, shut func()) {
		h.dark = screen.dark
		h.frames(3)
		open()
		h.frame()
		f.film(9, 3)
		f.save("page-" + name + screen.name)
		h.frames(40)
		shut()
		h.frame()
		f.film(9, 3)
		f.save("page-" + name + "-close" + screen.name)
	}
	h, f := window(screen.size, editsChat)
	m := h.editedMessage(isText)
	slide("edits", h, f, func() { h.a.history.openEdits(m) }, h.a.history.closeEdits)

	h, f = window(screen.size, mockstore.DemoForum)
	forum, _ := h.a.selectedChat()
	topics := h.a.store.(model.ForumSource).Topics(forum.ID).Topics
	slide("topic", h, f, func() { h.a.openTopic(forum, topics[0]) }, h.a.closeComments)

	h, f = window(screen.size, 0)
	var post *model.Message
	for _, c := range h.a.store.Chats() {
		if c.Kind != model.KindChannel {
			continue
		}
		for _, m := range h.a.store.(model.ConversationStore).History(c.ID).Messages {
			if m.Comments > 0 {
				post = &m
			}
		}
	}
	if post == nil {
		t.Fatal("the demo has no post with comments")
	}
	h.a.open(chatPick{ID: post.Key.ChatID})
	h.frames(30)
	slide("comments", h, f, func() { h.a.openComments(*post) }, h.a.closeComments)
}

// sendMotion films a message sent, and one that comes.
func sendMotion(t *testing.T, window func() (*columnHarness, *filmstrip)) {
	send := func(name, text string, elsewhere bool) {
		h, f := window()
		p := h.a.history
		before := len(p.messages)
		f.take()
		if elsewhere {
			if err := h.a.store.(interface {
				Send(context.Context, int64, model.OutgoingMessage) error
			}).Send(context.Background(), 5, model.OutgoingMessage{RandomID: 77, Text: text}); err != nil {
				t.Fatal(err)
			}
		} else {
			p.composer.submit(5, model.OutgoingMessage{Text: text})
		}
		waitFor(t, "the message", h.frame, func() bool { return len(p.messages) > before })
		f.film(8, 2)
		h.frames(30)
		f.save("send-" + name)
	}
	long := "Длинное сообщение, которое занимает несколько строк, чтобы было видно, как история над ним поднимается плавно, а не прыгает на всю его высоту разом.\nВторая строка.\nТретья строка.\nЧетвёртая строка."
	send("short", "Привет!", false)
	send("long", long, false)
	send("arrival", long, true)

}

// counterMotion films the counters of the list and of the buttons over the
// history.
func counterMotion(h *columnHarness, f *filmstrip) {
	t, page := h.t, h.a.drop.area
	counted := &countedStore{Store: h.a.store.(*mockstore.Store), change: func(*model.Chat) {}}
	h.a.store, h.a.history.source = counted, counted
	h.frames(30)
	first := h.a.store.Chats()
	f.area, f.scale, f.cols = image.Rect(page.Min.X-100, 100, page.Min.X, 290), 2, 8
	step := func(name string, change func(i int, c *model.Chat)) {
		t.Helper()
		counted.change = func(c *model.Chat) {
			if i := chatIndex(first, c.ID); i >= 0 {
				change(i, c)
			}
		}
		h.frame()
		f.film(8, 2)
		h.frames(30)
		f.save("counter-" + name)
	}
	set := func(unread, mentions, reactions int) func(int, *model.Chat) {
		return func(_ int, c *model.Chat) {
			c.Unread, c.UnreadMentions, c.UnreadReactions = unread, mentions, reactions
		}
	}
	step("none", set(0, 0, 0))
	step("comes", set(9, 1, 0))
	step("grows", set(12, 1, 0))
	step("falls", set(8, 1, 0))
	step("read", set(0, 0, 1))
	step("goes", set(0, 0, 0))

	f.area, f.scale, f.cols = image.Rect(page.Max.X-120, page.Max.Y-330, page.Max.X, page.Max.Y-60), 1.5, 8
	button := func(name string, mentions, reactions int) {
		t.Helper()
		ids := make([]model.MessageID, max(mentions, reactions))
		for i := range ids {
			ids[i] = model.MessageID(i + 1)
		}
		counted.marks = map[model.UnreadMark][]model.MessageID{model.UnreadMentions: ids[:mentions], model.UnreadReactions: ids[:reactions]}
		h.frame()
		f.film(8, 2)
		h.frames(30)
		f.save("buttons-" + name)
	}
	button("comes", 3, 2)
	button("changes", 4, 1)
	button("one-goes", 0, 1)
	button("goes", 0, 0)
}

// mouse clicks at pos with button.
func (h *columnHarness) mouse(pos f32.Point, button pointer.Buttons) {
	stamp := func() time.Duration { return time.Duration(h.now.UnixNano()) }
	h.router.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: pos, Time: stamp()})
	h.frame()
	h.router.Queue(pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: button, Position: pos, Time: stamp()})
	h.frame()
	h.router.Queue(pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: pos, Time: stamp()})
	h.frame()
}
