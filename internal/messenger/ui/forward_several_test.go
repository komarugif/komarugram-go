// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"gioui.org/f32"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"

	"komarugram/internal/messenger/model"
)

// forwardOf opens the dialog that forwards the message of chat that is says.
func (h *columnHarness) forwardOf(chat int64, is ...func(model.Message) bool) *forwardPicker {
	h.t.Helper()
	h.a.open(chatPick{ID: chat})
	p := h.a.history
	waitFor(h.t, "open chat", h.frame, func() bool { return p.chat == chat && len(p.messages) > 0 })
	var parts []model.Message
	for _, is := range is {
		i := slices.IndexFunc(p.messages, is)
		if i < 0 {
			h.t.Fatal("no such message in the chat")
		}
		parts = append(parts, messageParts(p.messages[i])...)
	}
	p.openForwardParts(h.context(), parts, false)
	h.frames(3)
	return &p.forwarding
}

// pick clicks the first n chats of the dialog, and returns their ids.
func (h *columnHarness) pickChats(f *forwardPicker, n int) []int64 {
	h.t.Helper()
	var ids []int64
	for _, c := range h.a.history.forwardTargets(h.context(), h.a.catalog()) {
		if len(ids) == n {
			break
		}
		if f.rows[c.ID] == nil {
			f.rows[c.ID] = new(chatPickerRow)
		}
		f.rows[c.ID].click.Click()
		h.frame()
		ids = append(ids, c.ID)
	}
	return ids
}

// overAvatar puts the pointer over the small avatar of c in the dialog, and
// lets the time pass that its tooltip takes.
func (h *columnHarness) overAvatar(c model.Chat) {
	h.t.Helper()
	// The chat list, drawn before the dialog, names the chats too.
	found := semanticsOf(&h.router).labeled(h.a.catalog().ChatTitle(c))
	if len(found) == 0 {
		h.t.Fatal("no avatar of the chat")
	}
	h.router.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: center(found[len(found)-1].Desc.Bounds)})
	h.frame()
	h.now = h.now.Add(time.Second)
	h.frame()
}

func forwardedFrom(m model.Message) bool { return m.Outgoing && m.ForwardPostID != 0 }

func TestForwardToSeveralChats(t *testing.T) {
	h := newColumnHarness(t, image.Pt(1000, 800))
	f := h.forwardOf(2, isText)
	l := h.a.catalog()
	h.tap(l.T("history.forward_next"))
	if f.confirming {
		t.Fatal("went on with no chat picked")
	}
	ids := h.pickChats(f, 4)
	// A second click takes the chat out.
	f.rows[ids[1]].click.Click()
	h.frame()
	ids = slices.Delete(ids, 1, 2)
	h.tap(l.T("history.forward_next"))
	if !f.confirming || !h.shows(l.Count("history.forward_confirm_several", 3, nil)) {
		t.Fatal("no question for three chats")
	}
	h.overAvatar(f.chosen[1])
	if tips := &f.avatars.tips; tips.shownAt.IsZero() || tips.text != l.ChatTitle(f.chosen[1]) {
		t.Fatalf("over an avatar the tooltip is %q", tips.text)
	}
	if h.shows(l.T("history.forward_go_to")) {
		t.Fatal("offers to go to one of several chats")
	}
	f.back.click.Click()
	h.frames(2)
	if f.confirming || len(f.chosen) != 3 {
		t.Fatal("back lost the chats", f.chosen)
	}
	h.tap(l.T("history.forward_next"))
	before := map[int64]int{}
	for _, id := range ids {
		before[id] = len(h.a.history.source.History(id).Messages)
	}
	f.confirm.click.Click()
	waitFor(t, "the forwards", h.frame, func() bool {
		return !slices.ContainsFunc(ids, func(id int64) bool {
			ms := h.a.history.source.History(id).Messages
			return len(ms) != before[id]+1 || !forwardedFrom(ms[len(ms)-1])
		})
	})
	waitFor(t, "the dialog to close", h.frame, func() bool { return !f.modal.Shown() })
	if f.preview.page != nil {
		t.Fatal("the closed dialog keeps its preview")
	}
	if got, want := h.a.history.toast.text, l.Count("history.forwarding", 3, nil); got != want {
		t.Fatalf("told %q, want %q", got, want)
	}
}

