// SPDX-License-Identifier: Unlicense OR MIT

package translation

import (
	"cmp"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf16"

	"komarugram/internal/messenger/model"
)

// A text is translated a line at a time, and a long line a few sentences at a time:
// the model reads some 500 characters at once. What the model is not to change, as
// links, names and code, goes to it as a mark in the text's place. Formatting over
// the whole of a piece is not shown to it, and is put back over what it gives.

// maxPiece is how long a piece is, in UTF-16 units, where it has a place to part.
const maxPiece = 480

// The marks the model knows in one text (pkg/mt).
const (
	maxLinks = 16
	maxKept  = 32
)

// piece is a part of a text, from and to in UTF-16 units. One that is not to be
// translated, as code or a line of links, is copied.
type piece struct {
	from, to int
	copied   bool
}

// kept tells of an entity whose text stays as it is.
func kept(kind string) bool {
	switch kind {
	case "mention", "hashtag", "cashtag", "bot_command", "email", "phone", "bank_card", "date", model.EntityCode, model.EntityPre, model.EntityEmoji:
		return true
	}
	return false
}

func keptEntity(e model.Entity) bool { return kept(e.Kind) || e.Kind == model.EntityURL && e.URL == "" }

// tags are those of the formatting the model knows.
var tags = map[string]string{
	model.EntityBold: "b", model.EntityItalic: "i", model.EntityUnderline: "u", model.EntityStrike: "s",
	model.EntitySpoiler: "spoiler", model.EntityQuote: "blockquote",
}

// source is a text to be translated.
type source struct {
	text     []uint16
	entities []model.Entity
	pieces   []piece
	// keep tells of each unit whether it stays as it is.
	keep []bool
}

func newSource(text string, entities []model.Entity) *source {
	s := &source{text: utf16.Encode([]rune(text))}
	for _, e := range model.SortEntities(entities) {
		if e.Offset = max(e.Offset, 0); e.Offset < len(s.text) {
			e.Length = min(e.Length, len(s.text)-e.Offset)
			s.entities = append(s.entities, e)
		}
	}
	s.part()
	return s
}

func space(u uint16) bool { return u < 0xd800 && unicode.IsSpace(rune(u)) }

// part finds the pieces: what is between them is white space, and stays.
func (s *source) part() {
	keep := make([]bool, len(s.text))
	s.keep = keep
	for _, e := range s.entities {
		if keptEntity(e) {
			for i := e.Offset; i < e.Offset+e.Length; i++ {
				keep[i] = true
			}
		}
	}
	add := func(from, to int) {
		for from < to && space(s.text[from]) {
			from++
		}
		for from < to && space(s.text[to-1]) {
			to--
		}
		if from == to {
			return
		}
		letters := false
		for i := from; i < to && !letters; i++ {
			if !keep[i] {
				r := rune(s.text[i])
				if utf16.IsSurrogate(r) && i+1 < to {
					r = utf16.DecodeRune(r, rune(s.text[i+1]))
				}
				letters = unicode.IsLetter(r)
			}
		}
		s.pieces = append(s.pieces, piece{from, to, !letters})
	}
	line := func(from, to int) {
		for to-from > maxPiece {
			// The last end of a sentence that fits, or of a word, or none.
			sentence, word := 0, 0
			for i := from + 1; i <= from+maxPiece; i++ {
				if keep[i-1] && keep[i] {
					continue
				}
				switch s.text[i-1] {
				case '.', '!', '?', '…', ';':
					if space(s.text[i]) {
						sentence = i
					}
				case '。', '！', '？', '；':
					sentence = i
				default:
					if space(s.text[i]) {
						word = i
					}
				}
			}
			at := cmp.Or(sentence, word, from+maxPiece)
			if at == from+maxPiece && utf16.IsSurrogate(rune(s.text[at])) && utf16.IsSurrogate(rune(s.text[at-1])) {
				at--
			}
			add(from, at)
			from = at
		}
		add(from, to)
	}
	from := 0
	for i, u := range s.text {
		// A block of code is one piece with its lines.
		if u == '\n' && !(keep[i] && i > 0 && keep[i-1]) {
			line(from, i)
			from = i + 1
		}
	}
	line(from, len(s.text))
}

