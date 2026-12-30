// SPDX-License-Identifier: Unlicense OR MIT

package cli

import (
	"slices"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/uniseg"

	"komarugram/internal/messenger/model"
	"komarugram/internal/terminal"
)

// A custom emoji in the message field is the ordinary one it stands for, with
// two marks after it that tell which it is: they are of one character with it,
// and so stay with it as the text is edited, and go with it. The field draws the
// ordinary one, and the picture is put over it.

// composedDigit is the first of the marks, and composedDigits how many there
// are: what a font tells the shapes of a character apart by, of which one alone
// is written after one.
const (
	composedDigit  = '\U000e0100'
	composedDigits = 240
)

// composedMark is the text of a custom emoji in a field.
func (a *App) composedMark(item model.PickerItem) string {
	e := emojiAt{id: item.DocumentID, words: item.Emoji}
	i := slices.IndexFunc(a.composed, func(m emojiAt) bool { return m.id == e.id && m.words == e.words })
	if i < 0 {
		if i = len(a.composed); i >= composedDigits*composedDigits {
			return e.words
		}
		a.composed = append(a.composed, e)
	}
	return composedBase(e.words) + string([]rune{composedDigit + rune(i/composedDigits), composedDigit + rune(i%composedDigits)})
}

// composedBase is the ordinary emoji shown for words, which takes the cells a
// picture does.
func composedBase(words string) string {
	if terminal.Width(words) != emojiCells.X || uniseg.GraphemeClusterCount(words) != 1 {
		return emojiToken
	}
	return words
}

// composedEmoji is the custom emoji a character of a field is.
func (a *App) composedEmoji(character string) (emojiAt, bool) {
	low, size := utf8.DecodeLastRuneInString(character)
	base := character[:len(character)-size]
	high, size := utf8.DecodeLastRuneInString(base)
	base = base[:len(base)-size]
	digit := func(r rune) bool { return r >= composedDigit && r < composedDigit+composedDigits }
	if !digit(low) || !digit(high) {
		return emojiAt{}, false
	}
	i := int(high-composedDigit)*composedDigits + int(low-composedDigit)
	if i >= len(a.composed) || composedBase(a.composed[i].words) != base {
		return emojiAt{}, false
	}
	return a.composed[i], true
}

// written is what a field has as it is sent.
func (a *App) written(field string) (string, []model.Entity) {
	if !strings.ContainsFunc(field, func(r rune) bool { return r >= composedDigit && r < composedDigit+composedDigits }) {
		return terminal.Clean(field), nil
	}
	var text, plain strings.Builder
	var entities []model.Entity
	length := func(s string) int { return len(utf16.Encode([]rune(s))) }
	flush := func() {
		text.WriteString(terminal.Clean(plain.String()))
		plain.Reset()
	}
	for state := -1; field != ""; {
		var c string
		c, field, _, state = uniseg.FirstGraphemeClusterInString(field, state)
		e, ok := a.composedEmoji(c)
		if !ok {
			plain.WriteString(c)
			continue
		}
		flush()
		entities = append(entities, model.Entity{Kind: model.EntityEmoji, Offset: length(text.String()), Length: length(e.words), DocumentID: e.id})
		text.WriteString(e.words)
	}
	flush()
	return text.String(), entities
}

// drawComposed puts the pictures of the custom emoji over the field drawn.
func (a *App) drawComposed(screen tcell.Screen) {
	if len(a.composed) == 0 || a.arranged.composer == nil {
		return
	}
	x, y, w, h := a.arranged.composer.GetRect()
	for row := y; row < y+h; row++ {
		for column := x; column+1 < x+w; column++ {
			primary, more, style, _ := screen.GetContent(column, row)
			if len(more) < 2 {
				continue
			}
			e, ok := a.composedEmoji(string(primary) + string(more))
			if !ok {
				continue
			}
			spans := styled(composedBase(e.words), style)
			if _, _, attrs := style.Decompose(); attrs&tcell.AttrReverse == 0 && a.drawsEmoji() {
				spans = a.emojiSpans(e, style)
			}
			put(screen, column, row, emojiCells.X, spans, style)
		}
	}
}
