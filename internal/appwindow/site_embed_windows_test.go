// SPDX-License-Identifier: Unlicense OR MIT

//go:build windows

package appwindow

import (
	"fmt"
	"image"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"gio-mw/defaults"
	"gio-mw/defaults/schemes"
	"gio-mw/token"

	"gioui.org/io/system"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"

	"komarugram/pkg/miniapp"
)

// The site panel of the news feed hosts a webview in a child window of the
// application's own, over a window whose every pixel the application draws
// itself, a frame at a time. The tests here drive the webview the way the
// panel does, against a window of this application's own: open a page,
// hide it as the window's overlays do, show it again, and check the pixels
// of the screen — the webview must be on it each time it is shown, whatever
// the window draws beneath or around it.
//
// The tests open a small topmost window for the time they run, and take
// their time, as they start the Edge WebView2 runtime; they skip in -short.

var (
	siteTestUser32 = windows.NewLazySystemDLL("user32.dll")
	siteTestGdi32  = windows.NewLazySystemDLL("gdi32.dll")

	procSiteGetWindowRect      = siteTestUser32.NewProc("GetWindowRect")
	procSiteFindWindowExW      = siteTestUser32.NewProc("FindWindowExW")
	procSiteSetProcessDPIAware = siteTestUser32.NewProc("SetProcessDPIAware")

	procSiteGetDC                  = siteTestUser32.NewProc("GetDC")
	procSiteReleaseDC              = siteTestUser32.NewProc("ReleaseDC")
	procSiteCreateCompatibleDC     = siteTestGdi32.NewProc("CreateCompatibleDC")
	procSiteCreateCompatibleBitmap = siteTestGdi32.NewProc("CreateCompatibleBitmap")
	procSiteSelectObject           = siteTestGdi32.NewProc("SelectObject")
	procSiteBitBlt                 = siteTestGdi32.NewProc("BitBlt")
	procSiteGetDIBits              = siteTestGdi32.NewProc("GetDIBits")
	procSiteDeleteDC               = siteTestGdi32.NewProc("DeleteDC")
	procSiteDeleteObject           = siteTestGdi32.NewProc("DeleteObject")
)

// siteTestBMI is BITMAPINFOHEADER of a top-down 32-bit image.
type siteTestBMI struct {
	Size          uint32
	Width         int32
	Height        int32
	Planes        uint16
	BitCount      uint16
	Compression   uint32
	SizeImage     uint32
	XPelsPerMeter int32
	YPelsPerMeter int32
	ClrUsed       uint32
	ClrImportant  uint32
}

// siteTestContent is a window of the application's own drawn over with one
// color, a frame at a time, that hosts a webview of its own once the window
// is told of: the panel of the news feed's site in miniature.
type siteTestContent struct {
	url    string
	window *Window

	mu      sync.Mutex
	view    uintptr
	caption int
	embed   *miniapp.Embed
	err     error
	opened  bool
	// overlay stands for what the window draws over the webview: while it
	// is on, the webview is hidden, as the overlays of the window hide it.
	overlay atomic.Bool
	// quiet stops the frames: the window presents nothing while it is on.
	quiet atomic.Bool
	// frames is how many frames to present: one, for a single frame drawn
	// over the window, as an overlay appearing does.
	frames atomic.Int32
	// placed is closed once the webview is placed and shown by a frame.
	placed   sync.Once
	placedCh chan struct{}
	// rect and visible are what the webview was last placed as, changed
	// when they change, as the panel places its webview.
	rect  image.Rectangle
	shown bool
	theme *token.Theme
}

func (c *siteTestContent) Theme(gtx layout.Context) *token.Theme {
	if c.theme == nil {
		c.theme = defaults.NewTheme(gtx, schemes.SchemeBaselineDark())
	}
	return c.theme
}

func (c *siteTestContent) Update(gtx layout.Context) {}

