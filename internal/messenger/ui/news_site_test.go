// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"gio-mw/exp/powersave"
	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/io/semantic"
	"gioui.org/layout"

	"komarugram/internal/messenger/mockstore"
	"komarugram/internal/messenger/model"
	"komarugram/pkg/miniapp"
)

// fakeSiteHost stands in for the webview of a site open beside the feed:
// what the panel asks of it is kept, to be told of.
type fakeSiteHost struct {
	mu                            sync.Mutex
	state                         miniapp.EmbedState
	ready                         bool
	bounds                        image.Rectangle
	visible                       bool
	navigated                     []string
	back, forward, reload, closed int
}

func (f *fakeSiteHost) Navigate(url string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.navigated = append(f.navigated, url)
	f.state.URL = url
}

func (f *fakeSiteHost) Back() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.back++
}

func (f *fakeSiteHost) Forward() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.forward++
}

func (f *fakeSiteHost) Reload() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reload++
}

func (f *fakeSiteHost) State() miniapp.EmbedState {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.state
}

func (f *fakeSiteHost) SetBounds(rect image.Rectangle) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.bounds = rect
}

func (f *fakeSiteHost) SetVisible(on bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.visible = on
}

func (f *fakeSiteHost) Ready() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.ready
}

func (f *fakeSiteHost) Err() error { return nil }

func (f *fakeSiteHost) Close() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.closed++
}

func (f *fakeSiteHost) Done() <-chan struct{} { return nil }

func (f *fakeSiteHost) count(what string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	switch what {
	case "back":
		return f.back
	case "forward":
		return f.forward
	case "reload":
		return f.reload
	case "closed":
		return f.closed
	}
	return 0
}

// A link of a news post goes to the feed's site panel first, then to the
// browser of the Mini Apps, then to the dialog of an external link.
func TestNewsSiteLinkRouting(t *testing.T) {
	p := newChatPage(mockstore.New(time.Now(), 0), func() {})
	var order []string
	p.openNewsSite = func(target string) bool {
		order = append(order, "panel")
		return false
	}
	p.openSite = func(target string) bool {
		order = append(order, "miniapps")
		return false
	}
	p.askLink("https://example.com/post")
	if !slices.Equal(order, []string{"panel", "miniapps"}) {
		t.Fatalf("the link did not ask the panel and then Mini Apps: %v", order)
	}
	if p.link != "https://example.com/post" {
		t.Fatalf("the link dialog did not get the link: %q", p.link)
	}
	order = nil
	p.openNewsSite = func(target string) bool {
		order = append(order, "panel")
		return true
	}
	p.askLink("https://example.com/post")
	if !slices.Equal(order, []string{"panel"}) {
		t.Fatalf("a link the panel takes still went on: %v", order)
	}
}

