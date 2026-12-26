// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"testing"

	"github.com/gotd/td/tg"

	"komarugram/internal/messenger/model"
)

// Edits Telegram tells of leave the versions they replaced, whatever they
// changed: a photo, a caption of an album's part, the buttons; a reaction,
// told as an edit not to show, leaves none.
func TestMessageEditsOfAnyKind(t *testing.T) {
	s := testStore(t)
	s.SetKeep(model.Keep{Edits: true})
	ctx := context.Background()
	photo := func(id int64) *tg.MessageMediaPhoto {
		return &tg.MessageMediaPhoto{Photo: &tg.Photo{ID: id, Sizes: []tg.PhotoSizeClass{&tg.PhotoSize{Type: "x", W: 80, H: 80, Size: 100}}}}
	}
	send := func(m tg.Message, edit bool) {
		t.Helper()
		m.PeerID = &tg.PeerUser{UserID: 5}
		var u tg.UpdateClass = &tg.UpdateNewMessage{Message: &m}
		if edit {
			u = &tg.UpdateEditMessage{Message: &m}
		}
		if err := s.Handle(ctx, &tg.Updates{Updates: []tg.UpdateClass{u}}); err != nil {
			t.Fatal(err)
		}
	}
	keys := func(text string) *tg.ReplyInlineMarkup {
		return &tg.ReplyInlineMarkup{Rows: []tg.KeyboardInlineButtonRow{{Buttons: []tg.KeyboardInlineButton{{Text: text, Type: &tg.InlineButtonTypeURL{URL: "https://telegram.org"}}}}}}
	}
	send(tg.Message{ID: 20, Date: 10, GroupedID: 7, Media: photo(1), Message: "album"}, false)
	send(tg.Message{ID: 21, Date: 10, GroupedID: 7, Media: photo(2)}, false)
	send(tg.Message{ID: 22, Date: 10, Message: "bot", ReplyMarkup: keys("one")}, false)
	send(tg.Message{ID: 20, Date: 10, EditDate: 15, EditHide: true, GroupedID: 7, Media: photo(1), Message: "album"}, true)
	send(tg.Message{ID: 21, Date: 10, EditDate: 20, GroupedID: 7, Media: photo(3)}, true)
	send(tg.Message{ID: 20, Date: 10, EditDate: 30, GroupedID: 7, Media: photo(1), Message: "album, edited"}, true)
	send(tg.Message{ID: 22, Date: 10, EditDate: 20, Message: "bot", ReplyMarkup: keys("two")}, true)

	message := func(id int) model.Message {
		m, ok, err := s.Cache().Message(ctx, 5, id)
		if err != nil || !ok {
			t.Fatalf("message %d: %v, %v", id, ok, err)
		}
		return m
	}
	album := model.GroupAlbums([]model.Message{message(20), message(21)})[0]
	kept, err := s.MessageEdits(ctx, album)
	if err != nil || len(kept) != 2 {
		t.Fatalf("kept of the album: %+v, %v", kept, err)
	}
	got := model.GroupAlbums(model.Versions(album, kept))
	if len(got) != 3 {
		t.Fatalf("%d versions of the album", len(got))
	}
	for i, want := range []struct{ text, photo string }{{"album", "photo/2"}, {"album", "photo/3"}, {"album, edited", "photo/3"}} {
		parts := got[i].Attachments
		if len(parts) != 2 || parts[0].Text != want.text || model.MediaObject(parts[1].Media.ID) != want.photo {
			t.Errorf("version %d: %+v", i, parts)
		}
	}
	kept, err = s.MessageEdits(ctx, message(22))
	if err != nil || len(kept) != 1 || kept[0].Buttons[0][0].Text != "one" {
		t.Fatalf("kept of the bot's message: %+v, %v", kept, err)
	}
}
