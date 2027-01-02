// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"image"
	"strings"
	"sync"

	"gio-mw/token"
	"gio-mw/wdk"

	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/paint"
	"gioui.org/widget"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/miniapps"
	"komarugram/pkg/miniapp"
)

// siteHost is the webview a site open beside the feed is shown in. It is
// what the news feed's site panel drives, and the tests of it a stand-in
// stands for.
type siteHost interface {
	Navigate(url string)
	Back()
	Forward()
	Reload()
	State() miniapp.EmbedState
	SetBounds(rect image.Rectangle)
	SetVisible(on bool)
	Ready() bool
	Err() error
	Close()
	Done() <-chan struct{}
}

// siteView is a site open beside the news feed, in the place of the
// discussion panel: a webview hosted in the window's own, on the platforms
// that have one, under a header of the discussion's own kind: a close
// button, the page's controls and its address. The webview comes up on its
// own thread, which talks to the window's: the panel opens at once, and
// the site appears in it once the webview is there.
type siteView struct {
	// mu holds what the webview's launch and its page tell from their own
	// threads: the host, its state, its failure, and whether the launch is
	// on its way; closed is set by closeSite, so the launch's goroutine
	// ends what it brought up. The toolbar's clicks and its address field
	// are the frame's own.
	mu       sync.Mutex
	host     siteHost
	page     miniapp.EmbedState
	err      error
	failed   bool
	closed   bool
	starting bool
	// url is the page the panel is on, as far as it knows: what a link
	// asked while the webview was not up yet, too.
	url string
	// rect is where the webview was last placed, in the window's client
	// area, and placed whether it is shown: an overlay over the panel
	// hides the webview, and it comes back where it was.
	rect    image.Rectangle
	visible bool
	// back, forward and reload are the page's controls in the panel's
	// header, and address the field of its address.
	back, forward, reload surface
	address               widget.Editor
	// editing is set while the address field holds what the user is
	// writing, and not the page's own address: theirs is kept until its
	// ask is sent or it is erased back.
	editing bool
}

// siteHostTitle names the site link, as the panel's header does.
func siteHostTitle(link string) string {
	if host, ok := miniapps.SiteHost(link); ok {
		return host
	}
	return link
}

// state is where the webview's page was last, as its navigation told.
func (s *siteView) state() miniapp.EmbedState {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.page
}

// openSite opens link beside the feed, hosted in the window's own webview.
// It reports false when the site cannot be hosted there — the window has
// no native view to host it in, or the platform has none — and the caller
// opens it the other way it does. The webview is brought up on its own;
// the panel opens at once, and the site appears in it once it is there.
func (p *newsPage) openSite(a *App, link string) bool {
	if !p.wide || a.nativeView == 0 || !miniapp.Embedded() {
		return false
	}
	if site := p.site; site != nil {
		// The panel is open: its page moves to the site of the link.
		site.mu.Lock()
		site.url = link
		host, starting, failed := site.host, site.starting, site.failed
		site.mu.Unlock()
		// The page moved on its own: the address follows it, whatever
		// was being written.
		site.editing = false
		switch {
		case host != nil && host.Err() != nil:
			p.closeSite()
		case host != nil:
			host.Navigate(link)
		case starting:
			// Brought up on its way already; the link becomes its page.
		case failed:
			// The webview never came up: the site starts over.
			p.closeSite()
		}
	}
	if p.site == nil {
		site := &siteView{url: link, starting: true}
		site.address.SingleLine = true
		site.address.Submit = true
		site.page = miniapp.EmbedState{URL: link}
		p.site = site
		view := a.nativeView
		go func() {
			// The webview's thread talks to the window's while it comes
			// up: the window keeps handling events, and the site shows
			// in the panel once it is there.
			defer crash.Recover("open site", func(e *crash.Panic) {
				site.mu.Lock()
				site.starting, site.failed, site.err = false, true, e
				site.mu.Unlock()
				a.window.Invalidate()
			})
			host, err := miniapp.OpenEmbedded(context.Background(), miniapps.Root(), link, view, image.Rectangle{}, func(page miniapp.EmbedState) {
				// The webview's own thread: what it tells is kept, and
				// the frame reads it as it draws the panel.
				site.mu.Lock()
				site.page = page
				site.mu.Unlock()
				a.window.Invalidate()
			})
			site.mu.Lock()
			site.starting = false
			keep := err == nil && !site.closed && site.host == nil
			if err != nil {
				site.failed, site.err = true, err
			} else if keep {
				site.host = host
			}
			// A link was clicked while the webview came up.
			want := site.url
			site.mu.Unlock()
			if !keep && host != nil {
				host.Close()
			} else if keep && want != link {
				host.Navigate(want)
			}
			a.window.Invalidate()
		}()
	}
	p.sidePost = nil
	if a.thread != nil && a.thread.news {
		a.closeComments()
	}
	p.panelOpen = true
	a.window.Invalidate()
	return true
}

