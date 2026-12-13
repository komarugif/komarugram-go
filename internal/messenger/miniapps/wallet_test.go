// SPDX-License-Identifier: Unlicense OR MIT

package miniapps

import (
	"net/url"
	"strings"
	"testing"

	"komarugram/internal/messenger/model"
	"komarugram/pkg/miniapp"
)

// The connect link a page of the Mini Apps browser opens: every form the
// clients know, the ask inside validated the way tdesktop's
// ParseTonConnectLink and webk's tonConnectWire do.

// connectAsk is fragment.com's own: its manifest, its id, a proof.
const connectAsk = `{"manifestUrl":"https://fragment.com/tonconnect-manifest.json","items":[{"name":"ton_addr"},{"name":"ton_proof","payload":"tc-login:1:2:3"}]}`

// connectQuery is the ask as a link's query.
var connectQuery = "v=2&id=" + strings.Repeat("ab", 32) +
	"&r=" + escape(connectAsk) + "&ret=" + escape("https://fragment.com/connected") + "&trace_id=0123abcd-12ab-34cd-56ef-0123456789ab"

// escape percent-encodes what a query's value must not carry raw.
func escape(v string) string {
	const hex = "0123456789ABCDEF"
	out := make([]byte, 0, len(v))
	for i := 0; i < len(v); i++ {
		c := v[i]
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' ||
			c == '-' || c == '_' || c == '.' || c == '~' {
			out = append(out, c)
			continue
		}
		out = append(out, '%', hex[c>>4], hex[c&0xf])
	}
	return string(out)
}

func TestWalletConnectLinkOf(t *testing.T) {
	for _, form := range []struct {
		name string
		url  string
	}{
		{"tc", "tc://connect?" + connectQuery},
		{"ton", "ton://connect?" + connectQuery},
		{"tg", "tg://ton-connect?" + connectQuery},
		{"webk", "tc://tonconnect?" + connectQuery},
		{"t.me", "https://t.me/sendgrams?startapp=tonconnect-" + squeeze(connectQuery)},
		{"tg resolve", "tg://resolve?domain=sendgrams&startapp=tonconnect-" + squeeze(connectQuery)},
		{"tg sendgrams", "tg://sendgrams?startapp=tonconnect-" + squeeze(connectQuery)},
		{"t.me direct", "https://t.me/sendgrams?v=2&id=" + strings.Repeat("ab", 32) + "&r=" + escape(connectAsk) + "&ret=" + escape("https://fragment.com/connected") + "&trace_id=0123abcd-12ab-34cd-56ef-0123456789ab"},
		{"tg direct", "tg://sendgrams?v=2&id=" + strings.Repeat("ab", 32) + "&r=" + escape(connectAsk) + "&ret=" + escape("https://fragment.com/connected") + "&trace_id=0123abcd-12ab-34cd-56ef-0123456789ab"},
	} {
		link, ret, ok := walletConnectLinkOf(form.url)
		if !ok {
			t.Fatalf("%s: the link was not a connect", form.name)
		}
		if link.DappClientID != strings.Repeat("ab", 32) {
			t.Errorf("%s: client id %q", form.name, link.DappClientID)
		}
		if link.ManifestURL != "https://fragment.com/tonconnect-manifest.json" {
			t.Errorf("%s: manifest %q", form.name, link.ManifestURL)
		}
		if link.ProofPayload != "tc-login:1:2:3" {
			t.Errorf("%s: proof %q", form.name, link.ProofPayload)
		}
		if link.TraceID != "0123abcd-12ab-34cd-56ef-0123456789ab" {
			t.Errorf("%s: trace %q", form.name, link.TraceID)
		}
		if ret != "https://fragment.com/connected" {
			t.Errorf("%s: ret %q", form.name, ret)
		}
	}
}

// squeeze is the start parameter's own form, as the TON Connect SDK
// writes it: every value percent-encoded with all but letters and digits
// escaped, then "--" for "%", "__" for "=", "-" for "&".
func squeeze(query string) string {
	values, err := url.ParseQuery(query)
	if err != nil {
		panic(err)
	}
	const hex = "0123456789ABCDEF"
	strict := func(v string) string {
		out := make([]byte, 0, len(v))
		for i := 0; i < len(v); i++ {
			c := v[i]
			if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' {
				out = append(out, c)
				continue
			}
			out = append(out, '%', hex[c>>4], hex[c&0xf])
		}
		return string(out)
	}
	var parts []string
	for _, key := range []string{"v", "id", "r", "ret", "trace_id"} {
		for _, v := range values[key] {
			parts = append(parts, key+"__"+strict(v))
		}
	}
	return strings.ReplaceAll(strings.Join(parts, "-"), "%", "--")
}

