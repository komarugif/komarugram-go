// SPDX-License-Identifier: Unlicense OR MIT

package widget

import (
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Intl formats what a widget's Intl asks of the host: the shim delegates
// numbers, dates, plural rules, relative times, lists, collation and case
// (the kinds number, numberParts, numberOptions, date, dateMethod,
// dateParts, dateOptions, plural, relative, list, compare, upper, lower). A
// request is a JSON object as the shim sends it; the answer is a string,
// empty when the kind is not known. It runs on the engine's goroutine.
type Intl interface {
	Format(request string) string
}

// BasicIntl answers without locale data, as widget-sandbox's own BasicIntl
// does, and as V8 answers in English for the cases intl-cases.json marks
// basic: numbers with the separators of a few dozen languages but the
// currency placed as en-US places it; dates, relative times and lists in
// en-US; CLDR's plural rules; dates in UTC; a collator of Latin-1; case in
// ASCII. What the system's ICU answers beyond that is not here.
type BasicIntl struct{}

const (
	nbsp  = " "
	nnbsp = " "
)

type part struct{ kind, text string }

type parts []part

func (p parts) joined() string {
	var b strings.Builder
	for _, x := range p {
		b.WriteString(x.text)
	}
	return b.String()
}

func (p parts) json() string {
	out := array()
	for _, x := range p {
		o := object()
		o.set("type", str(x.kind)).set("value", str(x.text))
		out.push(o)
	}
	return out.String()
}

// Format answers one request.
func (BasicIntl) Format(request string) string {
	req, ok := parseJSON(request, false)
	if !ok || !req.isObject() {
		return ""
	}
	return basicFormat(req)
}

func basicFormat(req value) string {
	opts := req.get("opts")
	switch kind := req.get("kind").text(); kind {
	case "number":
		return numberParts(req.get("value").number(), opts, localeOf(req)).joined()
	case "numberParts":
		return numberParts(req.get("value").number(), opts, localeOf(req)).json()
	case "numberOptions":
		return numberOptions(req)
	case "date", "dateMethod":
		return dateParts(req.get("value").number(), opts, req.get("method").text()).joined()
	case "dateParts":
		return dateParts(req.get("value").number(), opts, req.get("method").text()).json()
	case "dateOptions":
		return dateOptions(req)
	case "plural":
		return plural(req)
	case "relative":
		return relative(req)
	case "list":
		return list(req)
	case "compare":
		return strconv.Itoa(compare(req))
	case "upper", "lower":
		b := []byte(req.get("value").text())
		for i, c := range b {
			switch {
			case kind == "upper" && c >= 'a' && c <= 'z':
				b[i] = c - 32
			case kind == "lower" && c >= 'A' && c <= 'Z':
				b[i] = c + 32
			}
		}
		return string(b)
	}
	return ""
}

func localeOf(req value) string {
	l := req.get("locale")
	if l.isString() && l.s != "" {
		return l.s
	}
	if l.isArray() && l.at(0).isString() {
		return l.at(0).s
	}
	return "en-US"
}

// languageKey is CLDR's language for the rules: the primary subtag, and
// pt-PT apart from pt (Brazil).
func languageKey(locale string) string {
	subtags := strings.FieldsFunc(asciiLower(locale), func(r rune) bool { return r == '-' || r == '_' })
	if strings.HasPrefix(locale, "-") || strings.HasPrefix(locale, "_") || len(subtags) == 0 {
		return "en"
	}
	if subtags[0] == "pt" {
		for _, s := range subtags[1:] {
			if len(s) == 2 {
				if s == "br" {
					return "pt"
				}
				return "pt-pt"
			}
		}
	}
	return subtags[0]
}

func in(key string, list ...string) bool { return slices.Contains(list, key) }

// ───── numbers ─────

// symbols are a language's separators (V8's for 1234.5 and 12345.5):
// minGrouping 2 leaves integers of four digits ungrouped.
type symbols struct {
	group, decimal             string
	minGrouping                int
	percentSpace, percentFirst bool
}

func symbolsFor(locale string) symbols {
	lang := languageKey(locale)
	spaced := in(lang, "ru", "be", "cs", "sk", "sv", "nb", "no", "nn", "fi", "fr", "lt", "da", "de", "es", "ro", "hr", "sl", "ca")
	switch {
	case lang == "fr":
		return symbols{nnbsp, ",", 1, true, false}
	case in(lang, "ru", "uk", "kk", "uz", "cs", "sk", "sv", "nb", "no", "nn", "fi", "lt"):
		return symbols{nbsp, ",", 1, spaced, false}
	case in(lang, "be", "pl", "pt-pt", "bg", "hu", "lv", "et", "ka", "hy"):
		return symbols{nbsp, ",", 2, spaced, false}
	case in(lang, "da", "de", "nl", "pt", "tr", "id", "ro", "el", "vi", "sr", "hr", "ca", "az"):
		return symbols{".", ",", 1, spaced, lang == "tr"}
	case in(lang, "es", "it", "sl"):
		return symbols{".", ",", 2, spaced, false}
	}
	return symbols{",", ".", 1, false, false}
}

// plainDecimal is the shortest decimal that reads back as a, which V8
// rounds from, written out without an exponent.
func plainDecimal(a float64) string {
	s := strconv.FormatFloat(a, 'e', -1, 64)
	mant, expText, _ := strings.Cut(s, "e")
	exp, _ := strconv.Atoi(expText)
	digits := strings.Replace(mant, ".", "", 1)
	point := 1 + exp
	switch {
	case point <= 0:
		return "0." + strings.Repeat("0", -point) + digits
	case point >= len(digits):
		return digits + strings.Repeat("0", point-len(digits))
	}
	return digits[:point] + "." + digits[point:]
}

// increment adds one to the last digit; true when it carried out of the
// first ("99" to "100").
func increment(d []byte) ([]byte, bool) {
	i := len(d) - 1
	for i >= 0 && d[i] == '9' {
		d[i] = '0'
		i--
	}
	if i < 0 {
		return append([]byte{'1'}, d...), true
	}
	d[i]++
	return d, false
}

type digits struct{ integer, fraction string }

func split(s string) digits {
	i, f, _ := strings.Cut(s, ".")
	return digits{i, f}
}

func trimLeft(s string, c byte) string {
	i := 0
	for i < len(s) && s[i] == c {
		i++
	}
	return s[i:]
}

// roundFraction is s rounded half away from zero (ECMA-402's halfExpand) to
// frac digits of fraction, then trimmed of trailing zeros down to minFrac.
func roundFraction(s string, minFrac, frac int) digits {
	d := split(s)
	up := len(d.fraction) > frac && d.fraction[frac] >= '5'
	f := d.fraction
	if len(f) > frac {
		f = f[:frac]
	} else {
		f += strings.Repeat("0", frac-len(f))
	}
	all := []byte(d.integer + f)
	if up {
		all, _ = increment(all)
	}
	out := digits{string(all[:len(all)-frac]), string(all[len(all)-frac:])}
	for len(out.fraction) > minFrac && strings.HasSuffix(out.fraction, "0") {
		out.fraction = out.fraction[:len(out.fraction)-1]
	}
	return out
}

// roundSignificant is s rounded half away from zero to maxSig significant
// digits, padded to minSig.
func roundSignificant(s string, minSig, maxSig int) digits {
	d := split(s)
	all := []byte(d.integer + d.fraction)
	point := len(d.integer)
	first := strings.IndexFunc(string(all), func(r rune) bool { return r != '0' })
	if first < 0 {
		return digits{"0", strings.Repeat("0", max(minSig-1, 0))}
	}
	if keep := first + maxSig; keep < len(all) {
		up := all[keep] >= '5'
		all = all[:keep]
		if up {
			var carried bool
			if all, carried = increment(all); carried {
				point++
			}
		}
	}
	if len(all) < point {
		all = append(all, strings.Repeat("0", point-len(all))...)
	}
	significant := func(x string) int {
		if l := strings.IndexFunc(x, func(r rune) bool { return r != '0' }); l >= 0 {
			return len(x) - l
		}
		return 0
	}
	if n := significant(string(all)); n < minSig {
		all = append(all, strings.Repeat("0", minSig-n)...)
	}
	out := digits{string(all[:point]), string(all[point:])}
	// Trailing zeros of the fraction go while the minimum stays shown.
	for strings.HasSuffix(out.fraction, "0") && significant(out.integer+out.fraction) > minSig {
		out.fraction = out.fraction[:len(out.fraction)-1]
	}
	out.integer = trimLeft(out.integer, '0')
	if out.integer == "" {
		out.integer = "0"
	}
	return out
}

func clamp(v, lo, hi int) int { return min(max(v, lo), hi) }

// fractionDigits are ECMA-402's defaults and their interplay: currency 2,
// percent 0, decimal 0–3.
func fractionDigits(opts value) (minFrac, maxFrac int) {
	style := opts.get("style").text()
	code := strings.ToUpper(opts.get("currency").text())
	defMin, defMax := 0, 3
	if style == "currency" {
		defMin, defMax = 2, 2
		if code == "JPY" || code == "KRW" {
			defMin, defMax = 0, 0
		}
	} else if style == "percent" {
		defMax = 0
	}
	hasMin, hasMax := opts.get("minimumFractionDigits").isNumber(), opts.get("maximumFractionDigits").isNumber()
	minFrac = defMin
	if hasMin {
		minFrac = opts.get("minimumFractionDigits").intOr(0)
	}
	minFrac = clamp(minFrac, 0, 100)
	maxFrac = max(defMax, minFrac)
	if hasMax {
		maxFrac = opts.get("maximumFractionDigits").intOr(0)
	}
	maxFrac = clamp(maxFrac, 0, 100)
	if hasMax && !hasMin {
		minFrac = min(defMin, maxFrac)
	}
	return min(minFrac, maxFrac), maxFrac
}

func currencyName(code string, one bool) string {
	switch code {
	case "USD":
		if one {
			return "US dollar"
		}
		return "US dollars"
	case "EUR":
		if one {
			return "euro"
		}
		return "euros"
	case "GBP":
		if one {
			return "British pound"
		}
		return "British pounds"
	case "JPY":
		return "Japanese yen"
	}
	return code
}

func currencySymbol(code string) string {
	switch code {
	case "USD":
		return "$"
	case "EUR":
		return "€"
	case "GBP":
		return "£"
	case "JPY":
		return "¥"
	}
	return code + nbsp
}

func numberParts(v float64, opts value, locale string) parts {
	if math.IsNaN(v) {
		return parts{{"nan", "NaN"}}
	}
	style := opts.get("style").text()
	negative := v < 0 || v == 0 && math.Signbit(v)
	var d digits
	inf := math.IsInf(v, 0)
	if inf {
		d.integer = "∞"
	} else {
		s := plainDecimal(math.Abs(v))
		if style == "percent" {
			// ×100 on the decimal digits: 0.256 is 25.6, not 25.600000000000001.
			p := split(s)
			p.fraction += "00"
			s = p.integer + p.fraction[:2] + "." + p.fraction[2:]
			dot := strings.IndexByte(s, '.')
			lead := strings.IndexFunc(s, func(r rune) bool { return r != '0' })
			if lead < 0 {
				lead = len(s)
			}
			s = s[min(lead, dot-1):]
		}
		if opts.get("minimumSignificantDigits").isNumber() || opts.get("maximumSignificantDigits").isNumber() {
			minSig := clamp(opts.get("minimumSignificantDigits").intOr(1), 1, 21)
			maxSig := clamp(opts.get("maximumSignificantDigits").intOr(21), minSig, 21)
			d = roundSignificant(s, minSig, maxSig)
		} else {
			minFrac, maxFrac := fractionDigits(opts)
			d = roundFraction(s, minFrac, maxFrac)
		}
		if minInt := clamp(opts.get("minimumIntegerDigits").intOr(1), 1, 21); len(d.integer) < minInt {
			d.integer = strings.Repeat("0", minInt-len(d.integer)) + d.integer
		}
	}
	zero := strings.Trim(d.integer, "0") == "" && strings.Trim(d.fraction, "0") == ""
	sign := opts.get("signDisplay").text()
	if sign == "" {
		sign = "auto"
	}
	signPart := ""
	switch sign {
	case "auto":
		if negative {
			signPart = "-"
		}
	case "always":
		signPart = "+"
		if negative {
			signPart = "-"
		}
	case "exceptZero":
		if !zero {
			signPart = "+"
			if negative {
				signPart = "-"
			}
		}
	case "negative":
		if negative && !zero {
			signPart = "-"
		}
	}
	var out parts
	if signPart == "-" {
		out = append(out, part{"minusSign", "-"})
	} else if signPart == "+" {
		out = append(out, part{"plusSign", "+"})
	}
	code := strings.ToUpper(opts.get("currency").text())
	display := opts.get("currencyDisplay").text()
	currency := style == "currency" && code != ""
	if currency && display != "name" {
		if symbol := currencySymbol(code); display == "code" || len(symbol) > len(code) {
			out = append(out, part{"currency", code}, part{"literal", nbsp})
		} else {
			out = append(out, part{"currency", symbol})
		}
	}
	sym := symbolsFor(locale)
	percent := style == "percent"
	if percent && sym.percentFirst {
		out = append(out, part{"percentSign", "%"})
	}
	if inf {
		out = append(out, part{"infinity", d.integer})
	} else {
		n := len(d.integer)
		grouping := (!opts.get("useGrouping").isBool() || opts.get("useGrouping").b) && n >= 3+sym.minGrouping
		head := n
		if grouping {
			head = n % 3
			if head == 0 {
				head = 3
			}
		}
		out = append(out, part{"integer", d.integer[:head]})
		for i := head; i < n; i += 3 {
			out = append(out, part{"group", sym.group}, part{"integer", d.integer[i : i+3]})
		}
		if d.fraction != "" {
			out = append(out, part{"decimal", sym.decimal}, part{"fraction", d.fraction})
		}
	}
	if percent && !sym.percentFirst {
		if sym.percentSpace {
			out = append(out, part{"literal", nbsp})
		}
		out = append(out, part{"percentSign", "%"})
	}
	if currency && display == "name" {
		out = append(out, part{"literal", " "}, part{"currency", currencyName(code, d.integer == "1" && d.fraction == "")})
	}
	return out
}

func numberOptions(req value) string {
	opts := req.get("opts")
	style := opts.get("style").text()
	if style == "" {
		style = "decimal"
	}
	minFrac, maxFrac := fractionDigits(opts)
	out := object()
	out.set("locale", str(localeOf(req))).set("numberingSystem", str("latn")).set("style", str(style))
	if code := opts.get("currency").text(); style == "currency" && code != "" {
		out.set("currency", str(strings.ToUpper(code)))
	}
	out.set("minimumIntegerDigits", num(float64(clamp(opts.get("minimumIntegerDigits").intOr(1), 1, 21)))).
		set("minimumFractionDigits", num(float64(minFrac))).set("maximumFractionDigits", num(float64(maxFrac)))
	if g := opts.get("useGrouping"); g.isBool() && !g.b {
		out.set("useGrouping", boolean(false))
	} else {
		out.set("useGrouping", str("auto"))
	}
	sign := opts.get("signDisplay").text()
	if sign == "" {
		sign = "auto"
	}
	out.set("signDisplay", str(sign))
	return out.String()
}

// ───── dates, en-US in UTC ─────

func two(v int) string {
	if v < 10 && v >= 0 {
		return "0" + strconv.Itoa(v)
	}
	return strconv.Itoa(v)
}

func dateParts(epochMs float64, rawOpts value, method string) parts {
	if math.IsNaN(epochMs) || math.IsInf(epochMs, 0) {
		return parts{{"literal", "Invalid Date"}}
	}
	seconds := math.Floor(epochMs / 1000)
	millis := int(epochMs - seconds*1000)
	if seconds > 1e15 || seconds < -1e15 {
		return parts{{"literal", "Invalid Date"}}
	}
	tm := time.Unix(int64(seconds), 0).UTC()
	// A copy: the defaults below are set on it, not on the request.
	opts := object()
	if rawOpts.isObject() {
		opts.o = slices.Clone(rawOpts.o)
	}
	text := func(k string) string { return opts.get(k).text() }
	has := func(k string) bool { return !opts.get(k).isNull() }
	// The shim sends explicit fields; a request without any gets ECMA-402's defaults.
	if !has("weekday") && !has("era") && !has("year") && !has("month") && !has("day") && !has("hour") && !has("minute") && !has("second") &&
		!has("fractionalSecondDigits") && !has("dateStyle") && !has("timeStyle") {
		if method != "toLocaleTimeString" {
			opts.set("year", str("numeric")).set("month", str("numeric")).set("day", str("numeric"))
		}
		if method == "toLocaleTimeString" || method == "toLocaleString" {
			opts.set("hour", str("numeric")).set("minute", str("numeric")).set("second", str("numeric"))
		}
	}
	if dateStyle, timeStyle := text("dateStyle"), text("timeStyle"); dateStyle != "" || timeStyle != "" {
		f := object()
		if dateStyle == "full" {
			f.set("weekday", str("long"))
		}
		if dateStyle == "full" || dateStyle == "long" {
			f.set("month", str("long"))
		}
		if dateStyle == "medium" {
			f.set("month", str("short"))
		}
		if dateStyle == "short" {
			f.set("month", str("numeric")).set("year", str("2-digit"))
		} else if dateStyle != "" {
			f.set("year", str("numeric"))
		}
		if dateStyle != "" {
			f.set("day", str("numeric"))
		}
		if timeStyle != "" {
			f.set("hour", str("numeric")).set("minute", str("2-digit"))
		}
		if timeStyle == "full" || timeStyle == "long" || timeStyle == "medium" {
			f.set("second", str("2-digit"))
		}
		if timeStyle == "full" {
			f.set("timeZoneName", str("long"))
		}
		if timeStyle == "long" {
			f.set("timeZoneName", str("short"))
		}
		for _, k := range []string{"hour12", "hourCycle"} {
			if has(k) {
				f.set(k, opts.get(k))
			}
		}
		opts = f
	}

	var out parts
	field := func(kind, t string) { out = append(out, part{kind, t}) }
	lit := func(t string) {
		if len(out) > 0 && out[len(out)-1].kind == "literal" {
			out[len(out)-1].text += t
		} else {
			out = append(out, part{"literal", t})
		}
	}
	month := text("month")
	textMonth := month == "long" || month == "short" || month == "narrow"
	year := tm.Year()
	yearText := func() string {
		if text("year") == "2-digit" {
			return two(year % 100)
		}
		return strconv.Itoa(year)
	}
	dayText := func() string {
		if text("day") == "2-digit" {
			return two(tm.Day())
		}
		return strconv.Itoa(tm.Day())
	}
	anyDate := has("weekday") || has("era") || has("year") || has("month") || has("day")
	if has("weekday") {
		w := tm.Weekday().String()
		switch text("weekday") {
		case "long":
		case "narrow":
			w = w[:1]
		default:
			w = w[:3]
		}
		field("weekday", w)
		if has("year") || has("month") || has("day") {
			lit(", ")
		}
	}
	if textMonth {
		m := tm.Month().String()
		switch month {
		case "narrow":
			m = m[:1]
		case "short":
			m = m[:3]
		}
		field("month", m)
		if has("day") {
			lit(" ")
			field("day", dayText())
		}
		if has("year") {
			if has("day") {
				lit(", ")
			} else {
				lit(" ")
			}
			field("year", yearText())
		}
	} else {
		first := true
		next := func() {
			if !first {
				lit("/")
			}
			first = false
		}
		if has("month") {
			next()
			if month == "2-digit" {
				field("month", two(int(tm.Month())))
			} else {
				field("month", strconv.Itoa(int(tm.Month())))
			}
		}
		if has("day") {
			next()
			field("day", dayText())
		}
		if has("year") {
			next()
			field("year", yearText())
		}
	}
	if has("era") {
		lit(" ")
		era := "BC"
		switch text("era") {
		case "long":
			era = "Before Christ"
			if year > 0 {
				era = "Anno Domini"
			}
		case "narrow":
			era = "B"
			if year > 0 {
				era = "A"
			}
		default:
			if year > 0 {
				era = "AD"
			}
		}
		field("era", era)
	}
	anyTime := has("hour") || has("minute") || has("second") || has("fractionalSecondDigits")
	if anyDate && anyTime {
		if month == "long" {
			lit(" at ")
		} else {
			lit(", ")
		}
	}
	cycle := text("hourCycle")
	h12 := !(cycle == "h23" || cycle == "h24")
	if b := opts.get("hour12"); b.isBool() {
		h12 = b.b
		if b.b {
			cycle = "h12"
		}
	}
	if has("hour") {
		h := tm.Hour()
		var t string
		if h12 {
			v := h % 12
			if cycle != "h11" && v == 0 {
				v = 12
			}
			if text("hour") == "2-digit" {
				t = two(v)
			} else {
				t = strconv.Itoa(v)
			}
		} else {
			if cycle == "h24" && h == 0 {
				h = 24
			}
			t = two(h)
		}
		field("hour", t)
	}
	if has("minute") {
		if has("hour") {
			lit(":")
		}
		if has("hour") || text("minute") == "2-digit" {
			field("minute", two(tm.Minute()))
		} else {
			field("minute", strconv.Itoa(tm.Minute()))
		}
	}
	if has("second") {
		if has("hour") || has("minute") {
			lit(":")
		}
		if has("hour") || has("minute") || text("second") == "2-digit" {
			field("second", two(tm.Second()))
		} else {
			field("second", strconv.Itoa(tm.Second()))
		}
	}
	if fraction := opts.get("fractionalSecondDigits").intOr(0); fraction >= 1 && fraction <= 3 {
		if has("second") {
			lit(".")
		}
		ms := strconv.Itoa(1000 + clamp(millis, 0, 999))[1:]
		field("fractionalSecond", ms[:fraction])
	}
	if has("hour") && h12 {
		lit(nnbsp)
		if tm.Hour() < 12 {
			field("dayPeriod", "AM")
		} else {
			field("dayPeriod", "PM")
		}
	}
	if has("timeZoneName") {
		lit(" ")
		switch text("timeZoneName") {
		case "long", "longGeneric":
			field("timeZoneName", "Coordinated Universal Time")
		case "shortOffset", "longOffset":
			field("timeZoneName", "GMT")
		default:
			field("timeZoneName", "UTC")
		}
	}
	return out
}

func dateOptions(req value) string {
	opts := req.get("opts")
	out := object()
	zone := opts.get("timeZone").text()
	if zone == "" {
		zone = "UTC"
	}
	out.set("locale", str(localeOf(req))).set("calendar", str("gregory")).set("numberingSystem", str("latn")).set("timeZone", str(zone))
	for _, k := range []string{"hourCycle", "hour12", "weekday", "era", "year", "month", "day", "hour", "minute", "second", "fractionalSecondDigits", "timeZoneName", "dateStyle", "timeStyle"} {
		if v := opts.get(k); v.isString() || v.isNumber() || v.isBool() {
			out.set(k, v)
		}
	}
	return out.String()
}

// ───── plural rules, CLDR's ─────

// operands are CLDR's: n, i, v, f, t.
type operands struct {
	n          float64
	i, v, f, t int64
}

func (o operands) integral() bool { return o.t == 0 }

// atoll reads the digits of s, at most 18, as strtoll does a number in range.
func atoll(s string) int64 {
	n, _ := strconv.ParseInt(s, 10, 64)
	return n
}

// operandsOf is the number as Intl.NumberFormat would show it (0–3
// fraction digits by default), read as CLDR's operands.
func operandsOf(v float64, opts value) operands {
	minFrac := clamp(opts.get("minimumFractionDigits").intOr(0), 0, 15)
	maxFrac := max(minFrac, 3)
	if opts.get("maximumFractionDigits").isNumber() {
		maxFrac = opts.get("maximumFractionDigits").intOr(0)
	}
	maxFrac = clamp(maxFrac, minFrac, 15)
	d := roundFraction(plainDecimal(math.Abs(v)), minFrac, maxFrac)
	significant := strings.TrimRight(d.fraction, "0")
	integer := d.integer
	if len(integer) > 18 {
		integer = integer[len(integer)-18:]
	}
	fraction := d.fraction
	if fraction == "" {
		fraction = "0"
	}
	n, _ := strconv.ParseFloat(d.integer+"."+fraction, 64)
	o := operands{n: n, i: atoll(integer), v: int64(len(d.fraction))}
	if d.fraction != "" {
		o.f = atoll(d.fraction)
	}
	if significant != "" {
		o.t = atoll(significant)
	}
	return o
}

func between(x, lo, hi int64) bool { return x >= lo && x <= hi }

func cardinal(lang string, o operands) string {
	i, v, f, t, n := o.i, o.v, o.f, o.t, o.n
	n1 := n == 1
	millions := i != 0 && i%1000000 == 0 && v == 0
	pick := func(c bool, yes, no string) string {
		if c {
			return yes
		}
		return no
	}
	switch {
	case in(lang, "id", "in", "ja", "ko", "ms", "th", "vi", "zh", "lo", "km", "my", "jv", "yue", "su", "bo", "dz", "ig", "kea", "sah", "ses", "sg", "to", "wo", "yo", "ii", "nqo", "osa", "kde"):
		return "other"
	case in(lang, "af", "an", "asa", "az", "bal", "bem", "bez", "bg", "brx", "ce", "cgg", "chr", "ckb", "dv", "ee", "el", "eo", "eu", "fo", "fur", "gsw", "ha", "haw", "hu",
		"jgo", "jmc", "ka", "kaj", "kcg", "kk", "kkj", "kl", "ks", "ksb", "ku", "ky", "lb", "lg", "mas", "mgo", "ml", "mn", "mr", "nah", "nb", "nd", "ne", "nn",
		"nnh", "no", "nr", "ny", "nyn", "om", "or", "os", "pap", "ps", "rm", "rof", "rwk", "saq", "sd", "sdh", "seh", "sn", "so", "sq", "ss", "ssy", "st", "syr",
		"ta", "te", "teo", "tig", "tk", "tn", "tr", "ts", "ug", "uz", "ve", "vo", "vun", "wae", "xh", "xog"):
		return pick(n1, "one", "other")
	case lang == "es":
		return pick(n1, "one", pick(millions, "many", "other"))
	case in(lang, "ca", "it", "pt-pt"):
		return pick(i == 1 && v == 0, "one", pick(millions, "many", "other"))
	case in(lang, "fr", "pt"):
		return pick(i == 0 || i == 1, "one", pick(millions, "many", "other"))
	case in(lang, "ff", "hy", "kab"):
		return pick(i == 0 || i == 1, "one", "other")
	case in(lang, "am", "as", "bn", "doi", "fa", "gu", "hi", "kn", "pcm", "zu"):
		return pick(i == 0 || n1, "one", "other")
	case in(lang, "ak", "bho", "guw", "ln", "mg", "nso", "pa", "ti", "wa"):
		return pick(n == 0 || n == 1, "one", "other")
	case lang == "da":
		return pick(n1 || t != 0 && (i == 0 || i == 1), "one", "other")
	case lang == "is":
		return pick(t == 0 && i%10 == 1 && i%100 != 11 || t%10 == 1 && t%100 != 11, "one", "other")
	case lang == "mk":
		return pick(v == 0 && i%10 == 1 && i%100 != 11 || f%10 == 1 && f%100 != 11, "one", "other")
	case lang == "si":
		return pick(n == 0 || n == 1 || i == 0 && f == 1, "one", "other")
	case in(lang, "fil", "tl"):
		bad := func(x int64) bool { return x == 4 || x == 6 || x == 9 }
		return pick(v == 0 && between(i, 1, 3) || v == 0 && !bad(i%10) || v != 0 && !bad(f%10), "one", "other")
	case in(lang, "ru", "uk"):
		switch {
		case v != 0:
			return "other"
		case i%10 == 1 && i%100 != 11:
			return "one"
		case between(i%10, 2, 4) && !between(i%100, 12, 14):
			return "few"
		}
		return "many"
	case lang == "be":
		switch {
		case !o.integral():
			return "other"
		case i%10 == 1 && i%100 != 11:
			return "one"
		case between(i%10, 2, 4) && !between(i%100, 12, 14):
			return "few"
		}
		return "many"
	case lang == "pl":
		switch {
		case v != 0:
			return "other"
		case i == 1:
			return "one"
		case between(i%10, 2, 4) && !between(i%100, 12, 14):
			return "few"
		}
		return "many"
	case in(lang, "cs", "sk"):
		switch {
		case i == 1 && v == 0:
			return "one"
		case between(i, 2, 4) && v == 0:
			return "few"
		}
		return pick(v != 0, "many", "other")
	case in(lang, "hr", "sr", "bs", "sh"):
		switch {
		case v == 0 && i%10 == 1 && i%100 != 11 || f%10 == 1 && f%100 != 11:
			return "one"
		case v == 0 && between(i%10, 2, 4) && !between(i%100, 12, 14) || between(f%10, 2, 4) && !between(f%100, 12, 14):
			return "few"
		}
		return "other"
	case in(lang, "ro", "mo"):
		if i == 1 && v == 0 {
			return "one"
		}
		return pick(v != 0 || n == 0 || !n1 && o.integral() && between(i%100, 1, 19), "few", "other")
	case lang == "lt":
		switch {
		case o.integral() && i%10 == 1 && !between(i%100, 11, 19):
			return "one"
		case o.integral() && between(i%10, 2, 9) && !between(i%100, 11, 19):
			return "few"
		}
		return pick(f != 0, "many", "other")
	case lang == "lv":
		switch {
		case o.integral() && (i%10 == 0 || between(i%100, 11, 19)) || v == 2 && between(f%100, 11, 19):
			return "zero"
		case o.integral() && i%10 == 1 && i%100 != 11 || v == 2 && f%10 == 1 && f%100 != 11 || v != 2 && f%10 == 1:
			return "one"
		}
		return "other"
	case in(lang, "ar", "ars"):
		switch {
		case !o.integral():
			return "other"
		case n == 0:
			return "zero"
		case n == 1:
			return "one"
		case n == 2:
			return "two"
		case between(i%100, 3, 10):
			return "few"
		case between(i%100, 11, 99):
			return "many"
		}
		return "other"
	case in(lang, "he", "iw"):
		switch {
		case i == 1 && v == 0 || i == 0 && v != 0:
			return "one"
		case i == 2 && v == 0:
			return "two"
		}
		return "other"
	case lang == "sl":
		switch {
		case v == 0 && i%100 == 1:
			return "one"
		case v == 0 && i%100 == 2:
			return "two"
		case v == 0 && between(i%100, 3, 4) || v != 0:
			return "few"
		}
		return "other"
	}
	return pick(i == 1 && v == 0, "one", "other")
}

func ordinal(lang string, o operands) string {
	n := o.i
	anyOf := func(x int64, list ...int64) bool { return slices.Contains(list, x) }
	switch lang {
	case "ka":
		switch {
		case n == 1:
			return "one"
		case n == 0 || between(n%100, 2, 20) || anyOf(n%100, 40, 60, 80):
			return "many"
		}
		return "other"
	case "az":
		switch {
		case anyOf(n%10, 1, 2, 5, 7, 8) || anyOf(n%100, 20, 50, 70, 80):
			return "one"
		case anyOf(n%10, 3, 4) || anyOf(n%1000, 100, 200, 300, 400, 500, 600, 700, 800, 900):
			return "few"
		case n == 0 || n%10 == 6 || anyOf(n%100, 40, 60, 90):
			return "many"
		}
		return "other"
	case "mk":
		switch {
		case n%10 == 1 && n%100 != 11:
			return "one"
		case n%10 == 2 && n%100 != 12:
			return "two"
		case anyOf(n%10, 7, 8) && !anyOf(n%100, 17, 18):
			return "many"
		}
		return "other"
	}
	if !o.integral() {
		return "other"
	}
	switch {
	case lang == "en":
		switch {
		case n%10 == 1 && n%100 != 11:
			return "one"
		case n%10 == 2 && n%100 != 12:
			return "two"
		case n%10 == 3 && n%100 != 13:
			return "few"
		}
	case in(lang, "fr", "ro", "mo", "ms", "hy", "fil", "tl", "vi", "ga", "lo"):
		if n == 1 {
			return "one"
		}
	case lang == "ca":
		switch n {
		case 1, 3:
			return "one"
		case 2:
			return "two"
		case 4:
			return "few"
		}
	case lang == "it":
		if anyOf(n, 8, 11, 80, 800) {
			return "many"
		}
	case lang == "sv":
		if anyOf(n%10, 1, 2) && !anyOf(n%100, 11, 12) {
			return "one"
		}
	case lang == "hu":
		if n == 1 || n == 5 {
			return "one"
		}
	case lang == "kk":
		if n%10 == 6 || n%10 == 9 || n%10 == 0 && o.n != 0 {
			return "many"
		}
	case lang == "uk":
		if n%10 == 3 && n%100 != 13 {
			return "few"
		}
	case lang == "be":
		if anyOf(n%10, 2, 3) && !anyOf(n%100, 12, 13) {
			return "few"
		}
	case lang == "sq":
		if n == 1 {
			return "one"
		}
		if n%10 == 4 && n%100 != 14 {
			return "many"
		}
	case lang == "tk":
		if anyOf(n%10, 6, 9) || n == 10 {
			return "few"
		}
	case in(lang, "hi", "gu"):
		switch n {
		case 1:
			return "one"
		case 2, 3:
			return "two"
		case 4:
			return "few"
		case 6:
			return "many"
		}
	case in(lang, "bn", "as"):
		switch {
		case anyOf(n, 1, 5, 7, 8, 9, 10):
			return "one"
		case n == 2 || n == 3:
			return "two"
		case n == 4:
			return "few"
		case n == 6:
			return "many"
		}
	case lang == "mr":
		switch n {
		case 1:
			return "one"
		case 2, 3:
			return "two"
		case 4:
			return "few"
		}
	case lang == "ne":
		if between(n, 1, 4) {
			return "one"
		}
	}
	return "other"
}

func plural(req value) string {
	v := req.get("value").number()
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return "other"
	}
	opts := req.get("opts")
	o := operandsOf(v, opts)
	lang := languageKey(localeOf(req))
	if opts.get("type").text() == "ordinal" {
		return ordinal(lang, o)
	}
	return cardinal(lang, o)
}

