// SPDX-License-Identifier: Unlicense OR MIT

//go:build cgo

package mediacodec

/*
#cgo LDFLAGS: -lmediandk -landroid -lEGL -lGLESv2 -ldl

#include <dlfcn.h>
#include <pthread.h>
#include <stdint.h>
#include <stdlib.h>
#include <string.h>
#include <time.h>
#include <sys/system_properties.h>
#include <EGL/egl.h>
#include <EGL/eglext.h>
#include <GLES2/gl2.h>
#include <GLES2/gl2ext.h>
#include <media/NdkImage.h>
#include <media/NdkImageReader.h>

// What Android has from 8 on, and the client runs on 7. The types are of
// android/hardware_buffer.h, which declares the calls for 8 alone.
typedef struct AHardwareBuffer gl_buffer;
typedef struct {
	uint32_t width, height, layers, format;
	uint64_t usage;
	uint32_t stride, rfu0;
	uint64_t rfu1;
} gl_buffer_desc;
typedef media_status_t (*new_reader)(int32_t, int32_t, int32_t, uint64_t, int32_t, AImageReader **);
typedef media_status_t (*get_buffer)(const AImage *, gl_buffer **);
typedef void (*describe_buffer)(const gl_buffer *, gl_buffer_desc *);
typedef EGLClientBuffer (*client_buffer)(const gl_buffer *);

// Pictures in a format of the decoder's own, that only the GPU reads:
// AIMAGE_FORMAT_PRIVATE and AHARDWAREBUFFER_USAGE_GPU_SAMPLED_IMAGE.
enum { format_private = 0x22, usage_sampled = 1 << 8 };

static struct {
	pthread_once_t once;
	new_reader reader;
	get_buffer buffer;
	describe_buffer describe;
	client_buffer client;
	PFNEGLCREATEIMAGEKHRPROC create;
	PFNEGLDESTROYIMAGEKHRPROC destroy;
	PFNGLEGLIMAGETARGETTEXTURE2DOESPROC target;
} calls = {.once = PTHREAD_ONCE_INIT};

static void find_calls(void) {
	void *media = dlopen("libmediandk.so", RTLD_NOW), *android = dlopen("libandroid.so", RTLD_NOW);
	if (!media || !android) {
		return;
	}
	calls.reader = (new_reader)dlsym(media, "AImageReader_newWithUsage");
	calls.buffer = (get_buffer)dlsym(media, "AImage_getHardwareBuffer");
	calls.describe = (describe_buffer)dlsym(android, "AHardwareBuffer_describe");
	calls.client = (client_buffer)eglGetProcAddress("eglGetNativeClientBufferANDROID");
	calls.create = (PFNEGLCREATEIMAGEKHRPROC)eglGetProcAddress("eglCreateImageKHR");
	calls.destroy = (PFNEGLDESTROYIMAGEKHRPROC)eglGetProcAddress("eglDestroyImageKHR");
	calls.target = (PFNGLEGLIMAGETARGETTEXTURE2DOESPROC)eglGetProcAddress("glEGLImageTargetTexture2DOES");
}

// Whether the system's service of graphic buffers is the one of Waydroid over
// Mesa. Decoders of two GIFs asking it at once, as those of animated avatars
// shown together do, hang a thread of it, and with it whoever waits for a
// buffer; then it dies in dri_flush, and Android starts anew. By its crashes,
// its threads share a context of Mesa's that is made for one.
static int buffers_race(void) {
	char name[PROP_VALUE_MAX] = "";
	__system_property_get("ro.hardware.gralloc", name);
	return strcmp(name, "minigbm_gbm_mesa") == 0;
}

static int have_calls(void) {
	pthread_once(&calls.once, find_calls);
	return calls.reader && calls.buffer && calls.describe && calls.client && calls.create && calls.destroy && calls.target;
}

// A queue of pictures from a decoder, the one taken last of them held.
typedef struct {
	AImageReader *reader;
	ANativeWindow *window; // the reader's
	AImage *image;
	pthread_mutex_t lock;
	pthread_cond_t came;
	int ready;
} gl_surface;

static void image_came(void *context, AImageReader *reader) {
	gl_surface *s = context;
	pthread_mutex_lock(&s->lock);
	s->ready++;
	pthread_cond_signal(&s->came);
	pthread_mutex_unlock(&s->lock);
}

static void surface_close(gl_surface *s) {
	if (s->reader) {
		AImageReader_setImageListener(s->reader, NULL);
		if (s->image) {
			AImage_delete(s->image);
		}
		AImageReader_delete(s->reader);
	}
	pthread_cond_destroy(&s->came);
	pthread_mutex_destroy(&s->lock);
	free(s);
}

static gl_surface *surface_open(int32_t width, int32_t height) {
	if (!have_calls()) {
		return NULL;
	}
	gl_surface *s = calloc(1, sizeof *s);
	if (!s) {
		return NULL;
	}
	pthread_mutex_init(&s->lock, NULL);
	pthread_condattr_t attr;
	pthread_condattr_init(&attr);
	pthread_condattr_setclock(&attr, CLOCK_MONOTONIC);
	pthread_cond_init(&s->came, &attr);
	pthread_condattr_destroy(&attr);
	// One held, one on its way, and one to spare.
	AImageReader_ImageListener listener = {.context = s, .onImageAvailable = image_came};
	if (calls.reader(width, height, format_private, usage_sampled, 3, &s->reader) != AMEDIA_OK ||
			AImageReader_setImageListener(s->reader, &listener) != AMEDIA_OK ||
			AImageReader_getWindow(s->reader, &s->window) != AMEDIA_OK) {
		surface_close(s);
		return NULL;
	}
	return s;
}

// Waits for the next picture and holds it in place of the last: 0, 1 where
// none came, or an error of the reader's.
static int surface_take(gl_surface *s, int64_t wait_ns) {
	struct timespec until;
	clock_gettime(CLOCK_MONOTONIC, &until);
	wait_ns += until.tv_nsec;
	until.tv_sec += wait_ns / 1000000000;
	until.tv_nsec = wait_ns % 1000000000;
	pthread_mutex_lock(&s->lock);
	while (s->ready == 0) {
		if (pthread_cond_timedwait(&s->came, &s->lock, &until) != 0) {
			break;
		}
	}
	int ready = s->ready > 0;
	s->ready -= ready;
	pthread_mutex_unlock(&s->lock);
	if (!ready) {
		return 1;
	}
	AImage *next = NULL;
	// It waits for the decoder to have written the picture.
	media_status_t status = AImageReader_acquireNextImage(s->reader, &next);
	if (status != AMEDIA_OK) {
		return status;
	}
	if (s->image) {
		AImage_delete(s->image);
	}
	s->image = next;
	return 0;
}

// The one context that scales, for every surface: scaling a picture takes
// about a millisecond, and a context some megabytes. It is there while a
// surface is, and is current only within a call.
static struct {
	pthread_mutex_t lock;
	int users;
	EGLDisplay display;
	EGLContext context;
	EGLSurface surface;
	GLuint program, picture, tile, frame;
	GLint area, step, taps;
	int width, height; // of tile
} gl = {.lock = PTHREAD_MUTEX_INITIALIZER, .display = EGL_NO_DISPLAY, .context = EGL_NO_CONTEXT, .surface = EGL_NO_SURFACE};

static const char vertex_source[] =
	"attribute vec2 corner;\n"
	"uniform vec4 area;\n"
	"varying vec2 at;\n"
	"void main() {\n"
	"	gl_Position = vec4(corner * 2.0 - 1.0, 0.0, 1.0);\n"
	"	at = area.xy + corner * area.zw;\n"
	"}\n";

// Each pixel is the average of what it covers in the picture, of up to 4x4
// reads, each the average of 2x2 of its pixels.
static const char fragment_source[] =
	"#extension GL_OES_EGL_image_external : require\n"
	"#ifdef GL_FRAGMENT_PRECISION_HIGH\n"
	"precision highp float;\n"
	"#else\n"
	"precision mediump float;\n"
	"#endif\n"
	"uniform samplerExternalOES picture;\n"
	"uniform vec2 step;\n"
	"uniform vec2 taps;\n"
	"varying vec2 at;\n"
	"void main() {\n"
	"	vec3 sum = vec3(0.0);\n"
	"	for (int y = 0; y < 4; y++) {\n"
	"		for (int x = 0; x < 4; x++) {\n"
	"			vec2 tap = vec2(float(x), float(y));\n"
	"			if (tap.x < taps.x && tap.y < taps.y) {\n"
	"				sum += texture2D(picture, at + ((tap + 0.5) / taps - 0.5) * step).rgb;\n"
	"			}\n"
	"		}\n"
	"	}\n"
	"	gl_FragColor = vec4(sum / (taps.x * taps.y), 1.0);\n"
	"}\n";

static GLuint compile(GLenum kind, const char *source) {
	GLuint s = glCreateShader(kind);
	glShaderSource(s, 1, &source, NULL);
	glCompileShader(s);
	GLint ok = 0;
	glGetShaderiv(s, GL_COMPILE_STATUS, &ok);
	if (!ok) {
		glDeleteShader(s);
		return 0;
	}
	return s;
}

// What was current on the thread before: it may be another's.
typedef struct {
	EGLDisplay display;
	EGLContext context;
	EGLSurface draw, read;
} gl_current;

static int gl_enter(gl_current *before) {
	before->display = eglGetCurrentDisplay();
	before->context = eglGetCurrentContext();
	before->draw = eglGetCurrentSurface(EGL_DRAW);
	before->read = eglGetCurrentSurface(EGL_READ);
	return eglMakeCurrent(gl.display, gl.surface, gl.surface, gl.context);
}

static void gl_leave(const gl_current *before) {
	eglMakeCurrent(gl.display, EGL_NO_SURFACE, EGL_NO_SURFACE, EGL_NO_CONTEXT);
	if (before->context != EGL_NO_CONTEXT) {
		eglMakeCurrent(before->display, before->draw, before->read, before->context);
	}
}

// Its lock is held. The display is the process's, and is left as it is.
static void gl_end(void) {
	if (gl.context != EGL_NO_CONTEXT) {
		// The objects go with the context.
		eglDestroyContext(gl.display, gl.context);
	}
	if (gl.surface != EGL_NO_SURFACE) {
		eglDestroySurface(gl.display, gl.surface);
	}
	gl.context = EGL_NO_CONTEXT;
	gl.surface = EGL_NO_SURFACE;
	gl.program = gl.picture = gl.tile = gl.frame = 0;
	gl.width = gl.height = 0;
}

static int gl_objects(void) {
	GLuint vertex = compile(GL_VERTEX_SHADER, vertex_source), fragment = compile(GL_FRAGMENT_SHADER, fragment_source);
	if (!vertex || !fragment) {
		return 0;
	}
	gl.program = glCreateProgram();
	glAttachShader(gl.program, vertex);
	glAttachShader(gl.program, fragment);
	glBindAttribLocation(gl.program, 0, "corner");
	glLinkProgram(gl.program);
	glDeleteShader(vertex);
	glDeleteShader(fragment);
	GLint ok = 0;
	glGetProgramiv(gl.program, GL_LINK_STATUS, &ok);
	if (!ok) {
		return 0;
	}
	gl.area = glGetUniformLocation(gl.program, "area");
	gl.step = glGetUniformLocation(gl.program, "step");
	gl.taps = glGetUniformLocation(gl.program, "taps");
	glGenTextures(1, &gl.picture);
	glGenTextures(1, &gl.tile);
	glGenFramebuffers(1, &gl.frame);
	glDisable(GL_DITHER);
	return glGetError() == GL_NO_ERROR;
}

// Its lock is held.
static int gl_start(void) {
	if (gl.context != EGL_NO_CONTEXT) {
		return 1;
	}
	gl.display = eglGetDisplay(EGL_DEFAULT_DISPLAY);
	if (gl.display == EGL_NO_DISPLAY || !eglInitialize(gl.display, NULL, NULL)) {
		return 0;
	}
	static const EGLint wanted[] = {EGL_RENDERABLE_TYPE, EGL_OPENGL_ES2_BIT, EGL_SURFACE_TYPE, EGL_PBUFFER_BIT,
		EGL_RED_SIZE, 8, EGL_GREEN_SIZE, 8, EGL_BLUE_SIZE, 8, EGL_NONE};
	static const EGLint version[] = {EGL_CONTEXT_CLIENT_VERSION, 2, EGL_NONE};
	static const EGLint small[] = {EGL_WIDTH, 1, EGL_HEIGHT, 1, EGL_NONE};
	EGLConfig config;
	EGLint n = 0;
	if (!eglChooseConfig(gl.display, wanted, &config, 1, &n) || n < 1) {
		return 0;
	}
	gl.context = eglCreateContext(gl.display, config, EGL_NO_CONTEXT, version);
	gl.surface = eglCreatePbufferSurface(gl.display, config, small);
	gl_current before;
	int ok = 0;
	if (gl.context != EGL_NO_CONTEXT && gl.surface != EGL_NO_SURFACE && gl_enter(&before)) {
		ok = gl_objects();
		gl_leave(&before);
	}
	if (!ok) {
		gl_end();
	}
	return ok;
}

static int gl_use(void) {
	pthread_mutex_lock(&gl.lock);
	int ok = gl_start();
	gl.users += ok;
	pthread_mutex_unlock(&gl.lock);
	return ok;
}

static void gl_unuse(void) {
	pthread_mutex_lock(&gl.lock);
	if (--gl.users == 0) {
		gl_end();
	}
	pthread_mutex_unlock(&gl.lock);
}

static float taps_of(float covered) {
	int n = (int)(covered / 2 + 0.99f);
	return n < 1 ? 1 : n > 4 ? 4 : n;
}

// Scales the picture of s into out, of width x height, rows from the top: 0,
// or where it failed. The context is current.
static int gl_draw(gl_surface *s, uint8_t *out, int width, int height) {
	while (glGetError() != GL_NO_ERROR) {
	}
	gl_buffer *buffer = NULL;
	if (calls.buffer(s->image, &buffer) != AMEDIA_OK || !buffer) {
		return 2;
	}
	// The picture is a part of the buffer, whose sides are multiples of the
	// codec's blocks.
	gl_buffer_desc d;
	memset(&d, 0, sizeof d);
	calls.describe(buffer, &d);
	AImageCropRect crop = {0, 0, 0, 0};
	if (AImage_getCropRect(s->image, &crop) != AMEDIA_OK || crop.right <= crop.left || crop.bottom <= crop.top) {
		crop = (AImageCropRect){0, 0, (int32_t)d.width, (int32_t)d.height};
	}
	if (d.width == 0 || d.height == 0) {
		return 3;
	}
	static const EGLint kept[] = {EGL_IMAGE_PRESERVED_KHR, EGL_TRUE, EGL_NONE};
	EGLImageKHR image = calls.create(gl.display, EGL_NO_CONTEXT, EGL_NATIVE_BUFFER_ANDROID, calls.client(buffer), kept);
	if (image == EGL_NO_IMAGE_KHR) {
		return 4;
	}
	glActiveTexture(GL_TEXTURE0);
	glBindTexture(GL_TEXTURE_EXTERNAL_OES, gl.picture);
	glTexParameteri(GL_TEXTURE_EXTERNAL_OES, GL_TEXTURE_MIN_FILTER, GL_LINEAR);
	glTexParameteri(GL_TEXTURE_EXTERNAL_OES, GL_TEXTURE_MAG_FILTER, GL_LINEAR);
	glTexParameteri(GL_TEXTURE_EXTERNAL_OES, GL_TEXTURE_WRAP_S, GL_CLAMP_TO_EDGE);
	glTexParameteri(GL_TEXTURE_EXTERNAL_OES, GL_TEXTURE_WRAP_T, GL_CLAMP_TO_EDGE);
	calls.target(GL_TEXTURE_EXTERNAL_OES, image);
	glBindFramebuffer(GL_FRAMEBUFFER, gl.frame);
	if (gl.width != width || gl.height != height) {
		glBindTexture(GL_TEXTURE_2D, gl.tile);
		glTexParameteri(GL_TEXTURE_2D, GL_TEXTURE_MIN_FILTER, GL_NEAREST);
		glTexParameteri(GL_TEXTURE_2D, GL_TEXTURE_MAG_FILTER, GL_NEAREST);
		glTexParameteri(GL_TEXTURE_2D, GL_TEXTURE_WRAP_S, GL_CLAMP_TO_EDGE);
		glTexParameteri(GL_TEXTURE_2D, GL_TEXTURE_WRAP_T, GL_CLAMP_TO_EDGE);
		glTexImage2D(GL_TEXTURE_2D, 0, GL_RGBA, width, height, 0, GL_RGBA, GL_UNSIGNED_BYTE, NULL);
		glFramebufferTexture2D(GL_FRAMEBUFFER, GL_COLOR_ATTACHMENT0, GL_TEXTURE_2D, gl.tile, 0);
		gl.width = width;
		gl.height = height;
	}
	int failed = 0;
	if (glCheckFramebufferStatus(GL_FRAMEBUFFER) != GL_FRAMEBUFFER_COMPLETE) {
		failed = 5;
	} else {
		static const GLfloat corners[] = {0, 0, 1, 0, 0, 1, 1, 1};
		float w = crop.right - crop.left, h = crop.bottom - crop.top;
		glViewport(0, 0, width, height);
		glUseProgram(gl.program);
		// The first row drawn is the first read, and the picture's top.
		glUniform4f(gl.area, crop.left / (float)d.width, crop.top / (float)d.height, w / d.width, h / d.height);
		glUniform2f(gl.step, w / d.width / width, h / d.height / height);
		glUniform2f(gl.taps, taps_of(w / width), taps_of(h / height));
		glVertexAttribPointer(0, 2, GL_FLOAT, GL_FALSE, 0, corners);
		glEnableVertexAttribArray(0);
		glDrawArrays(GL_TRIANGLE_STRIP, 0, 4);
		glPixelStorei(GL_PACK_ALIGNMENT, 4);
		// It waits for the GPU, which then needs the picture no more.
		glReadPixels(0, 0, width, height, GL_RGBA, GL_UNSIGNED_BYTE, out);
		if (glGetError() != GL_NO_ERROR) {
			failed = 6;
		}
	}
	calls.destroy(gl.display, image);
	return failed;
}

static int surface_render(gl_surface *s, uint8_t *out, int width, int height) {
	if (!s->image) {
		return 1;
	}
	int failed = 7;
	pthread_mutex_lock(&gl.lock);
	// A context is lost with a reset of the GPU: another is made, once.
	for (int turn = 0; failed && turn < 2; turn++) {
		if (turn > 0) {
			gl_end();
		}
		gl_current before;
		if (!gl_start()) {
			break;
		}
		if (gl_enter(&before)) {
			failed = gl_draw(s, out, width, height);
			gl_leave(&before);
		}
	}
	pthread_mutex_unlock(&gl.lock);
	return failed;
}
*/
import "C"