// span is an entity in a piece, by its place among the text's, or -1.
type span struct {
	from, to, of int
}

// mark is a part of a piece that stays as it is: its text, and the entities in it,
// from its beginning.
type mark struct {
	text  []uint16
	spans []span
}

// marked is a piece as the model takes it, and what is to be put back.
type marked struct {
	text string
	// whole are the entities over all of it, and open those of each tag, in
	// their order.
	whole []int
	marks []mark
	open  map[string][]int
	// entities is how many the text has.
	entities int
}

// tagLike finds in the text itself what the model would take for a tag.
var tagLike = regexp.MustCompile(`</?[A-Za-z][^<>]{0,64}>`)

// markup makes a piece ready for the model.
func (s *source) markup(p piece) *marked {
	m := &marked{open: map[string][]int{}, entities: len(s.entities)}
	var atoms, spans []span
	for i, e := range s.entities {
		at := span{max(e.Offset, p.from), min(e.Offset+e.Length, p.to), i}
		if at.from >= at.to {
			continue
		}
		switch {
		case keptEntity(e):
			if len(atoms) == 0 || at.from >= atoms[len(atoms)-1].to {
				atoms = append(atoms, at)
			} else {
				spans = append(spans, at)
			}
		case at.from == p.from && at.to == p.to:
			m.whole = append(m.whole, i)
		default:
			spans = append(spans, at)
		}
	}
	// A tag written in the text is kept as it is too.
	text := string(utf16.Decode(s.text[p.from:p.to]))
	for _, found := range tagLike.FindAllStringIndex(text, -1) {
		from := p.from + len(utf16.Encode([]rune(text[:found[0]])))
		to := from + len(utf16.Encode([]rune(text[found[0]:found[1]])))
		if !slices.ContainsFunc(atoms, func(a span) bool { return from < a.to && a.from < to }) {
			atoms = append(atoms, span{from, to, -1})
		}
	}
	slices.SortFunc(atoms, func(a, b span) int { return cmp.Compare(a.from, b.from) })

	// The marks, as many as the model knows: past them the text goes as it is.
	type place struct{ from, to int }
	shown := map[int]string{}
	ends := map[int]int{}
	var places []place
	links, others := 0, 0
	for _, a := range atoms {
		link := a.of >= 0 && s.entities[a.of].Kind == model.EntityURL
		if link && links == maxLinks || !link && others == maxKept {
			continue
		}
		n := strconv.Itoa(len(m.marks))
		if link {
			links++
			shown[a.from] = `<a href="` + n + `" />`
		} else {
			others++
			shown[a.from] = `<emoji doc-id="` + n + `">🔹</emoji>`
		}
		ends[a.from] = a.to
		places = append(places, place{a.from, a.to})
		k := mark{text: s.text[a.from:a.to]}
		if a.of >= 0 {
			k.spans = append(k.spans, span{0, a.to - a.from, a.of})
		}
		m.marks = append(m.marks, k)
	}
	// Formatting does not part a mark: it goes around it, or into it.
	var tagged []span
	labels := 0
	for _, e := range spans {
		inside := false
		for i, a := range places {
			if e.from >= a.from && e.to <= a.to {
				m.marks[i].spans = append(m.marks[i].spans, span{e.from - a.from, e.to - a.from, e.of})
				inside = true
				break
			}
			if e.from > a.from && e.from < a.to {
				e.from = a.to
			}
			if e.to > a.from && e.to < a.to {
				e.to = a.from
			}
		}
		for e.from < e.to && space(s.text[e.from]) {
			e.from++
		}
		for e.from < e.to && space(s.text[e.to-1]) {
			e.to--
		}
		_, known := tags[s.entities[e.of].Kind]
		if !known && s.entities[e.of].Kind == model.EntityURL && labels < maxLinks {
			known = true
			labels++
		}
		if !inside && e.from < e.to && known {
			tagged = append(tagged, e)
		}
	}
	slices.SortStableFunc(tagged, func(a, b span) int {
		return cmp.Or(cmp.Compare(a.from, b.from), cmp.Compare(b.to, a.to))
	})

	var b strings.Builder
	var stack []span
	open := func(e span) {
		if of := s.entities[e.of]; of.Kind == model.EntityURL {
			b.WriteString(`<a href="` + strconv.Itoa(linkBase+e.of) + `">`)
		} else {
			tag := tags[of.Kind]
			m.open[tag] = append(m.open[tag], e.of)
			b.WriteString("<" + tag + ">")
		}
		stack = append(stack, e)
	}
	closing := func(e span) {
		if tag := tags[s.entities[e.of].Kind]; tag != "" {
			b.WriteString("</" + tag + ">")
		} else {
			b.WriteString("</a>")
		}
	}
	for i := p.from; i <= p.to; {
		// Those that end here close, with those opened after them, which open again.
		if first := slices.IndexFunc(stack, func(e span) bool { return e.to == i }); first >= 0 {
			rest := slices.Clone(stack[first:])
			for _, e := range slices.Backward(rest) {
				closing(e)
			}
			stack = stack[:first]
			for _, e := range rest {
				if e.to > i {
					open(e)
				}
			}
		}
		if i == p.to {
			break
		}
		for len(tagged) > 0 && tagged[0].from == i {
			open(tagged[0])
			tagged = tagged[1:]
		}
		if text := shown[i]; text != "" {
			b.WriteString(text)
			i = ends[i]
			continue
		}
		r, n := rune(s.text[i]), 1
		if utf16.IsSurrogate(r) && i+1 < p.to {
			if pair := utf16.DecodeRune(r, rune(s.text[i+1])); pair != unicode.ReplacementChar {
				r, n = pair, 2
			}
		}
		b.WriteRune(r)
		i += n
	}
	m.text = b.String()
	return m
}

