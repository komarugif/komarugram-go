// SPDX-License-Identifier: Unlicense OR MIT

package cli

import (
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf16"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/sendfiles"
	"komarugram/internal/terminal"
)

func repeat(s string, n int) string { return strings.Repeat(s, max(n, 0)) }

// spoilerMark takes the place of a character under a spoiler.
const spoilerMark = '░'

// markText is text with its entities as a terminal shows them: what is under
// a spoiler covered, if cover is set, and with links set the address of a
// link after the words it hides behind.
func markText(text string, entities []model.Entity, cover, links bool) string {
	if len(entities) == 0 {
		return text
	}
	units := utf16.Encode([]rune(text))
	covered := make([]bool, len(units))
	after := map[int]string{}
	for _, e := range entities {
		from, to := max(e.Offset, 0), min(e.Offset+e.Length, len(units))
		if from >= to {
			continue
		}
		switch {
		case e.Kind == "spoiler" && cover:
			for i := from; i < to; i++ {
				covered[i] = true
			}
		case e.Kind == "url" && links && e.URL != "":
			if words := string(utf16.Decode(units[from:to])); !sameAddress(words, e.URL) {
				after[to] += " (" + e.URL + ")"
			}
		}
	}
	var b strings.Builder
	at := 0
	for _, r := range string(utf16.Decode(units)) {
		b.WriteString(after[at])
		hidden := at < len(covered) && covered[at]
		at += utf16.RuneLen(r)
		if hidden && !unicode.IsSpace(r) {
			r = spoilerMark
		}
		b.WriteRune(r)
	}
	b.WriteString(after[at])
	return b.String()
}

// maskSpoilers is text with what is under a spoiler covered.
func maskSpoilers(text string, entities []model.Entity) string {
	return markText(text, entities, true, false)
}

// sameAddress reports whether words are the address url itself.
func sameAddress(words, url string) bool {
	bare := func(s string) string {
		s = strings.ToLower(strings.TrimSpace(s))
		for _, scheme := range []string{"https://", "http://", "mailto:", "tel:"} {
			s = strings.TrimPrefix(s, scheme)
		}
		return strings.TrimSuffix(s, "/")
	}
	return bare(words) == bare(url)
}

// senderName is who wrote m, by its name in the chat.
func (v *chatView) senderName(m model.Message, l localization.Catalog) string {
	switch {
	case m.Outgoing && !m.Post:
		return l.T("history.you")
	case m.SenderName != "":
		return terminal.CleanLine(m.SenderName)
	}
	return terminal.CleanLine(l.ChatTitle(v.chat))
}

// nameColors are the colors of the names in a chat.
var nameColors = []terminal.Color{terminal.Red, terminal.Green, terminal.Yellow, terminal.Blue, terminal.Magenta, terminal.Cyan}

func sameDay(a, b time.Time) bool {
	ay, am, ad := a.Local().Date()
	by, bm, bd := b.Local().Date()
	return ay == by && am == bm && ad == bd
}

