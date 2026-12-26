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
	"testing"
	"time"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

// editsChat is the demo's chat with the messages that were edited.
const editsChat = 3

// editsHarness is the client's window at the chat with edited messages.
func editsHarness(t *testing.T, size image.Point) *columnHarness {
	h := newColumnHarness(t, size)
	h.a.open(chatPick{ID: editsChat})
	h.frames(3)
	return h
}

// editedMessage is the message of the open chat is tells of.
func (h *columnHarness) editedMessage(is func(model.Message) bool) model.Message {
	h.t.Helper()
	for _, m := range h.a.history.messages {
		if edited(messageParts(m)) && is(m) {
			return m
		}
	}
	h.t.Fatal("no such edited message in the chat")
	return model.Message{}
}

// openEdits opens the history of the edits of m, and waits for it.
func (h *columnHarness) openEdits(m model.Message) *chatPage {
	h.t.Helper()
	p := h.a.history
	p.openEdits(m)
	waitFor(h.t, "the versions", h.frame, func() bool {
		return p.edits.source.count() > 0 && len(p.top().messages) > 0
	})
	h.frames(3)
	return p.top()
}

func isAlbum(m model.Message) bool    { return len(m.Attachments) > 1 }
func hasButtons(m model.Message) bool { return len(m.Buttons) > 0 }
func isText(m model.Message) bool     { return !isAlbum(m) && !hasButtons(m) }

// The history of edits shows each version as a message of a chat: a text
// that was formatted otherwise, one that had a photo, a bot's with other
// buttons, an album whole in each.
func TestEditsShowVersionsAsMessages(t *testing.T) {
	h := editsHarness(t, image.Pt(1000, 700))
	page := h.openEdits(h.editedMessage(isText))
	if n := len(page.messages); n != 3 {
		t.Fatalf("%d versions of the text", n)
	}
	first, photo, now := page.messages[0], page.messages[1], page.messages[2]
	runs := page.rows[first.Key.MessageID]
	if runs == nil || !slices.ContainsFunc(runs.runs, func(r model.TextRun) bool { return r.Emoji != 0 }) || !first.EditedAt.IsZero() {
		t.Errorf("the first version lost its look: %+v", first)
	}
	if photo.Kind != model.MessagePhoto || photo.Media == nil {
		t.Errorf("the version with a photo is %+v", photo)
	}
	if now.WebPage == nil || now.EditedAt.IsZero() {
		t.Errorf("the message as it is now is %+v", now)
	}
	if !h.shows("История правок") || !h.shows("3 версии") {
		t.Error("the header does not tell what the page is")
	}
	h.a.history.closeEdits()

	page = h.openEdits(h.editedMessage(hasButtons))
	if n := len(page.messages); n != 2 || page.messages[0].Buttons[0][0].Text != "Начать" {
		t.Errorf("%d versions of the bot's message", n)
	}
	h.a.history.closeEdits()

	page = h.openEdits(h.editedMessage(isAlbum))
	if len(page.messages) != 2 {
		t.Fatalf("%d versions of the album", len(page.messages))
	}
	for i, m := range page.messages {
		if len(m.Attachments) != 3 {
			t.Errorf("version %d of the album has %d parts", i, len(m.Attachments))
		}
	}
	if page.messages[0].Attachments[0].Media.ID == page.messages[1].Attachments[0].Media.ID {
		t.Error("the photo replaced is not in the first version")
	}
}

// The back button, Escape and another chat close the history of edits; it
// goes back to the chat as it was.
func TestEditsClose(t *testing.T) {
	for _, size := range []image.Point{{X: 1000, Y: 700}, phoneSize} {
		h := editsHarness(t, size)
		p, m := h.a.history, h.editedMessage(isText)
		h.openEdits(m)
		h.tap("Назад")
		if p.edits.open() || h.a.selected != editsChat {
			t.Fatalf("%v: back left the edits open, or the chat (%d)", size, h.a.selected)
		}
		h.openEdits(m)
		h.escape()
		if p.edits.open() || h.a.selected != editsChat {
			t.Fatalf("%v: Escape left the edits open, or the chat (%d)", size, h.a.selected)
		}
		h.openEdits(m)
		h.a.open(chatPick{ID: 2})
		h.frames(2)
		if p.edits.open() || p.top() != p {
			t.Fatalf("%v: the edits stayed over another chat", size)
		}
	}
}

