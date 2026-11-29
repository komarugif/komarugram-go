// SPDX-License-Identifier: Unlicense OR MIT

package widget

import (
	"math"
	"slices"
	"strings"
)

// The checks of SDK v1 (widget-sandbox's docs/sdk-v1.md §2.5–§2.18, §3): the
// fifth copy of the checked part of sdk-policy.ts, beside SdkPolicy.swift,
// SdkPolicy.kt and sdk_policy.cpp, and held to their fixture
// (sdk-policy.json). Everything a widget's script hands the host goes
// through here before the client sees it.
//
// Strings are bytes as the engine gives them: UTF-8, with a lone surrogate
// of a script's string in its three-byte WTF-8 form (ED A0..BF xx), which
// parseJSON keeps when asked to. wellFormed means valid UTF-8 without a
// surrogate: what the server, the clipboard and a link can take.

// ActionKind is what an Action asks for.
type ActionKind uint8

const (
	// ActionReady is TelegramWidget.ready(): the widget has drawn.
	ActionReady ActionKind = iota
	// ActionOpenLink opens URL after the user confirms it, shown in full.
	ActionOpenLink
	// ActionOpenTelegramLink opens a t.me link in the client.
	ActionOpenTelegramLink
	// ActionHaptic plays Haptic ("impact", "notification", "selection")
	// with HapticValue (the style or the type; empty for "selection").
	ActionHaptic
)

// Action is what a widget asks the client to do, after the glue's checks.
type Action struct {
	Kind ActionKind
	// URL of a link: https, scheme and host lowercase, what is not ASCII
	// after the host percent-encoded.
	URL         string
	Haptic      string
	HapticValue string
}

// Data is the bot's two strings for the message as the client has them
// (nil for none), the full state each time: ChatData stays in the chat (a
// copy never has it), PublicData a copy gets too. Each is 1–1024 bytes of
// text without NUL; "" is none, how the bot clears a field.
type Data struct {
	ChatData, PublicData *string
}

// Viewer is who looks at the widget: the Telegram user id a bot gets with a
// request (1 … 2^53 − 1) and, when the account has them, the names (1–64
// UTF-16 code units each), the username (5–32 of A–Z, a–z, 0–9 and _) and
// Premium. A field that breaks its rule is left out.
type Viewer struct {
	ID                            int64
	FirstName, LastName, Username *string
	IsPremium                     bool
}

// Message is where the widget is and what it may do: the flags of
// messageMediaWidget, which the server computes, and the chat. All false: no
// requests.
type Message struct {
	// IsCopy is a forwarded copy: never any chat data.
	IsCopy bool
	// CanQuery allows requests to the bot, on a tap.
	CanQuery bool
	// BackgroundQuery allows them without a tap too: one when the widget
	// appears, then one per 5 s while it is seen.
	BackgroundQuery bool
	// ChatType is "private", "group", "supergroup" or "channel"; anything
	// else is none. A copy and a preview get none.
	ChatType string
	// Viewer is the account that looks at the widget, given only where it
	// may send requests.
	Viewer *Viewer
	// Preview is an inline result not sent yet: no input, no bridge calls
	// but ready and setResizeAnchor, no chat type or viewer, storage never
	// kept. The request flags are ignored.
	Preview bool
	// Wallet is the client having a wallet for the user; with CanQuery the
	// widget gets TelegramWidget.wallet.
	Wallet bool
}

// Request is what the client sends to the bot, as a callback button's
// press: Data, 1–64 bytes. Wallet asks the server to attach the user's
// wallet.
type Request struct {
	Data   string
	Wallet bool
}

// WalletMessage is one message of a TON Connect transaction.
type WalletMessage struct {
	Address, Amount    string
	Payload, StateInit *string
}

// WalletTransaction is TON Connect's sendTransaction request, checked.
type WalletTransaction struct {
	ValidUntil    *int64
	Network, From *string
	Messages      []WalletMessage
}

// SignDataPayload is TON Connect's signData payload, checked: Type "text"
// (Text), "binary" (Bytes) or "cell" (Cell with its Schema).
type SignDataPayload struct {
	Type                                     string
	Text, Bytes, Schema, Cell, Network, From *string
}

// WalletCall is a wallet call that passed its checks: Method
// "sendTransaction" with Transaction, or "signData" with Payload; the
// outcome goes to the bot as a query with Data.
type WalletCall struct {
	Method      string
	Transaction WalletTransaction
	Payload     SignDataPayload
	Data        string
}

// Answer is the bot's answer as the client hands it over: the server's
// result, nil for none.
type Answer struct {
	Result *string
}

// Failure is a request the client could not complete.
type Failure uint8

const (
	// Answered: no failure.
	Answered Failure = iota
	FailedTimeout
	FailedRateLimited
	Failed
	// FailedRejected (the user declined) and FailedBadRequest (the wallet
	// refused) are a wallet call's; a request's are Failed.
	FailedRejected
	FailedBadRequest
)

// Outcome is what the client reports for a request: Answer when Failure is
// Answered.
type Outcome struct {
	Failure Failure
	Answer  Answer
}

// Storage is the Web Storage of one message, as the client keeps it.
type Storage struct {
	Local, Session map[string]string
}