func (c *siteTestContent) Layout(gtx layout.Context) {
	// The window draws over every pixel of itself, a frame at a time: the
	// webview must cover it regardless.
	size := gtx.Constraints.Max
	paint.FillShape(gtx.Ops, c.Theme(gtx).Scheme.Surface.Color.AsNRGBA(), clip.Rect{Max: size}.Op())

	c.mu.Lock()
	view, caption, embed := c.view, c.caption, c.embed
	c.mu.Unlock()
	if view != 0 && embed != nil {
		// The webview is placed over a part of the window, in the client
		// area of it, and hidden while the overlay is shown — told of
		// only when its place or its showing change, as the panel places
		// its own.
		body := image.Rect(40, 40, size.X-40, size.Y-40).Add(image.Pt(0, caption))
		if c.rect != body {
			c.rect = body
			embed.SetBounds(body)
		}
		if shown := !c.overlay.Load(); shown != c.shown {
			c.shown = shown
			embed.SetVisible(shown)
		}
		c.placed.Do(func() { close(c.placedCh) })
	}
	// A frame follows on the next tick while anything moves in the window:
	// the application presents only when something does. What asks for
	// frames by number gets that many and no more.
	switch {
	case c.frames.Load() > 0:
		if c.frames.Add(-1) >= 0 {
			gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(16 * time.Millisecond)})
		}
	case !c.quiet.Load():
		gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(30 * time.Millisecond)})
	}
}

// SetNativeView hosts the webview once the window's native handle is told
// of, the way the news feed's site panel opens its site beside the feed.
func (c *siteTestContent) SetNativeView(view uintptr, caption int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.view, c.caption = view, caption
	if view == 0 || c.opened {
		return
	}
	c.opened = true
	embed, err := miniapp.OpenEmbedded(tContext{}, c.url, view, image.Rectangle{}, func(miniapp.EmbedState) {})
	if err != nil {
		c.err = err
		return
	}
	c.embed = embed
}

// tContext is a context that never ends, as the application's own.
type tContext struct{}

func (tContext) Deadline() (deadline time.Time, ok bool) { return time.Time{}, false }
func (tContext) Done() <-chan struct{}                   { return nil }
func (tContext) Err() error                              { return nil }
func (tContext) Value(any) any                           { return nil }

// siteCountOnScreen counts the pixels of the screen rectangle that are the
// given color, within a small tolerance.
func siteCountOnScreen(x, y, w, h int32, red, green, blue byte) int {
	screen, _, _ := procSiteGetDC.Call(0)
	defer procSiteReleaseDC.Call(0, screen)
	mem, _, _ := procSiteCreateCompatibleDC.Call(screen)
	defer procSiteDeleteDC.Call(mem)
	bmp, _, _ := procSiteCreateCompatibleBitmap.Call(screen, uintptr(w), uintptr(h))
	defer procSiteDeleteObject.Call(bmp)
	procSiteSelectObject.Call(mem, bmp)
	procSiteBitBlt.Call(mem, 0, 0, uintptr(w), uintptr(h), screen, uintptr(x), uintptr(y), 0x00CC0020)
	var bmi siteTestBMI
	bmi.Size = uint32(unsafe.Sizeof(bmi))
	bmi.Width, bmi.Height, bmi.Planes, bmi.BitCount = w, -h, 1, 32
	pixels := make([]byte, int(w)*int(h)*4)
	procSiteGetDIBits.Call(mem, bmp, 0, uintptr(h), uintptr(unsafe.Pointer(&pixels[0])), uintptr(unsafe.Pointer(&bmi)), 0)
	n := 0
	near := func(a, b byte) bool { return a >= b-12 && a <= b+12 }
	for i := 0; i+3 < len(pixels); i += 4 {
		if near(pixels[i], blue) && near(pixels[i+1], green) && near(pixels[i+2], red) {
			n++
		}
	}
	return n
}

// siteShowsPage reports whether the window is covered in the page's color:
// the whole window is the page, wall to wall.
func siteShowsPage(t *testing.T, hwnd uintptr, red, green, blue byte) bool {
	t.Helper()
	var rect struct{ Left, Top, Right, Bottom int32 }
	if procSiteGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&rect))); rect.Right <= rect.Left || rect.Bottom <= rect.Top {
		t.Fatalf("the webview window has no place: %+v", rect)
	}
	w, h := rect.Right-rect.Left, rect.Bottom-rect.Top
	return siteCountOnScreen(rect.Left, rect.Top, w, h, red, green, blue) >= int(w)*int(h)*9/10
}

// siteWaitFor waits until what holds is so.
func siteWaitFor(t *testing.T, what string, timeout time.Duration, holds func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for !holds() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// siteLogRect tells what is on the screen where the webview is: the colors
// of a small patch of it, for the moments the page is not there.
func siteLogRect(t *testing.T, hwnd uintptr) {
	t.Helper()
	var rect struct{ Left, Top, Right, Bottom int32 }
	if procSiteGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&rect))); rect.Right <= rect.Left {
		return
	}
	w, h := min(rect.Right-rect.Left, 40), min(rect.Bottom-rect.Top, 40)
	t.Logf("the webview's place is %s", sitePatch(t, rect.Left, rect.Top, w, h))
}

