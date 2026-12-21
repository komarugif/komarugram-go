// SPDX-License-Identifier: Unlicense OR MIT

//go:build windows

package miniapp

import (
	"fmt"
	"image"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The embedded webview is driven here the way the news feed's site panel
// drives it: a page opens in a child window of a window of the test's own,
// placed over a part of it, then hidden and shown again, as the overlays of
// the window hide the webview while they are shown. What is checked is the
// one thing the panel cannot ask the webview itself: that its page is on
// the screen, each time it is shown, by the pixels of the screen.
//
// The test opens a small topmost window for the time it runs; it takes its
// time, as it starts the Edge WebView2 runtime, and skips in -short.

var (
	embedTestUser32 = windows.NewLazySystemDLL("user32.dll")
	embedTestGdi32  = windows.NewLazySystemDLL("gdi32.dll")

	procSetProcessDPIAware     = embedTestUser32.NewProc("SetProcessDPIAware")
	procGetWindowRectTest      = embedTestUser32.NewProc("GetWindowRect")
	procGetDCTest              = embedTestUser32.NewProc("GetDC")
	procReleaseDCTest          = embedTestUser32.NewProc("ReleaseDC")
	procFindWindowExW          = embedTestUser32.NewProc("FindWindowExW")
	procGetCurrentThreadIdTest = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetCurrentThreadId")

	procCreateCompatibleDC     = embedTestGdi32.NewProc("CreateCompatibleDC")
	procCreateCompatibleBitmap = embedTestGdi32.NewProc("CreateCompatibleBitmap")
	procSelectObject           = embedTestGdi32.NewProc("SelectObject")
	procBitBlt                 = embedTestGdi32.NewProc("BitBlt")
	procGetDIBits              = embedTestGdi32.NewProc("GetDIBits")
	procDeleteDCTest           = embedTestGdi32.NewProc("DeleteDC")
)

const (
	embedTestSrcCopy = 0x00CC0020
	wsVisible        = 0x10000000
	wsExTopmost      = 0x8
)

// embedTestBMI is BITMAPINFOHEADER of a top-down 32-bit image.
type embedTestBMI struct {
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

// embedTestParent is the window an embedded webview is a child of: created
// on a thread of its own, as the application's windows are on theirs, with
// the webview's child on yet another. It records the messages that arrive
// once it is being destroyed, which is where a child of another thread
// hands its focus back.
type embedTestParent struct {
	hwnd   uintptr
	closed chan struct{}
	msgsMu sync.Mutex
	gone   bool
	msgs   []uintptr
}

var (
	embedTestClass     = "KomaruGramEmbedTest"
	embedTestClassOnce sync.Once
	embedTestProc      = syscall.NewCallback(embedTestWndProc)
	embedTestParents   sync.Map // hwnd -> *embedTestParent
)

func embedTestWndProc(hwnd, msg, wParam, lParam uintptr) uintptr {
	if v, ok := embedTestParents.Load(hwnd); ok {
		p := v.(*embedTestParent)
		p.msgsMu.Lock()
		if msg == wmDestroy {
			p.gone = true
		} else if p.gone {
			p.msgs = append(p.msgs, msg)
		}
		p.msgsMu.Unlock()
	}
	switch msg {
	case wmClose:
		_, _, _ = procDestroyWindow.Call(hwnd)
		return 0
	case wmDestroy:
		_, _, _ = procPostQuitMessage.Call(0)
		return 0
	}
	ret, _, _ := procDefWindowProcW.Call(hwnd, msg, wParam, lParam)
	return ret
}

// startEmbedParent opens a topmost window at a known place on the screen,
// on a thread of its own, and pumps its messages until it is closed.
func startEmbedParent(t *testing.T) *embedTestParent {
	t.Helper()
	embedTestClassOnce.Do(func() {
		inst, _, _ := procGetModuleHandleW.Call(0)
		name, err := windows.UTF16PtrFromString(embedTestClass)
		if err != nil {
			t.Fatal(err)
		}
		wc := wndClassExW{
			Size:       uint32(unsafe.Sizeof(wndClassExW{})),
			WndProc:    embedTestProc,
			Instance:   inst,
			Background: colorWindow + 1, // white: what shows where the webview is hidden
			ClassName:  name,
		}
		if atom, _, _ := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc))); atom == 0 {
			t.Fatal("register the parent window class")
		}
	})
	started := make(chan *embedTestParent, 1)
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		name, _ := windows.UTF16PtrFromString(embedTestClass)
		title, _ := windows.UTF16PtrFromString("KomaruGram embed test")
		hwnd, _, _ := procCreateWindowExW.Call(
			wsExTopmost,
			uintptr(unsafe.Pointer(name)),
			uintptr(unsafe.Pointer(title)),
			wsOverlappedWindow|wsVisible,
			120, 120, 480, 360,
			0, 0, 0, 0,
		)
		if hwnd == 0 {
			close(started)
			return
		}
		parent := &embedTestParent{hwnd: hwnd, closed: make(chan struct{})}
		embedTestParents.Store(hwnd, parent)
		started <- parent
		var m wv2Msg
		for {
			ret, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
			if int32(ret) <= 0 {
				break
			}
			procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
			procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
		}
		close(parent.closed)
	}()
	parent := <-started
	if parent == nil {
		t.Fatal("create the parent window")
	}
	return parent
}