const (
	maxLinkLength     = 256
	storageQuotaBytes = 4096
	maxLocaleLength   = 35
	defaultLocale     = "en-US"
	hapticBurst       = 5
	hapticPerSecond   = 10
	hapticReportMs    = 1000
	hapticTouchMs     = 5000
	hapticSeriesMs    = 1000
	hapticSeriesGapMs = 10000
	hapticPressMaxMs  = 30000
	profileVersion    = 1
	// maxStorageCommitBytes is two full areas at 12 bytes of JSON a byte: a
	// longer commit cannot be within the quota.
	maxStorageCommitBytes = 2*12*storageQuotaBytes + 64
	// maxRejectionReports bounds how often each kind of refusal is reported.
	maxRejectionReports = 20

	maxWidgetDataBytes    = 1024
	maxRequestDataBytes   = 64
	maxRequestResultBytes = 1024
	maxCopyTextLength     = 256
	backgroundIntervalMs  = 5000
	maxRequestID          = 2147483647
	maxViewerID           = 9007199254740991
	maxViewerNameLength   = 64
	minViewerUsername     = 5
	maxViewerUsername     = 32

	maxWalletMessages = 255
	maxWalletBOC      = 8192
	maxWalletBOCTotal = 65536
	maxSignData       = 4096
	maxSignSchema     = 1024
	walletGrantMs     = 10000
)

var (
	themeKeys = []string{
		"bg_color", "text_color", "hint_color", "link_color", "button_color", "button_text_color",
		"secondary_bg_color", "accent_text_color", "subtitle_text_color", "destructive_text_color",
		"section_bg_color", "section_header_text_color", "section_separator_color", "header_bg_color", "bottom_bar_bg_color",
	}
	hapticImpactStyles      = []string{"light", "medium", "heavy", "rigid", "soft"}
	hapticNotificationTypes = []string{"error", "success", "warning"}
	telegramHosts           = []string{"t.me", "telegram.me", "telegram.dog"}
	privilegedMethods       = []string{"openLink", "openTelegramLink", "copyText"}
	previewMethods          = []string{"ready", "setResizeAnchor"}
	resizeAnchors           = []string{"top", "bottom"}
	chatTypes               = []string{"private", "group", "supergroup", "channel"}
	walletNetworks          = []string{"-239", "-3"}
)

func isPrivilegedMethod(m string) bool { return slices.Contains(privilegedMethods, m) }
func allowedInPreview(m string) bool   { return slices.Contains(previewMethods, m) }

func isHex(c byte) bool   { return c >= '0' && c <= '9' || c >= 'A' && c <= 'F' || c >= 'a' && c <= 'f' }
func isAlpha(c byte) bool { return c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' }
func isDigit(c byte) bool { return c >= '0' && c <= '9' }

// asciiLower lowercases A–Z only: a Unicode mapping (U+212A KELVIN SIGN to
// k) must not make a host of another script ASCII.
func asciiLower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + 32
		}
	}
	return string(b)
}

// integerIn is a JSON number that is an integer within [lo, hi]: not 1.5,
// not "1".
func integerIn(v value, lo, hi float64) (int64, bool) {
	n := v.number()
	if !v.isNumber() || math.IsNaN(n) || math.IsInf(n, 0) || math.Floor(n) != n || n < lo || n > hi {
		return 0, false
	}
	return int64(n), true
}

// utf8Sequence is the length of the well-formed UTF-8 sequence of a scalar
// value at s[i], a lead byte that is not ASCII; 0 for a bad lead or
// continuation byte, an overlong form, a surrogate, a value above U+10FFFF
// or a sequence cut short.
func utf8Sequence(s string, i int) int {
	at := func(k int) uint {
		if i+k < len(s) {
			return uint(s[i+k])
		}
		return 0x100
	}
	cont := func(k int, lo, hi uint) bool { b := at(k); return b >= lo && b <= hi }
	c := at(0)
	switch {
	case c >= 0xC2 && c <= 0xDF:
		if cont(1, 0x80, 0xBF) {
			return 2
		}
	case c == 0xE0:
		if cont(1, 0xA0, 0xBF) && cont(2, 0x80, 0xBF) {
			return 3
		}
	case c >= 0xE1 && c <= 0xEC || c == 0xEE || c == 0xEF:
		if cont(1, 0x80, 0xBF) && cont(2, 0x80, 0xBF) {
			return 3
		}
	case c == 0xED: // ED A0..BF would be U+D800..DFFF
		if cont(1, 0x80, 0x9F) && cont(2, 0x80, 0xBF) {
			return 3
		}
	case c == 0xF0:
		if cont(1, 0x90, 0xBF) && cont(2, 0x80, 0xBF) && cont(3, 0x80, 0xBF) {
			return 4
		}
	case c >= 0xF1 && c <= 0xF3:
		if cont(1, 0x80, 0xBF) && cont(2, 0x80, 0xBF) && cont(3, 0x80, 0xBF) {
			return 4
		}
	case c == 0xF4:
		if cont(1, 0x80, 0x8F) && cont(2, 0x80, 0xBF) && cont(3, 0x80, 0xBF) {
			return 4
		}
	}
	return 0
}

// utf16Length is the JS length of a string: 2 for each four-byte sequence,
// 1 for every other one, and for each byte that starts none.
func utf16Length(s string) int {
	n := 0
	for i := 0; i < len(s); {
		l := 1
		if s[i] >= 0x80 {
			l = utf8Sequence(s, i)
		}
		if l == 4 {
			n += 2
		} else {
			n++
		}
		i += max(l, 1)
	}
	return n
}

// wellFormed is valid UTF-8 without a surrogate code point.
func wellFormed(s string) bool {
	for i := 0; i < len(s); {
		l := 1
		if s[i] >= 0x80 {
			l = utf8Sequence(s, i)
		}
		if l == 0 {
			return false
		}
		i += l
	}
	return true
}

func isTelegramHost(host string) bool {
	for _, t := range telegramHosts {
		if host == t || len(host) > len(t) && strings.HasSuffix(host, t) && host[len(host)-len(t)-1] == '.' {
			return true
		}
	}
	return false
}