// sitePatch names the colors a patch of the screen is made of.
func sitePatch(t *testing.T, x, y, w, h int32) string {
	t.Helper()
	screen, _, _ := procSiteGetDC.Call(0)
	defer procSiteReleaseDC.Call(0, screen)
	mem, _, _ := procSiteCreateCompatibleDC.Call(screen)
	defer procSiteDeleteDC.Call(mem)
	bmp, _, _ := procSiteCreateCompatibleBitmap.Call(screen, uintptr(w), uintptr(h))
	defer procSiteDeleteObject.Call(bmp)
	procSiteSelectObject.Call(mem, bmp)
	procSiteBitBlt.Call(mem, 0, 0, uintptr(w), uintptr(h), screen, uintptr(x), uintptr(y), 0x00CC0020)
	var bmi siteTestBMI
	bmi.Size = uint32(unsafe.Sizeof(bmi))
	bmi.Width, bmi.Height, bmi.Planes, bmi.BitCount = w, -h, 1, 32
	pixels := make([]byte, int(w)*int(h)*4)
	procSiteGetDIBits.Call(mem, bmp, 0, uintptr(h), uintptr(unsafe.Pointer(&pixels[0])), uintptr(unsafe.Pointer(&bmi)), 0)
	counts := map[int]int{}
	for i := 0; i+3 < len(pixels); i += 4 {
		counts[int(pixels[i+2])<<16|int(pixels[i+1])<<8|int(pixels[i])]++
	}
	out := ""
	for c, n := range counts {
		if n >= 8 {
			if out != "" {
				out += ", "
			}
			out = fmt.Sprintf("%s#%06x %d", out, uint32(c), n)
		}
	}
	return out
}

// siteWritePage writes a page of one color, wall to wall, and returns its
// address: a color no part of the window shares, so that what the window
// draws where the webview is hidden is nothing like it.
func siteWritePage(t *testing.T, red, green, blue byte) string {
	t.Helper()
	page := filepath.Join(t.TempDir(), "page.html")
	html := fmt.Sprintf("<!doctype html><style>html,body{margin:0;padding:0;width:100%%;height:100%%;background:rgb(%d,%d,%d);overflow:hidden}</style>", red, green, blue)
	if err := os.WriteFile(page, []byte(html), 0o666); err != nil {
		t.Fatal(err)
	}
	return "file:///" + filepath.ToSlash(page)
}

// siteChildHwnd finds the window the webview is in, under the window the
// test opened.
func siteChildHwnd(parent uintptr) uintptr {
	name, _ := windows.UTF16PtrFromString("KomaruGramWebView2")
	hwnd, _, _ := procSiteFindWindowExW.Call(parent, 0, uintptr(unsafe.Pointer(name)), 0)
	return hwnd
}

// openSiteTestWindow opens a window of the application's own that hosts the
// page beside it, hidden, presenting nothing until asked to: the caller
// shows the page and presents frames as the scenario it drives needs.
func openSiteTestWindow(t *testing.T, url string) (*siteTestContent, *Host, func()) {
	t.Helper()
	procSiteSetProcessDPIAware.Call()

	content := &siteTestContent{url: url, placedCh: make(chan struct{})}
	host := new(Host)
	closed := make(chan struct{})
	host.Open(Spec{
		Options: Options{Title: "KomaruGram site test", Width: 640, Height: 480, TopMost: true},
		Build: func(w *Window) Content {
			content.window = w
			return content
		},
		Closed: func() { close(closed) },
	})
	shutdown := func() {
		// The window closes with the webview still hosted in it, as the
		// application's does over the site panel: the close guard takes
		// the focus off the hosted window before the window is destroyed,
		// so nothing of it falls back to the window once destroyed.
		content.window.Perform(system.ActionClose)
		select {
		case <-closed:
		case <-time.After(15 * time.Second):
			t.Error("the window did not close in time")
		}
		content.mu.Lock()
		embed := content.embed
		content.mu.Unlock()
		if embed != nil {
			embed.Close()
		}
	}

	siteWaitFor(t, "the webview to be placed", 30*time.Second, func() bool {
		content.mu.Lock()
		defer content.mu.Unlock()
		return content.err != nil || content.embed != nil
	})
	content.mu.Lock()
	err, embed := content.err, content.embed
	content.mu.Unlock()
	if err != nil {
		shutdown()
		t.Fatalf("the webview never came up: %v", err)
	}
	siteWaitFor(t, "the webview to come up", 30*time.Second, func() bool {
		return embed.Ready() || embed.Err() != nil
	})
	if err := embed.Err(); err != nil {
		shutdown()
		t.Fatalf("the webview never came up: %v", err)
	}
	<-content.placedCh

	content.mu.Lock()
	view := content.view
	content.mu.Unlock()
	child := siteChildHwnd(view)
	if child == 0 {
		shutdown()
		t.Fatal("the webview's window is not a child of the window")
	}
	return content, host, shutdown
}

