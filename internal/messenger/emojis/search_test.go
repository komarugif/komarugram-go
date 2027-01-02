// SPDX-License-Identifier: Unlicense OR MIT

package emojis

import (
	"strings"
	"testing"
)

func foundEmoji(query, language string) []string {
	var out []string
	for _, item := range Search(query, language) {
		out = append(out, item.Emoji)
	}
	return out
}

func emojiAt(list []string, emoji string) int {
	for i, e := range list {
		if strings.ReplaceAll(e, "️", "") == strings.ReplaceAll(emoji, "️", "") {
			return i
		}
	}
	return -1
}

// The search finds an emoji by its name and its keywords, in English and in
// the language of the client, and puts a name that is the query first.
func TestSearchEmoji(t *testing.T) {
	cat := foundEmoji("cat", "en")
	if emojiAt(cat, "🐈") < 0 || emojiAt(cat, "🐱") < 0 {
		t.Fatalf("cat: %v", cat)
	}
	if emojiAt(cat, "🐈") > emojiAt(cat, "🐱") {
		t.Errorf("the cat itself is after the cat's face: %v", cat[:min(len(cat), 8)])
	}
	if strings.Contains(strings.Join(cat, ""), "⛱") {
		t.Error("an umbrella is found for cat, as its name has the letters, not a word of them")
	}
	ru := foundEmoji("кот", "ru")
	if emojiAt(ru, "🐈") < 0 || emojiAt(ru, "🐱") < 0 {
		t.Fatalf("кот: %v", ru)
	}
	// English words are found in Russian, too, and ё is е.
	if emojiAt(foundEmoji("cat", "ru"), "🐈") < 0 {
		t.Error("English is not searched with Russian")
	}
	if got := foundEmoji("елка", "ru"); emojiAt(got, "🎄") < 0 {
		t.Errorf("ёлка with е: %v", got)
	}
	// Words of the query in any order, each the start of a word.
	if got := foundEmoji("face smi", "en"); emojiAt(got, "😀") < 0 {
		t.Errorf("face smi: %v", got[:min(len(got), 8)])
	}
	if got := foundEmoji("flag ukr", "en"); emojiAt(got, "🇺🇦") != 0 {
		t.Errorf("flag ukr: %v", got)
	}
	// A typed emoji is found itself.
	if got := foundEmoji("🐈", "en"); len(got) == 0 || emojiAt(got, "🐈") != 0 {
		t.Errorf("a typed emoji: %v", got)
	}
	if got := foundEmoji("qzxv", "en"); len(got) != 0 {
		t.Errorf("nothing was to be found: %v", got)
	}
	if got := foundEmoji("   ", "en"); got != nil {
		t.Errorf("a query of spaces finds %v", got)
	}
}

// Every emoji of a section has a name to be found by.
func TestEmojiKeywordsCoverSections(t *testing.T) {
	named := map[string]bool{}
	for _, e := range emojiIndexes()["en"] {
		named[strings.ReplaceAll(e.emoji, "️", "")] = true
	}
	missing := 0
	for _, section := range sections {
		for _, e := range strings.Fields(section) {
			if !named[strings.ReplaceAll(e, "️", "")] {
				missing++
			}
		}
	}
	if missing > 0 {
		t.Errorf("%d emoji have no English name", missing)
	}
}

func TestUkrainianEmojiSearch(t *testing.T) {
	for query, want := range map[string]string{"кіт": "🐈", "прапор Україна": "🇺🇦", "cat": "🐈"} {
		if got := foundEmoji(query, "uk"); emojiAt(got, want) < 0 {
			t.Errorf("%s did not find %s", query, want)
		}
	}
}
