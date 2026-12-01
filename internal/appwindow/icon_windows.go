// SPDX-License-Identifier: Unlicense OR MIT

package appwindow

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"

	"komarugram/internal/appicon"
)

var (
	iconUser32               = syscall.NewLazyDLL("user32.dll")
	iconGdi32                = syscall.NewLazyDLL("gdi32.dll")
	iconOle32                = windows.NewLazySystemDLL("ole32.dll")
	iconShell32              = windows.NewLazySystemDLL("shell32.dll")
	procIconSendMessageW     = iconUser32.NewProc("SendMessageW")
	procIconSetClassLongPtrW = iconUser32.NewProc("SetClassLongPtrW")
	procIconGetSysMetrics    = iconUser32.NewProc("GetSystemMetrics")
	procIconCreateIndirect   = iconUser32.NewProc("CreateIconIndirect")
	procIconCreateDIB        = iconGdi32.NewProc("CreateDIBSection")
	procIconCreateBitmap     = iconGdi32.NewProc("CreateBitmap")
	procIconDeleteObject     = iconGdi32.NewProc("DeleteObject")
	procIconCoInitEx         = iconOle32.NewProc("CoInitializeEx")
	procIconCoUninit         = iconOle32.NewProc("CoUninitialize")
	procIconCoCreate         = iconOle32.NewProc("CoCreateInstance")
	procIconSHChangeNotify   = iconShell32.NewProc("SHChangeNotify")

	clsidShellLinkIcon  = windows.GUID{Data1: 0x00021401, Data4: [8]byte{0xc0, 0, 0, 0, 0, 0, 0, 0x46}}
	iidShellLinkWIcon   = windows.GUID{Data1: 0x000214f9, Data4: [8]byte{0xc0, 0, 0, 0, 0, 0, 0, 0x46}}
	iidIPersistFileIcon = windows.GUID{Data1: 0x0000010b, Data4: [8]byte{0xc0, 0, 0, 0, 0, 0, 0, 0x46}}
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

	shcneAssocChanged = 0x08000000
	shcnfIDList       = 0x0000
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
	winIconMu         sync.Mutex
	winIconCache      = map[string]windowIcons{}
	lastShortcutIcon  string
)

// applyWindowIcon updates the window's titlebar, Alt-Tab and taskbar icon on
// Windows using cached HICONs, and updates Start Menu / pinned taskbar
// shortcuts pointing to this executable to use a matching .ico file.
// SendMessageW(WM_SETICON) and shortcut updates run in a short goroutine so
// the window goroutine never blocks Gio's Win32 UI thread.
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
		syncWindowsShortcutIcons(name)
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

func syncWindowsShortcutIcons(name string) {
	winIconMu.Lock()
	if lastShortcutIcon == name {
		winIconMu.Unlock()
		return
	}
	lastShortcutIcon = name
	winIconMu.Unlock()

	exe, err := os.Executable()
	if err != nil || exe == "" {
		return
	}
	exe = filepath.Clean(exe)
	cfgDir, err := os.UserConfigDir()
	if err != nil || cfgDir == "" {
		return
	}
	icoDir := filepath.Join(cfgDir, "komarugram-go")
	if err := os.MkdirAll(icoDir, 0o755); err != nil {
		return
	}
	icoPath := filepath.Join(icoDir, "appicon-"+name+".ico")
	if info, err := os.Stat(icoPath); err != nil || info.Size() == 0 {
		data, err := encodeICO(name)
		if err != nil {
			return
		}
		if err := os.WriteFile(icoPath, data, 0o644); err != nil {
			return
		}
	}

	appData := os.Getenv("APPDATA")
	if appData == "" {
		return
	}
	var candidates []string
	candidates = append(candidates, filepath.Join(appData, "Microsoft", "Windows", "Start Menu", "Programs", "KomaruGram Go.lnk"))
	if matches, err := filepath.Glob(filepath.Join(appData, "Microsoft", "Internet Explorer", "Quick Launch", "User Pinned", "TaskBar", "*.lnk")); err == nil {
		candidates = append(candidates, matches...)
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		candidates = append(candidates, filepath.Join(home, "Desktop", "KomaruGram Go.lnk"))
	}

	updated := false
	for _, lnk := range candidates {
		if updateShortcutIconIfTargetMatches(lnk, exe, icoPath) {
			updated = true
		}
	}
	if updated {
		procIconSHChangeNotify.Call(shcneAssocChanged, shcnfIDList, 0, 0)
	}
}