// close closes the parent window, and reports the messages it was told of
// once it was being destroyed.
func (p *embedTestParent) close() []uintptr {
	_, _, _ = procPostMessageW.Call(p.hwnd, wmClose, 0, 0)
	<-p.closed
	p.msgsMu.Lock()
	defer p.msgsMu.Unlock()
	return p.msgs
}

// embedChildHwnd finds the window the embedded webview is in, under the
// parent the test gave it.
func embedChildHwnd(parent uintptr) uintptr {
	name, _ := windows.UTF16PtrFromString(wv2ClassName)
	hwnd, _, _ := procFindWindowExW.Call(parent, 0, uintptr(unsafe.Pointer(name)), 0)
	return hwnd
}

// countOnScreen counts the pixels of the screen rectangle that are the
// given color, within a small tolerance.
func countOnScreen(x, y, w, h int32, red, green, blue byte) int {
	screen, _, _ := procGetDCTest.Call(0)
	defer procReleaseDCTest.Call(0, screen)
	mem, _, _ := procCreateCompatibleDC.Call(screen)
	defer procDeleteDCTest.Call(mem)
	bmp, _, _ := procCreateCompatibleBitmap.Call(screen, uintptr(w), uintptr(h))
	defer procDeleteObject.Call(bmp)
	procSelectObject.Call(mem, bmp)
	procBitBlt.Call(mem, 0, 0, uintptr(w), uintptr(h), screen, uintptr(x), uintptr(y), embedTestSrcCopy)
	var bmi embedTestBMI
	bmi.Size = uint32(unsafe.Sizeof(bmi))
	bmi.Width, bmi.Height, bmi.Planes, bmi.BitCount = w, -h, 1, 32
	pixels := make([]byte, int(w)*int(h)*4)
	procGetDIBits.Call(mem, bmp, 0, uintptr(h), uintptr(unsafe.Pointer(&pixels[0])), uintptr(unsafe.Pointer(&bmi)), 0)
	n := 0
	near := func(a, b byte) bool { return a >= b-12 && a <= b+12 }
	for i := 0; i+3 < len(pixels); i += 4 {
		if near(pixels[i], blue) && near(pixels[i+1], green) && near(pixels[i+2], red) {
			n++
		}
	}
	return n
}

// windowShowsPage reports whether the window is covered in the page's
// color: the whole window is the page, wall to wall.
func windowShowsPage(t *testing.T, hwnd uintptr, red, green, blue byte) bool {
	t.Helper()
	var rc wv2Rect
	if procGetWindowRectTest.Call(hwnd, uintptr(unsafe.Pointer(&rc))); rc.Right <= rc.Left || rc.Bottom <= rc.Top {
		t.Fatalf("the webview window has no place: %+v", rc)
	}
	w, h := rc.Right-rc.Left, rc.Bottom-rc.Top
	return countOnScreen(rc.Left, rc.Top, w, h, red, green, blue) >= int(w)*int(h)*9/10
}