func TestWalletConnectLinkOfRefuses(t *testing.T) {
	for _, link := range []string{
		"https://fragment.com/",                           // a page, not a link
		"tc://connect?v=1&id=" + strings.Repeat("ab", 32), // the protocol's other version
		"tc://connect?v=2",                                // no ask
		"tc://connect?v=2&id=short&r=" + escape(connectAsk),
		"tc://connect?v=2&id=" + strings.Repeat("ab", 32) + "&r=" + escape(`{"manifestUrl":"http://fragment.com/tonconnect-manifest.json","items":[{"name":"ton_addr"}]}`),                      // the manifest is not https
		"tc://connect?v=2&id=" + strings.Repeat("ab", 32) + "&r=" + escape(`{"manifestUrl":"https://fragment.com/tonconnect-manifest.json","items":[{"name":"ton_proof","payload":"x"}]}`),      // no address asked
		"tc://connect?v=2&id=" + strings.Repeat("ab", 32) + "&r=" + escape(`{"manifestUrl":"https://fragment.com/tonconnect-manifest.json","items":[{"name":"ton_addr"},{"name":"ton_addr"}]}`), // twice
		"tc://transfer/Ef0x8-lZ_l ets forget it", // the wallet's transfer link, not a connect
		"t.me/sendgrams?to=@user",                // a transfer, not a connect
	} {
		if _, _, ok := walletConnectLinkOf(link); ok {
			t.Errorf("took %q for a connect", link)
		}
	}
}

// The link fragment.com asked to have opened in a new window, as its page
// built it live: the squeeze form, and ret naming "back" rather than a
// place to return to.
func TestWalletConnectLinkOfFragmentLive(t *testing.T) {
	link, ret, ok := walletConnectLinkOf("https://t.me/sendgrams?startapp=tonconnect-v__2-id__8e815e3ba8b7f69ee6d44391391742148f19b079670a2c9d8919015c12809b5a-trace--5Fid__01a24183--2D096c--2D74d7--2Dbff3--2D742c4e12328f-r__--7B--22manifestUrl--22--3A--22https--3A--2F--2Ffragment--2Ecom--2Ftonconnect--2Dmanifest--2Ejson--22--2C--22items--22--3A--5B--7B--22name--22--3A--22ton--5Faddr--22--7D--2C--7B--22name--22--3A--22ton--5Fproof--22--2C--22payload--22--3A--22f07c4d74dbc13d8e23--22--7D--5D--7D-ret__back")
	if !ok {
		t.Fatal("the live link was not a connect")
	}
	if link.DappClientID != "8e815e3ba8b7f69ee6d44391391742148f19b079670a2c9d8919015c12809b5a" {
		t.Errorf("client id %q", link.DappClientID)
	}
	if link.ManifestURL != "https://fragment.com/tonconnect-manifest.json" {
		t.Errorf("manifest %q", link.ManifestURL)
	}
	if link.ProofPayload != "f07c4d74dbc13d8e23" {
		t.Errorf("proof %q", link.ProofPayload)
	}
	if link.TraceID != "01a24183-096c-74d7-bff3-742c4e12328f" {
		t.Errorf("trace %q", link.TraceID)
	}
	if ret != "" {
		t.Errorf("return %q, want none (back)", ret)
	}
}

func TestWalletConnectRetTarget(t *testing.T) {
	for _, ret := range []struct {
		raw  string
		want string
	}{
		{"https://fragment.com/connected", "https://fragment.com/connected"},
		{"back", ""},
		{"none", ""},
		{"javascript:alert(1)", ""},
		{"http://fragment.com/", ""},
		{"https://user@fragment.com/", ""},
		{"", ""},
	} {
		if got := retTarget(ret.raw); got != ret.want {
			t.Errorf("ret %q: %q, want %q", ret.raw, got, ret.want)
		}
	}
}

