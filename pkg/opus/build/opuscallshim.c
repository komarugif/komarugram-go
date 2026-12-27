/* The Opus of a call for the host: an encoder of 48 kHz mono sound, and a
 * decoder that also makes up for the packets a network loses.
 *
 * Everything the host is allowed to do with this module goes through these
 * exports, as with opusshim.c. */
#include <stdint.h>
#include <stdlib.h>

#include "opus.h"

#define EXPORT(name) __attribute__((export_name(#name)))

/* What the module needs it takes once, for a call: the two states and the
 * host's buffers. So it has a fixed arena in place of libc's allocator, which
 * also needs a newer linker than the NDK has. */
static _Alignas(16) uint8_t arena[512 << 10];
static size_t used;

void *malloc(size_t size) {
  size_t whole = (size + 15) & ~(size_t)15;
  if (whole < size || whole > sizeof arena - used) return NULL;
  void *p = arena + used;
  used += whole;
  return p;
}

void free(void *p) { (void)p; }

EXPORT(opusc_alloc) uint8_t *opusc_alloc(size_t size) { return (uint8_t *)malloc(size); }

/* NULL on failure, as the others. */
EXPORT(opusc_encoder) OpusEncoder *opusc_encoder(void) {
  int err = 0;
  OpusEncoder *e = opus_encoder_create(48000, 1, OPUS_APPLICATION_VOIP, &err);
  if (err != OPUS_OK) return NULL;
  /* A packet carries a coarse copy of the one before it, for the decoder to
   * take where that one is lost. */
  opus_encoder_ctl(e, OPUS_SET_INBAND_FEC(1));
  opus_encoder_ctl(e, OPUS_SET_SIGNAL(OPUS_SIGNAL_VOICE));
  opus_encoder_ctl(e, OPUS_SET_COMPLEXITY(5));
  return e;
}

/* Sets the bits a second, and the percent of packets lost to be ready for. */
EXPORT(opusc_tune) int opusc_tune(OpusEncoder *e, int32_t bitrate, int32_t loss) {
  int err = opus_encoder_ctl(e, OPUS_SET_BITRATE(bitrate));
  return err != OPUS_OK ? err : opus_encoder_ctl(e, OPUS_SET_PACKET_LOSS_PERC(loss));
}

/* Encodes samples of pcm into data, which has room for max bytes: its size, or
 * a negative Opus error. */
EXPORT(opusc_encode)
int opusc_encode(OpusEncoder *e, const int16_t *pcm, int32_t samples, uint8_t *data, int32_t max) {
  return opus_encode(e, pcm, samples, data, max);
}

EXPORT(opusc_decoder) OpusDecoder *opusc_decoder(void) {
  int err = 0;
  OpusDecoder *d = opus_decoder_create(48000, 1, &err);
  return err == OPUS_OK ? d : NULL;
}

/* Decodes a packet into pcm, with room for samples, and returns how many it
 * has. A size of 0 makes up samples for a packet lost, and fec takes from data
 * the copy of the packet before it instead. */
EXPORT(opusc_decode)
int opusc_decode(OpusDecoder *d, const uint8_t *data, int32_t size, int16_t *pcm, int32_t samples, int32_t fec) {
  return opus_decode(d, size > 0 ? data : NULL, size, pcm, samples, fec);
}
