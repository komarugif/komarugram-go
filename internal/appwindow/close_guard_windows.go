// SPDX-License-Identifier: Unlicense OR MIT

//go:build windows

package appwindow

import (
	"sync"
	"syscall"
)

// A window of the application's can host windows of other threads inside
// itself — the news feed's site webview is a child window of the window's,
// on a thread of the webview's own. Destroying the window then is a trap:
// a child of another thread is not destroyed with its parent, so the
// keyboard focus, held by the webview's windows, falls back to the window
// being destroyed, which is told WM_SETFOCUS after WM_DESTROY has already
// taken its callbacks away. Gio crashed there (panic-20261209-163834-fatal:
// a nil callbacks dereference), and nothing of the application can keep it
// from coming back: the event arrives inside DestroyWindow, before the
// window's own events are told of anything.
//
// The guard takes the focus back to the window itself before it is
// destroyed: with the focus on the window being destroyed, nothing falls
// back to it, and the messages of its destruction meet it alive.

var (
	closeGuardUser32 = syscall.NewLazyDLL("user32.dll")

	procSetWindowLongPtrW = closeGuardUser32.NewProc("SetWindowLongPtrW")
	procCallWindowProcW   = closeGuardUser32.NewProc("CallWindowProcW")
	procSetFocusW         = closeGuardUser32.NewProc("SetFocus")
	procDefWindowProcW    = closeGuardUser32.NewProc("DefWindowProcW")

	closeGuardProc   = syscall.NewCallback(closeGuardWndProc)
	closeGuarded     sync.Map      // hwnd -> the window procedure that was
	gwpWndProc       = ^uintptr(3) // GWLP_WNDPROC
	wmCloseGuard     = uintptr(0x0010)
	wmNCDestroyGuard = uintptr(0x0082)
)

// guardViewClose installs the close guard on the window's native handle,
// once: the window procedure that follows it is called from the window's
// own thread, which is not this one.
func (w *Window) guardViewClose() {
	guardWindowClose(w.view)
}

// guardWindowClose installs the close guard on hwnd, once.
func guardWindowClose(hwnd uintptr) {
	if hwnd == 0 {
		return
	}
	if _, loaded := closeGuarded.LoadOrStore(hwnd, uintptr(0)); loaded {
		return
	}
	old, _, _ := procSetWindowLongPtrW.Call(hwnd, gwpWndProc, closeGuardProc)
	if old == 0 {
		closeGuarded.Delete(hwnd)
		return
	}
	closeGuarded.Store(hwnd, old)
}

func closeGuardWndProc(hwnd, msg, wParam, lParam uintptr) uintptr {
	switch msg {
	case wmCloseGuard:
		// The focus comes off whatever hosted window holds it, back to
		// the window that is about to be destroyed: a hosted window of
		// another thread hands the focus back when it goes, and the
		// window must not receive that once destroyed.
		procSetFocusW.Call(hwnd)
	case wmNCDestroyGuard:
		defer closeGuarded.Delete(hwnd)
	}
	if old, ok := closeGuarded.Load(hwnd); ok {
		if proc, ok := old.(uintptr); ok && proc != 0 {
			ret, _, _ := procCallWindowProcW.Call(proc, hwnd, msg, wParam, lParam)
			return ret
		}
	}
	ret, _, _ := procDefWindowProcW.Call(hwnd, msg, wParam, lParam)
	return ret
}
