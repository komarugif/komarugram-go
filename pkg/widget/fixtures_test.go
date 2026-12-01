// SPDX-License-Identifier: Unlicense OR MIT

package widget

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// widgetSandbox is the checkout of widget-sandbox the tests read Telegram's
// shared fixtures and corpora from: the one KOMARUGRAM_WIDGET_JS points
// into (its packages/desktop/WidgetJS), or the clone of Telegram Desktop in
// the repository's root (AGENTS.md, "Telegram sources"). They are not in
// this repository; without them the tests are skipped.
func widgetSandbox(t testing.TB) string {
	t.Helper()
	dir := os.Getenv("KOMARUGRAM_WIDGET_JS")
	if dir == "" {
		dir = filepath.Join("..", "..", "tdesktop", "Telegram", "ThirdParty", "widget-sandbox", "packages", "desktop", "WidgetJS")
	}
	root := filepath.Join(dir, "..", "..", "..")
	if _, err := os.Stat(filepath.Join(root, "packages", "desktop", "tests", "fixtures", "cpu-budget.json")); err != nil {
		t.Skip("no checkout of widget-sandbox: set KOMARUGRAM_WIDGET_JS to its packages/desktop/WidgetJS")
	}
	return root
}

// fixture reads one of the fixtures widget-sandbox's four copies of the glue
// are held to.
func fixture(t testing.TB, name string) value {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(widgetSandbox(t), "packages", "desktop", "tests", "fixtures", name))
	if err != nil {
		t.Fatal(err)
	}
	v, ok := parseJSON(string(data), false)
	if !ok {
		t.Fatalf("%s is not JSON", name)
	}
	return v
}

