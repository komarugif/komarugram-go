// SPDX-License-Identifier: Unlicense OR MIT

//go:build cgo

package mediacodec

/*
#cgo LDFLAGS: -lmediandk -ldl

#include <dlfcn.h>
#include <stdint.h>
#include <stdlib.h>
#include <string.h>
#include <media/NdkMediaCodec.h>
#include <media/NdkMediaFormat.h>

// The NDK declares it from Android 9 on.
typedef AMediaFormat *(*get_format)(AMediaCodec *);

static media_status_t enc_open(AMediaCodec **out, const char *mime, int32_t width, int32_t height, int32_t frames, int32_t color,
		int32_t rate, int32_t channels, int32_t bits, int32_t live) {
	*out = NULL;
	AMediaCodec *codec = AMediaCodec_createEncoderByType(mime);
	if (!codec) {
		return AMEDIA_ERROR_UNSUPPORTED;
	}
	AMediaFormat *f = AMediaFormat_new();
	AMediaFormat_setString(f, "mime", mime);
	AMediaFormat_setInt32(f, "bitrate", bits);
	if (width > 0) {
		AMediaFormat_setInt32(f, "width", width);
		AMediaFormat_setInt32(f, "height", height);
		AMediaFormat_setInt32(f, "color-format", color);
		AMediaFormat_setInt32(f, "frame-rate", frames);
		AMediaFormat_setInt32(f, "i-frame-interval", live ? 3600 : 1);
		if (live) {
			AMediaFormat_setInt32(f, "bitrate-mode", 2); // constant
			AMediaFormat_setInt32(f, "latency", 1);
			AMediaFormat_setInt32(f, "priority", 0);
		}
		// BT.601 in the limited range, which is what players take a small
		// video for that does not tell.
		AMediaFormat_setInt32(f, "color-standard", 4);
		AMediaFormat_setInt32(f, "color-range", 2);
		AMediaFormat_setInt32(f, "color-transfer", 3);
	} else {
		AMediaFormat_setInt32(f, "sample-rate", rate);
		AMediaFormat_setInt32(f, "channel-count", channels);
		AMediaFormat_setInt32(f, "max-input-size", 8192);
		if (strcmp(mime, "audio/mp4a-latm") == 0) {
			AMediaFormat_setInt32(f, "aac-profile", 2);
		}
	}
	media_status_t status = AMediaCodec_configure(codec, f, NULL, NULL, AMEDIACODEC_CONFIGURE_FLAG_ENCODE);
	AMediaFormat_delete(f);
	if (status == AMEDIA_OK) {
		status = AMediaCodec_start(codec);
	}
	if (status != AMEDIA_OK) {
		AMediaCodec_delete(codec);
		return status;
	}
	*out = codec;
	return AMEDIA_OK;
}

// Changes the bits a second, unless bits is 0, and asks for a key frame.
static media_status_t enc_tune(AMediaCodec *codec, int32_t bits, int32_t key) {
	typedef media_status_t (*set_parameters)(AMediaCodec *, const AMediaFormat *);
	void *lib = dlopen("libmediandk.so", RTLD_NOW);
	set_parameters set = lib ? (set_parameters)dlsym(lib, "AMediaCodec_setParameters") : NULL;
	if (!set) {
		return AMEDIA_ERROR_UNSUPPORTED;
	}
	AMediaFormat *f = AMediaFormat_new();
	if (bits > 0) {
		AMediaFormat_setInt32(f, "video-bitrate", bits);
	}
	if (key) {
		AMediaFormat_setInt32(f, "request-sync", 0);
	}
	media_status_t status = set(codec, f);
	AMediaFormat_delete(f);
	return status;
}

// How the pictures sent are to lie; 0 is left where the system does not tell.
static void enc_takes(AMediaCodec *codec, int32_t *stride, int32_t *rows) {
	void *lib = dlopen("libmediandk.so", RTLD_NOW);
	get_format get = lib ? (get_format)dlsym(lib, "AMediaCodec_getInputFormat") : NULL;
	AMediaFormat *f = get ? get(codec) : NULL;
	if (f) {
		AMediaFormat_getInt32(f, "stride", stride);
		AMediaFormat_getInt32(f, "slice-height", rows);
		AMediaFormat_delete(f);
	}
}

// Copies header i of the output to out, of size room, and returns its size, 0
// for none.
static size_t enc_header(AMediaCodec *codec, int i, uint8_t *out, size_t room) {
	static const char *const keys[] = {"csd-0", "csd-1"};
	AMediaFormat *f = AMediaCodec_getOutputFormat(codec);
	void *data = NULL;
	size_t size = 0;
	if (!f) {
		return 0;
	}
	if (!AMediaFormat_getBuffer(f, keys[i], &data, &size) || size > room) {
		size = 0;
	}
	if (size > 0) {
		memcpy(out, data, size);
	}
	AMediaFormat_delete(f);
	return size;
}
*/
import "C"

import (
	"fmt"
	"log"
	"unsafe"
)

// ndkEncoder is an encoder of Android's.
type ndkEncoder struct {
	ndk
	in layout
}

func openEncoder(f EncoderFormat) (encoder, error) {
	mime := C.CString(f.MIME)
	defer C.free(unsafe.Pointer(mime))
	colors := []int{0}
	live := C.int32_t(0)
	if f.Live {
		live = 1
	}
	if f.Width > 0 {
		// Every encoder takes one of the two.
		colors = []int{colorNV12, colorI420}
	}
	var err error
	for _, color := range colors {
		e := &ndkEncoder{ndk: ndk{changed: true}}
		err = inTurn(func() C.media_status_t {
			return C.enc_open(&e.codec, mime, C.int32_t(f.Width), C.int32_t(f.Height), C.int32_t(f.FrameRate), C.int32_t(color),
				C.int32_t(f.Rate), C.int32_t(f.Channels), C.int32_t(f.BitRate), live)
		})
		if err != nil {
			continue
		}
		var stride, rows C.int32_t
		if f.Width > 0 {
			C.enc_takes(e.codec, &stride, &rows)
		}
		e.in = layout{color: color, width: f.Width, height: f.Height, stride: max(int(stride), f.Width), rows: max(int(rows), f.Height)}
		if _, known := told.LoadOrStore("encoder "+f.MIME, true); !known {
			log.Printf("mediacodec: %s is encoded by %q", f.MIME, e.name())
		}
		return e, nil
	}
	return nil, fmt.Errorf("no encoder of %s: %w", f.MIME, err)
}

func (e *ndkEncoder) takes() layout { return e.in }

func (e *ndkEncoder) tune(bits int, key bool) error {
	asked := C.int32_t(0)
	if key {
		asked = 1
	}
	switch status := C.enc_tune(e.codec, C.int32_t(bits), asked); status {
	case C.AMEDIA_OK:
		return nil
	case C.AMEDIA_ERROR_UNSUPPORTED:
		return unsupported("changing an encoder that runs")
	default:
		return fmt.Errorf("mediacodec: changing an encoder: status %d", int(status))
	}
}

func (e *ndkEncoder) headers() []byte {
	var all []byte
	for i := range 2 {
		part := make([]byte, 4096)
		all = append(all, part[:C.enc_header(e.codec, C.int(i), (*C.uint8_t)(unsafe.SliceData(part)), C.size_t(len(part)))]...)
	}
	return all
}