// messageLines are the rows of message i of v: its day when it is the first
// of it, who wrote it when that is another than the one before, and what it
// says after its time.
func (a *App) messageLines(v *chatView, i int, l localization.Catalog) []terminal.Line {
	m := v.messages[i]
	w := max(v.w-1, 4)
	dim := terminal.Style{Dim: true}
	var out []terminal.Line
	newDay := i == 0 || !sameDay(v.messages[i-1].Date, m.Date)
	if newDay && !m.Date.IsZero() {
		day := " " + l.DayOfMonth(m.Date.Local(), a.Now(), true) + " "
		side := (w - terminal.Width(day)) / 2
		out = append(out, terminal.Text(repeat("─", side)+day+repeat("─", side), dim))
	}
	if m.Kind == model.MessageService {
		ctx := localization.ServiceContext{Chat: l.ChatTitle(v.chat), Channel: v.chat.Kind == model.KindChannel, Now: a.Now()}
		if m.ReplyToMessageID != 0 {
			ctx.Pinned, ctx.PinnedGone = a.lookup(v, m.ReplyToMessageID)
		}
		text := terminal.CleanLine(l.Service(m, ctx))
		if text == "" {
			text = l.T("history.service")
		}
		for _, line := range terminal.Wrap(text, w-2) {
			out = append(out, terminal.Text(repeat(" ", (w-terminal.Width(line))/2)+line, dim))
		}
		return out
	}

	name := v.senderName(m, l)
	if newDay || v.messages[i-1].Kind == model.MessageService || v.messages[i-1].Outgoing != m.Outgoing || v.messages[i-1].SenderID != m.SenderID || v.senderName(v.messages[i-1], l) != name {
		style := terminal.Style{Bold: true}
		if !m.Outgoing {
			style.Color = nameColors[uint64(m.SenderID)%uint64(len(nameColors))]
		}
		line := terminal.Text(name, style)
		if m.PostAuthor != "" {
			line = append(line, terminal.Span{Text: " · " + terminal.CleanLine(m.PostAuthor), Style: dim})
		}
		out = append(out, line)
	}

	stamp := "15:04"
	if a.Preferences.Global().Look.Seconds {
		stamp = "15:04:05"
	}
	margin := len(stamp) + 1
	first := len(out)
	put := func(text string, style terminal.Style) {
		for _, line := range terminal.Wrap(text, w-margin) {
			out = append(out, terminal.Line{{Text: repeat(" ", margin)}, {Text: line, Style: style}})
		}
	}
	a.putContent(v, m, w-margin, put, l)
	if len(out) == first {
		put(l.T("history.empty_message"), dim)
	}
	if !m.Date.IsZero() {
		out[first][0] = terminal.Span{Text: m.Date.Local().Format(stamp) + " ", Style: dim}
	}
	if marks, style := a.marks(v, m, l); marks != "" {
		last := len(out) - 1
		if out[last].Width()+1+terminal.Width(marks) <= w {
			out[last] = append(out[last], terminal.Span{Text: " " + marks, Style: style})
		} else {
			put(marks, style)
		}
	}
	return out
}

// lookup finds message id of v, in its history or with the store; gone is
// set for one that is no more.
func (a *App) lookup(v *chatView, id model.MessageID) (m *model.Message, gone bool) {
	for i := range v.history.Messages {
		if v.history.Messages[i].Key.MessageID == id {
			return &v.history.Messages[i], false
		}
	}
	if s, ok := a.session.Store.(model.MessageLookup); ok {
		found, state := s.LookupMessage(v.chat.ID, id)
		if state == model.LookupFound {
			return &found, false
		}
		return nil, state == model.LookupGone
	}
	return nil, false
}

// putContent puts what m says, in the order Telegram's clients draw it.
func (a *App) putContent(v *chatView, m model.Message, w int, put func(string, terminal.Style), l localization.Catalog) {
	dim, accent := terminal.Style{Dim: true}, terminal.Style{Color: terminal.Blue}
	if m.ForwardName != "" {
		put(l.Format("history.forwarded_from", map[string]string{"name": terminal.CleanLine(m.ForwardName)}), dim)
	}
	if m.ReplyToMessageID != 0 && m.ReplyToMessageID != v.history.ThreadRoot {
		quote := l.T("history.reply")
		if to, _ := a.lookup(v, m.ReplyToMessageID); to != nil {
			quote = v.senderName(*to, l) + ": " + terminal.CleanLine(strings.TrimSpace(a.mediaLine(*to, l)+" "+maskSpoilers(to.Text, to.Entities)))
		}
		if m.ReplyQuote != "" {
			quote = terminal.CleanLine(m.ReplyQuote)
		}
		put(terminal.Cut("│ "+quote, w), dim)
	}
	if line := a.mediaLine(m, l); line != "" {
		put(line, accent)
	}
	if text := strings.TrimRight(markText(m.Text, m.Entities, !v.revealed[m.Key.MessageID], true), "\n "); text != "" {
		put(terminal.Clean(text), terminal.Style{})
	}
	if p := m.Poll; p != nil {
		put(terminal.CleanLine(p.Question), terminal.Style{Bold: true})
		for _, answer := range p.Answers {
			mark := "○"
			if answer.Chosen {
				mark = "●"
			}
			line := mark + " " + terminal.CleanLine(answer.Text)
			if p.ShowResults() {
				line += fmt.Sprintf(" — %d", answer.Voters)
			}
			put(line, terminal.Style{})
		}
	}
	if t := m.Todo; t != nil {
		put(terminal.CleanLine(t.Title), terminal.Style{Bold: true})
		for _, item := range t.Items {
			mark := "[ ]"
			if item.CompletedBy != 0 {
				mark = "[x]"
			}
			put(mark+" "+terminal.CleanLine(item.Text), terminal.Style{})
		}
	}
	if p := m.Place; p != nil {
		if line := terminal.CleanLine(p.Title + " " + p.Address); line != "" {
			put(line, terminal.Style{})
		}
	}
	if c := m.Contact; c != nil {
		line := c.FirstName + " " + c.LastName
		if !a.Preferences.Global().VisualPrivacy {
			line += " " + c.Phone
		}
		put(terminal.CleanLine(line), terminal.Style{})
	}
	if p := m.WebPage; p != nil {
		if line := terminal.CleanLine(p.Title); line != "" {
			put(terminal.Cut("│ "+line, w), dim)
		}
	}
	if len(m.Reactions) > 0 {
		var parts []string
		for _, r := range m.Reactions {
			emoji := terminal.CleanLine(r.Emoji)
			switch {
			case r.Paid:
				emoji = "⭐"
			case emoji == "":
				emoji = "◆"
			}
			parts = append(parts, fmt.Sprintf("%s %d", emoji, r.Count))
		}
		put(strings.Join(parts, "  "), dim)
	}
	for _, row := range m.Buttons {
		var parts []string
		for _, b := range row {
			parts = append(parts, "["+terminal.CleanLine(b.Text)+"]")
		}
		put(strings.Join(parts, " "), dim)
	}
}

