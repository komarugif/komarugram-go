// SPDX-License-Identifier: Unlicense OR MIT

//go:build cgo

package camera

/*
#cgo LDFLAGS: -lcamera2ndk -lmediandk

#include <pthread.h>
#include <stdint.h>
#include <stdlib.h>
#include <string.h>
#include <time.h>
#include <camera/NdkCameraDevice.h>
#include <camera/NdkCameraManager.h>
#include <camera/NdkCameraMetadata.h>
#include <camera/NdkCaptureRequest.h>
#include <media/NdkImage.h>
#include <media/NdkImageReader.h>

typedef struct {
	char id[64];
	int32_t front, orientation, width, height;
} cam_info;

// Lists the cameras that give pictures, room of them at most, and with each
// the smallest size whose short side is least or more, else the largest there
// is. Returns how many, or an error below 0.
static int cam_list(cam_info *out, int room, int32_t least) {
	ACameraManager *manager = ACameraManager_create();
	ACameraIdList *ids = NULL;
	camera_status_t status = ACameraManager_getCameraIdList(manager, &ids);
	if (status != ACAMERA_OK) {
		ACameraManager_delete(manager);
		return status;
	}
	int n = 0;
	for (int i = 0; i < ids->numCameras && n < room; i++) {
		ACameraMetadata *about = NULL;
		if (strlen(ids->cameraIds[i]) >= sizeof out[n].id || ACameraManager_getCameraCharacteristics(manager, ids->cameraIds[i], &about) != ACAMERA_OK) {
			continue;
		}
		cam_info c;
		memset(&c, 0, sizeof c);
		strcpy(c.id, ids->cameraIds[i]);
		ACameraMetadata_const_entry e;
		if (ACameraMetadata_getConstEntry(about, ACAMERA_LENS_FACING, &e) == ACAMERA_OK && e.count > 0) {
			c.front = e.data.u8[0] == ACAMERA_LENS_FACING_FRONT;
		}
		if (ACameraMetadata_getConstEntry(about, ACAMERA_SENSOR_ORIENTATION, &e) == ACAMERA_OK && e.count > 0) {
			c.orientation = e.data.i32[0];
		}
		if (ACameraMetadata_getConstEntry(about, ACAMERA_SCALER_AVAILABLE_STREAM_CONFIGURATIONS, &e) == ACAMERA_OK) {
			for (uint32_t k = 0; k + 3 < e.count; k += 4) {
				const int32_t *s = e.data.i32 + k;
				if (s[0] != AIMAGE_FORMAT_YUV_420_888 || s[3] != ACAMERA_SCALER_AVAILABLE_STREAM_CONFIGURATIONS_OUTPUT) {
					continue;
				}
				int64_t area = (int64_t)s[1] * s[2], had = (int64_t)c.width * c.height;
				int good = (s[1] < s[2] ? s[1] : s[2]) >= least, was = had > 0 && (c.width < c.height ? c.width : c.height) >= least;
				if (had == 0 || (good && !was) || (good == was && (good ? area < had : area > had))) {
					c.width = s[1];
					c.height = s[2];
				}
			}
		}
		ACameraMetadata_free(about);
		if (c.width > 0) {
			out[n++] = c;
		}
	}
	ACameraManager_deleteCameraIdList(ids);
	ACameraManager_delete(manager);
	return n;
}

typedef struct {
	ACameraManager *manager;
	ACameraDevice *device;
	AImageReader *reader;
	ACaptureSessionOutputContainer *outputs;
	ACaptureSessionOutput *output;
	ACameraOutputTarget *target;
	ACaptureRequest *request;
	ACameraCaptureSession *session;
	pthread_mutex_t lock;
	pthread_cond_t came;
	int ready, lost; // lost is why the camera went, 1 where another app took it
	AImage *image;
} cam;

typedef struct {
	int32_t width, height, y_stride, c_stride, c_step, y_size, cb_size, cr_size;
	uint8_t *y, *cb, *cr;
	int64_t at; // in ns, on the camera's clock
} cam_picture;

static void cam_went(cam *c, int why) {
	pthread_mutex_lock(&c->lock);
	if (!c->lost) {
		c->lost = why;
	}
	pthread_cond_signal(&c->came);
	pthread_mutex_unlock(&c->lock);
}

static void on_disconnected(void *context, ACameraDevice *device) { cam_went(context, 1); }
static void on_error(void *context, ACameraDevice *device, int error) { cam_went(context, 100 + error); }
static void on_session(void *context, ACameraCaptureSession *session) {}

static void on_image(void *context, AImageReader *reader) {
	cam *c = context;
	pthread_mutex_lock(&c->lock);
	c->ready = 1;
	pthread_cond_signal(&c->came);
	pthread_mutex_unlock(&c->lock);
}

static void cam_close(cam *c) {
	if (c->session) {
		ACameraCaptureSession_stopRepeating(c->session);
		ACameraCaptureSession_close(c->session);
	}
	if (c->device) {
		ACameraDevice_close(c->device);
	}
	if (c->request) {
		ACaptureRequest_free(c->request);
	}
	if (c->target) {
		ACameraOutputTarget_free(c->target);
	}
	if (c->outputs) {
		ACaptureSessionOutputContainer_free(c->outputs);
	}
	if (c->output) {
		ACaptureSessionOutput_free(c->output);
	}
	if (c->reader) {
		AImageReader_setImageListener(c->reader, NULL);
		if (c->image) {
			AImage_delete(c->image);
		}
		AImageReader_delete(c->reader);
	}
	ACameraManager_delete(c->manager);
	pthread_cond_destroy(&c->came);
	pthread_mutex_destroy(&c->lock);
	free(c);
}

// Lets the camera take fewer pictures a second in the dark, down to 15, each
// exposed for longer. Without a range for it the template's stays.
static void cam_dark(cam *c, const char *id) {
	ACameraMetadata *about = NULL;
	if (ACameraManager_getCameraCharacteristics(c->manager, id, &about) != ACAMERA_OK) {
		return;
	}
	ACameraMetadata_const_entry e;
	int32_t best[2] = {0, 0};
	if (ACameraMetadata_getConstEntry(about, ACAMERA_CONTROL_AE_AVAILABLE_TARGET_FPS_RANGES, &e) == ACAMERA_OK) {
		for (uint32_t i = 0; i + 1 < e.count; i += 2) {
			const int32_t *r = e.data.i32 + i;
			if (r[1] == 30 && r[0] >= 15 && (best[1] == 0 || r[0] < best[0])) {
				best[0] = r[0];
				best[1] = r[1];
			}
		}
	}
	ACameraMetadata_free(about);
	if (best[1] > 0) {
		ACaptureRequest_setEntry_i32(c->request, ACAMERA_CONTROL_AE_TARGET_FPS_RANGE, 2, best);
	}
}

static cam *cam_open(const char *id, int32_t width, int32_t height, int *failed) {
	cam *c = calloc(1, sizeof *c);
	if (!c) {
		*failed = 1;
		return NULL;
	}
	pthread_mutex_init(&c->lock, NULL);
	pthread_condattr_t attr;
	pthread_condattr_init(&attr);
	pthread_condattr_setclock(&attr, CLOCK_MONOTONIC);
	pthread_cond_init(&c->came, &attr);
	pthread_condattr_destroy(&attr);
	c->manager = ACameraManager_create();

	ACameraDevice_StateCallbacks device = {.context = c, .onDisconnected = on_disconnected, .onError = on_error};
	ACameraCaptureSession_stateCallbacks session = {.context = c, .onClosed = on_session, .onReady = on_session, .onActive = on_session};
	AImageReader_ImageListener listener = {.context = c, .onImageAvailable = on_image};
	ANativeWindow *window; // the reader's
	int r;
#define TRY(call) if ((r = (int)(call)) != 0) goto failed
	TRY(ACameraManager_openCamera(c->manager, id, &device, &c->device));
	TRY(AImageReader_new(width, height, AIMAGE_FORMAT_YUV_420_888, 4, &c->reader));
	TRY(AImageReader_setImageListener(c->reader, &listener));
	TRY(AImageReader_getWindow(c->reader, &window));
	TRY(ACaptureSessionOutput_create(window, &c->output));
	TRY(ACaptureSessionOutputContainer_create(&c->outputs));
	TRY(ACaptureSessionOutputContainer_add(c->outputs, c->output));
	TRY(ACameraOutputTarget_create(window, &c->target));
	TRY(ACameraDevice_createCaptureRequest(c->device, TEMPLATE_RECORD, &c->request));
	TRY(ACaptureRequest_addTarget(c->request, c->target));
	cam_dark(c, id);
	TRY(ACameraDevice_createCaptureSession(c->device, c->outputs, &session, &c->session));
	TRY(ACameraCaptureSession_setRepeatingRequest(c->session, NULL, 1, &c->request, NULL));
#undef TRY
	return c;
failed:
	*failed = r;
	cam_close(c);
	return NULL;
}

// Waits 100 ms at most for the newest picture, which stays until the next
// call: 1, 0 for none yet, or below 0 why there will be none.
static int cam_next(cam *c, cam_picture *p) {
	struct timespec until;
	clock_gettime(CLOCK_MONOTONIC, &until);
	until.tv_nsec += 100000000;
	if (until.tv_nsec >= 1000000000) {
		until.tv_nsec -= 1000000000;
		until.tv_sec++;
	}
	pthread_mutex_lock(&c->lock);
	while (!c->ready && !c->lost) {
		if (pthread_cond_timedwait(&c->came, &c->lock, &until) != 0) {
			break;
		}
	}
	int ready = c->ready, lost = c->lost;
	c->ready = 0;
	pthread_mutex_unlock(&c->lock);
	if (lost) {
		return -lost;
	}
	if (!ready) {
		return 0;
	}
	if (c->image) {
		AImage_delete(c->image);
		c->image = NULL;
	}
	if (AImageReader_acquireLatestImage(c->reader, &c->image) != AMEDIA_OK) {
		c->image = NULL;
		return 0;
	}
	int32_t step = 0;
	if (AImage_getWidth(c->image, &p->width) != AMEDIA_OK || AImage_getHeight(c->image, &p->height) != AMEDIA_OK ||
			AImage_getTimestamp(c->image, &p->at) != AMEDIA_OK ||
			AImage_getPlaneData(c->image, 0, &p->y, &p->y_size) != AMEDIA_OK ||
			AImage_getPlaneData(c->image, 1, &p->cb, &p->cb_size) != AMEDIA_OK ||
			AImage_getPlaneData(c->image, 2, &p->cr, &p->cr_size) != AMEDIA_OK ||
			AImage_getPlaneRowStride(c->image, 0, &p->y_stride) != AMEDIA_OK ||
			AImage_getPlaneRowStride(c->image, 1, &p->c_stride) != AMEDIA_OK ||
			AImage_getPlanePixelStride(c->image, 1, &p->c_step) != AMEDIA_OK ||
			AImage_getPlanePixelStride(c->image, 0, &step) != AMEDIA_OK || step != 1) {
		return 0;
	}
	return 1;
}
*/
import "C"