// closeSite ends the site beside the feed: its webview and its page go,
// also while the webview is still coming up.
func (p *newsPage) closeSite() {
	if p.site == nil {
		return
	}
	site := p.site
	p.site = nil
	site.mu.Lock()
	site.closed = true
	host := site.host
	site.mu.Unlock()
	if host != nil {
		host.Close()
	}
}

// hideSite hides the webview of the site beside the feed, without closing
// its page: the feed is not the page shown, or an overlay would draw over
// the panel, and nothing the window draws can cover the webview.
func (p *newsPage) hideSite() {
	if p.site == nil {
		return
	}
	p.site.visible = false
	p.site.mu.Lock()
	host := p.site.host
	p.site.mu.Unlock()
	if host != nil {
		host.SetVisible(false)
	}
}

// layoutSite draws the panel of the site open beside the feed — a header
// like the discussion's own, with the close button, the page's controls
// and its address — and tells the webview where its place is, in the
// window itself.
func (p *newsPage) layoutSite(gtx layout.Context, a *App, area image.Rectangle) layout.Dimensions {
	l := a.catalog()
	sc := scheme(gtx)
	site := p.site
	header := gtx.Dp(chatHeaderSize)
	width := gtx.Constraints.Max.X
	fillWindowSurface(gtx, sc.Surface.Color, image.Pt(width, header))

	site.mu.Lock()
	host := site.host
	starting := site.starting
	failure := site.err
	site.mu.Unlock()
	if host != nil {
		failure = host.Err()
	}
	page := site.state()
	ready := host != nil && host.Ready()

	// The input of the toolbar first: the page's controls, and the
	// address that moves the page itself.
	if ready {
		if page.CanBack && site.back.Clicked(gtx) {
			host.Back()
		}
		if page.CanForward && site.forward.Clicked(gtx) {
			host.Forward()
		}
		if site.reload.Clicked(gtx) {
			host.Reload()
		}
	}
	for {
		ev, ok := site.address.Update(gtx)
		if !ok {
			break
		}
		switch ev.(type) {
		case widget.ChangeEvent:
			// What the user writes is not the page's address: it is kept
			// until its ask is sent or it is erased back.
			site.editing = site.address.Text() != page.URL
		case widget.SubmitEvent:
			if target, ok := safeURL(strings.TrimSpace(site.address.Text())); ok {
				site.mu.Lock()
				site.url = target
				host := site.host
				site.mu.Unlock()
				if host != nil {
					host.Navigate(target)
				}
			}
			// Its ask sent, the address follows the page again.
			site.editing = false
			gtx.Execute(key.FocusCmd{})
		}
	}
	// The address follows the page, unless the user is writing one.
	if !site.editing && site.address.Text() != page.URL {
		site.address.SetText(page.URL)
	}

	// The close button, then the page's controls, then the address.
	x := gtx.Dp(8)
	offset(gtx, image.Pt(x, (header-gtx.Dp(48))/2), func(gtx layout.Context) layout.Dimensions {
		return navigationButton(gtx, &p.panelClose, iconClose, l.T("audio.close"))
	})
	x += gtx.Dp(48)
	for _, control := range []struct {
		click   *surface
		icon    wdk.IconWidget
		title   string
		enabled bool
	}{
		{&site.back, iconBack, l.T("news.site_back"), ready && page.CanBack},
		{&site.forward, iconAhead, l.T("news.site_forward"), ready && page.CanForward},
		{&site.reload, iconRefresh, l.T("news.site_reload"), ready},
	} {
		offset(gtx, image.Pt(x, (header-gtx.Dp(48))/2), func(gtx layout.Context) layout.Dimensions {
			return siteControlButton(gtx, control.click, control.icon, control.title, control.enabled)
		})
		x += gtx.Dp(48)
	}
	// The address field stands off the page's controls, at the header's
	// own margin.
	x += gtx.Dp(8)
	addr := image.Pt(max(width-x-gtx.Dp(8), 0), header)
	offset(gtx, image.Pt(x, 0), func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints = layout.Exact(addr)
		return siteAddressField(gtx, &site.address, l.T("news.site_address"))
	})

	// The webview covers the panel below the header, over the animation
	// of the panel's opening: it follows the area the panel is at.
	body := image.Rect(area.Min.X, header, area.Max.X, area.Max.Y)
	offset(gtx, image.Pt(0, header), func(gtx layout.Context) layout.Dimensions {
		fillRect(gtx, sc.SurfaceContainerLow, gtx.Constraints.Max)
		if !ready {
			return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				if failure != nil {
					return label(gtx, l.T("news.site_unavailable"), token.TypestyleBodyMedium, sc.SurfaceVariant.OnColor, 1)
				}
				if starting || host == nil {
					return label(gtx, l.T("forum.loading"), token.TypestyleBodyMedium, sc.SurfaceVariant.OnColor, 1)
				}
				return layout.Dimensions{}
			})
		}
		return layout.Dimensions{Size: gtx.Constraints.Max}
	})
	p.placeSite(a, body)
	return layout.Dimensions{Size: gtx.Constraints.Max}
}

