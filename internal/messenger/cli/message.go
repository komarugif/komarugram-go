// SPDX-License-Identifier: Unlicense OR MIT

package cli

import (
	"fmt"
	"image"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/uniseg"
	"golang.org/x/net/idna"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/sendfiles"
	"komarugram/internal/terminal"
)

const (
	// spoilerMark is what a cell under a spoiler is filled with.
	spoilerMark = '█'
	// coveredCell stands for it in a text until it is drawn (filled): others
	// may write the mark itself, with spaces that are to stay. Their
	// coveredCell becomes notCovered, as long in UTF-16, as do the marks of
	// emoji (isEmojiMark).
	coveredCell, notCovered = '\U0010eeed', '\U0010eeec'
)

// coverMode is what markText does with what is under a spoiler.
type coverMode int

const (
	uncovered coverMode = iota
	// coverWords has coveredCell in the cells of the words and leaves the
	// spaces between them, for the text to wrap as it does uncovered.
	coverWords
	// coverAll fills the spaces and the ends of lines too, for a text shown
	// on one line.
	coverAll
)

// stopPlace names what is chosen in a message, by the message or the part of an
// album it is of: a link of its words, by its number there from 1 on, one of
// its reactions, without its count, or with neither its media.
type stopPlace struct {
	part     model.MessageID
	n        int
	reaction model.Reaction
}

// media reports whether it is the media, or the message as a whole.
func (s stopPlace) media() bool { return s.n == 0 && !s.reacts() }

// reacts reports whether it is a reaction.
func (s stopPlace) reacts() bool { return s.reaction != model.Reaction{} }

// linkAt is a link in a text of markText's, from a byte of it to another.
type linkAt struct {
	from, to int
	url      string
	place    stopPlace
	chosen   bool
}

// stopArea is where a reaction, or words of a link, are in the rows of its
// message.
type stopArea struct {
	place stopPlace
	url   string
	at    image.Rectangle
}

// style is what the words of the link are drawn in: a terminal that can opens
// it, or tells its address, by itself.
func (k linkAt) style() tcell.Style {
	style := link.Underline(true).Reverse(k.chosen)
	u, err := url.Parse(k.url)
	if err == nil && u.Scheme == "" && u.Path != "" {
		// Written as example.org.
		u, err = url.Parse("https://" + k.url)
	}
	if err != nil || !slices.Contains([]string{"http", "https", "tg", "mailto", "tel"}, u.Scheme) {
		return style
	}
	// The terminal is to have it encoded, all of it ASCII.
	if host, err := idna.ToASCII(u.Host); err == nil {
		u.Host = host
	}
	return style.Url(u.String())
}

// inText is what in a text of markText's is more than its words.
type inText struct {
	links []linkAt
	emoji []emojiAt
}