func TestForwardChatsMost(t *testing.T) {
	h := newColumnHarness(t, image.Pt(1000, 800))
	f := h.forwardOf(2, isText)
	for i := range model.ForwardChatsMost + 1 {
		f.pick(model.Chat{ID: int64(1000 + i), Title: fmt.Sprint(i)}, h.a.catalog())
	}
	if len(f.chosen) != model.ForwardChatsMost || f.modal.toast.text == "" {
		t.Fatal("picked", len(f.chosen))
	}
	f.pick(f.chosen[0], h.a.catalog())
	f.pick(model.Chat{ID: 1}, h.a.catalog())
	if len(f.chosen) != model.ForwardChatsMost || f.chosen[len(f.chosen)-1].ID != 1 {
		t.Fatal("no room after a chat was taken out")
	}
}

// The preview has the messages as they come: whose they are, or not, and
// their captions, or not, as the switches say.
func TestForwardPreviewFollowsOptions(t *testing.T) {
	h := newColumnHarness(t, image.Pt(1000, 800))
	f := h.forwardOf(3, isAlbum, isText)
	if !f.allowOptions {
		t.Fatal("demo forwarding options unavailable")
	}
	h.pickChats(f, 1)
	f.next.click.Click()
	h.frames(3)
	msgs := f.preview.msgs
	if len(msgs) != 2 || len(msgs[0].Attachments) < 2 || !msgs[0].Outgoing || msgs[1].ForwardName == "" || msgs[1].ForwardDate.IsZero() || msgs[1].Reactions != nil {
		t.Fatalf("preview %+v", msgs)
	}
	f.options.DropAuthor = true
	h.frame()
	if f.preview.msgs[1].ForwardName != "" || f.preview.msgs[1].Text == "" {
		t.Fatal("the preview tells the author, or lost the text")
	}
	f.options.DropCaptions = true
	h.frame()
	for _, part := range f.preview.msgs[0].Attachments {
		if part.Text != "" {
			t.Fatal("the preview has the caption")
		}
	}
	// It is only to look at.
	h.finger().tap(f32.Pt(500, 400))
	h.frames(3)
	if h.a.viewer.open || !f.modal.Shown() || !f.confirming {
		t.Fatal("the preview took a click")
	}
}

// What the account wrote in Saved Messages comes with no mark of a forward,
// what it forwarded there with whom it is from.
func TestForwardPreviewFromSaved(t *testing.T) {
	h := newColumnHarness(t, image.Pt(1000, 800))
	h.a.open(chatPick{ID: 1})
	p := h.a.history
	waitFor(t, "Saved Messages", h.frame, func() bool { return p.chat == 1 && len(p.messages) > 0 })
	written := p.messages[slices.IndexFunc(p.messages, isText)]
	written.ForwardFromID, written.ForwardName, written.ForwardDate = 0, "", time.Time{}
	kept := written
	kept.Key.MessageID++
	kept.ForwardFromID, kept.ForwardName, kept.ForwardDate = 7, "Bob", written.Date
	p.openForwardParts(h.context(), []model.Message{written, kept}, false)
	f := &p.forwarding
	h.pickChats(f, 1)
	f.next.click.Click()
	h.frames(3)
	msgs := f.preview.msgs
	if len(msgs) != 2 || msgs[0].ForwardName != "" || msgs[0].ForwardFromID != 0 || !msgs[0].ForwardDate.IsZero() {
		t.Fatalf("marked as a forward: %+v", msgs)
	}
	if msgs[1].ForwardName != "Bob" || msgs[1].ForwardDate.IsZero() {
		t.Fatalf("lost whom it is from: %+v", msgs[1])
	}
}

// A store that only knows immediate forwarding cannot honour a schedule.
func TestScheduledForwardRequiresOptions(t *testing.T) {
	s := new(menuStore)
	opts := model.ForwardOptions{Schedule: model.Schedule{WhenOnline: true}}
	err := forwardWithOptions(context.Background(), s, 2, []model.MessageID{1}, 3, opts)
	if err == nil || len(s.forwarded) != 0 {
		t.Fatal("forwarded immediately despite a schedule")
	}
}

