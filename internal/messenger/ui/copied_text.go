// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"crypto/sha256"
	"io"
	"slices"
	"strings"
	"sync"

	"gioui.org/io/clipboard"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/widget"

	"komarugram/internal/messenger/model"
)

// copied is the formatted text the client put on the clipboard last. The
// clipboard takes plain text, so its formatting is kept here for the fields of
// every window and account, and is that of what is pasted while the clipboard
// has the same text. Of the text there is only a digest: one of a secret chat
// does not stay in memory after it.
var copied struct {
	sync.Mutex
	sum      [sha256.Size]byte
	entities []model.Entity
}

// copyRich puts t on the clipboard, with html beside it when there is some, and
// keeps its formatting for pasting.
func copyRich(gtx layout.Context, t model.RichText, html []byte) {
	copied.Lock()
	text := pastedText(t.Text)
	copied.sum, copied.entities = sha256.Sum256([]byte(text)), slices.Clone(t.Entities)
	if text != t.Text {
		// The offsets are those of the text as it was.
		copied.entities = nil
	}
	copied.Unlock()
	gtx.Execute(clipboard.WriteCmd{Type: clipboard.TypeText, Data: io.NopCloser(strings.NewReader(t.Text)), HTML: html})
}

// copiedEntities is the formatting of text, pasted, when it is what the client
// copied last.
func copiedEntities(text string) []model.Entity {
	copied.Lock()
	defer copied.Unlock()
	if text == "" || copied.sum != sha256.Sum256([]byte(text)) {
		return nil
	}
	return slices.Clone(copied.entities)
}

// withoutCustomEmoji leaves custom emoji the ordinary ones in their place: a
// secret chat has no others.
func withoutCustomEmoji(entities []model.Entity) []model.Entity {
	return slices.DeleteFunc(entities, func(e model.Entity) bool { return e.Kind == model.EntityEmoji })
}

// pastedText is text of the clipboard with the line ends of a message, as a
// system may write its own.
func pastedText(text string) string { return strings.ReplaceAll(text, "\r\n", "\n") }

// cutEntities are entities on [start, end) of their text, from its start. A
// part of a custom emoji is not one.
func cutEntities(entities []model.Entity, start, end int) []model.Entity {
	var out []model.Entity
	for _, e := range entities {
		from, to := max(e.Offset, start), min(e.Offset+e.Length, end)
		if from >= to || e.Kind == model.EntityEmoji && to-from != e.Length {
			continue
		}
		e.Offset, e.Length = from-start, to-from
		out = append(out, e)
	}
	return out
}

// addEntities puts added, the formatting of text inserted at the UTF-16 offset
// at, among entities, which are on the text with it already.
func addEntities(entities, added []model.Entity, at int) []model.Entity {
	if len(added) == 0 {
		return entities
	}
	for _, e := range added {
		e.Offset += at
		start, end := e.Offset, e.Offset+e.Length
		switch e.Kind {
		case model.EntityEmoji:
		case model.EntityURL:
			// A link has no other in it.
			entities = removeFormat(entities, start, end, func(o model.Entity) bool { return o.Kind == model.EntityURL })
		default:
			if formatCovers(entities, e.Kind, start, end) {
				continue
			}
		}
		entities = append(slices.Clip(entities), e)
	}
	return model.SortEntities(entities)
}

// selectedRich is what is selected in editor, formatted with entities.
func selectedRich(editor *widget.Editor, entities []model.Entity) model.RichText {
	text := editor.Text()
	a, b := editor.Selection()
	start, end := runeToU16(text, min(a, b)), runeToU16(text, max(a, b))
	return model.RichText{Text: editor.SelectedText(), Entities: cutEntities(entities, start, end)}
}

// updateCopy takes Ctrl+C and Ctrl+X before editor, which copies its text
// alone, and tells whether the text was cut.
func updateCopy(gtx layout.Context, editor *widget.Editor, entities []model.Entity) bool {
	for {
		ev, ok := gtx.Event(
			key.Filter{Focus: editor, Name: "C", Required: key.ModShortcut},
			key.Filter{Focus: editor, Name: "X", Required: key.ModShortcut},
		)
		if !ok {
			return false
		}
		e, ok := ev.(key.Event)
		if !ok || e.State != key.Press {
			continue
		}
		t := selectedRich(editor, entities)
		if t.Text == "" {
			continue
		}
		copyRich(gtx, t, nil)
		if e.Name == "X" && editor.Delete(1) != 0 {
			return true
		}
	}
}