import (
	"errors"
	"fmt"
	"image"
	"time"
	"unsafe"
)

// glSurface has a decoder's pictures in the GPU's memory, as buffers of the
// system's (AImageReader), which OpenGL ES reads as textures: Android from 8
// on has what it takes.
type glSurface struct{ s *C.gl_surface }

func openSurface(width, height int) (surface, error) {
	if C.buffers_race() != 0 {
		return nil, unsupported("graphic buffers are not safe to ask for here (minigbm_gbm_mesa)")
	}
	s := C.surface_open(C.int32_t(width), C.int32_t(height))
	if s == nil {
		return nil, unsupported("pictures of %dx%d in the GPU's memory", width, height)
	}
	if C.gl_use() == 0 {
		C.surface_close(s)
		return nil, unsupported("no OpenGL ES to scale with")
	}
	return &glSurface{s}, nil
}

func (g *glSurface) window() *C.ANativeWindow { return g.s.window }

func (g *glSurface) take(wait time.Duration) error {
	switch status := C.surface_take(g.s, C.int64_t(wait)); status {
	case 0:
		return nil
	case 1:
		return errors.New("mediacodec: the picture did not come to the GPU")
	default:
		return fmt.Errorf("mediacodec: the picture not taken: %d", int(status))
	}
}

func (g *glSurface) render(dst *image.RGBA) error {
	size := dst.Rect.Size()
	if size.X <= 0 || size.Y <= 0 || size.X > MaxSide || size.Y > MaxSide || dst.Stride != 4*size.X {
		return fmt.Errorf("mediacodec: a picture of %v in rows of %d bytes", size, dst.Stride)
	}
	if failed := C.surface_render(g.s, (*C.uint8_t)(unsafe.SliceData(dst.Pix)), C.int(size.X), C.int(size.Y)); failed != 0 {
		return fmt.Errorf("mediacodec: the GPU did not scale the picture: %d", int(failed))
	}
	return nil
}

func (g *glSurface) close() {
	C.surface_close(g.s)
	C.gl_unuse()
	g.s = nil
}
