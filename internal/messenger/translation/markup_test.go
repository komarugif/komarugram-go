// SPDX-License-Identifier: Unlicense OR MIT

package translation

import (
	"math/rand/v2"
	"reflect"
	"strings"
	"testing"
	"unicode/utf16"

	"komarugram/internal/messenger/model"
)

// through gives text and its entities to translate, a piece at a time, and puts
// together what comes of it.
func through(text string, entities []model.Entity, translate func(string) string) (model.TranslatedText, []string) {
	s := newSource(text, entities)
	r, at := result{}, 0
	var asked []string
	for _, p := range s.pieces {
		r.text = append(r.text, s.text[at:p.from]...)
		if at = p.to; p.copied {
			r.copyOf(s, p.from, p.to)
			continue
		}
		m := s.markup(p)
		asked = append(asked, m.text)
		r.unmark(m, translate(m.text), true)
	}
	r.text = append(r.text, s.text[at:]...)
	return r.translated(s), asked
}

// entity finds the entity of kind over part in text.
func entity(text, part, kind string) model.Entity {
	before, _, ok := strings.Cut(text, part)
	if !ok {
		panic(part)
	}
	size := func(s string) int { return len(utf16.Encode([]rune(s))) }
	return model.Entity{Kind: kind, Offset: size(before), Length: size(part)}
}

// What the model is given, and what becomes of its answer.
func TestMarkup(t *testing.T) {
	link := func(e model.Entity) model.Entity { e.URL = "https://example.com"; return e }
	for _, tc := range []struct {
		name, text string
		entities   func(text string) []model.Entity
		asked      []string
		answers    []string
		want       string
		after      func(text string) []model.Entity
	}{
		{
			name: "formatting and links", text: "😀 Read our site or https://t.me now",
			entities: func(s string) []model.Entity {
				return []model.Entity{entity(s, "Read our", "bold"), link(entity(s, "our site", "url")), entity(s, "https://t.me", "url")}
			},
			asked:   []string{`😀 <b>Read <a href="1001">our</a></b><a href="1001"> site</a> or <a href="0" /> now`},
			answers: []string{`😀 Сейчас <b>читайте</b> <a href="1001">наш сайт</a> или <a href="0" />`},
			want:    "😀 Сейчас читайте наш сайт или https://t.me",
			after: func(s string) []model.Entity {
				return []model.Entity{entity(s, "читайте", "bold"), link(entity(s, "наш сайт", "url")), entity(s, "https://t.me", "url")}
			},
		},
		{
			name: "what covers a line is not shown", text: "Good news\n\nAnd more\n#tag @name",
			entities: func(s string) []model.Entity {
				return []model.Entity{entity(s, "Good news\n\nAnd more", "quote"), entity(s, "Good news", "bold"), entity(s, "#tag", "hashtag"), entity(s, "@name", "mention")}
			},
			asked: []string{"Good news", "And more"}, answers: []string{"Хорошие новости", "И ещё"},
			want: "Хорошие новости\n\nИ ещё\n#tag @name",
			after: func(s string) []model.Entity {
				return []model.Entity{entity(s, "Хорошие новости\n\nИ ещё", "quote"), entity(s, "Хорошие новости", "bold"), entity(s, "#tag", "hashtag"), entity(s, "@name", "mention")}
			},
		},
		{
			name: "code stays, and so do tags that are text", text: "Use go vet or <b>this</b>\nfunc main() {\n\n}",
			entities: func(s string) []model.Entity {
				return []model.Entity{entity(s, "go vet", "code"), entity(s, "func main() {\n\n}", "pre")}
			},
			asked:   []string{`Use <emoji doc-id="0">🔹</emoji> or <emoji doc-id="1">🔹</emoji>this<emoji doc-id="2">🔹</emoji>`},
			answers: []string{`Или <emoji doc-id="1">🔹</emoji>это<emoji doc-id="2">🔹</emoji>`},
			want:    "Или <b>это</b> go vet\nfunc main() {\n\n}",
			after: func(s string) []model.Entity {
				return []model.Entity{entity(s, "go vet", "code"), entity(s, "func main() {\n\n}", "pre")}
			},
		},
		{
			name: "a broken answer", text: "one two",
			entities: func(s string) []model.Entity { return []model.Entity{entity(s, "two", "bold")} },
			asked:    []string{"one <b>two</b>"}, answers: []string{`</i>раз <b>два <a href="77">x</a><a href="1999">y</a><emoji doc-id="9">z</emoji>`},
			want:  "раз два xy",
			after: func(s string) []model.Entity { return []model.Entity{entity(s, "два xy", "bold")} },
		},
	} {
		n := 0
		got, asked := through(tc.text, tc.entities(tc.text), func(string) string { n++; return tc.answers[n-1] })
		if !reflect.DeepEqual(asked, tc.asked) {
			t.Errorf("%s: the model is given\n%q, not\n%q", tc.name, asked, tc.asked)
		}
		if got.Text != tc.want || !reflect.DeepEqual(got.Entities, tc.after(tc.want)) {
			t.Errorf("%s: %q with %+v, not %q with %+v", tc.name, got.Text, got.Entities, tc.want, tc.after(tc.want))
		}
	}
}

