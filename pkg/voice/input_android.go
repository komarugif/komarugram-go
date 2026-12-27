// SPDX-License-Identifier: Unlicense OR MIT

//go:build cgo

package voice

/*
#cgo LDFLAGS: -lOpenSLES -ldl

#include <dlfcn.h>
#include <pthread.h>
#include <stdint.h>
#include <stdlib.h>
#include <string.h>
#include <time.h>
#include <SLES/OpenSLES.h>
#include <SLES/OpenSLES_Android.h>
#include <SLES/OpenSLES_AndroidConfiguration.h>

// The microphone fills blocks of 20 ms, which wait in a ring of a second for
// Go to take them.
enum { block = 960, blocks = 4, ring = 50 };

// The interface's id by its name. The names themselves are not the system's in
// the client: Oboe (third_party/oto) defines them anew, as null.
static SLInterfaceID mic_id(const char *name) {
	void *lib = dlopen("libOpenSLES.so", RTLD_NOW);
	const SLInterfaceID *id = lib ? (const SLInterfaceID *)dlsym(lib, name) : NULL;
	return id ? *id : NULL;
}

typedef struct {
	SLObjectItf engine, recorder;
	SLRecordItf record;
	SLAndroidSimpleBufferQueueItf queue;
	pthread_mutex_t lock;
	pthread_cond_t came;
	int16_t filling[blocks][block];
	int next; // of filling, the block that is full next
	int16_t full[ring][block];
	int first, count;
} microphone;

static void mic_filled(SLAndroidSimpleBufferQueueItf queue, void *context) {
	microphone *m = context;
	pthread_mutex_lock(&m->lock);
	if (m->count < ring) {
		memcpy(m->full[(m->first + m->count) % ring], m->filling[m->next], sizeof m->filling[0]);
		m->count++;
		pthread_cond_signal(&m->came);
	}
	pthread_mutex_unlock(&m->lock);
	(*queue)->Enqueue(queue, m->filling[m->next], sizeof m->filling[0]);
	m->next = (m->next + 1) % blocks;
}

static void mic_close(microphone *m) {
	if (m->record) {
		(*m->record)->SetRecordState(m->record, SL_RECORDSTATE_STOPPED);
	}
	// Destroy waits for a callback that runs.
	if (m->recorder) {
		(*m->recorder)->Destroy(m->recorder);
	}
	if (m->engine) {
		(*m->engine)->Destroy(m->engine);
	}
	pthread_cond_destroy(&m->came);
	pthread_mutex_destroy(&m->lock);
	free(m);
}

// Opens the microphone, for a call as the system cleans it for one.
static microphone *mic_open(int call, int *failed) {
	microphone *m = calloc(1, sizeof *m);
	if (!m) {
		*failed = 1;
		return NULL;
	}
	pthread_mutex_init(&m->lock, NULL);
	pthread_condattr_t attr;
	pthread_condattr_init(&attr);
	pthread_condattr_setclock(&attr, CLOCK_MONOTONIC);
	pthread_cond_init(&m->came, &attr);
	pthread_condattr_destroy(&attr);

	SLEngineItf engine;
	SLDataLocator_IODevice device = {SL_DATALOCATOR_IODEVICE, SL_IODEVICE_AUDIOINPUT, SL_DEFAULTDEVICEID_AUDIOINPUT, NULL};
	SLDataSource source = {&device, NULL};
	SLDataLocator_AndroidSimpleBufferQueue queue = {SL_DATALOCATOR_ANDROIDSIMPLEBUFFERQUEUE, blocks};
	SLDataFormat_PCM format = {SL_DATAFORMAT_PCM, 1, SL_SAMPLINGRATE_48, SL_PCMSAMPLEFORMAT_FIXED_16, SL_PCMSAMPLEFORMAT_FIXED_16,
		SL_SPEAKER_FRONT_CENTER, SL_BYTEORDER_LITTLEENDIAN};
	SLDataSink sink = {&queue, &format};
	const SLInterfaceID ids[] = {mic_id("SL_IID_ANDROIDSIMPLEBUFFERQUEUE"), mic_id("SL_IID_ANDROIDCONFIGURATION")};
	const SLboolean needed[] = {SL_BOOLEAN_TRUE, SL_BOOLEAN_FALSE};
	SLresult r;
#define TRY(call) if ((r = (call)) != SL_RESULT_SUCCESS) goto failed
	TRY(slCreateEngine(&m->engine, 0, NULL, 0, NULL, NULL));
	TRY((*m->engine)->Realize(m->engine, SL_BOOLEAN_FALSE));
	TRY((*m->engine)->GetInterface(m->engine, mic_id("SL_IID_ENGINE"), &engine));
	TRY((*engine)->CreateAudioRecorder(engine, &m->recorder, &source, &sink, 2, ids, needed));
	SLAndroidConfigurationItf configuration;
	if (call && (*m->recorder)->GetInterface(m->recorder, ids[1], &configuration) == SL_RESULT_SUCCESS) {
		const SLuint32 preset = SL_ANDROID_RECORDING_PRESET_VOICE_COMMUNICATION;
		(*configuration)->SetConfiguration(configuration, SL_ANDROID_KEY_RECORDING_PRESET, &preset, sizeof preset);
	}
	TRY((*m->recorder)->Realize(m->recorder, SL_BOOLEAN_FALSE));
	TRY((*m->recorder)->GetInterface(m->recorder, ids[0], &m->queue));
	TRY((*m->queue)->RegisterCallback(m->queue, mic_filled, m));
	for (int i = 0; i < blocks; i++) {
		TRY((*m->queue)->Enqueue(m->queue, m->filling[i], sizeof m->filling[0]));
	}
	TRY((*m->recorder)->GetInterface(m->recorder, mic_id("SL_IID_RECORD"), &m->record));
	TRY((*m->record)->SetRecordState(m->record, SL_RECORDSTATE_RECORDING));
#undef TRY
	return m;
failed:
	*failed = (int)r;
	mic_close(m);
	return NULL;
}

// Takes the oldest block to out, waiting 100 ms at most: 1, or 0 for none.
static int mic_read(microphone *m, int16_t *out) {
	struct timespec until;
	clock_gettime(CLOCK_MONOTONIC, &until);
	until.tv_nsec += 100000000;
	if (until.tv_nsec >= 1000000000) {
		until.tv_nsec -= 1000000000;
		until.tv_sec++;
	}
	pthread_mutex_lock(&m->lock);
	while (m->count == 0) {
		if (pthread_cond_timedwait(&m->came, &m->lock, &until) != 0) {
			break;
		}
	}
	int got = m->count > 0;
	if (got) {
		memcpy(out, m->full[m->first], sizeof m->full[0]);
		m->first = (m->first + 1) % ring;
		m->count--;
	}
	pthread_mutex_unlock(&m->lock);
	return got;
}
*/
import "C"

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"sync"
	"time"

	"komarugram/pkg/intent"
	"komarugram/pkg/mediacodec"
	"komarugram/pkg/mp4"
	"komarugram/pkg/opus"
)

