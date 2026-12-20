// SPDX-License-Identifier: Unlicense OR MIT

//go:build darwin && !ios && cgo

package appwindow

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework AppKit
#include <AppKit/AppKit.h>

static CFDataRef readAttachment(int *files) {
	@autoreleasepool {
		NSPasteboard *board = NSPasteboard.generalPasteboard;
		// Finder may offer a preview and a display name alongside the files.
		if ([board.types containsObject:NSPasteboardTypeFileURL]) {
			NSMutableArray *urls = [NSMutableArray array];
			for (NSPasteboardItem *item in board.pasteboardItems) {
				NSString *value = [item stringForType:NSPasteboardTypeFileURL];
				NSURL *url = value ? [NSURL URLWithString:value] : nil;
				if (url.isFileURL) {
					[urls addObject:url.absoluteString];
				}
			}
			if (urls.count) {
				*files = YES;
				NSString *list = [urls componentsJoinedByString:@"\r\n"];
				return CFBridgingRetain([list dataUsingEncoding:NSUTF8StringEncoding]);
			}
		}

		// Keep PNG bytes intact. Preview and screenshots may offer only TIFF.
		NSData *png = [board dataForType:NSPasteboardTypePNG];
		if (!png.length) {
			NSPasteboardType type = [board availableTypeFromArray:@[NSPasteboardTypeTIFF, @"public.jpeg"]];
			if (!type) return NULL;
			NSData *data = [board dataForType:type];
			if (!data.length) return NULL;
			NSBitmapImageRep *image = [NSBitmapImageRep imageRepWithData:data];
			png = [image representationUsingType:NSBitmapImageFileTypePNG properties:@{}];
		}
		return CFBridgingRetain(png);
	}
}
*/
import "C"

import (
	"unsafe"

	"gioui.org/io/clipboard"
)

// ClipboardAttachment supplements Gio's text-only macOS clipboard reader.
func (w *Window) ClipboardAttachment() (typ string, content []byte) {
	w.Run(func() {
		var files C.int
		data := C.readAttachment(&files)
		if data == 0 {
			return
		}
		defer C.CFRelease(C.CFTypeRef(data))
		n := C.CFDataGetLength(data)
		if n <= 0 || n > 1<<31-1 {
			return
		}
		typ = clipboard.TypePNG
		if files != 0 {
			typ = clipboard.TypeURIList
		}
		content = C.GoBytes(unsafe.Pointer(C.CFDataGetBytePtr(data)), C.int(n))
	})
	return
}
