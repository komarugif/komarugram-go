// SPDX-License-Identifier: Unlicense OR MIT

package widget

import (
	"math"
	"strconv"
	"strings"
	"unicode/utf8"
)

// value is a JSON value as the glue reads what the widget's script sends:
// objects keep their members in order, a key given twice included, so that
// each check can take the first or the last as Telegram's glue does; nesting
// is bounded. encoding/json would turn a lone surrogate into U+FFFD, and a
// link or a request's data with one would pass the checks that must refuse
// it.
type value struct {
	kind valueKind
	b    bool
	n    float64
	s    string
	a    []value
	o    []member
}

type member struct {
	key string
	val value
}

type valueKind uint8

const (
	jsonNull valueKind = iota
	jsonBool
	jsonNumber
	jsonString
	jsonArray
	jsonObject
)

// maxDepth bounds the nesting of what is parsed.
const maxDepth = 128

func str(s string) value      { return value{kind: jsonString, s: s} }
func num(n float64) value     { return value{kind: jsonNumber, n: n} }
func boolean(b bool) value    { return value{kind: jsonBool, b: b} }
func object() value           { return value{kind: jsonObject} }
func array(vs ...value) value { return value{kind: jsonArray, a: append([]value{}, vs...)} }

// orNull is the string, or null for none.
func orNull(s *string) value {
	if s == nil {
		return value{}
	}
	return str(*s)
}

func (v value) isNull() bool   { return v.kind == jsonNull }
func (v value) isBool() bool   { return v.kind == jsonBool }
func (v value) isNumber() bool { return v.kind == jsonNumber }
func (v value) isString() bool { return v.kind == jsonString }
func (v value) isArray() bool  { return v.kind == jsonArray }
func (v value) isObject() bool { return v.kind == jsonObject }

func (v value) boolOr(def bool) bool {
	if v.kind == jsonBool {
		return v.b
	}
	return def
}

func (v value) number() float64 { return v.numberOr(0) }

func (v value) numberOr(def float64) float64 {
	if v.kind == jsonNumber {
		return v.n
	}
	return def
}

// intOr is the number cut toward zero, within the range of an int32; def
// for anything else.
func (v value) intOr(def int) int {
	if v.kind != jsonNumber || math.IsNaN(v.n) || math.IsInf(v.n, 0) {
		return def
	}
	return int(math.Trunc(math.Max(math.MinInt32, math.Min(math.MaxInt32, v.n))))
}

func (v value) text() string {
	if v.kind == jsonString {
		return v.s
	}
	return ""
}

func (v value) size() int {
	switch v.kind {
	case jsonArray:
		return len(v.a)
	case jsonObject:
		return len(v.o)
	}
	return 0
}

// at is the element i of an array, null past it or for anything else.
func (v value) at(i int) value {
	if v.kind == jsonArray && i >= 0 && i < len(v.a) {
		return v.a[i]
	}
	return value{}
}

// find is the first member key of an object, or nil.
func (v value) find(key string) *value {
	if v.kind != jsonObject {
		return nil
	}
	for i := range v.o {
		if v.o[i].key == key {
			return &v.o[i].val
		}
	}
	return nil
}

// get is the first member key of an object, null without one.
func (v value) get(key string) value {
	if f := v.find(key); f != nil {
		return *f
	}
	return value{}
}

// last is the member key a JS object built by JSON.parse would have: with
// a key given twice, the last value.
func (v value) last(key string) *value {
	var found *value
	for i := range v.o {
		if v.o[i].key == key {
			found = &v.o[i].val
		}
	}
	return found
}

// set replaces the first member key of an object, or appends it.
func (v *value) set(key string, x value) *value {
	if v.kind != jsonObject {
		*v = object()
	}
	for i := range v.o {
		if v.o[i].key == key {
			v.o[i].val = x
			return v
		}
	}
	v.o = append(v.o, member{key, x})
	return v
}

func (v *value) push(x value) *value {
	if v.kind != jsonArray {
		*v = array()
	}
	v.a = append(v.a, x)
	return v
}

// equal is deep equality, object members in any order.
func (v value) equal(w value) bool {
	if v.kind != w.kind {
		return false
	}
	switch v.kind {
	case jsonBool:
		return v.b == w.b
	case jsonNumber:
		return v.n == w.n
	case jsonString:
		return v.s == w.s
	case jsonArray:
		if len(v.a) != len(w.a) {
			return false
		}
		for i := range v.a {
			if !v.a[i].equal(w.a[i]) {
				return false
			}
		}
	case jsonObject:
		if len(v.o) != len(w.o) {
			return false
		}
		for _, m := range v.o {
			x := w.find(m.key)
			if x == nil || !m.val.equal(*x) {
				return false
			}
		}
	}
	return true
}