// linkBase sets the numbers of links with a text of their own, which are of the
// entities, apart from those of the marks.
const linkBase = 1000

// result is a translation as it is put together.
type result struct {
	text  []uint16
	spans []span
}

func (r *result) put(text string) { r.text = append(r.text, utf16.Encode([]rune(text))...) }

var tagOut = regexp.MustCompile(`</?(?:b|i|u|s|spoiler|blockquote|a)>|<a href="(\d+)"( /)?>|<emoji doc-id="(\d+)">[^<]*</emoji>`)

// unmark puts text, the model's translation of m, at the end of r; last, that it is
// the whole of it: a mark the model lost goes after it.
func (r *result) unmark(m *marked, text string, last bool) {
	start := len(r.text)
	type opened struct {
		tag string
		at  span
	}
	var stack []opened
	count := map[string]int{}
	end := func(o opened) {
		if o.at.to = len(r.text); o.at.of >= 0 && o.at.to > o.at.from {
			r.spans = append(r.spans, o.at)
		}
	}
	seen := make([]bool, len(m.marks))
	put := func(number string) {
		if n, err := strconv.Atoi(number); err == nil && n < len(m.marks) {
			seen[n] = true
			r.mark(m.marks[n])
		}
	}
	for text != "" {
		at := tagOut.FindStringSubmatchIndex(text)
		if at == nil {
			break
		}
		r.put(text[:at[0]])
		tag := text[at[0]:at[1]]
		part := func(i int) string {
			if at[2*i] < 0 {
				return ""
			}
			return text[at[2*i]:at[2*i+1]]
		}
		switch {
		case part(3) != "":
			put(part(3))
		case part(2) != "":
			put(part(1))
		case strings.HasPrefix(tag, "</"):
			name := strings.Trim(tag, "</>")
			for i, o := range slices.Backward(stack) {
				if o.tag == name {
					end(o)
					stack = slices.Delete(stack, i, i+1)
					break
				}
			}
		case part(1) != "":
			of, _ := strconv.Atoi(part(1))
			if of -= linkBase; of < 0 || of >= m.entities {
				of = -1
			}
			stack = append(stack, opened{"a", span{from: len(r.text), of: of}})
		default:
			name := strings.Trim(tag, "<>")
			of := -1
			if all := m.open[name]; len(all) > 0 {
				of = all[min(count[name], len(all)-1)]
			}
			count[name]++
			stack = append(stack, opened{name, span{from: len(r.text), of: of}})
		}
		text = text[at[1]:]
	}
	if !last {
		// A tag half written is not shown.
		if cut := strings.LastIndexByte(text, '<'); cut >= 0 && !strings.Contains(text[cut:], ">") {
			text = text[:cut]
		}
	}
	r.put(text)
	for _, o := range stack {
		end(o)
	}
	if last {
		for n, ok := range seen {
			if !ok {
				r.put(" ")
				r.mark(m.marks[n])
			}
		}
	}
	for _, of := range m.whole {
		r.spans = append(r.spans, span{start, len(r.text), of})
	}
}