// ───── relative times and lists, in English ─────

func relative(req value) string {
	opts := req.get("opts")
	v := req.get("value").number()
	unit := strings.TrimSuffix(req.get("unit").text(), "s")
	style := opts.get("style").text()
	narrow, short := style == "narrow", style == "short"
	if opts.get("numeric").text() == "auto" && v == math.Floor(v) && math.Abs(v) <= 1 {
		n := int(v)
		switch {
		case unit == "day":
			switch {
			case n < 0:
				return "yesterday"
			case n > 0:
				return "tomorrow"
			}
			return "today"
		case n == 0 && unit == "second":
			return "now"
		case n == 0 && (unit == "minute" || unit == "hour"):
			return "this " + unit
		case in(unit, "week", "month", "quarter", "year"):
			word := unit
			if narrow || short {
				word = map[string]string{"week": "wk.", "month": "mo.", "quarter": "qtr.", "year": "yr."}[unit]
			}
			switch {
			case n < 0:
				return "last " + word
			case n > 0:
				return "next " + word
			}
			return "this " + word
		}
	}
	count := numberParts(math.Abs(v), object(), "en-US").joined()
	one := count == "1"
	var amount string
	switch {
	case narrow:
		suffix, ok := map[string]string{"second": "s", "minute": "m", "hour": "h", "day": "d", "week": "w", "month": "mo", "quarter": "q"}[unit]
		if !ok {
			suffix = "y"
		}
		amount = count + suffix
	case short:
		word, ok := map[string]string{"second": "sec.", "minute": "min.", "hour": "hr.", "week": "wk.", "month": "mo."}[unit]
		switch {
		case unit == "day" && one:
			word = "day"
		case unit == "day":
			word = "days"
		case unit == "quarter" && one:
			word = "qtr."
		case unit == "quarter":
			word = "qtrs."
		case !ok:
			word = "yr."
		}
		amount = count + " " + word
	default:
		amount = count + " " + unit
		if !one {
			amount += "s"
		}
	}
	if v < 0 || v == 0 && math.Signbit(v) {
		return amount + " ago"
	}
	return "in " + amount
}