// markText is text, clean, with its entities as a terminal shows them: what is
// under a spoiler covered as mode says, in as many cells as it takes, and where
// its links are, and with emoji set its custom emoji, each a character two
// cells wide.
func markText(text string, entities []model.Entity, mode coverMode, emoji bool) (string, inText) {
	text = strings.Map(func(r rune) rune {
		if r == coveredCell || isEmojiMark(r) {
			return notCovered
		}
		return r
	}, text)
	if len(entities) == 0 {
		return terminal.Clean(text), inText{}
	}
	units := utf16.Encode([]rune(text))
	covered := make([]bool, len(units))
	for _, e := range entities {
		if e.Kind == "spoiler" && mode != uncovered {
			for i := max(e.Offset, 0); i < min(e.Offset+e.Length, len(units)); i++ {
				covered[i] = true
			}
		}
	}
	var links []linkAt
	for _, e := range entities {
		from, to := max(e.Offset, 0), min(e.Offset+e.Length, len(units))
		// The address of a link under a spoiler would tell what is there.
		if from >= to || slices.Contains(covered[from:to], true) {
			continue
		}
		words := string(utf16.Decode(units[from:to]))
		switch address := e.URL; {
		case e.Kind == "url" && address == "":
			links = append(links, linkAt{from: from, to: to, url: words})
		case e.Kind == "url" && !strings.HasPrefix(address, "#"):
			// A place in the same text leads nowhere here.
			links = append(links, linkAt{from: from, to: to, url: address})
		case e.Kind == "email":
			links = append(links, linkAt{from: from, to: to, url: "mailto:" + words})
		case e.Kind == "mention":
			links = append(links, linkAt{from: from, to: to, url: "https://t.me/" + strings.TrimPrefix(words, "@")})
		}
	}
	pictured := map[int]model.Entity{}
	for _, e := range entities {
		from, to := e.Offset, e.Offset+e.Length
		if emoji && e.Kind == model.EntityEmoji && e.DocumentID != 0 && from >= 0 && from < to && to <= len(units) && !slices.Contains(covered[from:to], true) {
			pictured[from] = e
		}
	}
	var b strings.Builder
	var pictures []emojiAt
	// bytes is where in b each unit starts.
	bytes, at := make([]int, len(units)+1), 0
	for rest, state := string(utf16.Decode(units)), -1; rest != ""; {
		var c string
		var width int
		c, rest, width, state = uniseg.FirstGraphemeClusterInString(rest, state)
		hidden := covered[at]
		if hidden && strings.TrimSpace(c) == "" {
			hidden = mode == coverAll
			width = 1
		}
		next := at + len(utf16.Encode([]rune(c)))
		e, picture := pictured[at]
		for end := e.Offset + e.Length; picture && next < end; {
			// One of several characters, as some of those for them are.
			var more string
			more, rest, _, state = uniseg.FirstGraphemeClusterInString(rest, state)
			c, next = c+more, next+len(utf16.Encode([]rune(more)))
		}
		for ; at < next; at++ {
			bytes[at] = b.Len()
		}
		if picture {
			words := terminal.CleanLine(c)
			token := words
			if first, _, w, _ := uniseg.FirstGraphemeClusterInString(words, -1); w != emojiCells.X || first != words {
				token = emojiToken
			}
			pictures = append(pictures, emojiAt{b.Len(), b.Len() + len(token), e.DocumentID, words})
			b.WriteString(token)
		} else if hidden {
			b.WriteString(repeat(string(coveredCell), width))
		} else {
			b.WriteString(terminal.Clean(c))
		}
	}
	bytes[at] = b.Len()
	for i := range links {
		links[i].from, links[i].to = bytes[links[i].from], bytes[links[i].to]
	}
	return b.String(), inText{links, pictures}
}

// maskSpoilers is text with what is under a spoiler covered, for one line.
func maskSpoilers(text string, entities []model.Entity) string {
	out, _ := markText(text, entities, coverAll, false)
	return out
}

// words is what m says as markText has it for a text that wraps.
func (v *chatView) words(m model.Message) (string, inText) {
	mode := coverWords
	if v.revealed[m.Key.MessageID] {
		mode = uncovered
	}
	text, in := markText(m.Text, m.Entities, mode, v.emoji)
	for i := range in.links {
		k := &in.links[i]
		k.place = stopPlace{part: m.Key.MessageID, n: i + 1}
		k.chosen = v.selected == k.place.part && v.stop == k.place
	}
	return text, in
}

// filled is a row of a text of markText's in style, its spoilers filled
// through: their words, and the spaces between those.
func filled(row string, style tcell.Style) line {
	const mark = string(coveredCell)
	if !strings.Contains(row, mark) {
		return styled(row, style)
	}
	var out line
	for row != "" {
		at := strings.Index(row, mark)
		if at < 0 {
			return append(out, span{row, style})
		}
		if at > 0 {
			out = append(out, span{row[:at], style})
		}
		rest, cells := row[at:], 0
		for {
			words := strings.TrimLeft(rest, mark)
			cells += (len(rest) - len(words)) / len(mark)
			next := strings.TrimLeft(words, " ")
			if rest = words; !strings.HasPrefix(next, mark) {
				break
			}
			cells += len(words) - len(next)
			rest = next
		}
		out, row = append(out, span{repeat(string(spoilerMark), cells), cover}), rest
	}
	return out
}

// linked is row, a part of a text from its byte from on, in style but for its
// links, and with its spoilers filled.
func linked(row string, from int, links []linkAt, style tcell.Style) line {
	var out line
	at := 0
	for _, k := range links {
		start, end := max(k.from-from, at), min(k.to-from, len(row))
		if start >= end {
			continue
		}
		if start > at {
			out = append(out, filled(row[at:start], style)...)
		}
		out = append(out, filled(row[start:end], k.style())...)
		at = end
	}
	if at < len(row) || len(out) == 0 {
		out = append(out, filled(row[at:], style)...)
	}
	return out
}

