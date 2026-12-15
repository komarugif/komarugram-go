// SPDX-License-Identifier: Unlicense OR MIT

#include <stdint.h>
#include <stddef.h>

typedef struct HWScaler HWScaler;
typedef struct HWDecoder HWDecoder;
typedef struct {
    uint32_t left, top, sw, sh, w, h, fx, fy, linear, same;
    float gain, black, rv, gu, gv, bu;
} HWPlan;

int hwvt_available(void);
HWDecoder *hwvt_create(int count);
void hwvt_destroy(HWDecoder *d);
int hwvt_configure(HWDecoder *d, const void *sps, size_t ns, const void *pps, size_t np);
int hwvt_decode(HWDecoder *d, int index, const void *data, size_t size, int width, int height);
int hwvt_read(HWDecoder *d, int index, int x, int y, int w, int h, uint8_t *luma, uint8_t *cb, uint8_t *cr);

HWScaler *hwvt_scaler(const char *source);
void hwvt_release(HWScaler *s);
int hwvt_render(HWScaler *s, HWDecoder *d, int index, HWPlan p, void *dst, size_t stride);
