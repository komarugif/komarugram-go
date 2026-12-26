// SPDX-License-Identifier: Unlicense OR MIT

package appwindow

import (
	"sync"
	"sync/atomic"

	"golang.org/x/sys/windows"

	"komarugram/internal/appicon"
	"komarugram/internal/crash"
)

var (
	iconUser32      = windows.NewLazySystemDLL("user32.dll")
	sendWindowIcon  = iconUser32.NewProc("SendMessageW")
	setClassIcon    = iconUser32.NewProc("SetClassLongPtrW")
	setClassIcon32  = iconUser32.NewProc("SetClassLongW")
	iconMetric      = iconUser32.NewProc("GetSystemMetrics")
	windowIconCache = sync.OnceValue(loadWindowIcons)
)

const (
	wmSetIcon   = 0x0080
	iconSmall   = 0
	iconBig     = 1
	gclpHIcon   = ^uintptr(13)
	gclpHIconSm = ^uintptr(33)
)

type windowIcons struct{ small, big windows.Handle }

type nativeWindowIcon struct {
	hwnd atomic.Uintptr
}

func (w *Window) setNativeIconView(hwnd uintptr) {
	if w.nativeIcon.hwnd.Swap(hwnd) != hwnd && hwnd != 0 {
		// Gio's event loop may still be delivering the native view event.
		go func() {
			defer crash.Recover("set the icon of a Windows view", nil)
			w.setIcon()
		}()
	}
}

func (w *Window) applyIcon() {
	hwnd := w.nativeIcon.hwnd.Load()
	if hwnd == 0 {
		return
	}
	w.host.mu.Lock()
	name := w.host.icon
	w.host.mu.Unlock()
	icons := windowIconCache()[name]
	if icons == (windowIcons{}) {
		icons = windowIconCache()[appicon.Default]
	}
	// Run on the native thread, so WM_SETICON is synchronous there and
	// serialized with destruction of the HWND.
	w.Window.Run(func() {
		if w.nativeIcon.hwnd.Load() != hwnd {
			return
		}
		setClass := setClassIcon
		if setClass.Find() != nil {
			setClass = setClassIcon32
		}
		if icons.small != 0 {
			setClass.Call(hwnd, gclpHIconSm, uintptr(icons.small))
			sendWindowIcon.Call(hwnd, wmSetIcon, iconSmall, uintptr(icons.small))
		}
		if icons.big != 0 {
			setClass.Call(hwnd, gclpHIcon, uintptr(icons.big))
			sendWindowIcon.Call(hwnd, wmSetIcon, iconBig, uintptr(icons.big))
		}
	})
}

// The HWNDs and their shared class can reference these for the process lifetime.
func loadWindowIcons() map[string]windowIcons {
	small, _, _ := iconMetric.Call(49) // SM_CXSMICON
	big, _, _ := iconMetric.Call(11)   // SM_CXICON
	icons := make(map[string]windowIcons)
	for _, name := range []string{appicon.Default, appicon.NewYear} {
		images := appicon.ImagesOf(name, max(int(small), 16), max(int(big), 32))
		s, _ := appicon.NewHICON(images[0])
		b, _ := appicon.NewHICON(images[1])
		icons[name] = windowIcons{s, b}
	}
	return icons
}