// The page of a trusted site opens a dApp's connect link: the runner serves
// it — the session the store opens, the ask the user confirms with the
// account's password, and the page returned where the link named.
func TestRunnerWalletConnect(t *testing.T) {
	h := newHarness(t)
	h.site.homepage = "https://fragment.com"
	h.store.connectPrompt = model.WalletConnectPrompt{
		Dapp: "Fragment", Domain: "fragment.com",
		Address: "0QDVFpbPruKp0vUAhGl9TtYsj5T1q9KfEhy84ebLMNCypC2Z",
	}
	h.connectReply = func(ask WalletConnect, answer func(WalletConnectAnswer)) {
		if ask.Dapp != "Fragment" || ask.Domain != "fragment.com" || !ask.Proof {
			t.Errorf("asked to confirm %+v", ask.WalletConnectPrompt)
		}
		if ask.Ret != "https://fragment.com/connected" {
			t.Errorf("asked to return to %q", ask.Ret)
		}
		answer(WalletConnectAnswer{Allow: true, Password: []byte("the account's password")})
	}
	h.r.OpenSite("https://fragment.com/username/some", "acc")
	h.wait("the site to open", func() bool { h.mu.Lock(); defer h.mu.Unlock(); return h.siteURL != "" })

	// The page opens the dApp's connect link.
	h.site.mu.Lock()
	h.site.navs = append(h.site.navs, "tc://connect?"+connectQuery)
	h.site.mu.Unlock()

	h.wait("the connect to end", func() bool { h.mu.Lock(); defer h.mu.Unlock(); return len(h.walletConnected) == 1 })
	h.wait("the page to be returned", func() bool {
		h.site.mu.Lock()
		defer h.site.mu.Unlock()
		return len(h.site.movedTo) == 1
	})
	h.store.connectMu.Lock()
	asked, answers := len(h.store.connectAsked), append([]string(nil), h.store.connectAnswers...)
	h.store.connectMu.Unlock()
	if asked != 1 || len(answers) != 1 || answers[0] != "the account's password" {
		t.Errorf("the store was asked %d times, answered %v", asked, answers)
	}
	h.site.mu.Lock()
	movedTo := append([]string(nil), h.site.movedTo...)
	h.site.mu.Unlock()
	if len(movedTo) != 1 || movedTo[0] != "https://fragment.com/connected" {
		t.Errorf("the page was returned to %v", movedTo)
	}
	h.mu.Lock()
	done := h.walletConnected[0]
	h.mu.Unlock()
	if done.dapp != "Fragment" || done.err != nil {
		t.Errorf("the connect ended %q, %v", done.dapp, done.err)
	}
}

// The page that carries the Telegram widget asks to open the deep link of
// the dApp's connect: the connect is served, and the link is not asked
// about.
func TestRunnerWalletConnectLinkAsk(t *testing.T) {
	h := newHarness(t)
	h.site.homepage = "https://t.me"
	h.store.connectPrompt = model.WalletConnectPrompt{Dapp: "Fragment", Domain: "fragment.com"}
	h.connectReply = func(ask WalletConnect, answer func(WalletConnectAnswer)) {
		answer(WalletConnectAnswer{Allow: true, Password: []byte("the account's password")})
	}
	h.r.OpenSite("https://t.me/sendgrams", "acc")
	h.wait("the site to open", func() bool { h.mu.Lock(); defer h.mu.Unlock(); return h.siteURL != "" })

	// The page asks to open the wallet's deep link with the connect in it.
	h.site.mu.Lock()
	h.site.events = append(h.site.events, miniapp.Event{Type: "web_app_open_tg_link", Data: `{"path_full":"/sendgrams?startapp=tonconnect-` + squeeze(connectQuery) + `"}`})
	h.site.mu.Unlock()

	h.wait("the connect to end", func() bool { h.mu.Lock(); defer h.mu.Unlock(); return len(h.walletConnected) == 1 })
	h.mu.Lock()
	links := append([]string(nil), h.links...)
	h.mu.Unlock()
	if len(links) != 0 {
		t.Errorf("asked to open %v on top of the connect", links)
	}
}

// Refusing the connect sends nothing and still returns the page: the dApp
// hears of nothing, and the user is back where they were.
func TestRunnerWalletConnectRefused(t *testing.T) {
	h := newHarness(t)
	h.site.homepage = "https://fragment.com"
	h.store.connectPrompt = model.WalletConnectPrompt{Dapp: "Fragment", Domain: "fragment.com"}
	h.r.OpenSite("https://fragment.com/", "acc")
	h.wait("the site to open", func() bool { h.mu.Lock(); defer h.mu.Unlock(); return h.siteURL != "" })

	h.site.mu.Lock()
	h.site.navs = append(h.site.navs, "https://t.me/sendgrams?startapp=tonconnect-"+squeeze(connectQuery))
	h.site.mu.Unlock()

	h.wait("the ask to come", func() bool { h.mu.Lock(); defer h.mu.Unlock(); return len(h.connects) == 1 })
	// The harness answers nothing, as the user closing the window would not.
	h.wait("the page to be left alone", func() bool { h.mu.Lock(); defer h.mu.Unlock(); return len(h.failed) == 0 && len(h.connects) == 1 })
	h.store.connectMu.Lock()
	answers := len(h.store.connectAnswers)
	h.store.connectMu.Unlock()
	if answers != 0 {
		t.Errorf("the refusal answered %d times", answers)
	}
}

