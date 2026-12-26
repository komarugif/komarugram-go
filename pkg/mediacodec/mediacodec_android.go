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

// The NDK declares these from Android 9 on, and the client runs on 7.
typedef bool (*get_rect)(AMediaFormat *, const char *, int32_t *, int32_t *, int32_t *, int32_t *);
typedef media_status_t (*get_name)(AMediaCodec *, char **);
typedef void (*release_name)(AMediaCodec *, char *);

static void *symbol(const char *name) {
	void *lib = dlopen("libmediandk.so", RTLD_NOW);
	return lib ? dlsym(lib, name) : NULL;
}

typedef struct {
	int64_t at_us;
	int32_t index, offset, size;
	uint32_t flags;
} mc_output;

typedef struct {
	int32_t color, width, height, stride, rows;
	// Of the picture shown, right and bottom included; cropped is 0 where the
	// decoder does not tell.
	int32_t left, top, right, bottom, cropped;
} mc_picture;

// Makes and starts a decoder. config is n parts one after another, of sizes.
static media_status_t mc_open(AMediaCodec **out, const char *mime, int32_t width, int32_t height, int32_t rate, int32_t channels,
		int32_t max_input, const uint8_t *config, const int32_t *sizes, int32_t n, ANativeWindow *window) {
	*out = NULL;
	AMediaCodec *codec = AMediaCodec_createDecoderByType(mime);
	if (!codec) {
		return AMEDIA_ERROR_UNSUPPORTED;
	}
	AMediaFormat *f = AMediaFormat_new();
	AMediaFormat_setString(f, "mime", mime);
	if (width > 0) {
		AMediaFormat_setInt32(f, "width", width);
		AMediaFormat_setInt32(f, "height", height);
		// COLOR_FormatYUV420Flexible: in memory, in planes the format put
		// out tells of.
		// Pictures for a surface are laid out as the GPU likes.
		if (!window) {
			AMediaFormat_setInt32(f, "color-format", 0x7f420888);
		}
		// Not "low-latency": a codec that has no such mode refuses to be
		// configured with it, as Android's own in software do.
	} else {
		AMediaFormat_setInt32(f, "sample-rate", rate);
		AMediaFormat_setInt32(f, "channel-count", channels);
	}
	if (max_input > 0) {
		AMediaFormat_setInt32(f, "max-input-size", max_input);
	}
	static const char *const keys[] = {"csd-0", "csd-1", "csd-2"};
	for (int32_t i = 0; i < n && i < 3; i++) {
		AMediaFormat_setBuffer(f, keys[i], (void *)config, sizes[i]);
		config += sizes[i];
	}
	media_status_t status = AMediaCodec_configure(codec, f, window, NULL, 0);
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

static void mc_name(AMediaCodec *codec, char *out, size_t size) {
	out[0] = 0;
	get_name get = (get_name)symbol("AMediaCodec_getName");
	release_name release = (release_name)symbol("AMediaCodec_releaseName");
	char *name = NULL;
	if (get && release && get(codec, &name) == AMEDIA_OK && name) {
		strncpy(out, name, size - 1);
		out[size - 1] = 0;
		release(codec, name);
	}
}

static int32_t mc_input(AMediaCodec *codec, int64_t wait_us) {
	return (int32_t)AMediaCodec_dequeueInputBuffer(codec, wait_us);
}

// Fills an input buffer and sends it; -1 where the sample does not fit.
static int32_t mc_queue(AMediaCodec *codec, int32_t index, const uint8_t *data, int32_t size, int64_t at_us, int32_t end) {
	size_t room = 0;
	uint8_t *in = AMediaCodec_getInputBuffer(codec, index, &room);
	if (!in || (size_t)size > room) {
		return -1;
	}
	if (size > 0) {
		memcpy(in, data, size);
	}
	return AMediaCodec_queueInputBuffer(codec, index, 0, size, at_us, end ? AMEDIACODEC_BUFFER_FLAG_END_OF_STREAM : 0);
}

static int32_t mc_dequeue(AMediaCodec *codec, int64_t wait_us, mc_output *out) {
	AMediaCodecBufferInfo info;
	memset(&info, 0, sizeof info);
	out->index = (int32_t)AMediaCodec_dequeueOutputBuffer(codec, &info, wait_us);
	out->offset = info.offset;
	out->size = info.size;
	out->at_us = info.presentationTimeUs;
	out->flags = info.flags;
	return out->index;
}

static void mc_layout(AMediaCodec *codec, mc_picture *p) {
	memset(p, 0, sizeof *p);
	AMediaFormat *f = AMediaCodec_getOutputFormat(codec);
	if (!f) {
		return;
	}
	AMediaFormat_getInt32(f, "color-format", &p->color);
	AMediaFormat_getInt32(f, "width", &p->width);
	AMediaFormat_getInt32(f, "height", &p->height);
	AMediaFormat_getInt32(f, "stride", &p->stride);
	AMediaFormat_getInt32(f, "slice-height", &p->rows);
	get_rect get = (get_rect)symbol("AMediaFormat_getRect");
	p->cropped = get && get(f, "crop", &p->left, &p->top, &p->right, &p->bottom);
	AMediaFormat_delete(f);
}

static void mc_sound(AMediaCodec *codec, int32_t *rate, int32_t *channels, int32_t *encoding) {
	*rate = *channels = 0;
	*encoding = 2;
	AMediaFormat *f = AMediaCodec_getOutputFormat(codec);
	if (!f) {
		return;
	}
	AMediaFormat_getInt32(f, "sample-rate", rate);
	AMediaFormat_getInt32(f, "channel-count", channels);
	AMediaFormat_getInt32(f, "pcm-encoding", encoding);
	AMediaFormat_delete(f);
}

static void mc_close(AMediaCodec *codec) {
	AMediaCodec_stop(codec);
	AMediaCodec_delete(codec);
}
*/
import "C"

import (
	"fmt"
	"log"
	"sync"
	"time"
	"unsafe"
)

const supported = true

// flagKey is BUFFER_FLAG_KEY_FRAME, which the NDK names only from Android 14
// on.
const flagKey = 1

// ndk is a decoder of Android's.
type ndk struct {
	codec *C.AMediaCodec
	// width and height are of the video asked for: what a decoder that does
	// not tell the picture's place in its buffers shows.
	width, height int
	// changed is set when what is put out is laid out anew: shown, rate and
	// channels are of before.
	changed        bool
	shown          layout
	rate, channels int
}

// opening has the codecs made, configured and started one after another.
// Android 13's client of its OMX codecs dies when several threads do that at
// once, as the stickers of a set shown together did, and the process with it
// (SIGSEGV in the thread CodecLooper). They may end at the same time.
//
// The wait for a turn has an end: a service of the system's that hangs keeps
// the codec being made for ever, and what comes after goes on in the sandbox.
var opening = newTurns()

// inTurn makes a codec with start in its turn.
func inTurn(start func() C.media_status_t) error {
	if !opening.enter(stuck) {
		return unsupported("the system is still making another codec")
	}
	defer opening.leave()
	if status := start(); status != C.AMEDIA_OK {
		return unsupported("status %d", int(status))
	}
	return nil
}

// told holds the types whose decoder the log has named.
var told sync.Map

func open(f format) (backend, error) {
	mime := C.CString(f.mime)
	defer C.free(unsafe.Pointer(mime))
	var config []byte
	var sizes []C.int32_t
	for _, part := range f.config {
		if len(part) > 0 {
			config = append(config, part...)
			sizes = append(sizes, C.int32_t(len(part)))
		}
	}
	d := &ndk{width: f.width, height: f.height, changed: true}
	// Room for a sample with the headers before it.
	room := 0
	if f.maxInput > 0 {
		room = max(f.maxInput+len(config)+64, 64<<10)
	}
	var window *C.ANativeWindow
	if s, ok := f.surface.(*glSurface); ok {
		window = s.window()
	}
	err := inTurn(func() C.media_status_t {
		return C.mc_open(&d.codec, mime, C.int32_t(f.width), C.int32_t(f.height), C.int32_t(f.rate), C.int32_t(f.channels), C.int32_t(room),
			(*C.uint8_t)(unsafe.SliceData(config)), unsafe.SliceData(sizes), C.int32_t(len(sizes)), window)
	})
	if err != nil {
		return nil, fmt.Errorf("%s of %dx%d: %w", f.mime, f.width, f.height, err)
	}
	if _, known := told.LoadOrStore(f.mime, true); !known {
		log.Printf("mediacodec: %s is decoded by %q", f.mime, d.name())
	}
	return d, nil
}

// name is what the system calls the codec, "" before Android 9.
func (d *ndk) name() string {
	var name [128]C.char
	C.mc_name(d.codec, &name[0], C.size_t(len(name)))
	return C.GoString(&name[0])
}

func (d *ndk) input(wait time.Duration) (int, error) {
	switch i := C.mc_input(d.codec, C.int64_t(wait.Microseconds())); {
	case i >= 0:
		return int(i), nil
	case i == C.AMEDIACODEC_INFO_TRY_AGAIN_LATER:
		return -1, nil
	default:
		return -1, fmt.Errorf("mediacodec: no input buffer: %d", int(i))
	}
}

func (d *ndk) queue(index int, data []byte, at time.Duration, end bool) error {
	last := C.int32_t(0)
	if end {
		last = 1
	}
	if s := C.mc_queue(d.codec, C.int32_t(index), (*C.uint8_t)(unsafe.SliceData(data)), C.int32_t(len(data)), C.int64_t(at.Microseconds()), last); s != 0 {
		return fmt.Errorf("mediacodec: a sample of %d bytes not taken: %d", len(data), int(s))
	}
	return nil
}

func (d *ndk) output(wait time.Duration) (output, error) {
	for {
		var o C.mc_output
		switch i := C.mc_dequeue(d.codec, C.int64_t(wait.Microseconds()), &o); {
		case i >= 0:
			return output{index: int(i), offset: int(o.offset), size: int(o.size), at: time.Duration(o.at_us) * time.Microsecond,
				end: o.flags&C.AMEDIACODEC_BUFFER_FLAG_END_OF_STREAM != 0, config: o.flags&C.AMEDIACODEC_BUFFER_FLAG_CODEC_CONFIG != 0, key: o.flags&flagKey != 0}, nil
		case i == C.AMEDIACODEC_INFO_TRY_AGAIN_LATER:
			return output{index: -1}, nil
		case i == C.AMEDIACODEC_INFO_OUTPUT_FORMAT_CHANGED:
			d.changed = true
		case i == C.AMEDIACODEC_INFO_OUTPUT_BUFFERS_CHANGED:
		default:
			return output{index: -1}, fmt.Errorf("mediacodec: the codec failed: %d", int(i))
		}
	}
}

func (d *ndk) data(o output) ([]byte, error) {
	var size C.size_t
	p := C.AMediaCodec_getOutputBuffer(d.codec, C.size_t(o.index), &size)
	if p == nil || o.offset < 0 || o.size < 0 || o.offset+o.size > int(size) {
		return nil, fmt.Errorf("mediacodec: %d bytes at %d in an output buffer of %d", o.size, o.offset, int(size))
	}
	return unsafe.Slice((*byte)(unsafe.Pointer(p)), int(size))[o.offset : o.offset+o.size], nil
}

func (d *ndk) release(index int, show bool) error {
	if s := C.AMediaCodec_releaseOutputBuffer(d.codec, C.size_t(index), C.bool(show)); s != C.AMEDIA_OK {
		return fmt.Errorf("mediacodec: an output buffer not released: %d", int(s))
	}
	return nil
}

func (d *ndk) picture() (layout, error) {
	if !d.changed {
		return d.shown, nil
	}
	var p C.mc_picture
	C.mc_layout(d.codec, &p)
	l := layout{color: int(p.color), width: int(p.width), height: int(p.height), stride: int(p.stride), rows: int(p.rows)}
	if l.width <= 0 || l.height <= 0 {
		return layout{}, fmt.Errorf("mediacodec: the decoder does not tell its pictures' size")
	}
	// Decoders that lay pictures out with no room between leave these out.
	if l.stride <= 0 {
		l.stride = l.width
	}
	if l.rows <= 0 {
		l.rows = l.height
	}
	if p.cropped != 0 {
		l.left, l.top = int(p.left), int(p.top)
		l.width, l.height = int(p.right-p.left)+1, int(p.bottom-p.top)+1
	} else {
		l.width, l.height = min(l.width, d.width), min(l.height, d.height)
	}
	d.shown, d.changed = l, false
	return l, nil
}

func (d *ndk) sound() (rate, channels int, err error) {
	if d.changed {
		var r, c, encoding C.int32_t
		C.mc_sound(d.codec, &r, &c, &encoding)
		if encoding != 2 {
			return 0, 0, unsupported("samples of encoding %d", int(encoding))
		}
		d.rate, d.channels, d.changed = int(r), int(c), false
	}
	return d.rate, d.channels, nil
}

func (d *ndk) flush() error {
	if s := C.AMediaCodec_flush(d.codec); s != C.AMEDIA_OK {
		return fmt.Errorf("mediacodec: not flushed: %d", int(s))
	}
	return nil
}

func (d *ndk) close() {
	C.mc_close(d.codec)
	d.codec = nil
}