// encodeICO packs multi-size PNG frames for name into a standard Windows .ico.
func encodeICO(name string) ([]byte, error) {
	imgs := appicon.ImagesFor(name, 16, 24, 32, 48, 64, 128, 256)
	frames := make([][]byte, len(imgs))
	for i, im := range imgs {
		var buf bytes.Buffer
		if err := png.Encode(&buf, im); err != nil {
			return nil, err
		}
		frames[i] = buf.Bytes()
	}
	var out bytes.Buffer
	// ICONDIR header: reserved=0, type=1 (ICO), count=len(frames)
	_ = binary.Write(&out, binary.LittleEndian, uint16(0))
	_ = binary.Write(&out, binary.LittleEndian, uint16(1))
	_ = binary.Write(&out, binary.LittleEndian, uint16(len(frames)))
	offset := uint32(6 + 16*len(frames))
	for i, im := range imgs {
		dim := byte(im.Bounds().Dx())
		if im.Bounds().Dx() >= 256 {
			dim = 0 // 0 encodes 256 in ICO directory entries
		}
		out.WriteByte(dim)
		out.WriteByte(dim)
		out.WriteByte(0) // palette colors
		out.WriteByte(0) // reserved
		_ = binary.Write(&out, binary.LittleEndian, uint16(1))  // color planes
		_ = binary.Write(&out, binary.LittleEndian, uint16(32)) // bits per pixel
		_ = binary.Write(&out, binary.LittleEndian, uint32(len(frames[i])))
		_ = binary.Write(&out, binary.LittleEndian, offset)
		offset += uint32(len(frames[i]))
	}
	for _, f := range frames {
		out.Write(f)
	}
	return out.Bytes(), nil
}

type comVtbl struct{ table *[32]uintptr }

func (o *comVtbl) call(method int, args ...uintptr) int32 {
	hr, _, _ := syscall.SyscallN(o.table[method], append([]uintptr{uintptr(unsafe.Pointer(o))}, args...)...)
	return int32(hr)
}

func updateShortcutIconIfTargetMatches(lnkPath, exe, icoPath string) bool {
	if _, err := os.Stat(lnkPath); err != nil {
		return false
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	const (
		coinitApartmentThreaded = 0x2
		clsctxInprocServer      = 0x1
		stgmReadWrite           = 0x2
		methodQueryInterface    = 0
		methodRelease           = 2
		methodGetPath           = 3
		methodGetIconLocation   = 16
		methodSetIconLocation   = 17
		methodPersistLoad       = 5
		methodPersistSave       = 6
	)
	if hr, _, _ := procIconCoInitEx.Call(0, coinitApartmentThreaded); int32(hr) < 0 {
		return false
	}
	defer procIconCoUninit.Call()

	var link *comVtbl
	if hr, _, _ := procIconCoCreate.Call(
		uintptr(unsafe.Pointer(&clsidShellLinkIcon)), 0, clsctxInprocServer,
		uintptr(unsafe.Pointer(&iidShellLinkWIcon)), uintptr(unsafe.Pointer(&link)),
	); int32(hr) < 0 || link == nil {
		return false
	}
	defer link.call(methodRelease)

	var pf *comVtbl
	if link.call(methodQueryInterface, uintptr(unsafe.Pointer(&iidIPersistFileIcon)), uintptr(unsafe.Pointer(&pf))) < 0 || pf == nil {
		return false
	}
	defer pf.call(methodRelease)

	lnk16, _ := windows.UTF16PtrFromString(lnkPath)
	if pf.call(methodPersistLoad, uintptr(unsafe.Pointer(lnk16)), stgmReadWrite) < 0 {
		return false
	}

	var targetBuf [windows.MAX_PATH]uint16
	if link.call(methodGetPath, uintptr(unsafe.Pointer(&targetBuf[0])), uintptr(len(targetBuf)), 0, 0) < 0 {
		return false
	}
	target := filepath.Clean(windows.UTF16ToString(targetBuf[:]))
	if !strings.EqualFold(target, exe) {
		return false
	}

	var iconBuf [windows.MAX_PATH]uint16
	var iconIdx int32
	if link.call(methodGetIconLocation, uintptr(unsafe.Pointer(&iconBuf[0])), uintptr(len(iconBuf)), uintptr(unsafe.Pointer(&iconIdx))) >= 0 {
		if strings.EqualFold(filepath.Clean(windows.UTF16ToString(iconBuf[:])), filepath.Clean(icoPath)) && iconIdx == 0 {
			return false // already up to date
		}
	}

	ico16, _ := windows.UTF16PtrFromString(icoPath)
	if link.call(methodSetIconLocation, uintptr(unsafe.Pointer(ico16)), 0) < 0 {
		return false
	}
	return pf.call(methodPersistSave, uintptr(unsafe.Pointer(lnk16)), 1) >= 0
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
