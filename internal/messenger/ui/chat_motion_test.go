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

// TestRenderChatMotion saves the animations of a chat's window, each a sheet
// of its frames: the bars of the header, the pages that slide over the chat,
// the history as a message is sent.
//
//	CHAT_MOTION_PNG_DIR=/tmp/motion go test ./internal/messenger/ui -run RenderChatMotion
//
// CHAT_MOTION names one of them: header, page or send.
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