// siteControlButton is one of the panel's page controls: the navigation
// button, or its icon alone, in a muted color, where there is no page the
// control would go to.
func siteControlButton(gtx layout.Context, s *surface, icon wdk.IconWidget, title string, enabled bool) layout.Dimensions {
	if enabled {
		return navigationButton(gtx, s, icon, title)
	}
	sc := scheme(gtx)
	content := sc.SurfaceVariant.OnColor.SetOpacity(token.OpacityLevel3)
	size := image.Pt(gtx.Dp(48), gtx.Dp(48))
	gtx.Constraints = layout.Exact(size)
	return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints = layout.Exact(image.Pt(gtx.Dp(24), gtx.Dp(24)))
		return icon(gtx, content)
	})
}

// siteAddressField draws the panel's address field: a pill with the link
// icon and the page's address, as the search over a chat's header has its
// own.
func siteAddressField(gtx layout.Context, field *widget.Editor, hint string) layout.Dimensions {
	sc := scheme(gtx)
	theme := wdk.GetMaterialTheme(gtx)
	size := gtx.Constraints.Max
	height := gtx.Dp(40)
	top := (size.Y - height) / 2
	offset(gtx, image.Pt(0, top), func(gtx layout.Context) layout.Dimensions {
		fillRounded(gtx, sc.SurfaceContainerHigh, image.Pt(size.X, height), height/2)
		return layout.Dimensions{}
	})
	px := gtx.Dp(20)
	offset(gtx, image.Pt(gtx.Dp(12), (size.Y-px)/2), func(gtx layout.Context) layout.Dimensions {
		return exact(gtx, image.Pt(px, px), func(gtx layout.Context) layout.Dimensions {
			return iconLink(gtx, sc.SurfaceVariant.OnColor)
		})
	})
	style := theme.Typescale[token.TypestyleBodyLarge]
	field.LineHeight = style.LineHeight
	field.Label = hint
	textX := gtx.Dp(12) + px + gtx.Dp(10)
	line := gtx.Sp(style.LineHeight)
	fieldGtx := gtx
	fieldGtx.Constraints = layout.Exact(image.Pt(max(size.X-textX-gtx.Dp(12), 0), line))
	offset(fieldGtx, image.Pt(textX, (size.Y-line)/2), func(gtx layout.Context) layout.Dimensions {
		if field.Len() == 0 {
			label(gtx, hint, token.TypestyleBodyLarge, sc.SurfaceVariant.OnColor, 1)
		}
		color := op.Record(gtx.Ops)
		paint.ColorOp{Color: sc.Surface.OnColor.AsNRGBA()}.Add(gtx.Ops)
		text := color.Stop()
		color = op.Record(gtx.Ops)
		paint.ColorOp{Color: sc.Primary.Color.SetOpacity(token.OpacityLevel3).AsNRGBA()}.Add(gtx.Ops)
		selection := color.Stop()
		return field.Layout(gtx, theme.TextShaper, style.AsRegularFont(), style.Size, text, selection)
	})
	return layout.Dimensions{Size: size}
}