// deaf is how long an open microphone may give nothing.
const deaf = 5 * time.Second

func init() {
	page = func() error { return nil }
	native, nativeEncode = recordAndroid, encodeAndroid
	extension = sync.OnceValue(func() string {
		// Android has an encoder of Opus from 10 on.
		e, err := mediacodec.OpenEncoder(opusFormat)
		if err != nil {
			return ".m4a"
		}
		e.Close()
		return ".ogg"
	})
}

// recordAndroid records with OpenSL ES, which every Android the client runs on
// has, once the user lets the client use the microphone.
func recordAndroid(r *Recorder) (bool, error) {
	if allowed, err := intent.Permit(r.ctx, "android.permission.RECORD_AUDIO"); err != nil {
		return false, err
	} else if !allowed {
		return false, ErrAccess
	}
	quit := make(chan struct{})
	r.mu.Lock()
	r.quit = sync.OnceFunc(func() { close(quit) })
	stopped := r.stopped
	r.mu.Unlock()
	if stopped {
		return false, nil
	}
	var failed C.int
	call := C.int(0)
	if r.take != nil {
		call = 1
	}
	mic := C.mic_open(call, &failed)
	if mic == nil {
		return false, fmt.Errorf("%w: OpenSL ES result %d", ErrMic, int(failed))
	}
	defer C.mic_close(mic)
	got := false
	samples := make([]int16, C.block)
	for last := time.Now(); ; {
		if err := r.ctx.Err(); err != nil {
			return got, err
		}
		if C.mic_read(mic, (*C.int16_t)(&samples[0])) != 0 {
			r.add(samples)
			got, last = true, time.Now()
		} else if time.Since(last) > deaf {
			return got, fmt.Errorf("%w: it gives no sound", ErrBusy)
		}
		select {
		case <-quit:
			return got, nil
		default:
		}
	}
}

var opusFormat = mediacodec.EncoderFormat{MIME: mediacodec.Opus, Rate: Rate, Channels: 1, BitRate: 32000}

// encodeAndroid writes pcm to path with Android's encoders: as Opus in OGG,
// or, by the name Extension gave, as AAC in M4A, which Telegram takes for a
// voice message too.
func encodeAndroid(ctx context.Context, pcm []int16, path string) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if FileMIME(path) == "audio/mp4" {
		err = writeM4A(ctx, f, pcm)
	} else {
		err = writeOpus(ctx, f, pcm)
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return fmt.Errorf("encode voice: %w", err)
	}
	return nil
}

func writeOpus(ctx context.Context, w io.Writer, pcm []int16) error {
	// 20 ms a packet, and as much after the end for what the encoder delays.
	const unit = Rate / 50
	packets, config, err := mediacodec.EncodeSound(ctx, opusFormat, pcm, unit, unit)
	if err != nil {
		return err
	}
	// Android puts marks of its own before the head, or tells none; the delay
	// is libopus's then.
	head := opus.Head(1, 312, Rate)
	if at := bytes.Index(config, []byte("OpusHead")); at >= 0 && len(config) >= at+19 {
		head = config[at : at+19]
	}
	data := make([][]byte, len(packets))
	for i, p := range packets {
		data[i] = p.Data
	}
	return opus.WriteOGG(w, head, data, int64(len(pcm)))
}

func writeM4A(ctx context.Context, w io.Writer, pcm []int16) error {
	track, err := AACTrack(ctx, pcm)
	if err != nil {
		return err
	}
	return mp4.Mux(w, track)
}

// AACTrack encodes pcm, of Rate, as the sound of an MP4 file.
func AACTrack(ctx context.Context, pcm []int16) (mp4.MuxTrack, error) {
	const unit = 1024
	packets, config, err := mediacodec.EncodeSound(ctx,
		mediacodec.EncoderFormat{MIME: mediacodec.AAC, Rate: Rate, Channels: 1, BitRate: 64000}, pcm, unit, 2*unit)
	if err != nil {
		return mp4.MuxTrack{}, err
	}
	t := mp4.MuxTrack{Codec: mp4.MuxAAC, Config: config, Channels: 1, Timescale: Rate, Length: uint64(len(pcm))}
	for _, p := range packets {
		t.Samples = append(t.Samples, mp4.MuxSample{Data: p.Data, Duration: unit, Keyframe: true})
	}
	return t, nil
}