func list(req value) string {
	opts := req.get("opts")
	kind, style := opts.get("type").text(), opts.get("style").text()
	items := req.get("value").a
	two := len(items) == 2
	var last string // before the last item
	switch {
	case kind == "unit" && style == "narrow":
		last = " "
	case kind == "unit":
		last = ", "
	case kind == "disjunction" && two:
		last = " or "
	case kind == "disjunction":
		last = ", or "
	case style == "narrow":
		last = ", "
	case style == "short" && two:
		last = " & "
	case style == "short":
		last = ", & "
	case two:
		last = " and "
	default:
		last = ", and "
	}
	middle := ", "
	if kind == "unit" && style == "narrow" {
		middle = " "
	}
	var b strings.Builder
	for i, item := range items {
		if i > 0 {
			if i == len(items)-1 {
				b.WriteString(last)
			} else {
				b.WriteString(middle)
			}
		}
		b.WriteString(item.text())
	}
	return b.String()
}

// ───── collation ─────

// element is one of collation: primary (class, then value), the accent,
// and whether it is upper case.
type element struct {
	class   int
	primary int64
	accent  int
	upper   int
}

// codePoints reads UTF-8 leniently, as the C++ glue does: a bad byte is a
// code point of its own.
func codePoints(s string) []rune {
	var out []rune
	for i := 0; i < len(s); {
		c := s[i]
		n := 1
		var cp rune
		switch {
		case c < 0x80:
			cp = rune(c)
		case c>>5 == 6:
			n, cp = 2, rune(c&0x1F)
		case c>>4 == 14:
			n, cp = 3, rune(c&0x0F)
		case c>>3 == 30:
			n, cp = 4, rune(c&0x07)
		default:
			cp = rune(c)
		}
		for k := 1; k < n && i+k < len(s); k++ {
			cp = cp<<6 | rune(s[i+k]&0x3F)
		}
		out = append(out, cp)
		i += n
	}
	return out
}