func short(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

// The CPU budget against cpu-budget.json: the script's quota and the
// main-thread window are two budgets of one policy, and opsCost is the
// window's model of the ops.
func TestCPUBudgetFixture(t *testing.T) {
	root := fixture(t, "cpu-budget.json")
	cases := root.get("cases").a
	if len(cases) <= 5 {
		t.Fatalf("%d cases", len(cases))
	}
	costSteps := 0
	for _, c := range cases {
		name, cfg := c.get("name").text(), c.get("config")
		b := newCPUBudget(cfg.get("cpuLimitMs").number(), cfg.get("cpuQuotaMs").number(), cfg.get("cpuQuotaWindowMs").number(), cfg.get("cpuKillAfterMs").number())
		for i, step := range c.get("steps").a {
			at := step.get("at").number()
			where := fmt.Sprintf("%s: step %d @%v", name, i, at)
			switch {
			case step.find("decide") != nil:
				expect := step.get("expect")
				got := b.decide(step.get("decide").text(), at)
				ok := got.run == expect.get("run").boolOr(false)
				if ok && got.run {
					ok = got.sliceMs == expect.get("sliceMs").number()
				} else if ok {
					ok = got.retryAt == expect.get("retryAt").number()
				}
				if !ok {
					t.Errorf("%s: got %+v, want %s", where, got, expect)
				}
			case step.find("record") != nil:
				b.record(step.get("cpuMs").number(), at)
			case step.find("kill") != nil:
				if got := b.shouldKill(at); got != step.get("kill").boolOr(false) {
					t.Errorf("%s: kill %v", where, got)
				}
			case step.find("used") != nil:
				if got := b.used(at); math.Abs(got-step.get("used").number()) >= 1e-9 {
					t.Errorf("%s: used %v, want %v", where, got, step.get("used").number())
				}
			case step.find("queries") != nil:
				q := step.get("queries")
				want := step.get("expect").text()
				if got := queryLimitHit(int(q.at(0).number()), q.at(1).number()); got != want {
					t.Errorf("%s: %q, want %q", where, got, want)
				}
			case step.find("opsCost") != nil:
				costSteps++
				q := step.get("opsCost")
				if got := opsCostMs(q.at(0).number(), q.at(1).number()); math.Abs(got-step.get("expect").number()) >= 1e-9 {
					t.Errorf("%s: %v", where, got)
				}
			default:
				t.Errorf("%s: unknown step %s", where, step)
			}
		}
	}
	// The fixture of the strict limits (the main-thread window) or later.
	if costSteps < 6 {
		t.Errorf("%d opsCost steps: a stale fixture", costSteps)
	}
}

// expandRepeat makes {"repeat": [s, n]} of a fixture s repeated n times.
func expandRepeat(v value) value {
	switch v.kind {
	case jsonArray:
		out := array()
		for _, x := range v.a {
			out.push(expandRepeat(x))
		}
		return out
	case jsonObject:
		if r := v.get("repeat"); v.size() == 1 && r.isArray() {
			return str(strings.Repeat(r.at(0).text(), r.at(1).intOr(0)))
		}
		out := object()
		for _, m := range v.o {
			out.set(m.key, expandRepeat(m.val))
		}
		return out
	}
	return v
}

func optText(v value) *string {
	if v.isString() {
		s := v.s
		return &s
	}
	return nil
}

func okOrNull(s string, ok bool) value {
	if !ok {
		return value{}
	}
	return str(s)
}

// The SDK's policy against sdk-policy.json, every section.
func TestSDKPolicyFixture(t *testing.T) {
	root := fixture(t, "sdk-policy.json")
	cases := 0
	check := func(got, want value, what string) {
		t.Helper()
		cases++
		if !got.equal(want) {
			t.Errorf("%s → %s, want %s", short(what, 120), short(got.String(), 160), short(want.String(), 160))
		}
	}
	for _, c := range root.get("links").a {
		check(okOrNull(checkLinkValue(c.get("method").text(), c.get("url"))), c.get("expect"), c.get("method").text()+" "+c.get("url").String())
	}
	for _, c := range root.get("haptics").a {
		got := value{}
		if h, ok := checkHaptic(c.get("args")); ok {
			got = object()
			got.set("haptic", str(h.haptic))
			if h.value != nil {
				got.set("value", str(*h.value))
			}
		}
		check(got, c.get("expect"), c.get("args").String())
	}
	var anchors, requests, copies, watches, wallets int
	for _, c := range root.get("bridge").a {
		got := value{}
		call, ok := checkBridgeCall(c.get("method"), c.get("args"))
		if ok {
			got = call.toJSON()
			set := 0
			for _, b := range []bool{call.action != nil, call.resizeAnchor != nil, call.request != nil, call.copyText != nil, call.watchPublicData != nil, call.wallet != nil} {
				if b {
					set++
				}
			}
			if set != 1 {
				t.Errorf("%s: %d kinds of call at once", c.get("method"), set)
			}
			if call.wallet != nil {
				wallets++
			}
		}
		check(got, c.get("expect"), c.get("method").String()+" "+c.get("args").String())
		switch c.get("method").text() {
		case "setResizeAnchor":
			anchors++
		case "request":
			requests++
		case "copyText":
			copies++
		case "watchPublicData":
			watches++
		}
	}
	if anchors < 15 || requests < 19 || copies < 12 || watches < 6 || wallets != 3 {
		t.Errorf("a stale fixture: %d setResizeAnchor, %d request, %d copyText, %d watchPublicData entries, %d valid wallet calls", anchors, requests, copies, watches, wallets)
	}
	touchSteps := 0
	for _, c := range root.get("hapticGate").a {
		cases++
		g := newHapticGate()
		for i, s := range c.get("steps").a {
			if s.get("touch").isString() {
				touchSteps++
				if s.get("touch").s == "down" {
					g.press(s.get("at").number())
				} else {
					g.release(s.get("at").number())
				}
				continue
			}
			if got := g.decide(s.get("at").number(), s.get("visible").boolOr(false)).String(); got != s.get("expect").text() {
				t.Errorf("%s, step %d: %s, want %s", c.get("name").text(), i, got, s.get("expect").text())
			}
		}
	}
	if touchSteps < 6 {
		t.Errorf("%d touch steps: a stale fixture", touchSteps)
	}
	for _, c := range root.get("themeParams").a {
		check(themeParamsJSON(checkThemeParamsValue(c.get("input"))), c.get("expect"), c.get("input").String())
	}
	for _, c := range root.get("locales").a {
		check(okOrNull(checkLocaleValue(c.get("input"))), c.get("expect"), c.get("input").String())
	}
	for _, c := range root.get("storage").a {
		got := value{}
		if commit, ok := checkStorageCommit(expandRepeat(c.get("input"))); ok {
			got = commit.toJSON()
		}
		what := c.get("note").text()
		if what == "" {
			what = c.get("input").String()
		}
		check(got, expandRepeat(c.get("expect")), what)
	}
	for _, c := range root.get("utf8").a {
		cases++
		if got := len(c.get("s").text()); got != c.get("bytes").intOr(-1) {
			t.Errorf("%q is %d bytes", c.get("s").text(), got)
		}
	}
	nulData := 0
	for _, c := range root.get("widgetData").a {
		in := expandRepeat(c.get("input"))
		got := checkData(Data{ChatData: optText(in.get("chatData")), PublicData: optText(in.get("publicData"))}, c.get("copy").boolOr(false))
		check(got.toJSON(), expandRepeat(c.get("expect")), c.get("note").text()+" "+in.String())
		if c.find("copy") != nil && strings.Contains(c.get("input").String(), `\u0000`) {
			nulData++
		}
	}
	viewerShapes := 0
	for _, c := range root.get("viewer").a {
		in := expandRepeat(c.get("input"))
		var v *Viewer
		if in.get("id").isNumber() {
			v = &Viewer{ID: int64(in.get("id").number()), FirstName: optText(in.get("first_name")), LastName: optText(in.get("last_name")),
				Username: optText(in.get("username")), IsPremium: in.get("is_premium").boolOr(false)}
		}
		check(checkViewer(v).toJSON(), expandRepeat(c.get("expect")), c.get("note").text()+" "+in.String())
		if c.get("expect").find("rejected") != nil {
			viewerShapes++
		}
	}
	if viewerShapes < 20 {
		t.Errorf("%d viewer cases with a rejected list: a stale fixture", viewerShapes)
	}
	for _, c := range root.get("chatType").a {
		check(okOrNull(checkChatType(c.get("input").text())), c.get("expect"), c.get("input").String())
	}
	edits := 0
	for _, c := range root.get("answers").a {
		in := expandRepeat(c.get("input"))
		got := value{}
		if a, ok := checkAnswer(Answer{Result: optText(in.get("result"))}); ok {
			got = object()
			got.set("result", orNull(a.Result))
		}
		check(got, expandRepeat(c.get("expect")), c.get("note").text()+" "+in.String())
		if c.get("expect").find("edit") != nil {
			edits++
		}
	}
	flagged, shows := 0, 0
	for _, c := range root.get("requestGate").a {
		cases++
		var g requestGate
		steps := c.get("steps").a
		if len(steps) == 0 {
			t.Errorf("%s: no steps", c.get("name").text())
		}
		for i, s := range steps {
			if s.find("canQuery") != nil {
				flagged++
			}
			b := func(k string) bool { return s.get(k).boolOr(false) }
			where := fmt.Sprintf("%s, step %d", c.get("name").text(), i)
			switch s.get("op").text() {
			case "finish":
				answered := optTime{}
				if a := s.get("answeredAt"); a.isNumber() {
					answered = someTime(a.n)
				}
				g.finish(answered)
			case "decideWallet":
				if got := g.decideWallet(s.get("at").number(), b("gesture"), b("visible"), b("canQuery"), b("wallet")).String(); got != s.get("expect").text() {
					t.Errorf("%s: %s, want %s", where, got, s.get("expect").text())
				}
			case "show":
				shows++
				busy := g.busy()
				if got := g.show(s.get("at").number()); got != b("expect") {
					t.Errorf("%s: show %v", where, got)
				}
				if g.busy() != busy {
					t.Errorf("%s: show changed what is in flight", where)
				}
			default:
				got := g.decide(s.get("at").number(), requestConditions{b("gesture"), b("visible"), b("canQuery"), b("backgroundQuery"), b("withWallet"), b("wallet")}).String()
				if got != s.get("expect").text() {
					t.Errorf("%s: %s, want %s", where, got, s.get("expect").text())
				}
			}
		}
	}
	verdicts := map[string]bool{}
	for _, c := range root.get("requestRefusals").a {
		var v requestVerdict
		for ; v <= verdictRateLimited && v.String() != c.get("verdict").text(); v++ {
		}
		if v > verdictRateLimited {
			t.Errorf("no verdict %s", c.get("verdict"))
			continue
		}
		verdicts[v.String()] = true
		got := value{}
		if r := v.refusal(); r != "" {
			got = str(r)
		}
		check(got, c.get("expect"), c.get("verdict").text())
	}
	if len(verdicts) != 9 {
		t.Errorf("%d verdicts", len(verdicts))
	}
	if flagged < 10 || shows < 2 || nulData < 1 || edits != 0 {
		t.Errorf("a stale fixture: %d gate steps with canQuery, %d show steps, %d NUL data cases, %d answers with an edit", flagged, shows, nulData, edits)
	}
	for _, c := range root.get("walletTransactions").a {
		got := value{}
		if tx, ok := checkWalletTransaction(expandRepeat(c.get("input"))); ok {
			got = tx.toJSON()
		}
		check(got, expandRepeat(c.get("expect")), c.get("note").text()+" "+c.get("input").String())
	}
	for _, c := range root.get("signDataPayloads").a {
		got := value{}
		if p, ok := checkSignDataPayload(expandRepeat(c.get("input"))); ok {
			got = p.toJSON()
		}
		check(got, expandRepeat(c.get("expect")), c.get("note").text()+" "+c.get("input").String())
	}
	for _, c := range root.get("previewMethods").a {
		cases++
		if got := allowedInPreview(c.get("method").text()); got != c.get("allowed").boolOr(false) {
			t.Errorf("%s allowed in a preview: %v", c.get("method"), got)
		}
	}
	for _, section := range []string{"links", "haptics", "bridge", "hapticGate", "themeParams", "locales", "storage", "utf8",
		"widgetData", "viewer", "chatType", "answers", "requestGate", "requestRefusals", "previewMethods", "walletTransactions", "signDataPayloads"} {
		if root.get(section).size() == 0 {
			t.Errorf("no %s in the fixture", section)
		}
	}
	if cases <= 150 {
		t.Errorf("%d cases", cases)
	}
	t.Logf("%d cases", cases)
}

// What the fixture cannot carry: lone surrogates, as the engine hands a
// script's string over, and invalid UTF-8 are refused everywhere a string
// leaves the widget.
func TestSDKStringsRefuseSurrogates(t *testing.T) {
	const lone, loneLow, emoji = "\xED\xA0\x80", "\xED\xB0\x80", "\U0001F600"
	for _, bad := range []string{"a" + lone, loneLow + "b", lone + loneLow, "\xFF", "x\xC3", "\xC0\xAF"} {
		if _, ok := checkRequestData(bad); ok {
			t.Errorf("request data %q", bad)
		}
		if _, ok := checkCopyText(bad); ok {
			t.Errorf("copyText %q", bad)
		}
		if checkWidgetDataValue(bad) {
			t.Errorf("data %q", bad)
		}
		if _, ok := checkAnswer(Answer{Result: &bad}); ok {
			t.Errorf("answer %q", bad)
		}
		if _, ok := checkLink("openLink", "https://example.com/"+bad); ok {
			t.Errorf("link with %q", bad)
		}
	}
	for _, call := range []string{`["request",[1,"a\ud800"]]`, `["copyText",["\udc00"]]`, `["openLink",["https://example.com/\ud800"]]`} {
		v, ok := parseJSON(call, true)
		if !ok {
			t.Fatal(call)
		}
		if _, ok := checkBridgeCall(v.at(0), v.at(1)); ok {
			t.Errorf("%s passed", call)
		}
		// Without keeping them, the surrogate is U+FFFD and the call would pass.
		v, _ = parseJSON(call, false)
		if _, ok := checkBridgeCall(v.at(0), v.at(1)); !ok {
			t.Errorf("%s with U+FFFD refused", call)
		}
	}
	if v, _ := parseJSON(`"😀\ud800A"`, true); v.s != emoji+lone+"A" {
		t.Errorf("%q", v.s)
	}
	if got, _ := checkLink("openLink", "https://example.com/é"); got != "https://example.com/%C3%A9" {
		t.Errorf("%s", got)
	}
	if _, ok := checkLink("openLink", "https://Kelvin.com/"); ok {
		t.Error("KELVIN SIGN lowercased into ASCII")
	}
	emojis := strings.Repeat(emoji, 128)
	if _, ok := checkCopyText(emojis); !ok {
		t.Error("128 emoji")
	}
	if _, ok := checkCopyText(emojis + "a"); ok {
		t.Error("129 UTF-16 pairs and a letter")
	}
}

// The gesture policy against gesture-policy.json, every section.
func TestGesturePolicyFixture(t *testing.T) {
	root := fixture(t, "gesture-policy.json")
	constants := map[string]float64{"TOUCH_SLOP_PX": TouchSlop, "HOLD_MS": HoldTime, "DOUBLE_TAP_MS": DoubleTapTime, "DOUBLE_TAP_SLOP_PX": DoubleTapSlop, "EDGE_STRIP_PX": EdgeStrip}
	if root.get("constants").size() != len(constants) {
		t.Errorf("%d constants", root.get("constants").size())
	}
	for _, m := range root.get("constants").o {
		if want, ok := constants[m.key]; !ok || want != m.val.number() {
			t.Errorf("%s is %v here", m.key, want)
		}
	}
	claimJSON := func(c Claim) value {
		o := object()
		o.set("x", boolean(c.X)).set("y", boolean(false)).set("hold", boolean(c.Hold))
		return o
	}
	claims := 0
	for _, c := range root.get("claims").a {
		claims++
		var tas []string
		for _, ta := range c.get("touchActions").a {
			tas = append(tas, ta.text())
		}
		if got := claimJSON(ClaimOf(tas, c.get("prevented").boolOr(false))); !got.equal(c.get("expect")) {
			t.Errorf("%s prevented %s → %s", c.get("touchActions"), c.get("prevented"), got)
		}
	}
	verdictJSON := func(v Verdict, ok bool) value {
		if !ok {
			return value{}
		}
		o := object()
		o.set("owner", str(v.Owner.String())).set("gesture", str(v.Gesture.String())).set("cancel", boolean(v.Cancel))
		if v.Action != NoBubbleAction {
			o.set("action", str(v.Action.String()))
		}
		if v.Event != NoGestureEvent {
			o.set("event", str(v.Event.String()))
		}
		if v.Edge {
			o.set("edge", boolean(true))
		}
		return o
	}
	cases, steps, claimed := 0, 0, 0
	for _, c := range root.get("cases").a {
		cases++
		var a GestureArbiter
		for i, s := range c.get("steps").a {
			steps++
			where := fmt.Sprintf("%s: step %d %s", c.get("name").text(), i, short(s.String(), 80))
			var v Verdict
			ok := true
			p := func(k string, i int) float64 { return s.get(k).at(i).number() }
			switch {
			case s.find("down") != nil:
				pointer := Touch
				if name := s.get("pointer"); name.isString() {
					switch name.s {
					case "touch":
					case "pen":
						pointer = Pen
					case "mouse":
						pointer = Mouse
					default:
						t.Errorf("%s: unknown pointer", where)
					}
				}
				var claim Claim
				if given := s.find("claimed"); given != nil {
					claimed++
					claim = Claim{X: given.get("x").boolOr(false), Hold: given.get("hold").boolOr(false)}
				} else {
					name := s.get("claim").text()
					if name == "" {
						name = "auto"
					}
					claim = ClaimOf([]string{name}, false)
				}
				v = a.Down(p("down", 0), p("down", 1), p("down", 2), claim, pointer, s.get("button").intOr(0))
			case s.find("move") != nil:
				v, ok = a.Move(p("move", 0), p("move", 1), p("move", 2))
			case s.find("up") != nil:
				v, ok = a.Up(p("up", 0), p("up", 1), p("up", 2))
			case s.find("tick") != nil:
				v, ok = a.Tick(s.get("tick").number())
			case s.get("cancel").boolOr(false):
				a.Cancel()
				continue
			case s.find("holdDeadline") != nil:
				got := value{}
				if d, ok := a.HoldDeadline(); ok {
					got = num(d)
				}
				if !got.equal(s.get("holdDeadline")) {
					t.Errorf("%s → %s", where, got)
				}
				continue
			default:
				t.Errorf("%s: unknown step", where)
				continue
			}
			if got := verdictJSON(v, ok); s.find("expect") == nil || !got.equal(s.get("expect")) {
				t.Errorf("%s → %s", where, got)
			}
		}
	}
	// v0.1.3's fixture (vertical drags are the chat's) or later.
	if claims < 21 || cases < 28 || steps < 174 || claimed < 3 {
		t.Errorf("a stale fixture: %d claims, %d cases, %d steps, %d claims given", claims, cases, steps, claimed)
	}
}

// intlSpaces makes the three spaces V8 writes (U+00A0, U+202F, U+2009) one,
// as the fixture says to compare.
func intlSpaces(s string) string {
	return strings.NewReplacer(" ", " ", " ", " ", " ", " ").Replace(s)
}

// BasicIntl answers as V8 does every case intl-cases.json marks basic; the
// rest are the system's ICU's, which this client does not have.
func TestIntlFixture(t *testing.T) {
	root := fixture(t, "intl-cases.json")
	var intl BasicIntl
	checked, others := 0, 0
	for _, c := range root.get("cases").a {
		if !c.get("basic").boolOr(false) {
			others++
			continue
		}
		checked++
		got := intl.Format(c.get("request").String())
		want := c.get("expected")
		ok := false
		switch {
		case want.isString():
			ok = intlSpaces(got) == intlSpaces(want.s)
		case want.isArray():
			g, parsed := parseJSON(got, false)
			ok = parsed && g.isArray() && g.size() == want.size()
			for i := 0; ok && i < want.size(); i++ {
				ok = g.at(i).get("type").text() == want.at(i).get("type").text() && intlSpaces(g.at(i).get("value").text()) == intlSpaces(want.at(i).get("value").text())
			}
		default:
			g, parsed := parseJSON(got, false)
			ok = parsed && g.isObject()
			for _, m := range want.o {
				ok = ok && g.get(m.key).String() == m.val.String()
			}
		}
		if !ok {
			t.Errorf("%s → %q, want %s", c.get("request"), got, want)
		}
	}
	if checked <= 100 {
		t.Errorf("%d cases", checked)
	}
	t.Logf("%d basic cases; %d are ICU's only", checked, others)
}
