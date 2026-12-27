/* The VP8 of a call for the host: an encoder in real time, whose bits a second
 * change as the network does, and a decoder of what a stranger sends.
 *
 * Everything the host is allowed to do with this module goes through these
 * exports. The module has no main and no reason to touch the outside world. */
#include <stdint.h>
#include <stdlib.h>
#include <string.h>

#include "vpx/vp8cx.h"
#include "vpx/vp8dx.h"
#include "vpx/vpx_decoder.h"
#include "vpx/vpx_encoder.h"

#define EXPORT(name) __attribute__((export_name(#name)))

/* libc's allocator needs a newer linker than the NDK has, so the module has a
 * plain one: blocks one after another in an arena, the first that is large
 * enough taken, and free ones side by side joined. libvpx allocates a few
 * large blocks as a stream starts or changes its size, and none for a frame. */
typedef struct block {
  size_t size; /* of what follows the header, a multiple of 16 */
  size_t used;
  size_t pad[2];
} block;

static _Alignas(16) uint8_t arena[24 << 20];

static block *after(block *b) { return (block *)((uint8_t *)(b + 1) + b->size); }

void *malloc(size_t size) {
  block *b = (block *)arena, *end = (block *)(arena + sizeof arena);
  if (b->size == 0) b->size = sizeof arena - sizeof(block);
  if (size > sizeof arena) return NULL;
  size = size ? (size + 15) & ~(size_t)15 : 16;
  for (; b < end; b = after(b)) {
    if (b->used) continue;
    while (after(b) < end && !after(b)->used) b->size += sizeof(block) + after(b)->size;
    if (b->size < size) continue;
    if (b->size >= size + sizeof(block) + 16) {
      size_t rest = b->size - size - sizeof(block);
      b->size = size;
      after(b)->size = rest;
      after(b)->used = 0;
    }
    b->used = 1;
    return b + 1;
  }
  return NULL;
}

void free(void *p) {
  if (p != NULL) ((block *)p - 1)->used = 0;
}

void *calloc(size_t count, size_t size) {
  if (size != 0 && count > sizeof arena / size) return NULL;
  void *p = malloc(count * size);
  if (p != NULL) memset(p, 0, count * size);
  return p;
}

void *realloc(void *p, size_t size) {
  void *q = malloc(size);
  if (p != NULL && q != NULL) {
    size_t had = ((block *)p - 1)->size;
    memcpy(q, p, had < size ? had : size);
    free(p);
  }
  return q;
}

EXPORT(vp8c_alloc) uint8_t *vp8c_alloc(size_t size) { return (uint8_t *)malloc(size); }

typedef struct {
  vpx_codec_ctx_t codec;
  vpx_codec_enc_cfg_t cfg;
  vpx_image_t image;
  const vpx_codec_cx_pkt_t *packet;
} encoder;

/* An encoder of width x height pictures, kbps thousand bits a second, at speed
 * (1 slowest, 16 fastest). NULL on failure. The settings are those WebRTC has
 * for a camera. */
EXPORT(vp8c_encoder) encoder *vp8c_encoder(int width, int height, int kbps, int speed) {
  encoder *e = (encoder *)calloc(1, sizeof(encoder));
  if (e == NULL) return NULL;
  vpx_codec_enc_cfg_t *c = &e->cfg;
  if (width <= 0 || height <= 0 || kbps <= 0 || vpx_codec_enc_config_default(vpx_codec_vp8_cx(), c, 0)) {
    free(e);
    return NULL;
  }
  c->g_w = (unsigned int)width;
  c->g_h = (unsigned int)height;
  /* Times are in milliseconds. */
  c->g_timebase.num = 1;
  c->g_timebase.den = 1000;
  c->g_threads = 1;
  c->g_lag_in_frames = 0;
  c->g_pass = VPX_RC_ONE_PASS;
  c->g_error_resilient = VPX_ERROR_RESILIENT_DEFAULT;
  c->rc_end_usage = VPX_CBR;
  c->rc_target_bitrate = (unsigned int)kbps;
  c->rc_dropframe_thresh = 30;
  c->rc_min_quantizer = 2;
  c->rc_max_quantizer = 56;
  c->rc_undershoot_pct = 100;
  c->rc_overshoot_pct = 15;
  c->rc_buf_initial_sz = 500;
  c->rc_buf_optimal_sz = 600;
  c->rc_buf_sz = 1000;
  /* The host asks for a key frame where the other side needs one. */
  c->kf_mode = VPX_KF_DISABLED;
  if (vpx_codec_enc_init(&e->codec, vpx_codec_vp8_cx(), c, 0)) {
    free(e);
    return NULL;
  }
  if (vpx_codec_control(&e->codec, VP8E_SET_CPUUSED, -speed) ||
      vpx_codec_control(&e->codec, VP8E_SET_STATIC_THRESHOLD, 1) ||
      vpx_codec_control(&e->codec, VP8E_SET_TOKEN_PARTITIONS, VP8_ONE_TOKENPARTITION) ||
      vpx_codec_control(&e->codec, VP8E_SET_MAX_INTRA_BITRATE_PCT, 300) ||
      vpx_img_alloc(&e->image, VPX_IMG_FMT_I420, (unsigned int)width, (unsigned int)height, 16) == NULL) {
    vpx_codec_destroy(&e->codec);
    free(e);
    return NULL;
  }
  return e;
}