// latin1 is a Latin-1 letter as its base letter and accent (1 grave, 2
// acute, 3 circumflex, 4 tilde, 5 diaeresis, 6 ring, 7 cedilla, 8 stroke).
func latin1(cp rune) (byte, int, bool) {
	const bases = "AAAAAAACEEEEIIIIDNOOOOO*OUUUUY"
	accents := [...]int{1, 2, 3, 4, 5, 6, 0, 7, 1, 2, 3, 5, 1, 2, 3, 5, 9, 4, 1, 2, 3, 4, 5, 0, 8, 1, 2, 3, 5, 2}
	upper := cp
	if cp >= 0xE0 && cp <= 0xFE {
		upper = cp - 0x20
	}
	if upper < 0xC0 || upper > 0xDD || upper == 0xD7 || upper == 0xC6 {
		return 0, 0, false
	}
	return bases[upper-0xC0], accents[upper-0xC0], true
}

func isASCIIDigit(r rune) bool { return r >= '0' && r <= '9' }
func isASCIIAlpha(r rune) bool { return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' }

func elements(s string, numeric bool) []element {
	const punctuation = " \t\n\r_-,;:!?.'\"()[]{}@*/\\&#%`^+<=>|~$"
	var out []element
	cps := codePoints(s)
	for i := 0; i < len(cps); i++ {
		cp := cps[i]
		switch {
		case isASCIIDigit(cp) && numeric:
			// A run of digits is one element ordered by its value: leading
			// zeros dropped, longer is larger.
			j := i
			var run []byte
			for j < len(cps) && isASCIIDigit(cps[j]) {
				run = append(run, byte(cps[j]))
				j++
			}
			lead := 0
			for lead < len(run)-1 && run[lead] == '0' {
				lead++
			}
			run = run[lead:]
			key := int64(len(run)) << 40
			for k := 0; k < min(len(run), 10); k++ {
				key += int64(run[k]-'0') << (36 - 4*k)
			}
			out = append(out, element{1, key, 0, 0})
			i = j - 1
			continue
		case isASCIIDigit(cp):
			out = append(out, element{1, int64(cp - '0'), 0, 0})
			continue
		case isASCIIAlpha(cp):
			up := 0
			if cp <= 'Z' {
				up = 1
			}
			out = append(out, element{2, int64(cp|0x20) - 'a', 0, up})
			continue
		}
		if base, accent, ok := latin1(cp); ok {
			if base == '*' {
				out = append(out, element{3, int64(cp), 0, 0})
				continue
			}
			up := 0
			if cp < 0xE0 {
				up = 1
			}
			out = append(out, element{2, int64(base|0x20) - 'a', accent, up})
			continue
		}
		switch cp {
		case 0xDF: // ß as ss
			out = append(out, element{2, 's' - 'a', 0, 0}, element{2, 's' - 'a', 0, 0})
			continue
		case 0xC6, 0xE6: // æ as ae
			up := 0
			if cp == 0xC6 {
				up = 1
			}
			out = append(out, element{2, 0, 0, up}, element{2, 'e' - 'a', 0, up})
			continue
		}
		if cp < 0x80 {
			if p := strings.IndexByte(punctuation, byte(cp)); p >= 0 {
				out = append(out, element{0, int64(p), 0, 0})
				continue
			}
		}
		class := 3
		if cp < 0xC0 {
			class = 0
		}
		out = append(out, element{class, int64(cp) + 0x100, 0, 0})
	}
	return out
}

func compare(req value) int {
	opts := req.get("opts")
	sensitivity := opts.get("sensitivity").text()
	numeric := opts.get("numeric").boolOr(false)
	a, b := elements(req.get("a").text(), numeric), elements(req.get("b").text(), numeric)
	level := func(less func(x, y element) int) int {
		for i := 0; i < min(len(a), len(b)); i++ {
			if c := less(a[i], b[i]); c != 0 {
				return c
			}
		}
		switch {
		case len(a) == len(b):
			return 0
		case len(a) < len(b):
			return -1
		}
		return 1
	}
	cmp := func(x, y int64) int {
		switch {
		case x < y:
			return -1
		case x > y:
			return 1
		}
		return 0
	}
	c := level(func(x, y element) int {
		if x.class != y.class {
			return cmp(int64(x.class), int64(y.class))
		}
		return cmp(x.primary, y.primary)
	})
	if c != 0 || sensitivity == "base" {
		return c
	}
	if sensitivity != "case" {
		c = level(func(x, y element) int { return cmp(int64(x.accent), int64(y.accent)) })
		if c != 0 || sensitivity == "accent" {
			return c
		}
	}
	return level(func(x, y element) int { return cmp(int64(x.upper), int64(y.upper)) })
}