// TestSiteWebviewRenders drives the webview of the window the way the news
// feed's site panel does, against the window's own drawing: the page must
// be on the screen each time the webview is shown, and off it each time an
// overlay hides it — and it must stay on through the frames the window
// presents beneath it.
func TestSiteWebviewRenders(t *testing.T) {
	// NEWS_SITE_EMBED runs the test against the window's own drawing; it
	// is not run by default, for it reproduces what the site panel cannot
	// yet do: the frame the window presents over an idle webview erases
	// its page from the screen, and Chromium brings it back only while it
	// composites on its own — the caveat of hosting the webview in a
	// child window of a window the application presents a frame at a
	// time. The test is the record of what the panel needs to be hosted
	// another way, and the check the other way passes.
	if os.Getenv("NEWS_SITE_EMBED") == "" {
		t.Skip("NEWS_SITE_EMBED is not set: the test opens a window and starts the Edge WebView2 runtime, and reproduces the known limitation")
	}
	if testing.Short() {
		t.Skip("the embedded webview is dear: it starts the Edge runtime")
	}
	if !miniapp.Embedded() {
		t.Skip("this platform has no web view to host a site in")
	}
	const red, green, blue = 0x9B, 0x33, 0xE8

	content, _, shutdown := openSiteTestWindow(t, siteWritePage(t, red, green, blue))
	defer shutdown()
	content.mu.Lock()
	view := content.view
	content.mu.Unlock()
	child := siteChildHwnd(view)

	// The window presents nothing while the test sets the scene: the feed
	// is still, the page of its site panel is hidden, and the webview has
	// long been up and idle. One frame then shows the page — and the
	// window keeps still after it.
	content.quiet.Store(true)
	content.overlay.Store(true)
	time.Sleep(2 * time.Second)
	content.frames.Store(1)
	content.overlay.Store(false)
	siteWaitFor(t, "the page on screen", 15*time.Second, func() bool {
		if siteShowsPage(t, child, red, green, blue) {
			return true
		}
		siteLogRect(t, child)
		return false
	})
	time.Sleep(3 * time.Second)
	if !siteShowsPage(t, child, red, green, blue) {
		t.Fatal("the page left the screen while the window presented nothing")
	}

	// The one frame of an overlay, drawn over the window the webview is
	// part of, with the page long still: the page must stay on the
	// screen, as it was before the frame. The window's own drawing covers
	// every pixel of it — what is drawn over the webview's place must not
	// take the screen from it.
	content.frames.Store(1)
	time.Sleep(500 * time.Millisecond)
	var missing, samples int
	for i := 0; i < 40; i++ {
		samples++
		if !siteShowsPage(t, child, red, green, blue) {
			missing++
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Logf("the page was off the screen in %d of %d samples", missing, samples)
	if missing > 0 {
		t.Errorf("the page left the screen after one frame over it: %d of %d samples", missing, samples)
	}

	// An overlay over the panel hides the webview, and the panel coming
	// back shows it again, with the frames flowing around them.
	content.quiet.Store(false)
	content.overlay.Store(true)
	siteWaitFor(t, "the page off screen", 10*time.Second, func() bool {
		return !siteShowsPage(t, child, red, green, blue)
	})
	content.overlay.Store(false)
	siteWaitFor(t, "the page back on screen", 10*time.Second, func() bool {
		return siteShowsPage(t, child, red, green, blue)
	})
	content.overlay.Store(true)
	siteWaitFor(t, "the page off screen again", 10*time.Second, func() bool {
		return !siteShowsPage(t, child, red, green, blue)
	})
	content.overlay.Store(false)
	siteWaitFor(t, "the page back on screen again", 10*time.Second, func() bool {
		return siteShowsPage(t, child, red, green, blue)
	})

	// The webview goes with the panel.
	content.mu.Lock()
	embed := content.embed
	content.mu.Unlock()
	embed.Close()
	siteWaitFor(t, "the webview to go", 15*time.Second, func() bool {
		select {
		case <-embed.Done():
			return true
		default:
			return false
		}
	})
}
