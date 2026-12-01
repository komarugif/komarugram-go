// SPDX-License-Identifier: Unlicense OR MIT

package appwindow

import (
	"image"
	"syscall"
	"unsafe"

	"komarugram/internal/appicon"
)

var (
	iconUser32             = syscall.NewLazyDLL("user32.dll")
	iconGdi32              = syscall.NewLazyDLL("gdi32.dll")
	procIconSendMessageW   = iconUser32.NewProc("SendMessageW")
	procIconGetSysMetrics  = iconUser32.NewProc("GetSystemMetrics")
	procIconCreateIndirect = iconUser32.NewProc("CreateIconIndirect")
	procIconDestroy        = iconUser32.NewProc("DestroyIcon")
	procIconCreateDIB      = iconGdi32.NewProc("CreateDIBSection")
	procIconCreateBitmap   = iconGdi32.NewProc("CreateBitmap")
	procIconDeleteObject   = iconGdi32.NewProc("DeleteObject")
)

const (
	wmSetIcon    = 0x0080
	iconSmall    = 0
	iconBig      = 1
	smCXIcon     = 11
	smCXSmIcon   = 49
	iconDIBRGB   = 0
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

// applyWindowIcon creates HICONs for name and sets both ICON_SMALL (titlebar)
// and ICON_BIG (taskbar / Alt-Tab) on hwnd via WM_SETICON, because Gio on
// Windows ignores app.Icon options and only loads the static exe resource.
func applyWindowIcon(hwnd uintptr, name string) (windowIcons, bool) {
	if hwnd == 0 {
		return windowIcons{}, false
	}
	smallSize := systemMetric(smCXSmIcon, 16)
	bigSize := max(systemMetric(smCXIcon, 32), 128)
	imgs := appicon.ImagesFor(name, smallSize, bigSize)
	smallH := createWinHICON(imgs[0])
	bigH := createWinHICON(imgs[1])
	if smallH == 0 && bigH == 0 {
		return windowIcons{}, false
	}
	if smallH != 0 {
		procIconSendMessageW.Call(hwnd, wmSetIcon, iconSmall, smallH)
	}
	if bigH != 0 {
		procIconSendMessageW.Call(hwnd, wmSetIcon, iconBig, bigH)
	}
	return windowIcons{small: smallH, big: bigH}, true
}

func destroyWindowIcons(cur *windowIcons) {
	if cur.small != 0 {
		procIconDestroy.Call(cur.small)
		cur.small = 0
	}
	if cur.big != 0 {
		procIconDestroy.Call(cur.big)
		cur.big = 0
	}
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