// mediaLine names what m carries: "[Photo]", "[File · notes.txt · 12 KB]".
func (a *App) mediaLine(m model.Message, l localization.Catalog) string {
	key := m.PreviewMediaKey()
	if key == "" {
		return ""
	}
	parts := []string{l.T(key)}
	if media := m.Media; media != nil {
		if m.Kind == model.MessageSticker && media.Emoji != "" {
			parts[0] = media.Emoji + " " + parts[0]
		}
		title := media.Title
		if media.Performer != "" {
			title = strings.TrimSuffix(media.Performer+" – "+title, " – ")
		}
		if title == "" && (m.Kind == model.MessageFile || m.Kind == model.MessageMusic) {
			title = media.FileName
		}
		if title != "" {
			parts = append(parts, title)
		}
		if media.Duration > 0 && m.Kind != model.MessageGIF && m.Kind != model.MessageSticker {
			s := int(media.Duration.Round(time.Second) / time.Second)
			parts = append(parts, fmt.Sprintf("%d:%02d", s/60, s%60))
		}
		if m.Kind == model.MessageFile && media.Size > 0 {
			parts = append(parts, sendfiles.SizeIn(media.Size, l.T("size.bytes"), l.T("size.kilobytes"), l.T("size.megabytes")))
		}
	}
	if m.MediaSpoiler {
		parts = append(parts, l.T("cli.spoiler"))
	}
	return "[" + terminal.CleanLine(strings.Join(parts, " · ")) + "]"
}

// marks are what follows a message: that it was edited or deleted, and how
// far one of the account's went.
func (a *App) marks(v *chatView, m model.Message, l localization.Catalog) (string, terminal.Style) {
	style := terminal.Style{Dim: true}
	look := a.Preferences.Global().Look
	var parts []string
	if m.Deleted {
		mark := look.DeletedMark
		if mark == "" {
			mark = l.T("history.deleted_mark")
		}
		parts = append(parts, mark)
	}
	if !m.EditedAt.IsZero() {
		mark := look.EditedMark
		if mark == "" {
			mark = l.T("history.edited")
		}
		parts = append(parts, mark)
	}
	switch {
	case m.SendError != "":
		style = terminal.Style{Color: terminal.Red}
		parts = append(parts, "✗ "+l.T("composer.send_failed"))
	case m.Sending:
		parts = append(parts, "…")
	case !m.Outgoing || m.Post || v.chat.Kind == model.KindSaved || v.chat.Kind == model.KindChannel:
	case m.Key.MessageID <= v.chat.ReadOutbox:
		parts = append(parts, "✓✓")
	default:
		parts = append(parts, "✓")
	}
	return terminal.CleanLine(strings.Join(parts, " ")), style
}
