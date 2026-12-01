// SPDX-License-Identifier: Unlicense OR MIT

package appwindow

import (
	"image"
	"sync"
	"syscall"
	"unsafe"

	"komarugram/internal/appicon"
)

var (
	iconUser32               = syscall.NewLazyDLL("user32.dll")
	iconGdi32                = syscall.NewLazyDLL("gdi32.dll")
	procIconSendMessageW     = iconUser32.NewProc("SendMessageW")
	procIconSetClassLongPtrW = iconUser32.NewProc("SetClassLongPtrW")
	procIconGetSysMetrics    = iconUser32.NewProc("GetSystemMetrics")
	procIconCreateIndirect   = iconUser32.NewProc("CreateIconIndirect")
	procIconCreateDIB        = iconGdi32.NewProc("CreateDIBSection")
	procIconCreateBitmap     = iconGdi32.NewProc("CreateBitmap")
	procIconDeleteObject     = iconGdi32.NewProc("DeleteObject")
)

const (
	wmSetIcon   = 0x0080
	iconSmall   = 0
	iconBig     = 1
	smCXIcon    = 11
	smCXSmIcon  = 49
	iconDIBRGB  = 0
	gclpHIcon   = ^uintptr(13) // -14 (GCLP_HICON)
	gclpHIconSm = ^uintptr(33) // -34 (GCLP_HICONSM)
)

type winBitmapInfoHeader struct {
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

type winIconInfo struct {
	Icon     int32
	XHotspot uint32
	YHotspot uint32
	Mask     uintptr
	Color    uintptr
}

type windowIcons struct {
	small, big uintptr
}

var (
	winIconMu    sync.Mutex
	winIconCache = map[string]windowIcons{}
)

// applyWindowIcon updates the window's titlebar, Alt-Tab and taskbar icon on
// Windows using cached HICONs. SendMessageW(WM_SETICON) and SetClassLongPtrW
// run in a short goroutine so the window goroutine never blocks Gio's Win32
// UI thread while a Frame or View event is in flight.
func applyWindowIcon(hwnd uintptr, name string) (windowIcons, bool) {
	if hwnd == 0 {
		return windowIcons{}, false
	}
	icons := cachedWindowIcons(name)
	if icons.small == 0 && icons.big == 0 {
		return windowIcons{}, false
	}
	go func() {
		if icons.small != 0 {
			procIconSetClassLongPtrW.Call(hwnd, gclpHIconSm, icons.small)
			procIconSendMessageW.Call(hwnd, wmSetIcon, iconSmall, icons.small)
		}
		if icons.big != 0 {
			procIconSetClassLongPtrW.Call(hwnd, gclpHIcon, icons.big)
			procIconSendMessageW.Call(hwnd, wmSetIcon, iconBig, icons.big)
		}
	}()
	return icons, true
}

// destroyWindowIcons is a no-op because HICONs are cached for the lifetime of
// the process (at most two variants).
func destroyWindowIcons(*windowIcons) {}

func cachedWindowIcons(name string) windowIcons {
	winIconMu.Lock()
	if cached, ok := winIconCache[name]; ok {
		winIconMu.Unlock()
		return cached
	}
	winIconMu.Unlock()

	smallSize := systemMetric(smCXSmIcon, 16)
	bigSize := max(systemMetric(smCXIcon, 32), 128)
	imgs := appicon.ImagesFor(name, smallSize, bigSize)
	icons := windowIcons{
		small: createWinHICON(imgs[0]),
		big:   createWinHICON(imgs[1]),
	}
	if icons.small == 0 && icons.big == 0 {
		return windowIcons{}
	}

	winIconMu.Lock()
	if existing, ok := winIconCache[name]; ok {
		winIconMu.Unlock()
		return existing
	}
	winIconCache[name] = icons
	winIconMu.Unlock()
	return icons
}

func systemMetric(index, fallback int) int {
	v, _, _ := procIconGetSysMetrics.Call(uintptr(index))
	if int(v) > 0 {
		return int(v)
	}
	return fallback
}

func createWinHICON(im *image.NRGBA) uintptr {
	size := im.Bounds().Dx()
	if size <= 0 {
		return 0
	}
	header := winBitmapInfoHeader{
		Width:    int32(size),
		Height:   -int32(size), // top-down rows
		Planes:   1,
		BitCount: 32,
	}
	header.Size = uint32(unsafe.Sizeof(header))
	info := struct {
		Header winBitmapInfoHeader
		Colors [1]uint32
	}{Header: header}
	var bits unsafe.Pointer
	colorBmp, _, _ := procIconCreateDIB.Call(0, uintptr(unsafe.Pointer(&info)), iconDIBRGB, uintptr(unsafe.Pointer(&bits)), 0, 0)
	if colorBmp == 0 {
		return 0
	}
	defer procIconDeleteObject.Call(colorBmp)
	pixels := unsafe.Slice((*byte)(bits), size*size*4)
	for i := 0; i < len(im.Pix); i += 4 {
		// BGRA, straight alpha.
		pixels[i], pixels[i+1], pixels[i+2], pixels[i+3] = im.Pix[i+2], im.Pix[i+1], im.Pix[i], im.Pix[i+3]
	}
	maskBmp, _, _ := procIconCreateBitmap.Call(uintptr(size), uintptr(size), 1, 1, 0)
	if maskBmp == 0 {
		return 0
	}
	defer procIconDeleteObject.Call(maskBmp)
	ii := winIconInfo{Icon: 1, Mask: maskBmp, Color: colorBmp}
	icon, _, _ := procIconCreateIndirect.Call(uintptr(unsafe.Pointer(&ii)))
	return icon
}