// isURLASCII is ASCII that may stand unescaped after the authority: RFC
// 3986's unreserved and reserved characters, and %.
func isURLASCII(c byte) bool {
	return isAlpha(c) || isDigit(c) || strings.IndexByte("-._~:/?#[]@!$&'()*+,;=%", c) >= 0
}

// checkLink is the URL a link call opens, or false when it breaks the rules:
// an absolute https URL, no user name or password, an ASCII host of LDH
// labels (an IDN in its xn-- form), an optional port, at most 256 bytes as
// given and once what is not ASCII after the host is percent-encoded.
// openTelegramLink takes t.me, telegram.me and telegram.dog and their
// subdomains only; any other method is openLink, which takes every other
// host. Invalid UTF-8 and surrogates are refused.
func checkLink(method, url string) (string, bool) {
	if len(url) > maxLinkLength || len(url) < 8 || asciiLower(url[:8]) != "https://" {
		return "", false
	}
	end := 8
	for end < len(url) && url[end] != '/' && url[end] != '?' && url[end] != '#' {
		end++
	}
	authority := url[8:end]
	if strings.IndexByte(authority, '@') >= 0 {
		return "", false
	}
	host, port, hasPort := strings.Cut(authority, ":")
	host = asciiLower(host)
	if hasPort {
		if port == "" || len(port) > 5 {
			return "", false
		}
		n := 0
		for i := 0; i < len(port); i++ {
			if !isDigit(port[i]) {
				return "", false
			}
			n = n*10 + int(port[i]-'0')
		}
		if n > 65535 {
			return "", false
		}
	}
	if host == "" || len(host) > 253 {
		return "", false
	}
	for _, label := range strings.Split(host, ".") {
		if label == "" || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return "", false
		}
		for i := 0; i < len(label); i++ {
			if c := label[i]; !(isDigit(c) || c >= 'a' && c <= 'z' || c == '-') {
				return "", false
			}
		}
	}
	if isTelegramHost(host) != (method == "openTelegramLink") {
		return "", false
	}
	const hex = "0123456789ABCDEF"
	var rest []byte
	for i := end; i < len(url); {
		c := url[i]
		if c < 0x80 {
			if !isURLASCII(c) || c == '%' && !(i+2 < len(url) && isHex(url[i+1]) && isHex(url[i+2])) {
				return "", false
			}
			rest = append(rest, c)
			i++
			continue
		}
		n := utf8Sequence(url, i)
		if n == 0 {
			return "", false
		}
		for k := range n {
			b := url[i+k]
			rest = append(rest, '%', hex[b>>4], hex[b&15])
		}
		i += n
	}
	out := "https://" + host
	if hasPort {
		out += ":" + port
	}
	out += string(rest)
	if len(out) > maxLinkLength {
		return "", false
	}
	return out, true
}

func checkLinkValue(method string, url value) (string, bool) {
	if !url.isString() {
		return "", false
	}
	return checkLink(method, url.s)
}

type hapticCall struct {
	haptic string
	value  *string
}

// checkHaptic reads a haptic call's arguments: ['impact', style],
// ['notification', type] or ['selection'].
func checkHaptic(args value) (hapticCall, bool) {
	if !args.isArray() {
		return hapticCall{}, false
	}
	kind, v := args.at(0), args.at(1)
	switch {
	case kind.isString() && kind.s == "impact" && args.size() == 2 && v.isString() && slices.Contains(hapticImpactStyles, v.s),
		kind.isString() && kind.s == "notification" && args.size() == 2 && v.isString() && slices.Contains(hapticNotificationTypes, v.s):
		return hapticCall{kind.s, &v.s}, true
	case kind.isString() && kind.s == "selection" && args.size() == 1:
		return hapticCall{haptic: "selection"}, true
	}
	return hapticCall{}, false
}

// checkResizeAnchor is exactly "top" or "bottom".
func checkResizeAnchor(edge value) (string, bool) {
	if !edge.isString() || !slices.Contains(resizeAnchors, edge.s) {
		return "", false
	}
	return edge.s, true
}

// bridgeCall is a bridge call that passed its checks: exactly one of its
// fields is set.
type bridgeCall struct {
	action          *Action
	resizeAnchor    *string
	request         *bridgeRequest
	wallet          *bridgeWallet
	copyText        *string
	watchPublicData *bool
}

type bridgeRequest struct {
	// id is the shim's number for the call, 1 … 2^31 − 1: the answer goes
	// back with it.
	id     int64
	data   string
	wallet bool
}

type bridgeWallet struct {
	id   int64
	call WalletCall
}

func (a Action) toJSON() value {
	o := object()
	switch a.Kind {
	case ActionReady:
		o.set("kind", str("ready"))
	case ActionOpenLink:
		o.set("kind", str("openLink")).set("url", str(a.URL))
	case ActionOpenTelegramLink:
		o.set("kind", str("openTelegramLink")).set("url", str(a.URL))
	case ActionHaptic:
		o.set("kind", str("haptic")).set("haptic", str(a.Haptic))
		if a.HapticValue != "" {
			o.set("value", str(a.HapticValue))
		}
	}
	return o
}

func (c bridgeCall) toJSON() value {
	if c.action != nil {
		return c.action.toJSON()
	}
	o := object()
	switch {
	case c.resizeAnchor != nil:
		o.set("kind", str("setResizeAnchor")).set("edge", str(*c.resizeAnchor))
	case c.request != nil:
		o.set("kind", str("request")).set("id", num(float64(c.request.id))).set("data", str(c.request.data))
		if c.request.wallet {
			o.set("wallet", boolean(true))
		}
	case c.wallet != nil:
		o.set("kind", str("wallet")).set("id", num(float64(c.wallet.id))).set("call", c.wallet.call.toJSON())
	case c.copyText != nil:
		o.set("kind", str("copyText")).set("text", str(*c.copyText))
	case c.watchPublicData != nil:
		o.set("kind", str("watchPublicData")).set("on", boolean(*c.watchPublicData))
	}
	return o
}

