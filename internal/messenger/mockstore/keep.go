// SPDX-License-Identifier: Unlicense OR MIT

package mockstore

import (
	"context"
	"strings"
	"time"
	"unicode/utf16"

	"komarugram/internal/messenger/model"
)

var _ model.KeepStore = (*Store)(nil)

// SetKeep implements model.KeepStore: the demo keeps the edits it has
// whatever is asked.
func (s *Store) SetKeep(model.Keep) {}

// MessageEdits implements model.KeepStore. The message of formatted text was
// written otherwise first, with formatting and a custom emoji of its own, and
// had a photo for a while; the bot's had other buttons; and the album,
// another first photo and no caption to it. The edits history draws each as
// the history does.
func (s *Store) MessageEdits(ctx context.Context, msg model.Message) ([]model.Message, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	old := msg
	old.Attachments = nil
	if len(msg.Attachments) > 0 {
		old = msg.Attachments[0]
	}
	if old.EditedAt.IsZero() {
		return nil, nil
	}
	old.EditedAt = time.Time{}
	switch {
	case strings.HasPrefix(msg.Text, demoRichText):
		old.WebPage = nil
		photo := old
		photo.Kind, photo.Media, photo.EditedAt = model.MessagePhoto, demoPhoto(1), msg.Date.Add(time.Minute)
		photo.Entities = nil
		old.Text, old.Entities = demoRichFirst, demoEntities(demoRichFirst, [][2]string{{"bold", "Черновик"}, {"strike", "без"}, {"underline", "форматирования"}, {"emoji", "☀"}})
		return []model.Message{old, photo}, nil
	case len(msg.Attachments) > 1:
		old.Text, old.Media = "", demoPhoto(1)
	case len(msg.Buttons) > 0:
		old.Text = "Кнопки бота."
		old.Buttons = [][]model.MessageButton{{{Text: "Начать", Kind: "callback", Data: []byte("start")}}}
	default:
		return nil, nil
	}
	return []model.Message{old}, nil
}

// demoRichText is the message of formatted text, and demoRichFirst what it
// said before its edit. demoPhotoCaption is a photo's caption, which the
// viewer draws with its formatting and custom emoji.
const (
	demoRichText     = "👋 Привет! Жирный, курсив, код и спойлер. Telegram"
	demoRichFirst    = "Черновик без форматирования ☀"
	demoPhotoCaption = "Изображение из локального кеша, а в конце сюрприз ☀"
)

// demoEntities are entities of kind over the first occurrence of each
// word of text; a custom emoji's is the demo's.
func demoEntities(text string, words [][2]string) []model.Entity {
	var out []model.Entity
	for _, pair := range words {
		i := strings.Index(text, pair[1])
		if i < 0 {
			continue
		}
		e := model.Entity{Kind: pair[0], Offset: len(utf16.Encode([]rune(text[:i]))), Length: len(utf16.Encode([]rune(pair[1])))}
		switch e.Kind {
		case "url":
			e.URL = "https://telegram.org"
			// A word that is an address itself opens that address;
			// anything else the demo keeps on its own site.
			if strings.Contains(pair[1], ".") {
				e.URL = pair[1]
				if !strings.Contains(e.URL, "://") {
					e.URL = "https://" + e.URL
				}
			}
		case model.EntityEmoji:
			e.DocumentID = 1
		}
		out = append(out, e)
	}
	return out
}