// A version is only looked at: its menu has nothing that changes the
// message, and its store cannot.
func TestEditsOnlyShow(t *testing.T) {
	h := editsHarness(t, image.Pt(1000, 700))
	page := h.openEdits(h.editedMessage(isText))
	for _, m := range page.messages {
		for _, a := range page.menuActions(m) {
			if !slices.Contains([]menuAction{actionCopyText, actionSave, actionEmojiPacks, actionTranslate}, a) {
				t.Errorf("a version offers action %d", a)
			}
		}
	}
	if !slices.Contains(page.menuActions(page.messages[1]), actionSave) {
		t.Error("the photo of a version cannot be saved")
	}
	for name, can := range map[string]bool{
		"react":   func() bool { _, ok := page.source.(model.Reactor); return ok }(),
		"delete":  func() bool { _, ok := page.source.(model.MessageDeleter); return ok }(),
		"forward": func() bool { _, ok := page.source.(model.MessageForwarder); return ok }(),
		"read":    func() bool { _, ok := page.source.(model.GhostStore); return ok }(),
		"vote":    func() bool { _, ok := page.source.(model.PollStore); return ok }(),
	} {
		if can {
			t.Errorf("the page of versions can %s", name)
		}
	}
}

// failingEdits fails to read the versions until it is told not to.
type failingEdits struct {
	model.KeepStore
	fail bool
	kept []model.Message
}

func (f *failingEdits) MessageEdits(context.Context, model.Message) ([]model.Message, error) {
	if f.fail {
		return nil, errors.New("no cache")
	}
	return f.kept, nil
}

// The history of edits follows the message as it is edited again, tells when
// nothing was kept, and reads again after a failure.
func TestEditsHistoryLoads(t *testing.T) {
	changed := make(chan struct{}, 8)
	keep := &failingEdits{fail: true}
	h := &editsHistory{keep: keep, changed: func() { changed <- struct{}{} }}
	m := model.Message{Key: model.MessageKey{ChatID: 1, MessageID: 5}, Text: "now", ContentRevision: 1}
	h.show(m, 0)
	<-changed
	if got := h.History(1); got.Err == nil || got.LoadingOlder || len(got.Messages) != 0 {
		t.Fatalf("after a failure: %+v", got)
	}
	keep.fail = false
	h.LoadOlder(1)
	<-changed
	if got := h.History(1); got.Err != nil || len(got.Messages) != 1 {
		t.Fatalf("read again: %+v", got)
	}
	again := m
	again.Text, again.EditedAt, again.ContentRevision = "again", time.Unix(200, 0), 2
	keep.kept = []model.Message{m}
	if h.shows(again) {
		t.Fatal("the message edited again is taken as shown")
	}
	h.show(again, 0)
	if got := h.History(1); len(got.Messages) != 1 {
		t.Fatal("the versions shown went while the new ones were read")
	}
	<-changed
	if got := h.count(); got != 2 {
		t.Fatalf("%d versions after another edit", got)
	}
}

// editAgain edits m, a text of the open chat, once more, as an update of
// Telegram's does, with what it said kept: the store of h becomes one that
// tells so.
func (h *columnHarness) editAgain(m model.Message, text string) {
	p := h.a.history
	history := p.source.History(p.chat)
	history.Messages = slices.Clone(history.Messages)
	i := slices.IndexFunc(history.Messages, func(o model.Message) bool { return o.Key == m.Key })
	old := history.Messages[i]
	next := old
	next.Text, next.Entities, next.EditedAt = text, nil, old.VersionTime().Add(time.Minute)
	next.ContentRevision = model.Revision(next)
	history.Messages[i] = next
	history.Revision++
	kept, _ := p.edits.source.keep.MessageEdits(context.Background(), old)
	p.edits.source.keep = &failingEdits{kept: append(kept, old)}
	p.source = &editedHistory{p.source, history}
}

// editedHistory is a store whose open chat's history is h.
type editedHistory struct {
	model.ConversationStore
	h model.History
}

func (s *editedHistory) History(int64) model.History { return s.h }

// A version that comes while the history of edits is open flies up to its
// place as a message sent does; those it opens with, and what comes with the
// animations off, are in theirs at once.
func TestNewVersionFlies(t *testing.T) {
	for _, animated := range []bool{true, false} {
		h := editsHarness(t, image.Pt(1000, 700))
		h.animated = animated
		m := h.editedMessage(isText)
		page := h.openEdits(m)
		if len(page.flights) != 0 {
			t.Fatalf("animated %v: the versions fly as the history opens", animated)
		}
		h.editAgain(m, "Ещё раз")
		waitFor(t, "the new version", h.frame, func() bool { return len(page.messages) == 4 })
		last := page.messages[3]
		f := page.flights[last.Key.MessageID]
		if last.Text != "Ещё раз" || (f != nil) != animated || len(page.flights) > 1 {
			t.Fatalf("animated %v: %q flies: %v, of %d", animated, last.Text, f != nil, len(page.flights))
		}
		if f != nil && f.arrival {
			t.Error("the version rises as a message that came, not as one sent")
		}
		h.frames(60)
		if len(page.flights) != 0 {
			t.Error("the flight has no end")
		}
	}
}