func (m WalletMessage) toJSON() value {
	o := object()
	o.set("address", str(m.Address)).set("amount", str(m.Amount))
	if m.Payload != nil {
		o.set("payload", str(*m.Payload))
	}
	if m.StateInit != nil {
		o.set("stateInit", str(*m.StateInit))
	}
	return o
}

func (t WalletTransaction) toJSON() value {
	list := array()
	for _, m := range t.Messages {
		list.push(m.toJSON())
	}
	o := object()
	if t.ValidUntil != nil {
		o.set("valid_until", num(float64(*t.ValidUntil)))
	}
	if t.Network != nil {
		o.set("network", str(*t.Network))
	}
	if t.From != nil {
		o.set("from", str(*t.From))
	}
	o.set("messages", list)
	return o
}

func (p SignDataPayload) toJSON() value {
	o := object()
	o.set("type", str(p.Type))
	for _, f := range []struct {
		k string
		v *string
	}{{"text", p.Text}, {"bytes", p.Bytes}, {"schema", p.Schema}, {"cell", p.Cell}, {"network", p.Network}, {"from", p.From}} {
		if f.v != nil {
			o.set(f.k, str(*f.v))
		}
	}
	return o
}

func (w WalletCall) toJSON() value {
	o := object()
	o.set("method", str(w.Method))
	if w.Method == "signData" {
		o.set("payload", w.Payload.toJSON())
	} else {
		o.set("transaction", w.Transaction.toJSON())
	}
	o.set("data", str(w.Data))
	return o
}

// checkBridgeCall is the call, or false when its method is unknown or its
// arguments are wrong (bridge-rejected).
func checkBridgeCall(method, args value) (bridgeCall, bool) {
	if !args.isArray() || !method.isString() {
		return bridgeCall{}, false
	}
	var call bridgeCall
	switch m := method.s; m {
	case "ready":
		if args.size() != 0 {
			return call, false
		}
		call.action = &Action{Kind: ActionReady}
	case "openLink", "openTelegramLink":
		if args.size() != 1 {
			return call, false
		}
		url, ok := checkLinkValue(m, args.at(0))
		if !ok {
			return call, false
		}
		kind := ActionOpenLink
		if m == "openTelegramLink" {
			kind = ActionOpenTelegramLink
		}
		call.action = &Action{Kind: kind, URL: url}
	case "haptic":
		h, ok := checkHaptic(args)
		if !ok {
			return call, false
		}
		a := &Action{Kind: ActionHaptic, Haptic: h.haptic}
		if h.value != nil {
			a.HapticValue = *h.value
		}
		call.action = a
	case "setResizeAnchor":
		if args.size() != 1 {
			return call, false
		}
		edge, ok := checkResizeAnchor(args.at(0))
		if !ok {
			return call, false
		}
		call.resizeAnchor = &edge
	case "request":
		// [id, data] or [id, data, options]: an integer id, then the data's own check.
		if args.size() != 2 && args.size() != 3 {
			return call, false
		}
		data, ok := checkRequestDataValue(args.at(1))
		wallet := false
		okWallet := true
		if args.size() == 3 {
			wallet, okWallet = checkRequestOptions(args.at(2))
		}
		id, okID := integerIn(args.at(0), 1, maxRequestID)
		if !ok || !okWallet || !okID {
			return call, false
		}
		call.request = &bridgeRequest{id, data, wallet}
	case "wallet":
		// [id, method, the method's argument, data]
		id, okID := integerIn(args.at(0), 1, maxRequestID)
		data, okData := "", false
		if args.size() == 4 {
			data, okData = checkRequestDataValue(args.at(3))
		}
		if !okID || !okData {
			return call, false
		}
		w := WalletCall{Data: data}
		switch name := args.at(1); {
		case name.isString() && name.s == "sendTransaction":
			tx, ok := checkWalletTransaction(args.at(2))
			if !ok {
				return call, false
			}
			w.Method, w.Transaction = "sendTransaction", tx
		case name.isString() && name.s == "signData":
			p, ok := checkSignDataPayload(args.at(2))
			if !ok {
				return call, false
			}
			w.Method, w.Payload = "signData", p
		default:
			return call, false
		}
		call.wallet = &bridgeWallet{id, w}
	case "watchPublicData":
		// Exactly one boolean: not "true", not 1.
		if args.size() != 1 || !args.at(0).isBool() {
			return call, false
		}
		on := args.at(0).b
		call.watchPublicData = &on
	case "copyText":
		if args.size() != 1 {
			return call, false
		}
		text, ok := checkCopyTextValue(args.at(0))
		if !ok {
			return call, false
		}
		call.copyText = &text
	default:
		return call, false
	}
	return call, true
}

// checkRequestOptions is whether a request's options ask for the wallet: an
// object with at most wallet, a boolean (absent or null: false).
func checkRequestOptions(options value) (bool, bool) {
	if !options.isObject() {
		return false, false
	}
	for _, m := range options.o {
		if m.key != "wallet" {
			return false, false
		}
	}
	w := options.get("wallet")
	if w.isNull() {
		return false, true
	}
	if !w.isBool() {
		return false, false
	}
	return w.b, true
}

func isBase64Char(c byte) bool {
	return isAlpha(c) || isDigit(c) || c == '+' || c == '/' || c == '_' || c == '-'
}