func (v value) String() string {
	var b strings.Builder
	v.write(&b)
	return b.String()
}

func (v value) write(b *strings.Builder) {
	switch v.kind {
	case jsonNull:
		b.WriteString("null")
	case jsonBool:
		b.WriteString(strconv.FormatBool(v.b))
	case jsonNumber:
		b.WriteString(jsonNumberText(v.n))
	case jsonString:
		quoteTo(b, v.s)
	case jsonArray:
		b.WriteByte('[')
		for i, x := range v.a {
			if i > 0 {
				b.WriteByte(',')
			}
			x.write(b)
		}
		b.WriteByte(']')
	case jsonObject:
		b.WriteByte('{')
		for i, m := range v.o {
			if i > 0 {
				b.WriteByte(',')
			}
			quoteTo(b, m.key)
			b.WriteByte(':')
			m.val.write(b)
		}
		b.WriteByte('}')
	}
}

// quote is s as a JSON string literal; its bytes go as they are, invalid
// UTF-8 included, as the scripts' strings come.
func quote(s string) string {
	var b strings.Builder
	quoteTo(&b, s)
	return b.String()
}

func quoteTo(b *strings.Builder, s string) {
	const hex = "0123456789abcdef"
	b.WriteByte('"')
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch c {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		case '\b':
			b.WriteString(`\b`)
		case '\f':
			b.WriteString(`\f`)
		default:
			if c < 0x20 {
				b.WriteString(`\u00`)
				b.WriteByte(hex[c>>4])
				b.WriteByte(hex[c&15])
			} else {
				b.WriteByte(c)
			}
		}
	}
	b.WriteByte('"')
}

// jsonNumberText writes a number as the glue does: a whole number below
// 10^15 without a fraction, anything else the shortest that reads back,
// null for what JSON has not.
func jsonNumberText(d float64) string {
	if math.IsNaN(d) || math.IsInf(d, 0) {
		return "null"
	}
	if d == math.Floor(d) && math.Abs(d) < 1e15 {
		return strconv.FormatInt(int64(d), 10)
	}
	return strconv.FormatFloat(d, 'g', -1, 64)
}

// parseJSON reads text strictly: nothing after the value but white space,
// nesting at most maxDepth. A lone surrogate's escape becomes U+FFFD, or,
// with keep, its own three bytes (WTF-8), as the engine gives a script's
// string with one: the SDK's checks refuse that, and storage keeps it.
func parseJSON(text string, keep bool) (value, bool) {
	p := parser{s: text, keep: keep}
	p.ws()
	var v value
	if !p.value(&v, 0) {
		return value{}, false
	}
	p.ws()
	return v, p.pos == len(p.s)
}

type parser struct {
	s    string
	pos  int
	keep bool
}

func (p *parser) ws() {
	for p.pos < len(p.s) {
		switch p.s[p.pos] {
		case ' ', '\t', '\n', '\r':
			p.pos++
		default:
			return
		}
	}
}

func (p *parser) lit(word string) bool {
	if !strings.HasPrefix(p.s[p.pos:], word) {
		return false
	}
	p.pos += len(word)
	return true
}

func (p *parser) hex4() (rune, bool) {
	if p.pos+4 > len(p.s) {
		return 0, false
	}
	var v rune
	for range 4 {
		c := p.s[p.pos]
		p.pos++
		v <<= 4
		switch {
		case c >= '0' && c <= '9':
			v |= rune(c - '0')
		case c >= 'a' && c <= 'f':
			v |= rune(c-'a') + 10
		case c >= 'A' && c <= 'F':
			v |= rune(c-'A') + 10
		default:
			return 0, false
		}
	}
	return v, true
}

// appendWTF8 writes a code point, a surrogate's too, as UTF-8 would.
func appendWTF8(b []byte, r rune) []byte {
	if r >= 0xD800 && r <= 0xDFFF {
		return append(b, byte(0xE0|r>>12), byte(0x80|(r>>6)&63), byte(0x80|r&63))
	}
	return utf8.AppendRune(b, r)
}