// TestRenderEdits draws the history of edits of a text, of a bot's message
// with buttons, of an album, of a message with no version kept, and a new
// version flying to its place, light and dark, in a window of two columns and in a phone's:
//
//	EDITS_PNG_DIR=/tmp/edits go test ./internal/messenger/ui -run RenderEdits
func TestRenderEdits(t *testing.T) { rendering(t, editsRender) }

func editsRender(t *testing.T) {
	dir := os.Getenv("EDITS_PNG_DIR")
	if dir == "" {
		t.Skip("set EDITS_PNG_DIR to a directory")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, screen := range []struct {
		name string
		size image.Point
		dark bool
	}{{"light", image.Pt(1000, 800), false}, {"dark", image.Pt(1000, 800), true}, {"phone", phoneSize, false}} {
		h := editsHarness(t, screen.size)
		h.dark = screen.dark
		shoot := func(h *columnHarness, name string) {
			t.Helper()
			img, err := renderSnapshot(&h.ops, h.size)
			if err != nil {
				t.Fatal(err)
			}
			var b bytes.Buffer
			if err := png.Encode(&b, img); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "edits-"+name+"-"+screen.name+".png"), b.Bytes(), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		save := func(h *columnHarness, name string) {
			t.Helper()
			h.frames(40)
			shoot(h, name)
		}
		for name, is := range map[string]func(model.Message) bool{"text": isText, "buttons": hasButtons, "album": isAlbum} {
			h.openEdits(h.editedMessage(is))
			save(h, name)
			h.a.history.closeEdits()
		}
		if screen.name != "dark" {
			// A version that comes flies up to its place.
			m := h.editedMessage(isText)
			page := h.openEdits(m)
			h.frames(30)
			source, keep := h.a.history.source, h.a.history.edits.source.keep
			h.animated = true
			h.editAgain(m, "Ещё одна правка: она прилетает снизу.")
			waitFor(t, "the new version", h.frame, func() bool { return len(page.messages) == 4 })
			for i := range 5 {
				shoot(h, fmt.Sprintf("flight-%d", i))
				h.frames(3)
			}
			h.animated = false
			h.a.history.closeEdits()
			h.a.history.source, h.a.history.edits.source.keep = source, keep
		}
		// A message the cache kept nothing of.
		plain := h.editedMessage(isText)
		plain.Key.MessageID, plain.Text, plain.Entities = 1<<20, localization.For("ru").T("edits.title"), nil
		h.openEdits(plain)
		save(h, "none")
		h.a.history.closeEdits()
	}
}

// A photo of a version opens among the versions' photos, with none of the
// chat's around it and nothing in the viewer that changes the message.
func TestEditsOpenInViewer(t *testing.T) {
	h := editsHarness(t, image.Pt(1000, 700))
	page := h.openEdits(h.editedMessage(isAlbum))
	first := page.messages[0].Attachments[0]
	page.openPhoto(first)
	h.frames(20)
	v := h.a.viewer
	if !v.open || v.current != first.Key.MessageID {
		t.Fatal("the photo of a version did not open")
	}
	if n := len(v.items); n != 6 {
		t.Errorf("%d photos in the viewer, want those of both versions of the album", n)
	}
	if v.canEdit(first) || v.canForward(first) {
		t.Error("the viewer offers to edit or forward a version")
	}
	// Escape closes the viewer alone.
	h.escape()
	waitFor(t, "the viewer to close", h.frame, func() bool { return !v.open })
	if !h.a.history.edits.open() {
		t.Error("Escape in the viewer closed the history of edits")
	}
}

// A history of edits that panics is closed, and the chat under it stays.
func TestEditsRecovery(t *testing.T) {
	h := editsHarness(t, image.Pt(1000, 700))
	page := h.openEdits(h.editedMessage(isText))
	// The days of the messages are kept until the history changes: without
	// them, every row panics.
	page.dayStart = nil
	failed := false
	func() {
		defer func() { failed = recover() != nil }()
		h.frame()
	}()
	if !failed {
		t.Fatal("fault injection did not panic")
	}
	if !h.a.RecoverFrame() || h.a.history.edits.open() || h.a.selected != editsChat {
		t.Fatal("the history of edits was not closed over its chat")
	}
	h.frames(2)
	if page := h.openEdits(h.editedMessage(isText)); len(page.messages) != 3 {
		t.Fatal("the history of edits did not open again")
	}
}
