// SPDX-License-Identifier: Unlicense OR MIT

//go:build darwin && !ios && cgo && !nometal

#import <Foundation/Foundation.h>
#import <VideoToolbox/VideoToolbox.h>
#import <Metal/Metal.h>
#include "hwvt_darwin.h"

struct HWDecoder {
    VTDecompressionSessionRef session;
    CMVideoFormatDescriptionRef format;
    int count;
    CVPixelBufferRef frames[];
};

int hwvt_available(void) {
    return VTIsHardwareDecodeSupported(kCMVideoCodecType_H264);
}

HWDecoder *hwvt_create(int count) {
    HWDecoder *d = calloc(1, sizeof(*d) + count * sizeof(CVPixelBufferRef));
    if (d) d->count = count;
    return d;
}

void hwvt_destroy(HWDecoder *d) {
    if (!d) return;
    if (d->session) {
        VTDecompressionSessionInvalidate(d->session);
        CFRelease(d->session);
    }
    if (d->format) CFRelease(d->format);
    for (int i = 0; i < d->count; i++) CVPixelBufferRelease(d->frames[i]);
    free(d);
}

static void decoded(void *ctx, void *slot, OSStatus status, VTDecodeInfoFlags flags,
                    CVImageBufferRef image, CMTime pts, CMTime duration) {
    if (!status && image && !(flags & kVTDecodeInfo_FrameDropped))
        *(CVPixelBufferRef *)slot = CVPixelBufferRetain(image);
}

int hwvt_configure(HWDecoder *d, const void *sps, size_t ns, const void *pps, size_t np) {
    @autoreleasepool {
        const uint8_t *sets[] = {sps, pps};
        size_t sizes[] = {ns, np};
        CMVideoFormatDescriptionRef format = NULL;
        OSStatus status = CMVideoFormatDescriptionCreateFromH264ParameterSets(
            NULL, 2, sets, sizes, 4, &format);
        if (status) return status;
        if (d->session) {
            // Recreating the decoder midstream would lose its references.
            if (!VTDecompressionSessionCanAcceptFormatDescription(d->session, format))
                status = kVTFormatDescriptionChangeNotSupportedErr;
        } else {
            NSDictionary *spec = @{
                (id)kVTVideoDecoderSpecification_RequireHardwareAcceleratedVideoDecoder: @YES
            };
            NSDictionary *attrs = @{
                (id)kCVPixelBufferMetalCompatibilityKey: @YES,
                (id)kCVPixelBufferIOSurfacePropertiesKey: @{},
                (id)kCVPixelBufferPixelFormatTypeKey: @[
                    @(kCVPixelFormatType_420YpCbCr8BiPlanarVideoRange),
                    @(kCVPixelFormatType_420YpCbCr8BiPlanarFullRange)]
            };
            VTDecompressionOutputCallbackRecord callback = {decoded, NULL};
            status = VTDecompressionSessionCreate(NULL, format, (CFDictionaryRef)spec,
                (CFDictionaryRef)attrs, &callback, &d->session);
        }
        if (status) {
            CFRelease(format);
            return status;
        }
        if (d->format) CFRelease(d->format);
        d->format = format;
        return 0;
    }
}

static int fits(CVPixelBufferRef frame, int w, int h) {
    return frame && CVPixelBufferGetPlaneCount(frame) == 2 &&
        CVPixelBufferGetWidthOfPlane(frame, 0) >= w &&
        CVPixelBufferGetHeightOfPlane(frame, 0) >= h &&
        CVPixelBufferGetWidthOfPlane(frame, 1) >= w / 2 &&
        CVPixelBufferGetHeightOfPlane(frame, 1) >= h / 2;
}

int hwvt_decode(HWDecoder *d, int index, const void *data, size_t size, int width, int height) {
    @autoreleasepool {
        CVPixelBufferRef *slot = &d->frames[index];
        CVPixelBufferRelease(*slot);
        *slot = NULL;
        CMBlockBufferRef block = NULL;
        CMSampleBufferRef sample = NULL;
        OSStatus status = CMBlockBufferCreateWithMemoryBlock(NULL, NULL, size, NULL,
            NULL, 0, size, 0, &block);
        if (status) return status;
        status = CMBlockBufferReplaceDataBytes(data, block, 0, size);
        if (!status)
            status = CMSampleBufferCreateReady(NULL, block, d->format, 1, 0, NULL, 1, &size, &sample);
        CFRelease(block);
        if (status) return status;
        // With both asynchronous and temporal processing off the callback
        // runs before return. Go puts these surfaces in display order.
        status = VTDecompressionSessionDecodeFrame(d->session, sample, 0, slot, NULL);
        CFRelease(sample);
        if (status) return status;
        return fits(*slot, width, height) ? 0 : kVTVideoDecoderBadDataErr;
    }
}

int hwvt_read(HWDecoder *d, int index, int x, int y, int w, int h, uint8_t *luma, uint8_t *cb, uint8_t *cr) {
    CVPixelBufferRef f = d->frames[index];
    if (!fits(f, x+w, y+h) || CVPixelBufferLockBaseAddress(f, kCVPixelBufferLock_ReadOnly)) return -1;
    const uint8_t *a = CVPixelBufferGetBaseAddressOfPlane(f, 0);
    const uint8_t *b = CVPixelBufferGetBaseAddressOfPlane(f, 1);
    size_t sy = CVPixelBufferGetBytesPerRowOfPlane(f, 0);
    size_t suv = CVPixelBufferGetBytesPerRowOfPlane(f, 1);
    for (int j = 0; j < h; j++) memcpy(luma + j*w, a + (y+j)*sy + x, w);
    for (int j = 0; j < h/2; j++) {
        const uint8_t *uv = b + (y/2+j)*suv + x;
        for (int i = 0; i < w; i += 2) {
            *cb++ = uv[i];
            *cr++ = uv[i+1];
        }
    }
    return CVPixelBufferUnlockBaseAddress(f, kCVPixelBufferLock_ReadOnly);
}