// refusingStore forwards to every chat but those that refuse.
type refusingStore struct {
	*menuStore
	refuse map[int64]bool
}

func (s refusingStore) ForwardMessages(ctx context.Context, from int64, ids []model.MessageID, to int64) error {
	if s.refuse[to] {
		return errors.New("refused")
	}
	return s.menuStore.ForwardMessages(ctx, from, ids, to)
}

func TestForwardToSeveralPartlyFails(t *testing.T) {
	for _, tc := range []struct {
		refuse []int64
		closes bool
	}{{[]int64{8}, true}, {[]int64{8, 9}, false}} {
		refuse := map[int64]bool{}
		for _, id := range tc.refuse {
			refuse[id] = true
		}
		h := newMenuHarnessOn(t, nil, func(s *menuStore) model.ConversationStore { return refusingStore{s, refuse} })
		h.still = true
		h.page.chats = func() []model.Chat {
			return []model.Chat{{ID: 8, Kind: model.KindUser, Title: "Ann"}, {ID: 9, Kind: model.KindUser, Title: "Bob"}}
		}
		h.page.openForwardParts(layout.Context{Ops: new(op.Ops)}, h.page.messages[:1], false)
		f := &h.page.forwarding
		h.frames(3)
		for _, id := range []int64{8, 9} {
			f.rows[id].click.Click()
			h.frame()
		}
		f.next.click.Click()
		h.frames(2)
		f.confirm.click.Click()
		h.frame()
		waitFor(t, "the outcome", h.frame, func() bool { return !f.busy })
		h.frames(5)
		if f.modal.Shown() == tc.closes {
			t.Fatal("the dialog is open:", f.modal.Shown())
		}
		told := h.page.toast.text
		if !tc.closes {
			told = f.modal.toast.text
		} else if !strings.Contains(told, "Ann") || strings.Contains(told, "Bob") {
			t.Fatal("the wrong chats named:", told)
		}
		if !strings.Contains(told, "refused") {
			t.Fatal("told", told)
		}
	}
}

func TestRenderForwardSeveral(t *testing.T) { rendering(t, forwardSeveralRender) }

func forwardSeveralRender(t *testing.T) {
	dir := os.Getenv("FORWARD_SEVERAL_PNG_DIR")
	if dir == "" {
		t.Skip("set FORWARD_SEVERAL_PNG_DIR to a directory")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, screen := range []struct {
		name string
		size image.Point
		dark bool
	}{{"light", image.Pt(1000, 800), false}, {"dark", image.Pt(1000, 800), true}, {"phone", phoneSize, false}} {
		h := newColumnHarness(t, screen.size)
		h.dark = screen.dark
		shoot := func(name string) {
			t.Helper()
			h.frames(40)
			img, err := renderSnapshot(&h.ops, h.size)
			if err != nil {
				t.Fatal(err)
			}
			var b bytes.Buffer
			if err := png.Encode(&b, img); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "forward-several-"+name+"-"+screen.name+".png"), b.Bytes(), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		f := h.forwardOf(3, isText, isAlbum)
		shoot("none")
		h.pickChats(f, 4)
		hoverLabel(t, &h.router, h.a.catalog().T("history.forward_next"))
		shoot("picked")
		f.next.click.Click()
		h.frame()
		shoot("confirm")
		h.overAvatar(f.chosen[2])
		shoot("tooltip")
		f.options.DropAuthor, f.options.DropCaptions = true, true
		f.dropAuthor.SetValues([]string{"author"})
		f.dropCaptions.SetValues([]string{"captions"})
		shoot("no-author")
		chats := h.a.history.chats()
		for i := 0; len(f.chosen) < model.ForwardChatsMost; i++ {
			c := chats[i%len(chats)]
			c.ID += int64(1000 * (1 + i/len(chats)))
			f.chosen = append(f.chosen, c)
		}
		shoot("most")
		f.modal.Hide()
		f = h.forwardOf(2, isText)
		h.pickChats(f, 1)
		f.next.click.Click()
		h.frame()
		shoot("one")
	}
}