// placeSite places the webview of the site over rect, in the coordinates of
// the page, and hides it while an overlay would draw over the panel: the
// webview is a window of its own inside the application's, covered by
// nothing the application draws.
func (p *newsPage) placeSite(a *App, body image.Rectangle) {
	rect := body.Add(a.pageOrigin).Add(image.Pt(0, a.nativeCaption))
	site := p.site
	site.mu.Lock()
	host := site.host
	site.mu.Unlock()
	// A frame may precede the asynchronous launch. Only remember what
	// has actually been sent to the host.
	if host == nil {
		return
	}
	if site.rect != rect {
		site.rect = rect
		host.SetBounds(rect)
	}
	// The overlays drawn over the whole window hide the webview: the
	// preview, the settings, the hidden channels and the language picker
	// over them and the interests of the feed, which cover the panel too,
	// as the dialog that sends a gift does. The feed's own
	// menus are clipped to the feed column and cannot reach the panel —
	// they leave the webview alone.
	visible := p.panelOpen && a.secrets.screen == "" && !p.preview.active && a.roundLayer.opacity == 0 && !a.dialogOver() && !a.chatDialogShown() &&
		!p.settings.Shown() && !p.hidden.modal.Shown() && !p.interests.modal.Shown() && !p.translateDraft.picker.Shown() && !a.translate.get.modal.Shown()
	if site.visible != visible {
		site.visible = visible
		host.SetVisible(visible)
	}
}

// openNewsSite opens link beside the news feed when the feed's own site
// panel is on, the feed is the page shown and the window can host a
// webview of its own; it reports false otherwise, leaving the link to open
// the way it does elsewhere.
func (a *App) openNewsSite(link string) bool {
	if !a.preferences.NewsBrowser() || a.section.kind != sectionNews || !a.news.wide || a.nativeView == 0 || !miniapp.Embedded() {
		return false
	}
	if ok, known := miniapp.EmbeddedRuntime(); !known || !ok {
		return false
	}
	return a.news.openSite(a, link)
}

// searchSiteRuntime starts looking for the webview the site panel needs,
// once, as the feed is first shown — not as its settings are opened: the
// setting is offered only where the machine can host the panel, and by
// the time the settings can be opened the answer is known.
func (p *newsPage) searchSiteRuntime() {
	if p.runtimeSearched {
		return
	}
	p.runtimeSearched = true
	miniapp.EmbeddedRuntimeSearch()
}

// newsSiteSupported reports whether the feed's own site panel can be
// shown in this window, as its setting is offered only where it can: the
// machine needs a webview to run it, and the window a native view of its
// own to place it in — a Wayland window has none, and nothing of the
// panel can be hosted in it. known says whether the webview was looked
// for yet, and EmbeddedRuntimeSearch starts the search.
func newsSiteSupported(a *App) bool {
	if !miniapp.Embedded() || a.nativeView == 0 {
		return false
	}
	ok, known := miniapp.EmbeddedRuntime()
	return known && ok
}