// waitForScreen waits until what holds is so, drawing nothing: the webview
// comes up and paints its page in its own time.
func waitForScreen(t *testing.T, what string, timeout time.Duration, holds func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for !holds() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// writeEmbedPage writes a page of one color, wall to wall, and returns its
// address: a color no part of the frame of the test's window shares, so
// that white is all that shows where the webview is hidden.
func writeEmbedPage(t *testing.T, red, green, blue byte) string {
	t.Helper()
	page := filepath.Join(t.TempDir(), "page.html")
	html := fmt.Sprintf("<!doctype html><style>html,body{margin:0;padding:0;width:100%%;height:100%%;background:rgb(%d,%d,%d);overflow:hidden}</style>", red, green, blue)
	if err := os.WriteFile(page, []byte(html), 0o666); err != nil {
		t.Fatal(err)
	}
	return "file:///" + filepath.ToSlash(page)
}

// openEmbeddedPage opens url in an embedded webview in the parent, waits
// for it to come up, places it and shows it: the panel's own doing, once.
func openEmbeddedPage(t *testing.T, url string, parent uintptr, red, green, blue byte) (*Embed, uintptr) {
	t.Helper()
	// The webview's processes may hold its files a moment after it closes.
	root, err := os.MkdirTemp("", "komarugram-sites-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	embed, err := OpenEmbedded(t.Context(), root, url, parent, image.Rectangle{}, func(EmbedState) {})
	if err != nil {
		t.Fatalf("open the site beside the feed: %v", err)
	}
	waitForScreen(t, "the webview to come up", 30*time.Second, func() bool {
		return embed.Ready() || embed.Err() != nil
	})
	if err := embed.Err(); err != nil {
		t.Fatalf("the webview never came up: %v", err)
	}
	embed.SetBounds(image.Rect(40, 60, 440, 320))
	embed.SetVisible(true)
	child := embedChildHwnd(parent)
	if child == 0 {
		t.Fatalf("the webview's window is not a child of the parent")
	}
	waitForScreen(t, "the page on screen", 30*time.Second, func() bool {
		return windowShowsPage(t, child, red, green, blue)
	})
	return embed, child
}

// TestEmbeddedRenders opens a page in an embedded webview, then hides it
// and shows it again, as the window's overlays hide the webview of the news
// feed's site panel while they are shown: the page must be on the screen
// each time it is shown, and off it each time it is hidden.
func TestEmbeddedRenders(t *testing.T) {
	if testing.Short() {
		t.Skip("the embedded webview is dear: it starts the Edge runtime")
	}
	procSetProcessDPIAware.Call()
	chosen := findBrowser()
	if !chosen.found || chosen.engine != engineWebView2 || chosen.usable() != nil {
		t.Skip("no Edge WebView2 runtime found")
	}
	const red, green, blue = 0x9B, 0x33, 0xE8

	parent := startEmbedParent(t)
	url := writeEmbedPage(t, red, green, blue)
	embed, child := openEmbeddedPage(t, url, parent.hwnd, red, green, blue)
	defer embed.Close()
	defer parent.close()

	// An overlay hides the webview: the page must leave the screen, and
	// keep off it while the overlay is shown.
	embed.SetVisible(false)
	waitForScreen(t, "the page off screen", 10*time.Second, func() bool {
		return !windowShowsPage(t, child, red, green, blue)
	})

	// The overlay goes, and the webview is shown again: the page must be
	// back where it was.
	embed.SetVisible(true)
	waitForScreen(t, "the page back on screen", 10*time.Second, func() bool {
		return windowShowsPage(t, child, red, green, blue)
	})

	// The panel moves while the webview is hidden, as the feed scrolls
	// behind an overlay: shown again, the page is where it now is.
	embed.SetVisible(false)
	embed.SetBounds(image.Rect(20, 30, 200, 300))
	embed.SetVisible(true)
	waitForScreen(t, "the page at its new place", 10*time.Second, func() bool {
		return windowShowsPage(t, child, red, green, blue)
	})

	// The webview goes when the panel closes.
	embed.Close()
	select {
	case <-embed.Done():
	case <-time.After(15 * time.Second):
		t.Error("the webview did not go in time")
	}
}