func (p *parser) string() (string, bool) {
	if p.pos >= len(p.s) || p.s[p.pos] != '"' {
		return "", false
	}
	p.pos++
	// Most strings have no escape: they are cut out of the text as they are.
	start := p.pos
	for p.pos < len(p.s) {
		c := p.s[p.pos]
		if c == '"' {
			p.pos++
			return p.s[start : p.pos-1], true
		}
		if c < 0x20 {
			return "", false
		}
		if c == '\\' {
			break
		}
		p.pos++
	}
	out := []byte(p.s[start:p.pos])
	for p.pos < len(p.s) {
		c := p.s[p.pos]
		p.pos++
		if c == '"' {
			return string(out), true
		}
		if c < 0x20 {
			return "", false
		}
		if c != '\\' {
			out = append(out, c)
			continue
		}
		if p.pos >= len(p.s) {
			return "", false
		}
		e := p.s[p.pos]
		p.pos++
		switch e {
		case '"', '\\', '/':
			out = append(out, e)
		case 'b':
			out = append(out, '\b')
		case 'f':
			out = append(out, '\f')
		case 'n':
			out = append(out, '\n')
		case 'r':
			out = append(out, '\r')
		case 't':
			out = append(out, '\t')
		case 'u':
			cp, ok := p.hex4()
			if !ok {
				return "", false
			}
			switch {
			case cp >= 0xD800 && cp <= 0xDBFF:
				// A pair only with a low surrogate right after; any other
				// escape after it is read on its own.
				var lo rune
				if strings.HasPrefix(p.s[p.pos:], `\u`) {
					at := p.pos
					p.pos += 2
					if lo, ok = p.hex4(); !ok {
						return "", false
					}
					if lo < 0xDC00 || lo > 0xDFFF {
						p.pos = at
					}
				}
				if lo >= 0xDC00 && lo <= 0xDFFF {
					cp = 0x10000 + (cp-0xD800)<<10 + (lo - 0xDC00)
				} else if !p.keep {
					cp = utf8.RuneError
				}
			case cp >= 0xDC00 && cp <= 0xDFFF && !p.keep:
				cp = utf8.RuneError
			}
			out = appendWTF8(out, cp)
		default:
			return "", false
		}
	}
	return "", false
}

func (p *parser) number(out *value) bool {
	start := p.pos
	digits := func() int {
		n := 0
		for p.pos < len(p.s) && p.s[p.pos] >= '0' && p.s[p.pos] <= '9' {
			p.pos++
			n++
		}
		return n
	}
	if p.pos < len(p.s) && p.s[p.pos] == '-' {
		p.pos++
	}
	switch {
	case p.pos >= len(p.s):
		return false
	case p.s[p.pos] == '0':
		p.pos++
	case p.s[p.pos] >= '1' && p.s[p.pos] <= '9':
		digits()
	default:
		return false
	}
	if p.pos < len(p.s) && p.s[p.pos] == '.' {
		p.pos++
		if digits() == 0 {
			return false
		}
	}
	if p.pos < len(p.s) && (p.s[p.pos] == 'e' || p.s[p.pos] == 'E') {
		p.pos++
		if p.pos < len(p.s) && (p.s[p.pos] == '+' || p.s[p.pos] == '-') {
			p.pos++
		}
		if digits() == 0 {
			return false
		}
	}
	// Out of range is ±Inf, or 0, as strtod gives.
	n, _ := strconv.ParseFloat(p.s[start:p.pos], 64)
	*out = num(n)
	return true
}

func (p *parser) value(out *value, depth int) bool {
	if depth > maxDepth || p.pos >= len(p.s) {
		return false
	}
	switch c := p.s[p.pos]; c {
	case '{':
		p.pos++
		obj := object()
		p.ws()
		if p.pos < len(p.s) && p.s[p.pos] == '}' {
			p.pos++
			*out = obj
			return true
		}
		for {
			p.ws()
			key, ok := p.string()
			if !ok {
				return false
			}
			p.ws()
			if p.pos >= len(p.s) || p.s[p.pos] != ':' {
				return false
			}
			p.pos++
			p.ws()
			var v value
			if !p.value(&v, depth+1) {
				return false
			}
			obj.o = append(obj.o, member{key, v})
			p.ws()
			if p.pos >= len(p.s) {
				return false
			}
			switch p.s[p.pos] {
			case ',':
				p.pos++
				continue
			case '}':
				p.pos++
				*out = obj
				return true
			}
			return false
		}
	case '[':
		p.pos++
		arr := array()
		p.ws()
		if p.pos < len(p.s) && p.s[p.pos] == ']' {
			p.pos++
			*out = arr
			return true
		}
		for {
			p.ws()
			var v value
			if !p.value(&v, depth+1) {
				return false
			}
			arr.a = append(arr.a, v)
			p.ws()
			if p.pos >= len(p.s) {
				return false
			}
			switch p.s[p.pos] {
			case ',':
				p.pos++
				continue
			case ']':
				p.pos++
				*out = arr
				return true
			}
			return false
		}
	case '"':
		s, ok := p.string()
		*out = str(s)
		return ok
	case 't':
		*out = boolean(true)
		return p.lit("true")
	case 'f':
		*out = boolean(false)
		return p.lit("false")
	case 'n':
		*out = value{}
		return p.lit("null")
	}
	return p.number(out)
}