// dressed is row, a part of a text from its byte from on, in style but for what
// is marked in it.
func (a *App) dressed(row string, from int, in inText, style tcell.Style) line {
	if len(in.links) == 0 && len(in.emoji) == 0 {
		return a.emojiLine(row, style)
	}
	var out line
	at := 0
	for _, e := range in.emoji {
		if start, end := e.from-from, e.to-from; start >= at && end <= len(row) {
			if start > at {
				out = append(out, linked(row[at:start], from+at, in.links, style)...)
			}
			out = append(out, a.emojiSpans(e, style)...)
			at = end
		}
	}
	if at < len(row) || len(out) == 0 {
		out = append(out, linked(row[at:], from+at, in.links, style)...)
	}
	return out
}

// avatarOfSender is whose avatar is beside the name over m, 0 for none: in a
// group, where there are many, its members' and that of the group for those who
// write in its name.
func avatarOfSender(c model.Chat, m model.Message) int64 {
	switch {
	case c.Kind != model.KindGroup:
		return 0
	case m.SenderID != 0:
		return m.SenderID
	}
	return c.ID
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

func sameDay(a, b time.Time) bool {
	ay, am, ad := a.Local().Date()
	by, bm, bd := b.Local().Date()
	return ay == by && am == bm && ad == bd
}

// messageLines are the rows of message i of v: its day when it is the first
// of it, who wrote it when that is another than the one before, and what it
// says after its time.
func (a *App) messageLines(v *chatView, i int, l localization.Catalog) []line {
	m := v.messages[i]
	w := max(v.w-1, 4)
	var out []line
	newDay := i == 0 || !sameDay(v.messages[i-1].Date, m.Date)
	if newDay && (!m.Date.IsZero() || m.Scheduled != nil) {
		day := " " + a.dayText(m, l) + " "
		side := (w - terminal.Width(day)) / 2
		out = append(out, styled(repeat("─", side)+day+repeat("─", side), dim))
	}
	if m.Kind == model.MessageService {
		ctx := localization.ServiceContext{Chat: l.ChatTitle(v.chat), Channel: v.chat.Kind == model.KindChannel, Now: a.Now()}
		if m.ReplyToMessageID != 0 {
			ctx.Pinned, ctx.PinnedGone = a.lookup(v, m.ReplyToMessageID)
		}
		words := terminal.CleanLine(l.Service(m, ctx))
		if words == "" {
			words = l.T("history.service")
		}
		for _, row := range terminal.Wrap(words, w-2) {
			out = append(out, styled(repeat(" ", (w-terminal.Width(row))/2)+row, dim))
		}
		return out
	}

	name := v.senderName(m, l)
	if newDay || v.messages[i-1].Kind == model.MessageService || v.messages[i-1].Outgoing != m.Outgoing || v.messages[i-1].SenderID != m.SenderID || v.senderName(v.messages[i-1], l) != name {
		style := bold
		if !m.Outgoing {
			style = style.Foreground(nameColors[uint64(m.SenderID)%uint64(len(nameColors))])
		}
		who := styled(name, style)
		if id := avatarOfSender(v.chat, m); id != 0 && a.drawsAvatars() {
			who = append(append(append(line{}, a.avatar(face{id: id, title: name}, lineAvatar)[0]...), span{" ", plain}), who...)
		}
		if m.PostAuthor != "" {
			who = append(who, span{" · " + terminal.CleanLine(m.PostAuthor), dim})
		}
		out = append(out, who)
	}

	stamp := "15:04"
	if a.Preferences.Global().Look.Seconds {
		stamp = "15:04:05"
	}
	margin := len(stamp) + 1
	first := len(out)
	put := func(words string, style tcell.Style, more ...inText) {
		var in inText
		if len(more) > 0 {
			in = more[0]
		}
		for _, row := range terminal.WrapAt(words, w-margin) {
			for _, k := range in.links {
				if from, to := max(k.from, row[0]), min(k.to, row[1]); from < to {
					x := margin + terminal.Width(words[row[0]:from])
					at := image.Rect(x, len(out), x+terminal.Width(words[from:to]), len(out)+1)
					v.areas[i] = append(v.areas[i], stopArea{k.place, k.url, at})
				}
			}
			out = append(out, append(line{{repeat(" ", margin), plain}}, a.dressed(words[row[0]:row[1]], row[0], in, style)...))
		}
	}
	indented := func(rows []line) {
		for _, row := range rows {
			out = append(out, append(line{{repeat(" ", margin), plain}}, row...))
		}
	}
	media := func() {
		from := len(out)
		if isAlbum(m) && tiled(m.Attachments) {
			rows, areas := a.albumTiles(v, m, w-margin, l)
			indented(rows)
			for _, area := range areas {
				area.at, area.picture = area.at.Add(image.Pt(margin, from)), area.picture.Add(image.Pt(margin, from))
				v.media[i] = append(v.media[i], area)
			}
			return
		}
		for _, part := range partsOf(m) {
			from, style, label := len(out), link, a.mediaLine(part, l)
			if isAlbum(m) {
				label = a.partLine(wholeAlbum(m), part, l)
				if v.onMedia(part.Key.MessageID) {
					style = style.Reverse(true)
				}
			}
			if label != "" {
				put(label, style)
			}
			picture := image.Pt(margin, len(out))
			indented(a.inlinePicture(v, part, image.Pt(min(w-margin, inlineWidth), min(inlineHeight, max(v.h/2, 3)))))
			if len(out) > from {
				v.media[i] = append(v.media[i], mediaArea{part, image.Rect(0, from, anywhere, len(out)), picture})
			}
			if isAlbum(m) {
				a.putText(v, part, put)
			}
		}
	}
	reactions := func() {
		rows, areas := a.reactionRows(v, m, w-margin)
		for _, area := range areas {
			area.at = area.at.Add(image.Pt(margin, len(out)))
			v.areas[i] = append(v.areas[i], area)
		}
		indented(rows)
	}
	a.putContent(v, m, w-margin, put, media, reactions, l)
	if len(out) == first {
		put(l.T("history.empty_message"), dim)
	}
	if !m.Date.IsZero() {
		out[first][0] = span{m.Date.Local().Format(stamp) + " ", dim}
	}
	if marks, style := a.marks(v, wholeAlbum(m), l); marks != "" {
		last := len(out) - 1
		if out[last].width()+1+terminal.Width(marks) <= w {
			out[last] = append(out[last], span{" " + marks, style})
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
	if s, ok := a.shownStore().(model.MessageLookup); ok {
		found, state := s.LookupMessage(v.chat.ID, id)
		if state == model.LookupFound {
			return &found, false
		}
		return nil, state == model.LookupGone
	}
	return nil, false
}

// putContent puts what m says, in the order Telegram's clients draw it:
// media puts what names its media, and its picture if it is to show, and
// with the files of an album what is said of each; reactions puts those to it.
func (a *App) putContent(v *chatView, m model.Message, w int, put putter, media, reactions func(), l localization.Catalog) {
	if m.ForwardName != "" {
		put(l.Format("history.forwarded_from", map[string]string{"name": terminal.CleanLine(m.ForwardName)}), dim)
	}
	if m.ReplyToMessageID != 0 && m.ReplyToMessageID != v.history.ThreadRoot {
		quote := l.T("history.reply")
		if to, _ := a.lookup(v, m.ReplyToMessageID); to != nil {
			quote = v.senderName(*to, l) + ": " + strings.TrimSpace(a.mediaLine(*to, l)+" "+a.oneLine(to.Text, to.Entities))
		}
		if m.ReplyQuote != "" {
			quote = terminal.CleanLine(m.ReplyQuote)
		}
		put(terminal.Cut("│ "+quote, w), dim)
	}
	media()
	if !isAlbum(m) || tiled(m.Attachments) {
		for _, part := range captions(m) {
			a.putText(v, part, put)
		}
	}
	if p := m.Poll; p != nil {
		put(terminal.CleanLine(p.Question), bold)
		for _, answer := range p.Answers {
			mark := "○"
			if answer.Chosen {
				mark = "●"
			}
			line := mark + " " + terminal.CleanLine(answer.Text)
			if p.ShowResults() {
				line += fmt.Sprintf(" — %d", answer.Voters)
			}
			put(line, plain)
		}
	}
	if t := m.Todo; t != nil {
		put(terminal.CleanLine(t.Title), bold)
		for _, item := range t.Items {
			mark := "[ ]"
			if item.CompletedBy != 0 {
				mark = "[x]"
			}
			put(mark+" "+terminal.CleanLine(item.Text), plain)
		}
	}
	if p := m.Place; p != nil {
		if line := terminal.CleanLine(p.Title + " " + p.Address); line != "" {
			put(line, plain)
		}
	}
	if c := m.Contact; c != nil {
		line := c.FirstName + " " + c.LastName
		if !a.Preferences.Global().VisualPrivacy {
			line += " " + c.Phone
		}
		put(terminal.CleanLine(line), plain)
	}
	if p := m.WebPage; p != nil {
		if line := terminal.CleanLine(p.Title); line != "" {
			put(terminal.Cut("│ "+line, w), dim)
		}
	}
	reactions()
	for _, row := range m.Buttons {
		var parts []string
		for _, b := range row {
			parts = append(parts, "["+terminal.CleanLine(b.Text)+"]")
		}
		put(strings.Join(parts, " "), dim)
	}
}

// putter puts words as rows of a message, with what is marked in them.
type putter func(words string, style tcell.Style, in ...inText)

// putText puts the words of m, its spoilers covered unless uncovered.
func (a *App) putText(v *chatView, m model.Message, put putter) {
	text, in := v.words(m)
	if text = strings.TrimRight(text, "\n "); text != "" {
		put(text, plain, in)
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
			parts = append(parts, playLength(media.Duration))
		}
		if m.Kind == model.MessageFile && media.Size > 0 {
			parts = append(parts, sendfiles.SizeIn(media.Size, l.T("size.bytes"), l.T("size.kilobytes"), l.T("size.megabytes")))
		}
	}
	if a.covered(m) {
		parts = append(parts, l.T("cli.spoiler"))
	}
	if timer := a.timerText(m, l); timer != "" {
		parts = append(parts, timer)
	}
	return "[" + terminal.CleanLine(strings.Join(parts, " · ")) + "]"
}

// covered reports whether the media of m, in the open chat, is under a spoiler.
func (a *App) covered(m model.Message) bool {
	return m.MediaSpoiler && !isTimed(m) && !(a.chat != nil && a.chat.revealed[m.Key.MessageID])
}

// deletedMark is what a deleted message is marked with.
func (a *App) deletedMark(l localization.Catalog) string {
	if mark := terminal.CleanLine(a.Preferences.Global().Look.DeletedMark); mark != "" {
		return mark
	}
	return l.T("history.deleted_mark")
}

// marks are what follows a message: that it was edited or deleted, and how
// far one of the account's went.
func (a *App) marks(v *chatView, m model.Message, l localization.Catalog) (string, tcell.Style) {
	style := dim
	look := a.Preferences.Global().Look
	var parts []string
	if m.Deleted {
		parts = append(parts, a.deletedMark(l))
	}
	if !m.EditedAt.IsZero() {
		mark := look.EditedMark
		if mark == "" {
			mark = l.T("history.edited")
		}
		parts = append(parts, mark)
	}
	if m.LocalStatus != "" {
		parts = append(parts, m.LocalStatus)
	}
	if !m.ExpiresAt.IsZero() {
		parts = append(parts, "◷ "+a.countdown(m.ExpiresAt, l))
	}
	if s := m.Scheduled; s != nil && s.Schedule.Repeat > 0 {
		parts = append(parts, "↻ "+repeatText(s.Schedule.Repeat, l))
	}
	switch {
	case m.SendError != "" && m.Scheduled != nil:
		style = failure
		parts = append(parts, "✗ "+terminal.CleanLine(m.SendError))
	case m.SendError != "":
		style = failure
		parts = append(parts, "✗ "+l.T("composer.send_failed"))
	case m.Sending:
		parts = append(parts, "…")
	case m.Scheduled != nil && m.Scheduled.ID > 0:
	case !m.Outgoing || m.Post || v.chat.Kind == model.KindSaved || v.chat.Kind == model.KindChannel:
	case m.Key.MessageID <= v.chat.ReadOutbox:
		parts = append(parts, "✓✓")
	default:
		parts = append(parts, "✓")
	}
	return terminal.CleanLine(strings.Join(parts, " ")), style
}