func (r *result) mark(k mark) {
	at := len(r.text)
	r.text = append(r.text, k.text...)
	for _, e := range k.spans {
		r.spans = append(r.spans, span{at + e.from, at + e.to, e.of})
	}
}

// reached is how far in piece p of s a translation of n units has come, when a unit of
// it stands for as many of the text as share: at the beginning of a word, and not
// within what stays as it is.
func (s *source) reached(p piece, n int, share float64) int {
	at := p.from + int(float64(n)*share)
	if at >= p.to {
		return p.to
	}
	// A language without spaces has the words of this many letters.
	const word = 24
	found := false
	for i := at; i < min(p.to, at+word) && !found; i++ {
		if i > p.from && space(s.text[i-1]) && !space(s.text[i]) {
			at, found = i, true
		}
	}
	if !found && p.to <= at+word {
		// The last word of the piece is not left in part.
		return p.to
	}
	for at < p.to && at > p.from && (s.keep[at] && s.keep[at-1] || utf16.IsSurrogate(rune(s.text[at])) && s.text[at] >= 0xdc00) {
		at++
	}
	return at
}

// copyOf puts what is from and to of s at the end of r, with its entities.
func (r *result) copyOf(s *source, from, to int) {
	k := mark{text: s.text[from:to]}
	for i, e := range s.entities {
		if a, b := max(e.Offset, from), min(e.Offset+e.Length, to); a < b {
			k.spans = append(k.spans, span{a - from, b - from, i})
		}
	}
	r.mark(k)
}

// translated is r as the history takes it: the parts of an entity that went to the
// model in pieces are one again.
func (r *result) translated(s *source) model.TranslatedText {
	slices.SortStableFunc(r.spans, func(a, b span) int {
		return cmp.Or(cmp.Compare(a.of, b.of), cmp.Compare(a.from, b.from))
	})
	var entities []model.Entity
	last := -1
	for _, e := range r.spans {
		if n := len(entities) - 1; n >= 0 && last == e.of {
			before := &entities[n]
			gap := before.Offset + before.Length
			if e.from <= gap || !slices.ContainsFunc(r.text[gap:e.from], func(u uint16) bool { return !space(u) }) {
				before.Length = max(gap, e.to) - before.Offset
				continue
			}
		}
		last = e.of
		out := s.entities[e.of]
		out.Offset, out.Length = e.from, e.to-e.from
		entities = append(entities, out)
	}
	return model.TranslatedText{Text: string(utf16.Decode(r.text)), Entities: model.SortEntities(entities)}
}
