// SPDX-License-Identifier: Unlicense OR MIT

//go:build !js

package translation_test

import (
	"os"
	"strings"
	"testing"
	"time"

	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/translation"
	"komarugram/internal/testenv"
)

// TestLiveModel translates a few texts with the real model, whose languages it
// downloads into the directory KOMARUGRAM_TRANSLATION_DIR unless they are there, and
// writes what comes of them. The formatting and the links are to come through, and
// the program is not to stand still meanwhile.
//
//	KOMARUGRAM_TRANSLATION_DIR=/tmp/languages go test -v -run LiveModel ./internal/messenger/translation
func TestLiveModel(t *testing.T) {
	dir := os.Getenv("KOMARUGRAM_TRANSLATION_DIR")
	if dir == "" {
		t.Skip("set KOMARUGRAM_TRANSLATION_DIR to a directory for the languages")
	}
	s := translation.Open(dir)
	if missing, _ := s.Missing("en", "ru", "uk", "de"); len(missing) > 0 {
		began, size := time.Now(), s.DownloadSize(missing...)
		download(t, s, missing...)
		t.Logf("downloaded %v, %d bytes, in %v", missing, size, time.Since(began))
	}
	defer testenv.Stops(t)()
	const post = "Storage, rewritten\n\nWe spent the last three months rewriting the storage layer, and today it finally ships to everyone. The old one kept every message in a single file, which meant that a crash in the wrong moment could cost you the whole history. The new one writes small segments, checks them when the program starts and repairs what it can. In our tests it opens large chats about four times faster and takes a third less space on the disk. If you notice anything odd, please send us the log from the settings page: we read all of them.\n\nRun komaru --check after the update. Details are on our site, questions go to @komaru_help.\n\n#release #storage"
	over := func(text, part, kind, url string) model.Entity {
		before, _, _ := strings.Cut(text, part)
		return model.Entity{Kind: kind, Offset: len([]rune(before)), Length: len([]rune(part)), URL: url}
	}
	for _, tc := range []struct {
		from, into, text string
		entities         []model.Entity
	}{
		{"en", "ru", post, []model.Entity{
			over(post, "Storage, rewritten", "bold", ""), over(post, "four times faster", "italic", ""), over(post, "komaru --check", "code", ""),
			over(post, "our site", "url", "https://example.com"), over(post, "@komaru_help", "mention", ""), over(post, "#release", "hashtag", ""), over(post, "#storage", "hashtag", ""),
		}},
		{"ru", "en", "Слушай, я сегодня не смогу, заболел. Давай перенесём на выходные?", nil},
		{"ru", "en", "Сборка падает с ошибкой линковщика, почистил кэш, не помогло. Скинь свой go.mod, пожалуйста.", nil},
		{"uk", "ru", "Привіт! Завтра о десятій зустрічаємося біля метро, не забудь квитки.", nil},
		{"de", "ru", "Der Zug hat heute leider zwanzig Minuten Verspätung, wartet bitte nicht auf mich.", nil},
	} {
		began, first := time.Now(), time.Duration(0)
		got, err := s.Translate(t.Context(), translation.Text{From: tc.from, Into: tc.into, Text: tc.text, Entities: tc.entities}, func(model.TranslatedText) {
			if first == 0 {
				first = time.Since(began)
			}
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("%s-%s, %d characters in %v, the first word after %v:\n%s", tc.from, tc.into, len([]rune(tc.text)), time.Since(began).Round(time.Millisecond), first.Round(time.Millisecond), got.Text)
		runes := []rune(got.Text)
		kinds := map[string]int{}
		for _, e := range got.Entities {
			kinds[e.Kind]++
			t.Logf("  %s: %q", e.Kind, string(runes[e.Offset:e.Offset+e.Length]))
		}
		for _, e := range tc.entities {
			if kinds[e.Kind]--; kinds[e.Kind] < 0 {
				t.Errorf("the translation has no %s of %q", e.Kind, e.URL)
			}
		}
	}
}