import (
	"fmt"
	"strconv"
	"time"
	"unsafe"

	"komarugram/pkg/intent"
)

// Lens is a camera of the device.
type Lens struct {
	id            string
	Front         bool
	orientation   int
	width, height int
}

// Lenses are the first camera on the front of the device and the first on its
// back, or whichever there is: the others there are for zoom and depth. Their
// pictures are the smallest with least lines at least, else the largest.
func Lenses(least int) ([]Lens, error) {
	var found [32]C.cam_info
	n := C.cam_list(&found[0], C.int(len(found)), C.int32_t(least))
	if n < 0 {
		return nil, cameraError(int(n))
	}
	var front, back []Lens
	for _, c := range found[:n] {
		l := Lens{id: C.GoString(&c.id[0]), Front: c.front != 0, orientation: int(c.orientation), width: int(c.width), height: int(c.height)}
		if l.Front {
			front = append(front, l)
		} else {
			back = append(back, l)
		}
	}
	all := append(front[:min(1, len(front))], back[:min(1, len(back))]...)
	if len(all) == 0 {
		return nil, ErrCamera
	}
	return all, nil
}

func cameraError(status int) error {
	err := ErrDevice
	switch status {
	case C.ACAMERA_ERROR_PERMISSION_DENIED, C.ACAMERA_ERROR_CAMERA_DISABLED:
		err = ErrAccess
	case C.ACAMERA_ERROR_CAMERA_IN_USE, C.ACAMERA_ERROR_MAX_CAMERA_IN_USE:
		err = ErrBusy
	}
	return fmt.Errorf("%w: camera status %d", err, status)
}