func onlyKeys(o value, keys ...string) bool {
	for _, m := range o.o {
		if !slices.Contains(keys, m.key) {
			return false
		}
	}
	return true
}

// base64Text is base64 or base64url of 1 to limit characters, with at most
// two = at the end.
func base64Text(v value, limit int) (*string, bool) {
	if !v.isString() || len(v.s) > limit {
		return nil, false
	}
	s := v.s
	for i := 0; i < 2 && strings.HasSuffix(s, "="); i++ {
		s = s[:len(s)-1]
	}
	if s == "" {
		return nil, false
	}
	for i := 0; i < len(s); i++ {
		if !isBase64Char(s[i]) {
			return nil, false
		}
	}
	text := v.s
	return &text, true
}

// isAmount is nanotons: a decimal string of at most 37 digits without a
// leading zero (0 itself is an amount).
func isAmount(s string) bool {
	if s == "" || len(s) > 37 || len(s) > 1 && s[0] == '0' {
		return false
	}
	for i := 0; i < len(s); i++ {
		if !isDigit(s[i]) {
			return false
		}
	}
	return true
}

// signText is text the server and the bot can take: well-formed, no NUL, 1
// to limit bytes.
func signText(v value, limit int) (*string, bool) {
	if !v.isString() || v.s == "" || !wellFormed(v.s) || strings.IndexByte(v.s, 0) >= 0 || len(v.s) > limit {
		return nil, false
	}
	s := v.s
	return &s, true
}

// walletTarget reads the optional network and from of a transaction or a
// payload; false when one breaks its rule.
func walletTarget(input value, network, from **string) bool {
	if n := input.get("network"); !n.isNull() {
		if !n.isString() || !slices.Contains(walletNetworks, n.s) {
			return false
		}
		s := n.s
		*network = &s
	}
	if f := input.get("from"); !f.isNull() {
		a, ok := checkWalletAddress(f)
		if !ok {
			return false
		}
		*from = &a
	}
	return true
}

// checkWalletAddress is a TON address: raw (0: or -1: and 64 hex digits) or
// user-friendly (48 characters of base64 or base64url).
func checkWalletAddress(address value) (string, bool) {
	if a, ok := checkWalletDestination(address); ok {
		return a, true
	}
	if !address.isString() {
		return "", false
	}
	s := address.s
	prefix := 0
	if strings.HasPrefix(s, "0:") {
		prefix = 2
	} else if strings.HasPrefix(s, "-1:") {
		prefix = 3
	}
	if prefix == 0 || len(s) != prefix+64 {
		return "", false
	}
	for i := prefix; i < len(s); i++ {
		if !isHex(s[i]) {
			return "", false
		}
	}
	return s, true
}

// checkWalletDestination is a message's destination: user-friendly only.
func checkWalletDestination(address value) (string, bool) {
	if !address.isString() || len(address.s) != 48 {
		return "", false
	}
	for i := 0; i < 48; i++ {
		if !isBase64Char(address.s[i]) {
			return "", false
		}
	}
	return address.s, true
}

// checkWalletTransaction is a transaction for sendTransaction: TON
// Connect's fields only, 1–255 messages, payloads of at most 8192
// characters each and 65536 together.
func checkWalletTransaction(tx value) (WalletTransaction, bool) {
	var out WalletTransaction
	if !tx.isObject() || !onlyKeys(tx, "valid_until", "network", "from", "messages") {
		return out, false
	}
	if v := tx.get("valid_until"); !v.isNull() {
		n, ok := integerIn(v, 1, 4294967295)
		if !ok {
			return out, false
		}
		out.ValidUntil = &n
	}
	if !walletTarget(tx, &out.Network, &out.From) {
		return out, false
	}
	list := tx.get("messages")
	if !list.isArray() || list.size() < 1 || list.size() > maxWalletMessages {
		return out, false
	}
	total := 0
	for _, m := range list.a {
		if !m.isObject() || !onlyKeys(m, "address", "amount", "payload", "stateInit") {
			return out, false
		}
		address, ok := checkWalletDestination(m.get("address"))
		if !ok || !m.get("amount").isString() || !isAmount(m.get("amount").s) {
			return out, false
		}
		msg := WalletMessage{Address: address, Amount: m.get("amount").s}
		if p := m.get("payload"); !p.isNull() {
			if msg.Payload, ok = base64Text(p, maxWalletBOC); !ok {
				return out, false
			}
			total += len(*msg.Payload)
		}
		if p := m.get("stateInit"); !p.isNull() {
			if msg.StateInit, ok = base64Text(p, maxWalletBOC); !ok {
				return out, false
			}
			total += len(*msg.StateInit)
		}
		out.Messages = append(out.Messages, msg)
	}
	if total > maxWalletBOCTotal {
		return out, false
	}
	return out, true
}

// checkSignDataPayload is a signData payload: TON Connect's three kinds
// with their fields only, and network and from as a transaction's.
func checkSignDataPayload(payload value) (SignDataPayload, bool) {
	var out SignDataPayload
	if !payload.isObject() || !payload.get("type").isString() {
		return out, false
	}
	out.Type = payload.get("type").s
	var ok bool
	switch out.Type {
	case "text":
		if !onlyKeys(payload, "type", "network", "from", "text") {
			return out, false
		}
		out.Text, ok = signText(payload.get("text"), maxSignData)
	case "binary":
		if !onlyKeys(payload, "type", "network", "from", "bytes") {
			return out, false
		}
		out.Bytes, ok = base64Text(payload.get("bytes"), maxSignData)
	case "cell":
		if !onlyKeys(payload, "type", "network", "from", "schema", "cell") {
			return out, false
		}
		if out.Schema, ok = signText(payload.get("schema"), maxSignSchema); ok {
			out.Cell, ok = base64Text(payload.get("cell"), maxSignData)
		}
	}
	if !ok || !walletTarget(payload, &out.Network, &out.From) {
		return SignDataPayload{}, false
	}
	return out, true
}