// NEWS_SITE_PNG saves the site panel beside the feed, once the panel was
// driven as the user drives it.
func TestNewsSitePanel(t *testing.T) {
	path := os.Getenv("NEWS_SITE_PNG")
	if path != "" {
		var err error
		if path, err = filepath.Abs(path); err != nil {
			t.Fatal(err)
		}
		t.Chdir("../../..")
	}
	h := newWalletApp(t, image.Pt(1820, 900))
	a := h.app
	a.SetFocused(true)
	a.window.Motion.SetMode(powersave.ModeOff)
	var router input.Router
	draw := func(gtx layout.Context) {
		gtx.Source = router.Source()
		a.window.Motion.Frame(gtx)
		a.Update(gtx)
		a.Layout(gtx)
		router.Frame(gtx.Ops)
	}
	frame := func() { draw(h.context()) }
	frame()
	a.openSection(h.context(), section{kind: sectionNews})
	frame()
	if a.section.kind != sectionNews {
		t.Fatalf("the News section did not open: %v", a.section)
	}
	p := &a.news
	host := &fakeSiteHost{ready: true, state: miniapp.EmbedState{URL: "https://example.com/", CanForward: true}}
	site := &siteView{url: "https://example.com/"}
	site.address.SingleLine = true
	site.address.Submit = true
	site.page = host.state
	p.site = site
	p.panelOpen = true
	// Opening the native view can take longer than the first frame.
	frame()
	site.host = host
	frame()
	if host.bounds.Empty() || !host.visible {
		t.Fatal("late webview did not receive the panel's placement")
	}
	if p.site == nil || !p.wide {
		t.Fatalf("the site panel was closed instead of shown: site=%v wide=%v", p.site != nil, p.wide)
	}
	waitFor(t, "the site panel shown", frame, func() bool { return host.visible })

	// The page's controls: forward and reload go to the webview; back,
	// which has no page behind, does nothing.
	click := func(title string, want bool) {
		t.Helper()
		frame()
		var clickable bool
		for _, node := range semanticsOf(&router).controls(semantic.Button, title) {
			if !node.Desc.Bounds.Empty() {
				clickable = true
				at := center(node.Desc.Bounds)
				router.Queue(pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: at})
				frame()
				router.Queue(pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: at})
				frame()
			}
		}
		if want && !clickable {
			t.Fatalf("missing control %q", title)
		}
		if !want && clickable {
			t.Fatalf("control %q should have nothing to do", title)
		}
	}
	l := a.catalog()
	click(l.T("news.site_back"), false)
	click(l.T("news.site_forward"), true)
	if n := host.count("forward"); n != 1 {
		t.Fatalf("the forward control did not go forward: %d", n)
	}
	click(l.T("news.site_reload"), true)
	if n := host.count("reload"); n != 1 {
		t.Fatalf("the reload control did not reload: %d", n)
	}

	// The address moves the page: what is written becomes its site.
	site.address.SetText("example.org/about")
	router.Source().Execute(key.FocusCmd{Tag: &site.address})
	frame()
	router.Queue(key.Event{Name: key.NameEnter, State: key.Press})
	frame()
	host.mu.Lock()
	navigated := slices.Clone(host.navigated)
	host.mu.Unlock()
	if !slices.Contains(navigated, "https://example.org/about") {
		t.Fatalf("the address did not open the site: %v", navigated)
	}

	// The address follows the page again once its ask was sent: the page
	// moves, and the field shows where it is, focus or not.
	site.mu.Lock()
	site.page = miniapp.EmbedState{URL: "https://example.net/", CanBack: true}
	site.mu.Unlock()
	frame()
	if text := site.address.Text(); text != "https://example.net/" {
		t.Fatalf("the address did not follow the page after its ask was sent: %q", text)
	}

	// The feed's own menu is clipped to the feed column and cannot reach
	// the panel: the webview stays where it is while it is open.
	p.menuOpen = true
	frame()
	if !host.visible {
		t.Fatal("the feed's menu hid the webview")
	}
	p.menuOpen = false
	frame()

	a.roundLayer.opacity = 1
	p.placeSite(a, host.bounds.Sub(a.pageOrigin).Sub(image.Pt(0, a.nativeCaption)))
	if host.visible {
		t.Fatal("video recording left the webview over the window")
	}
	a.roundLayer.opacity = 0
	frame()
	if !host.visible {
		t.Fatal("webview stayed hidden after video recording")
	}

	// A preview of a post covers the whole window, panel included: the
	// webview stands aside while it is shown, and comes back where it
	// was once it is dismissed.
	p.preview = holdPreview{active: true}
	frame()
	if host.visible {
		t.Fatal("the preview over the window did not hide the webview")
	}
	p.preview = holdPreview{}
	frame()
	if !host.visible {
		t.Fatal("the webview did not come back after the preview")
	}

	// So do the dialogs that send a gift.
	a.gifts.open(model.Chat{ID: 5, Kind: model.KindUser, Title: "Мама"})
	frame()
	if host.visible {
		t.Fatal("the gifts over the window did not hide the webview")
	}
	a.gifts.dismiss()
	frame()
	if !host.visible {
		t.Fatal("the webview did not come back after the gifts")
	}
	a.panel.open()
	frame()
	if host.visible {
		t.Fatal("the panel of commands did not hide the webview")
	}
	a.panel.modal.Hide()
	frame()
	if !host.visible {
		t.Fatal("the webview did not come back after the panel of commands")
	}
	a.stats.open(model.Chat{ID: 8, Kind: model.KindChannel})
	frame()
	if host.visible {
		t.Fatal("statistics did not hide the webview")
	}
	a.stats.dismiss()
	frame()
	if !host.visible {
		t.Fatal("the webview did not come back after statistics")
	}

	// The webview keeps its place over whatever the window draws on top
	// of itself: nothing the application draws can cover it, which is
	// the caveat the panel carries — a toast or a menu of the window's
	// own draws under the site, and only the page's own overlays, above,
	// hide it.
	a.toast.Show("saved")
	frame()
	if !host.visible {
		t.Fatal("a toast over the window hid the webview")
	}
	a.toast.Hide()
	frame()

	// The close button ends the site: the webview goes with the panel.
	click(l.T("audio.close"), true)
	if p.site != nil || host.count("closed") != 1 {
		t.Fatalf("closing the panel left the site open: %v", p.site)
	}
	if path != "" {
		p.site, p.panelOpen = site, true
		frame()
		h.render(path, draw)
	}
}
