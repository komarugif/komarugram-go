// SPDX-License-Identifier: Unlicense OR MIT

//go:build windows

package miniapp

import (
	"bytes"
	"fmt"
	"image"
	"image/png"
	"syscall"
	"unsafe"

	xdraw "golang.org/x/image/draw"
	"golang.org/x/sys/windows"
)

const (
	wmSetIcon = 0x0080
	iconSmall = 0
	iconBig   = 1
)

// bitmapInfoHeader and iconInfo are the Windows shapes a picture is made
// an icon of.
type bitmapInfoHeader struct {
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

type iconInfo struct {
	Icon     int32
	XHotspot uint32
	YHotspot uint32
	Mask     windows.Handle
	Color    windows.Handle
}

const dibRGBColors = 0

// The window of an Edge WebView2 page carries the page's own picture: its
// favicon, asked of the browser — ICoreWebView2_15's FaviconChanged and
// GetFavicon, which have Chromium decode whatever the page names — and set
// as the window's icon, the way a browser window shows the page it is on.

// iCoreWebView2_15 is the browser's favicon API, reached from the page by
// QueryInterface. Its vtable is the whole ICoreWebView2 family in the order
// the SDK's WebView2.h declares them: the base ICoreWebView2, then one
// interface per version up to _15, whose own methods come last of all —
// add_FaviconChanged and GetFavicon are slots 109 and 112, not the fourth
// and fifth.
type iCoreWebView2_15 struct {
	vtbl *iCoreWebView2_15Vtbl
}

type iCoreWebView2_15Vtbl struct {
	iCoreWebView2Vtbl
	// ICoreWebView2_2
	AddWebResourceResponseReceived    uintptr
	RemoveWebResourceResponseReceived uintptr
	NavigateWithWebResourceRequest    uintptr
	AddDOMContentLoaded               uintptr
	RemoveDOMContentLoaded            uintptr
	GetCookieManager                  uintptr
	GetEnvironment                    uintptr
	// ICoreWebView2_3
	TrySuspend                          uintptr
	Resume                              uintptr
	GetIsSuspended                      uintptr
	SetVirtualHostNameToFolderMapping   uintptr
	ClearVirtualHostNameToFolderMapping uintptr
	// ICoreWebView2_4
	AddFrameCreated        uintptr
	RemoveFrameCreated     uintptr
	AddDownloadStarting    uintptr
	RemoveDownloadStarting uintptr
	// ICoreWebView2_5
	AddClientCertificateRequested    uintptr
	RemoveClientCertificateRequested uintptr
	// ICoreWebView2_6
	OpenTaskManagerWindow uintptr
	// ICoreWebView2_7
	PrintToPdf uintptr
	// ICoreWebView2_8
	AddIsMutedChanged                   uintptr
	RemoveIsMutedChanged                uintptr
	GetIsMuted                          uintptr
	PutIsMuted                          uintptr
	AddIsDocumentPlayingAudioChanged    uintptr
	RemoveIsDocumentPlayingAudioChanged uintptr
	GetIsDocumentPlayingAudio           uintptr
	// ICoreWebView2_9
	AddIsDefaultDownloadDialogOpenChanged    uintptr
	RemoveIsDefaultDownloadDialogOpenChanged uintptr
	GetIsDefaultDownloadDialogOpen           uintptr
	OpenDefaultDownloadDialog                uintptr
	CloseDefaultDownloadDialog               uintptr
	GetDefaultDownloadDialogCornerAlignment  uintptr
	PutDefaultDownloadDialogCornerAlignment  uintptr
	GetDefaultDownloadDialogMargin           uintptr
	PutDefaultDownloadDialogMargin           uintptr
	// ICoreWebView2_10
	AddBasicAuthenticationRequested    uintptr
	RemoveBasicAuthenticationRequested uintptr
	// ICoreWebView2_11
	CallDevToolsProtocolMethodForSession uintptr
	AddContextMenuRequested              uintptr
	RemoveContextMenuRequested           uintptr
	// ICoreWebView2_12
	AddStatusBarTextChanged    uintptr
	RemoveStatusBarTextChanged uintptr
	GetStatusBarText           uintptr
	// ICoreWebView2_13
	GetProfile uintptr
	// ICoreWebView2_14
	AddServerCertificateErrorDetected    uintptr
	RemoveServerCertificateErrorDetected uintptr
	ClearServerCertificateErrorActions   uintptr
	// ICoreWebView2_15
	AddFaviconChanged    uintptr
	RemoveFaviconChanged uintptr
	GetFaviconUri        uintptr
	GetFavicon           uintptr
}

// faviconI is the interface identifier of ICoreWebView2_15, as the SDK's
// WebView2.h has it.
var faviconI = windows.GUID{
	Data1: 0x517b2d1d, Data2: 0x7dae, Data3: 0x4a66,
	Data4: [8]byte{0xa4, 0xf4, 0x10, 0x35, 0x2f, 0xfb, 0x95, 0x18},
}

// faviconPNG asks for the favicon as a PNG, which has the browser decode
// whatever the page's icon is.
const faviconPNG = 0

// iStream is the stream the asked-for favicon arrives as: the picture
// itself, as PNG bytes.
type iStream struct {
	vtbl *iStreamVtbl
}

type iStreamVtbl struct {
	iUnknownVtbl
	Read uintptr
}

// wv2FaviconHandler is told by the browser that the page's picture changed.
type wv2FaviconHandler struct {
	vtbl *comHandlerVtbl
	p    *wv2Proto
}

// wv2FaviconDoneHandler is told where the asked-for favicon was written.
type wv2FaviconDoneHandler struct {
	vtbl *comHandlerVtbl
	p    *wv2Proto
}

var (
	wv2FaviconHandlerVtbl = comHandlerVtbl{
		iUnknownVtbl: iUnknownVtbl{
			QueryInterface: syscall.NewCallback(wv2FaviconQI),
			AddRef:         syscall.NewCallback(wv2RefStub),
			Release:        syscall.NewCallback(wv2RefStub),
		},
		Invoke: syscall.NewCallback(wv2FaviconInvoke),
	}
	wv2FaviconDoneHandlerVtbl = comHandlerVtbl{
		iUnknownVtbl: iUnknownVtbl{
			QueryInterface: syscall.NewCallback(wv2FaviconDoneQI),
			AddRef:         syscall.NewCallback(wv2RefStub),
			Release:        syscall.NewCallback(wv2RefStub),
		},
		Invoke: syscall.NewCallback(wv2FaviconDoneInvoke),
	}
)

func wv2FaviconQI(this *wv2FaviconHandler, _ uintptr, ppv *uintptr) uintptr {
	if ppv != nil {
		*ppv = uintptr(unsafe.Pointer(this))
	}
	return 0
}

func wv2FaviconDoneQI(this *wv2FaviconDoneHandler, _ uintptr, ppv *uintptr) uintptr {
	if ppv != nil {
		*ppv = uintptr(unsafe.Pointer(this))
	}
	return 0
}

func wv2FaviconInvoke(this *wv2FaviconHandler, _ *iCoreWebView2, _ uintptr) uintptr {
	this.p.askFavicon()
	return 0
}

func wv2FaviconDoneInvoke(this *wv2FaviconDoneHandler, err uintptr, stream *iStream) uintptr {
	if int32(err) < 0 || stream == nil {
		return 0
	}
	var data bytes.Buffer
	var chunk [8192]byte
	for {
		var n uint32
		r, _, _ := syscall.SyscallN(
			stream.vtbl.Read,
			uintptr(unsafe.Pointer(stream)),
			uintptr(unsafe.Pointer(&chunk[0])),
			uintptr(len(chunk)),
			uintptr(unsafe.Pointer(&n)),
		)
		if int32(r) < 0 || n == 0 {
			break
		}
		data.Write(chunk[:n])
		if data.Len() > 1<<20 {
			break
		}
	}
	// The stream belongs to the caller, which still has a use of it after
	// we return: releasing it here would destroy it under the browser.
	this.p.pageIcon(data.Bytes())
	return 0
}

// watchFavicon has the browser tell of the page's picture changing, and
// asks for it now: the window opens before the page has loaded.
func (p *wv2Proto) watchFavicon() {
	var favicon *iCoreWebView2_15
	r, _, _ := syscall.SyscallN(
		p.view.vtbl.QueryInterface,
		uintptr(unsafe.Pointer(p.view)),
		uintptr(unsafe.Pointer(&faviconI)),
		uintptr(unsafe.Pointer(&favicon)),
	)
	if int32(r) < 0 || favicon == nil {
		return
	}
	p.favicon = favicon
	var token int64
	_, _, _ = syscall.SyscallN(
		favicon.vtbl.AddFaviconChanged,
		uintptr(unsafe.Pointer(favicon)),
		uintptr(unsafe.Pointer(&p.faviconHandler)),
		uintptr(unsafe.Pointer(&token)),
	)
	p.askFavicon()
}

// askFavicon asks where the page's picture is written, as a PNG.
func (p *wv2Proto) askFavicon() {
	if p.favicon == nil {
		return
	}
	_, _, _ = syscall.SyscallN(
		p.favicon.vtbl.GetFavicon,
		uintptr(unsafe.Pointer(p.favicon)),
		faviconPNG,
		uintptr(unsafe.Pointer(&p.faviconDoneHandler)),
	)
}

// pageIcon makes the window's picture out of the favicon the browser sent.
func (p *wv2Proto) pageIcon(data []byte) {
	im, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return
	}
	small, errSmall := iconOf(im, 16)
	big, errBig := iconOf(im, 32)
	if errSmall != nil {
		if errBig == nil {
			_, _, _ = procDestroyIcon.Call(uintptr(big))
		}
		return
	}
	if errBig != nil {
		_, _, _ = procDestroyIcon.Call(uintptr(small))
		return
	}
	// The handlers run on the window's own thread, so the icon is told
	// directly, and the one it replaces is no longer drawn: destroyed.
	_, _, _ = procSendMessageW.Call(p.hwnd, wmSetIcon, iconSmall, uintptr(small))
	_, _, _ = procSendMessageW.Call(p.hwnd, wmSetIcon, iconBig, uintptr(big))
	if p.iconSmall != 0 {
		_, _, _ = procDestroyIcon.Call(uintptr(p.iconSmall))
	}
	if p.iconBig != 0 {
		_, _, _ = procDestroyIcon.Call(uintptr(p.iconBig))
	}
	p.iconSmall, p.iconBig = small, big
}