// checkRequestData is a request's data: a well-formed string of 1–64 bytes.
func checkRequestData(data string) (string, bool) {
	return data, wellFormed(data) && len(data) >= 1 && len(data) <= maxRequestDataBytes
}

func checkRequestDataValue(data value) (string, bool) {
	if !data.isString() {
		return "", false
	}
	return checkRequestData(data.s)
}

// checkCopyText is a copyText text: a well-formed string of 1–256 UTF-16
// code units.
func checkCopyText(text string) (string, bool) {
	if !wellFormed(text) {
		return "", false
	}
	n := utf16Length(text)
	return text, n >= 1 && n <= maxCopyTextLength
}

func checkCopyTextValue(text value) (string, bool) {
	if !text.isString() {
		return "", false
	}
	return checkCopyText(text.s)
}

// checkWidgetDataValue is one of the bot's strings: well-formed, 1–1024
// bytes, no NUL (other control characters are text).
func checkWidgetDataValue(v string) bool {
	return v != "" && wellFormed(v) && strings.IndexByte(v, 0) < 0 && len(v) <= maxWidgetDataBytes
}

// checkedData is the bot's data as the widget sees it, and the fields the
// client passed that broke the rules: "chatData", then "publicData".
type checkedData struct {
	chatData, publicData *string
	rejected             []string
}

func (c checkedData) toJSON() value {
	r := array()
	for _, f := range c.rejected {
		r.push(str(f))
	}
	o := object()
	o.set("chatData", orNull(c.chatData)).set("publicData", orNull(c.publicData)).set("rejected", r)
	return o
}

// checkData checks the full state of the bot's strings. A copy has no chat
// data: what the client passed is dropped, silently.
func checkData(d Data, copy bool) checkedData {
	var out checkedData
	check := func(v *string, field **string, name string) {
		if v == nil {
			return
		}
		if checkWidgetDataValue(*v) {
			s := *v
			*field = &s
		} else if *v != "" {
			out.rejected = append(out.rejected, name)
		}
	}
	if !copy {
		check(d.ChatData, &out.chatData, "chatData")
	}
	check(d.PublicData, &out.publicData, "publicData")
	return out
}

// checkedViewer is the viewer as the widget sees it, and the fields that
// broke their rules: "first_name", "last_name", "username", in that order.
type checkedViewer struct {
	viewer   *Viewer
	rejected []string
}

func (c checkedViewer) toJSON() value {
	r := array()
	for _, f := range c.rejected {
		r.push(str(f))
	}
	o := object()
	v := value{}
	if c.viewer != nil {
		v = viewerJSON(*c.viewer)
	}
	o.set("viewer", v).set("rejected", r)
	return o
}

// checkViewer: no viewer without an id of 1 … 2^53 − 1; names of 1–64 UTF-16
// code units, well-formed; a username of 5–32 ASCII letters, digits and _;
// Premium kept only when true.
func checkViewer(viewer *Viewer) checkedViewer {
	var out checkedViewer
	if viewer == nil || viewer.ID < 1 || viewer.ID > maxViewerID {
		return out
	}
	v := &Viewer{ID: viewer.ID, IsPremium: viewer.IsPremium}
	name := func(s *string, field **string, key string) {
		if s == nil {
			return
		}
		if n := utf16Length(*s); wellFormed(*s) && n >= 1 && n <= maxViewerNameLength {
			x := *s
			*field = &x
		} else {
			out.rejected = append(out.rejected, key)
		}
	}
	name(viewer.FirstName, &v.FirstName, "first_name")
	name(viewer.LastName, &v.LastName, "last_name")
	if u := viewer.Username; u != nil {
		ok := len(*u) >= minViewerUsername && len(*u) <= maxViewerUsername
		for i := 0; ok && i < len(*u); i++ {
			c := (*u)[i]
			ok = isAlpha(c) || isDigit(c) || c == '_'
		}
		if ok {
			x := *u
			v.Username = &x
		} else {
			out.rejected = append(out.rejected, "username")
		}
	}
	out.viewer = v
	return out
}

// viewerJSON is the viewer in the widget's field names, those of Mini Apps'
// WebAppUser. Unchecked: pass a checked viewer.
func viewerJSON(v Viewer) value {
	o := object()
	o.set("id", num(float64(v.ID)))
	if v.FirstName != nil {
		o.set("first_name", str(*v.FirstName))
	}
	if v.LastName != nil {
		o.set("last_name", str(*v.LastName))
	}
	if v.Username != nil {
		o.set("username", str(*v.Username))
	}
	if v.IsPremium {
		o.set("is_premium", boolean(true))
	}
	return o
}

// viewerFieldRule is why a field of the viewer was left out.
func viewerFieldRule(field string) string {
	switch field {
	case "first_name", "last_name":
		return "not text of 1–64 UTF-16 code units"
	case "username":
		return "not 5–32 characters of A–Z, a–z, 0–9 and _"
	case "is_premium":
		return "not a boolean"
	}
	return "broke its rule"
}

func checkChatType(t string) (string, bool) { return t, slices.Contains(chatTypes, t) }

// checkAnswer is the client's answer passed on: no result, or one
// well-formed, without NUL, of at most 1024 bytes (empty allowed). False
// for anything else: the widget gets INVALID_ANSWER.
func checkAnswer(a Answer) (Answer, bool) {
	if r := a.Result; r != nil && (!wellFormed(*r) || strings.IndexByte(*r, 0) >= 0 || len(*r) > maxRequestResultBytes) {
		return Answer{}, false
	}
	return a, true
}