// OpenLens is a camera that gives pictures.
type OpenLens struct {
	Lens
	c *C.cam
	// Turn is how its pictures are turned to be upright, looked at anew every
	// so often: the device may be turned while it records.
	Turn   int
	looked time.Time
}

// Open starts it.
func (l Lens) Open() (*OpenLens, error) {
	id := C.CString(l.id)
	defer C.free(unsafe.Pointer(id))
	var failed C.int
	c := C.cam_open(id, C.int32_t(l.width), C.int32_t(l.height), &failed)
	if c == nil {
		return nil, cameraError(int(failed))
	}
	return &OpenLens{Lens: l, c: c}, nil
}

// Next is the newest picture, good until the next call, and when it was taken
// on the camera's clock; ok is false where none came for a while.
func (l *OpenLens) Next() (p Planes, at time.Duration, ok bool, err error) {
	var c C.cam_picture
	switch got := C.cam_next(l.c, &c); {
	case got == -1:
		return p, 0, false, fmt.Errorf("%w: another app took the camera", ErrBusy)
	case got < 0:
		return p, 0, false, fmt.Errorf("%w: camera error %d", ErrDevice, -int(got)-100)
	case got == 0:
		return p, 0, false, nil
	}
	bytes := func(data *C.uint8_t, size C.int32_t) []byte { return unsafe.Slice((*byte)(data), int(size)) }
	p = Planes{
		width: int(c.width), height: int(c.height), y: bytes(c.y, c.y_size), cb: bytes(c.cb, c.cb_size), cr: bytes(c.cr, c.cr_size),
		yStride: int(c.y_stride), cStride: int(c.c_stride), cStep: int(c.c_step),
	}
	if !p.valid() {
		return p, 0, false, fmt.Errorf("%w: a picture of %dx%d in %d bytes", ErrDevice, p.width, p.height, len(p.y))
	}
	if time.Since(l.looked) > time.Second/2 {
		l.looked = time.Now()
		if text, err := intent.Call("komarugram.camera.Screen", "turned", "", "", 0); err == nil {
			screen, _ := strconv.Atoi(text)
			l.Turn = uprightTurn(l.orientation, screen, l.Front)
		}
	}
	return p, time.Duration(c.at), true, nil
}

// Close lets go of the camera.
func (l *OpenLens) Close() { C.cam_close(l.c) }