// selectedRich is the text selected in r with its formatting. What a spoiler
// covers is in neither until it is revealed.
func (r *messageRow) selectedRich() model.RichText {
	if r.noCopy {
		return model.RichText{}
	}
	lo, hi := min(r.text.anchor, r.text.caret), max(r.text.anchor, r.text.caret)
	var text strings.Builder
	var out []model.Entity
	// open are the entities that reach the end of the text so far, which the
	// next run goes on with.
	var open []int
	at, offset, block := 0, 0, 0
	link := ""
	for i, run := range r.runs {
		if i == 0 || r.runs[i-1].URL != run.URL {
			link = writtenLink(r.runs[i:])
		}
		runes := []rune(run.Text)
		start, end := max(0, lo-offset), min(len(runes), hi-offset)
		offset += len(runes)
		if start >= end {
			continue
		}
		if run.Spoiler && !r.revealed {
			const covered = "[•••]"
			text.WriteString(covered)
			at += u16Len(covered)
			open, block = nil, 0
			continue
		}
		part := string(runes[start:end])
		text.WriteString(part)
		n := u16Len(part)
		var next []int
		for _, e := range runEntities(run, link) {
			joined := false
			for _, j := range open {
				o := out[j]
				o.Offset, o.Length = 0, 0
				if o == e && (run.Block == block || e.Kind != model.EntityPre && e.Kind != model.EntityQuote) {
					out[j].Length += n
					next, joined = append(next, j), true
					break
				}
			}
			if !joined {
				e.Offset, e.Length = at, n
				next = append(next, len(out))
				out = append(out, e)
			}
		}
		if run.Emoji != 0 {
			for _, e := range emojiEntities(run, start, end) {
				e.Offset += at
				out = append(out, e)
			}
		}
		open, block = next, run.Block
		at += n
	}
	return model.RichText{Text: text.String(), Entities: model.SortEntities(out)}
}

// writtenLink is the address of the link runs begin with, empty for none and
// for one Telegram finds in the text by itself.
func writtenLink(runs []model.TextRun) string {
	url := runs[0].URL
	if url == "" || strings.HasPrefix(url, "#") {
		return ""
	}
	var text strings.Builder
	for _, run := range runs {
		if run.URL != url {
			break
		}
		text.WriteString(run.Text)
	}
	t := text.String()
	switch url {
	case t, "https://t.me/" + strings.TrimPrefix(t, "@"), "mailto:" + t, "tel:" + t:
		return ""
	}
	return url
}

// runEntities are the entities, with no place yet, of what a field can format
// in run, a part of a link to url, but for custom emoji.
func runEntities(run model.TextRun, url string) []model.Entity {
	var out []model.Entity
	add := func(on bool, e model.Entity) {
		if on {
			out = append(out, e)
		}
	}
	add(run.Quote, model.Entity{Kind: model.EntityQuote, Collapsed: run.Collapsed})
	add(run.Pre, model.Entity{Kind: model.EntityPre, Language: run.Language})
	add(run.Code && !run.Pre && !run.Math, model.Entity{Kind: model.EntityCode})
	add(run.Bold, model.Entity{Kind: model.EntityBold})
	add(run.Italic, model.Entity{Kind: model.EntityItalic})
	add(run.Underline, model.Entity{Kind: model.EntityUnderline})
	add(run.Strike, model.Entity{Kind: model.EntityStrike})
	add(run.Spoiler, model.Entity{Kind: model.EntitySpoiler})
	add(url != "", model.Entity{Kind: model.EntityURL, URL: url})
	return out
}

// emojiEntities are the custom emoji whole in the runes [start, end) of run,
// from start. A run has several when the same one repeats.
func emojiEntities(run model.TextRun, start, end int) []model.Entity {
	runes := []rune(run.Text)
	size := 1
	for size < len(runes) && (len(runes)%size != 0 || !slices.Equal(runes[size:], runes[:len(runes)-size])) {
		size++
	}
	n := u16Len(string(runes[:size]))
	var out []model.Entity
	for i := (start + size - 1) / size * size; i+size <= end; i += size {
		out = append(out, model.Entity{Kind: model.EntityEmoji, Offset: u16Len(string(runes[start:i])), Length: n, DocumentID: run.Emoji})
	}
	return out
}