func requestFailureCode(f Failure) string {
	switch f {
	case FailedTimeout:
		return "TIMEOUT"
	case FailedRateLimited:
		return "RATE_LIMITED"
	}
	return "FAILED"
}

func walletFailureCode(f Failure) string {
	switch f {
	case FailedRejected:
		return "REJECTED"
	case FailedBadRequest:
		return "BAD_REQUEST"
	}
	return requestFailureCode(f)
}

// requestVerdict is the gate's word on a request: foreground (it uses the
// task's press), background, granted (a wallet call within 10 s of the
// answer to one made by a press) and held (a background request of a widget
// off screen, sent when it appears) go out; the rest are refused.
type requestVerdict uint8

const (
	verdictForeground requestVerdict = iota
	verdictBackground
	verdictHeld
	verdictGranted
	verdictDisabled
	verdictNoWallet
	verdictBusy
	verdictNoActivation
	verdictRateLimited
)

var verdictNames = [...]string{"foreground", "background", "held", "granted", "disabled", "no-wallet", "busy", "no-activation", "rate-limited"}

func (v requestVerdict) String() string {
	if int(v) < len(verdictNames) {
		return verdictNames[v]
	}
	return "no-activation"
}

// refusal is what the widget's promise rejects with for a refused request,
// or "" for the verdicts that go to the client.
func (v requestVerdict) refusal() string {
	switch v {
	case verdictForeground, verdictBackground, verdictHeld, verdictGranted:
		return ""
	case verdictBusy:
		return "BUSY"
	case verdictRateLimited:
		return "RATE_LIMITED"
	}
	return "NOT_ALLOWED"
}

// optTime is a time in ms, or none.
type optTime struct {
	at float64
	ok bool
}

func someTime(at float64) optTime { return optTime{at, true} }

// requestGate lets a widget's requests out: only where the message allows
// them, one in flight, a press unlocking one; without a press only with
// backgroundQuery, one when the widget appears and then one per 5 s from the
// start of the last, while it is seen. A wallet call, and a request for the
// wallet, needs a press or the grant: the answer to the last call made by a
// press or a grant lets one wallet call follow within 10 s.
type requestGate struct {
	inFlight, held, granting bool
	lastBackground, grantAt  optTime
}

type requestConditions struct {
	gesture, visible, canQuery, backgroundQuery, withWallet, wallet bool
}

func (g *requestGate) out(v requestVerdict) requestVerdict {
	g.inFlight, g.granting = true, true
	g.grantAt = optTime{}
	return v
}

func (g *requestGate) decide(now float64, s requestConditions) requestVerdict {
	switch {
	case !s.canQuery:
		return verdictDisabled
	case s.withWallet && !s.wallet:
		return verdictNoWallet
	case g.inFlight:
		return verdictBusy
	case s.gesture && s.visible:
		return g.out(verdictForeground)
	case !s.backgroundQuery || s.withWallet:
		return verdictNoActivation
	case !s.visible:
		g.inFlight, g.held = true, true
		return verdictHeld
	case g.lastBackground.ok && now-g.lastBackground.at < backgroundIntervalMs:
		return verdictRateLimited
	}
	g.lastBackground = someTime(now)
	g.inFlight = true
	return verdictBackground
}

func (g *requestGate) decideWallet(now float64, gesture, visible, canQuery, wallet bool) requestVerdict {
	switch {
	case !canQuery:
		return verdictDisabled
	case !wallet:
		return verdictNoWallet
	case g.inFlight:
		return verdictBusy
	case gesture && visible:
		return g.out(verdictForeground)
	case visible && g.grantAt.ok && now-g.grantAt.at <= walletGrantMs:
		return g.out(verdictGranted)
	}
	return verdictNoActivation
}

// finish frees the gate once the answer or the failure has gone into the
// widget, or a held request was dropped; answered is when an answer
// without an error went in.
func (g *requestGate) finish(answered optTime) {
	if g.granting && answered.ok {
		g.grantAt = answered
	}
	g.inFlight, g.held, g.granting = false, false, false
}

// show is the widget appearing on screen: its next background request may
// go out at once. True when a held one goes out now, as this appearance's.
func (g *requestGate) show(now float64) bool {
	g.lastBackground = optTime{}
	if !g.held {
		return false
	}
	g.held = false
	g.lastBackground = someTime(now)
	return true
}

func (g *requestGate) busy() bool { return g.inFlight }

// hapticDecision is to play a haptic, to drop it, or to drop it and report
// haptic-limit.
type hapticDecision uint8

const (
	hapticPlay hapticDecision = iota
	hapticDrop
	hapticReport
)

func (d hapticDecision) String() string { return [...]string{"play", "drop", "report"}[d] }

// hapticGate: haptics need a visible widget and room in the bucket (5,
// refilled at 10 a second), and a touch: while a finger is down on the
// widget and 5 s after it is lifted they are free; outside that, the first
// opens a series whose first second passes, then nothing until the next
// touch, or 10 s after the series began without one. A widget cannot buzz
// the phone from a timer. Presses are the host's, never the widget's events.
// The arithmetic is the TS class's, in its order: the fixture steps through
// the floats.
type hapticGate struct {
	tokens                               float64
	last, reported, down, lifted, series optTime
}

func newHapticGate() hapticGate { return hapticGate{tokens: hapticBurst} }

func (g *hapticGate) press(now float64) { g.down = someTime(now) }

func (g *hapticGate) release(now float64) {
	g.down = optTime{}
	g.lifted = someTime(now)
}