// The page that asked for the connect dies with its window: the session
// the server held is closed, and the ask is told of — the window asking of
// the user closes with the word, nothing asked of a page that is gone.
func TestRunnerWalletConnectPageGone(t *testing.T) {
	h := newHarness(t)
	h.site.homepage = "https://fragment.com"
	h.store.connectPrompt = model.WalletConnectPrompt{Dapp: "Fragment", Domain: "fragment.com"}
	h.r.OpenSite("https://fragment.com/", "acc")
	h.wait("the site to open", func() bool { h.mu.Lock(); defer h.mu.Unlock(); return h.siteURL != "" })

	// The page asks to connect; the user is yet to answer.
	h.site.mu.Lock()
	h.site.navs = append(h.site.navs, "https://t.me/sendgrams?startapp=tonconnect-"+squeeze(connectQuery))
	h.site.mu.Unlock()
	h.wait("the ask to come", func() bool { h.mu.Lock(); defer h.mu.Unlock(); return len(h.connects) == 1 })

	// The page's window dies.
	h.site.Close()

	h.wait("the session to be closed", func() bool {
		h.store.connectMu.Lock()
		defer h.store.connectMu.Unlock()
		return len(h.store.connectDeclined) == 1
	})
	h.wait("the ask to be told of", func() bool { h.mu.Lock(); defer h.mu.Unlock(); return len(h.walletConnected) == 1 })
	h.mu.Lock()
	done := h.walletConnected[0]
	h.mu.Unlock()
	if done.dapp != "Fragment" || done.err == nil {
		t.Errorf("the connect ended %q, %v; want the page gone", done.dapp, done.err)
	}
	h.store.connectMu.Lock()
	answers := len(h.store.connectAnswers)
	h.store.connectMu.Unlock()
	if answers != 0 {
		t.Errorf("the dead page's connect answered %d times", answers)
	}
}

// Refusing the connect in the window closes the session the server held —
// the dApp is not left waiting — and still sends nothing of the wallet.
func TestRunnerWalletConnectDeclined(t *testing.T) {
	h := newHarness(t)
	h.site.homepage = "https://fragment.com"
	h.store.connectPrompt = model.WalletConnectPrompt{Dapp: "Fragment", Domain: "fragment.com"}
	h.connectReply = func(ask WalletConnect, answer func(WalletConnectAnswer)) {
		answer(WalletConnectAnswer{Allow: false})
	}
	h.r.OpenSite("https://fragment.com/", "acc")
	h.wait("the site to open", func() bool { h.mu.Lock(); defer h.mu.Unlock(); return h.siteURL != "" })

	h.site.mu.Lock()
	h.site.navs = append(h.site.navs, "https://t.me/sendgrams?startapp=tonconnect-"+squeeze(connectQuery))
	h.site.mu.Unlock()

	h.wait("the ask to come", func() bool { h.mu.Lock(); defer h.mu.Unlock(); return len(h.connects) == 1 })
	h.wait("the session to be closed", func() bool {
		h.store.connectMu.Lock()
		defer h.store.connectMu.Unlock()
		return len(h.store.connectDeclined) == 1
	})
	h.store.connectMu.Lock()
	declined, answers := append([]string(nil), h.store.connectDeclined...), len(h.store.connectAnswers)
	h.store.connectMu.Unlock()
	if len(declined) != 1 || declined[0] != "Fragment" {
		t.Errorf("declined %v", declined)
	}
	if answers != 0 {
		t.Errorf("the refusal answered %d times", answers)
	}
}

// The page asks to open a link in a new window, as WebView2 turns every
// window.open into: a connect in it is served, a link of the site's own is
// asked of the user.
func TestRunnerWalletWindowAsks(t *testing.T) {
	h := newHarness(t)
	h.site.homepage = "https://fragment.com"
	h.store.connectPrompt = model.WalletConnectPrompt{Dapp: "Fragment", Domain: "fragment.com"}
	h.connectReply = func(ask WalletConnect, answer func(WalletConnectAnswer)) {
		answer(WalletConnectAnswer{Allow: true, Password: []byte("the account's password")})
	}
	h.r.OpenSite("https://fragment.com/", "acc")
	h.wait("the site to open", func() bool { h.mu.Lock(); defer h.mu.Unlock(); return h.siteURL != "" })

	h.site.ask("https://t.me/sendgrams?v=2&id=" + strings.Repeat("ab", 32) + "&r=" + escape(connectAsk) + "&ret=" + escape("https://fragment.com/connected") + "&trace_id=0123abcd-12ab-34cd-56ef-0123456789ab")
	h.site.ask("https://example.org/page")

	h.wait("the connect to end", func() bool { h.mu.Lock(); defer h.mu.Unlock(); return len(h.walletConnected) == 1 })
	h.wait("the other link to be asked of the user", func() bool { h.mu.Lock(); defer h.mu.Unlock(); return len(h.links) == 1 })
	h.mu.Lock()
	links := append([]string(nil), h.links...)
	h.mu.Unlock()
	if len(links) != 1 || links[0] != "https://example.org/page" {
		t.Errorf("asked to open %v", links)
	}
}