EXPORT(vp8c_encoder_drop) void vp8c_encoder_drop(encoder *e) {
  if (e == NULL) return;
  vpx_img_free(&e->image);
  vpx_codec_destroy(&e->codec);
  free(e);
}

EXPORT(vp8c_bitrate) int vp8c_bitrate(encoder *e, int kbps) {
  if (kbps <= 0) return -1;
  e->cfg.rc_target_bitrate = (unsigned int)kbps;
  return (int)vpx_codec_enc_config_set(&e->codec, &e->cfg);
}

/* Plane 0 is luma, 1 and 2 are the chroma planes, at half the size. */
EXPORT(vp8c_in_plane) uint8_t *vp8c_in_plane(encoder *e, int plane) {
  return plane < 0 || plane > 2 ? NULL : e->image.planes[plane];
}

EXPORT(vp8c_in_stride) int vp8c_in_stride(encoder *e, int plane) {
  return plane < 0 || plane > 2 ? 0 : e->image.stride[plane];
}

/* Encodes the picture in the planes, taken at at and shown for lasts
 * milliseconds, as a key frame when key is set. Returns the size of the frame,
 * 0 for one left out to keep to the bits, or below 0 the vpx error code. */
EXPORT(vp8c_encode) int vp8c_encode(encoder *e, int64_t at, int lasts, int key) {
  e->packet = NULL;
  vpx_codec_err_t err = vpx_codec_encode(&e->codec, &e->image, at, (unsigned long)lasts,
                                         key ? VPX_EFLAG_FORCE_KF : 0, VPX_DL_REALTIME);
  if (err != VPX_CODEC_OK) return -(int)err;
  vpx_codec_iter_t iter = NULL;
  const vpx_codec_cx_pkt_t *packet;
  while ((packet = vpx_codec_get_cx_data(&e->codec, &iter)) != NULL) {
    if (packet->kind == VPX_CODEC_CX_FRAME_PKT) {
      e->packet = packet;
      return (int)packet->data.frame.sz;
    }
  }
  return 0;
}

EXPORT(vp8c_data) const uint8_t *vp8c_data(encoder *e) {
  return e->packet ? (const uint8_t *)e->packet->data.frame.buf : NULL;
}

EXPORT(vp8c_key) int vp8c_key(encoder *e) {
  return e->packet && (e->packet->data.frame.flags & VPX_FRAME_IS_KEY) ? 1 : 0;
}

typedef struct {
  vpx_codec_ctx_t codec;
  vpx_image_t *image;
} decoder;

EXPORT(vp8c_decoder) decoder *vp8c_decoder(void) {
  decoder *d = (decoder *)calloc(1, sizeof(decoder));
  if (d == NULL) return NULL;
  vpx_codec_dec_cfg_t cfg;
  memset(&cfg, 0, sizeof(cfg));
  cfg.threads = 1;
  if (vpx_codec_dec_init(&d->codec, vpx_codec_vp8_dx(), &cfg, 0)) {
    free(d);
    return NULL;
  }
  return d;
}

/* The size a key frame tells, width in the high half, without decoding it; 0
 * for another frame, or for nonsense. */
EXPORT(vp8c_size) uint32_t vp8c_size(const uint8_t *data, size_t size) {
  vpx_codec_stream_info_t info;
  memset(&info, 0, sizeof(info));
  info.sz = sizeof(info);
  if (vpx_codec_peek_stream_info(vpx_codec_vp8_dx(), data, (unsigned int)size, &info) || !info.is_kf) return 0;
  return info.w > 0xffff || info.h > 0xffff ? 0 : info.w << 16 | info.h;
}

/* Decodes a frame. Returns 0 for a picture, 1 for none, or below 0 the vpx
 * error code. */
EXPORT(vp8c_decode) int vp8c_decode(decoder *d, const uint8_t *data, size_t size) {
  d->image = NULL;
  vpx_codec_err_t err = vpx_codec_decode(&d->codec, data, (unsigned int)size, NULL, 0);
  if (err != VPX_CODEC_OK) return -(int)err;
  vpx_codec_iter_t iter = NULL;
  d->image = vpx_codec_get_frame(&d->codec, &iter);
  return d->image == NULL ? 1 : 0;
}

EXPORT(vp8c_width) int vp8c_width(decoder *d) { return d->image ? (int)d->image->d_w : 0; }
EXPORT(vp8c_height) int vp8c_height(decoder *d) { return d->image ? (int)d->image->d_h : 0; }

EXPORT(vp8c_out_plane) const uint8_t *vp8c_out_plane(decoder *d, int plane) {
  return d->image == NULL || plane < 0 || plane > 2 ? NULL : d->image->planes[plane];
}

EXPORT(vp8c_out_stride) int vp8c_out_stride(decoder *d, int plane) {
  return d->image == NULL || plane < 0 || plane > 2 ? 0 : d->image->stride[plane];
}