// dropIcon destroys the icons the window was given, as it goes.
func (p *wv2Proto) dropIcon() {
	if p.iconSmall != 0 {
		_, _, _ = procDestroyIcon.Call(uintptr(p.iconSmall))
	}
	if p.iconBig != 0 {
		_, _, _ = procDestroyIcon.Call(uintptr(p.iconBig))
	}
	p.iconSmall, p.iconBig = 0, 0
}

// iconOf makes a Windows icon of im at the size asked.
func iconOf(im image.Image, size int) (windows.Handle, error) {
	dst := image.NewNRGBA(image.Rect(0, 0, size, size))
	xdraw.CatmullRom.Scale(dst, dst.Bounds(), im, im.Bounds(), xdraw.Src, nil)
	header := bitmapInfoHeader{
		Width:    int32(size),
		Height:   -int32(size), // top-down rows
		Planes:   1,
		BitCount: 32,
	}
	header.Size = uint32(unsafe.Sizeof(header))
	// BITMAPINFO is the header and, for 32-bit pixels, an unused palette
	// entry.
	info := struct {
		Header bitmapInfoHeader
		Colors [1]uint32
	}{Header: header}
	var bits unsafe.Pointer
	color, _, err := procCreateDIBSection.Call(0, uintptr(unsafe.Pointer(&info)), dibRGBColors, uintptr(unsafe.Pointer(&bits)), 0, 0)
	if color == 0 {
		return 0, fmt.Errorf("create icon bitmap: %w", err)
	}
	defer procDeleteObject.Call(color)
	pixels := unsafe.Slice((*byte)(bits), size*size*4)
	for i := 0; i < len(dst.Pix); i += 4 {
		// BGRA, not premultiplied.
		pixels[i], pixels[i+1], pixels[i+2], pixels[i+3] = dst.Pix[i+2], dst.Pix[i+1], dst.Pix[i], dst.Pix[i+3]
	}
	// The mask is required but unused where the color bitmap has alpha.
	mask, _, err := procCreateBitmap.Call(uintptr(size), uintptr(size), 1, 1, 0)
	if mask == 0 {
		return 0, fmt.Errorf("create icon mask: %w", err)
	}
	defer procDeleteObject.Call(mask)
	ii := iconInfo{Icon: 1, Mask: windows.Handle(mask), Color: windows.Handle(color)}
	icon, _, err := procCreateIconIndirect.Call(uintptr(unsafe.Pointer(&ii)))
	if icon == 0 {
		return 0, fmt.Errorf("create icon: %w", err)
	}
	return windows.Handle(icon), nil
}