struct HWScaler {
    id<MTLDevice> device;
    id<MTLCommandQueue> queue;
    id<MTLComputePipelineState> average, scale;
    CVMetalTextureCacheRef cache;
    id<MTLBuffer> blocks, pixels;
};

void hwvt_release(HWScaler *s) {
    if (!s) return;
    [s->pixels release];
    [s->blocks release];
    if (s->cache) CFRelease(s->cache);
    [s->scale release];
    [s->average release];
    [s->queue release];
    [s->device release];
    free(s);
}

static id<MTLComputePipelineState> pipeline(id<MTLDevice> device, id<MTLLibrary> lib, NSString *name) {
    id<MTLFunction> fn = [lib newFunctionWithName:name];
    if (!fn) return nil;
    NSError *error = nil;
    id<MTLComputePipelineState> state = [device newComputePipelineStateWithFunction:fn error:&error];
    [fn release];
    if (!state) NSLog(@"hwvideo: %@", error);
    return state;
}

HWScaler *hwvt_scaler(const char *source) {
    @autoreleasepool {
        HWScaler *s = calloc(1, sizeof(*s));
        if (!s) return NULL;
        s->device = MTLCreateSystemDefaultDevice();
        s->queue = [s->device newCommandQueue];
        NSError *error = nil;
        id<MTLLibrary> lib = [s->device newLibraryWithSource:[NSString stringWithUTF8String:source]
            options:nil error:&error];
        if (!lib) NSLog(@"hwvideo: %@", error);
        s->average = pipeline(s->device, lib, @"averageBlocks");
        s->scale = pipeline(s->device, lib, @"scaleRGBA");
        [lib release];
        if (!s->queue || !s->average || !s->scale ||
            CVMetalTextureCacheCreate(NULL, NULL, s->device, NULL, &s->cache)) {
            hwvt_release(s);
            return NULL;
        }
        return s;
    }
}

static CVMetalTextureRef plane(HWScaler *s, CVPixelBufferRef f, size_t i) {
    CVMetalTextureRef tex = NULL;
    CVMetalTextureCacheCreateTextureFromImage(NULL, s->cache, f, NULL,
        i ? MTLPixelFormatRG8Unorm : MTLPixelFormatR8Unorm,
        CVPixelBufferGetWidthOfPlane(f, i), CVPixelBufferGetHeightOfPlane(f, i), i, &tex);
    return tex;
}

static int dispatchScale(HWScaler *s, id<MTLTexture> y, id<MTLTexture> uv, HWPlan p, void *dst, size_t stride) {
    if (!y || !uv) return -1;
    size_t bytes = p.w * p.h * 4;
    if (s->pixels.length < bytes) {
        [s->pixels release];
        s->pixels = [s->device newBufferWithLength:bytes options:MTLResourceStorageModeShared];
    }
    uint32_t bw = (p.sw+p.fx-1)/p.fx, bh = (p.sh+p.fy-1)/p.fy;
    size_t scratch = p.same ? 4 : 2 * (bw*bh + ((bw+1)/2)*((bh+1)/2));
    if (s->blocks.length < scratch) {
        [s->blocks release];
        s->blocks = [s->device newBufferWithLength:scratch options:MTLResourceStorageModePrivate];
    }
    if (!s->pixels || !s->blocks) return -1;
    id<MTLCommandBuffer> cmd = [s->queue commandBuffer];
    for (int pass = p.same ? 1 : 0; pass < 2; pass++) {
        id<MTLComputeCommandEncoder> enc = [cmd computeCommandEncoder];
        if (!enc) return -1;
        [enc setComputePipelineState:pass ? s->scale : s->average];
        [enc setTexture:y atIndex:0];
        [enc setTexture:uv atIndex:1];
        [enc setBytes:&p length:sizeof(p) atIndex:0];
        [enc setBuffer:s->blocks offset:0 atIndex:1];
        if (pass) [enc setBuffer:s->pixels offset:0 atIndex:2];
        uint32_t w = pass ? p.w : bw, h = pass ? p.h : bh;
        [enc dispatchThreadgroups:MTLSizeMake((w+7)/8, (h+7)/8, 1)
            threadsPerThreadgroup:MTLSizeMake(8, 8, 1)];
        [enc endEncoding];
    }
    [cmd commit];
    [cmd waitUntilCompleted];
    if (cmd.status != MTLCommandBufferStatusCompleted) return -1;
    for (int j = 0; j < p.h; j++)
        memcpy((uint8_t *)dst + j*stride, (uint8_t *)s->pixels.contents + j*p.w*4, p.w*4);
    return 0;
}

int hwvt_render(HWScaler *s, HWDecoder *d, int index, HWPlan p, void *dst, size_t stride) {
    @autoreleasepool {
        CVPixelBufferRef f = d->frames[index];
        if (!fits(f, p.left+p.sw, p.top+p.sh) || !p.fx || !p.fy) return -1;
        CVMetalTextureRef y = plane(s, f, 0), uv = plane(s, f, 1);
        int status = y && uv ? dispatchScale(s, CVMetalTextureGetTexture(y),
            CVMetalTextureGetTexture(uv), p, dst, stride) : -1;
        if (y) CFRelease(y);
        if (uv) CFRelease(uv);
        return status;
    }
}
