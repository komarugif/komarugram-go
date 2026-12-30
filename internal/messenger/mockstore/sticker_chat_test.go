// SPDX-License-Identifier: Unlicense OR MIT

package mockstore

import (
	"bytes"
	"os"
	"testing"
	"time"

	"komarugram/internal/messenger/model"
)

// The chat of stickers has all of its set, each with a file of its own; a
// client away from the repository goes without.
func TestStickerChat(t *testing.T) {
	s := New(time.Now(), 0)
	chats := len(s.Chats())
	if err := s.UseStickers(t.TempDir()); err == nil || len(s.Chats()) != chats {
		t.Fatalf("no stickers: %v, %d chats of %d", err, len(s.Chats()), chats)
	}
	dir := "../../../" + DemoStickers
	if err := s.UseStickers(dir); err != nil {
		t.Fatal(err)
	}
	messages := s.History(DemoStickerChat).Messages
	last := messages[len(messages)-1]
	if last.Kind != model.MessageSticker || last.Media.Emoji == "" || last.Date.After(time.Now()) {
		t.Errorf("the last is %+v", last)
	}
	set, err := s.StickerSet(t.Context(), *last.Media.StickerSet)
	if err != nil || len(set.Items) != len(messages)-1 || !set.Installed {
		t.Fatalf("a set of %d for %d messages, %v", len(set.Items), len(messages), err)
	}
	want, err := os.ReadFile(dir + "/002.webm")
	if err != nil {
		t.Fatal(err)
	}
	if got, err := s.Media(t.Context(), set.Items[1].Media); err != nil || !bytes.Equal(got, want) {
		t.Errorf("the second is %d bytes, %v", len(got), err)
	}
	// Some are custom emoji too, in a set of the picker.
	page, err := s.Picker(t.Context(), model.PickerRequest{Tab: model.PickerEmoji})
	if err != nil || len(page.Packs) != 1 {
		t.Fatalf("%d sets of emoji, %v", len(page.Packs), err)
	}
	item := page.Packs[0].Items[1]
	if m, err := s.CustomEmoji(t.Context(), item.DocumentID); err != nil || m.Media.ID != item.Media.Media.ID || !item.Custom {
		t.Errorf("the second is %+v, %v", m.Media, err)
	}
}