func (g *hapticGate) decide(now float64, visible bool) hapticDecision {
	if g.last.ok {
		g.tokens = min(hapticBurst, g.tokens+(max(0, now-g.last.at)*hapticPerSecond)/1000)
	}
	g.last = someTime(now)
	if g.down.ok && now-g.down.at > hapticPressMaxMs {
		g.release(g.down.at + hapticPressMaxMs)
	}
	touching := g.down.ok || g.lifted.ok && now-g.lifted.at <= hapticTouchMs
	allowed := visible
	if allowed && !touching && !(g.series.ok && now-g.series.at < hapticSeriesMs) {
		// A new series: after a touch at any time (one per touch), else 10 s
		// after the last one began.
		touchedSince := g.lifted.ok && (!g.series.ok || g.lifted.at > g.series.at)
		if !g.series.ok || touchedSince || now-g.series.at >= hapticSeriesGapMs {
			g.series = someTime(now)
		} else {
			allowed = false
		}
	}
	if allowed && g.tokens >= 1 {
		g.tokens--
		return hapticPlay
	}
	if g.reported.ok && now-g.reported.at < hapticReportMs {
		return hapticDrop
	}
	g.reported = someTime(now)
	return hapticReport
}

func isThemeColor(v string) bool {
	if len(v) != 7 || v[0] != '#' {
		return false
	}
	for i := 1; i < 7; i++ {
		if !isHex(v[i]) {
			return false
		}
	}
	return true
}

// checkThemeParams keeps the theme keys whose values are #rrggbb,
// lowercased.
func checkThemeParams(params map[string]string) map[string]string {
	out := map[string]string{}
	for _, k := range themeKeys {
		if v, ok := params[k]; ok && isThemeColor(v) {
			out[k] = asciiLower(v)
		}
	}
	return out
}

// checkThemeParamsValue is the same for a JSON object, its last value of a
// key given twice.
func checkThemeParamsValue(params value) map[string]string {
	out := map[string]string{}
	if !params.isObject() {
		return out
	}
	for _, k := range themeKeys {
		if v := params.last(k); v != nil && v.isString() && isThemeColor(v.s) {
			out[k] = asciiLower(v.s)
		}
	}
	return out
}

func themeParamsJSON(checked map[string]string) value {
	o := object()
	for _, k := range themeKeys {
		if v, ok := checked[k]; ok {
			o.set(k, str(v))
		}
	}
	return o
}

// checkLocale is a BCP 47 tag of at most 35 characters (ru, en-US, pt-BR,
// zh-Hant-TW): ^[A-Za-z]{2,8}(-[A-Za-z0-9]{1,8})*$.
func checkLocale(l string) (string, bool) {
	if l == "" || len(l) > maxLocaleLength {
		return "", false
	}
	i := 0
	for i < len(l) && isAlpha(l[i]) {
		i++
	}
	if i < 2 || i > 8 {
		return "", false
	}
	for i < len(l) {
		if l[i] != '-' {
			return "", false
		}
		i++
		start := i
		for i < len(l) && (isAlpha(l[i]) || isDigit(l[i])) {
			i++
		}
		if i-start < 1 || i-start > 8 {
			return "", false
		}
	}
	return l, true
}

func checkLocaleValue(l value) (string, bool) {
	if !l.isString() {
		return "", false
	}
	return checkLocale(l.s)
}

// storageBytes is the bytes of an area's keys and values.
func storageBytes(area map[string]string) int {
	n := 0
	for k, v := range area {
		n += len(k) + len(v)
	}
	return n
}

// checkStorageArea is an object of strings within the quota. A key given
// twice counts once, with its last value, as JSON.parse keeps it.
func checkStorageArea(area value) (map[string]string, bool) {
	if !area.isObject() {
		return nil, false
	}
	members := map[string]value{}
	for _, m := range area.o {
		members[m.key] = m.val
	}
	out := make(map[string]string, len(members))
	for k, v := range members {
		if !v.isString() {
			return nil, false
		}
		out[k] = v.s
	}
	if storageBytes(out) > storageQuotaBytes {
		return nil, false
	}
	return out, true
}

type storageCommit struct {
	local, session map[string]string
	hasLocal       bool
	hasSession     bool
}

func areaJSON(a map[string]string) value {
	keys := make([]string, 0, len(a))
	for k := range a {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	o := object()
	for _, k := range keys {
		o.set(k, str(a[k]))
	}
	return o
}

func (c storageCommit) toJSON() value {
	o := object()
	if c.hasLocal {
		o.set("local", areaJSON(c.local))
	}
	if c.hasSession {
		o.set("session", areaJSON(c.session))
	}
	return o
}

// checkStorageCommit is a commit (or a preload) of local and/or session,
// each checked whole; false when anything is wrong.
func checkStorageCommit(commit value) (storageCommit, bool) {
	var out storageCommit
	if !commit.isObject() {
		return out, false
	}
	members := map[string]value{}
	for _, m := range commit.o {
		members[m.key] = m.val
	}
	for k, v := range members {
		if k != "local" && k != "session" {
			return storageCommit{}, false
		}
		area, ok := checkStorageArea(v)
		if !ok {
			return storageCommit{}, false
		}
		if k == "local" {
			out.local, out.hasLocal = area, true
		} else {
			out.session, out.hasSession = area, true
		}
	}
	return out, true
}

// storagePreloadJSON is {"local": …, "session": …} of a client's preload, or
// {} and false when either area is over the quota.
func storagePreloadJSON(s Storage) (value, bool) {
	if storageBytes(s.Local) > storageQuotaBytes || storageBytes(s.Session) > storageQuotaBytes {
		return object(), false
	}
	return storageCommit{local: s.Local, session: s.Session, hasLocal: true, hasSession: true}.toJSON(), true
}