// A model that changes nothing gives each text back as it was, whatever formatting
// is over what.
func TestMarkupKeepsText(t *testing.T) {
	kinds := []string{"bold", "italic", "underline", "strike", "spoiler", "quote", "code", "pre", "url", "link", "mention", "hashtag", "emoji"}
	words := []string{"one", "два", "😀", "e\u0301", "<b>", "</a>", "a<b", "漢字。", "end.", "\n", "\n\n", "  ", "x"}
	r := rand.New(rand.NewPCG(1, 2))
	for range 3000 {
		var b strings.Builder
		for range r.IntN(60) {
			b.WriteString(words[r.IntN(len(words))])
			if r.IntN(3) > 0 {
				b.WriteByte(' ')
			}
		}
		if r.IntN(10) == 0 {
			b.WriteString(strings.Repeat(b.String(), 4))
		}
		text := b.String()
		units := utf16.Encode([]rune(text))
		var entities []model.Entity
		for range r.IntN(6) {
			from, to := r.IntN(len(units)+1), r.IntN(len(units)+1)
			if from > to {
				from, to = to, from
			}
			for _, at := range []*int{&from, &to} {
				if *at > 0 && *at < len(units) && units[*at] >= 0xdc00 && units[*at] < 0xe000 {
					*at--
				}
			}
			e := model.Entity{Kind: kinds[r.IntN(len(kinds))], Offset: from, Length: to - from}
			if e.Kind == "link" {
				e.Kind, e.URL = "url", "https://example.com"
			}
			entities = append(entities, e)
		}
		got, _ := through(text, entities, func(s string) string { return s })
		if got.Text != text {
			t.Fatalf("%q with %+v came back as %q", text, entities, got.Text)
		}
		for _, e := range got.Entities {
			if e.Offset < 0 || e.Length <= 0 || e.Offset+e.Length > len(units) {
				t.Fatalf("%q with %+v: an entity %+v", text, entities, e)
			}
		}
	}
}

// A long line is parted between its sentences, and no piece is longer than the model
// reads.
func TestPieces(t *testing.T) {
	line := strings.Repeat("A sentence of some words. ", 60)
	for name, text := range map[string]string{"sentences": line, "words": strings.ReplaceAll(line, ".", ""), "nothing": strings.Repeat("語", 1500)} {
		s := newSource(text, nil)
		if len(s.pieces) < 3 {
			t.Errorf("%s: %d pieces", name, len(s.pieces))
		}
		for _, p := range s.pieces {
			if p.to-p.from > maxPiece || p.copied {
				t.Errorf("%s: a piece %+v", name, p)
			}
			if end := s.text[p.to-1]; name == "sentences" && end != '.' {
				t.Errorf("a piece ends in %q", rune(end))
			}
		}
	}
}
