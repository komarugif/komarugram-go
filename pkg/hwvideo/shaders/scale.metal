// SPDX-License-Identifier: Unlicense OR MIT

#include <metal_stdlib>
using namespace metal;

// HWPlan in hwvt_darwin.h, from resample.VideoScaler.Plan.
struct Plan {
    uint left, top, sw, sh, w, h, fx, fy, linear, same;
    float gain, black, rv, gu, gv, bu;
};

using Plane = texture2d<float, access::read>;

uint2 blockSize(uint2 size, uint2 step) {
    return (size + step - 1) / step;
}

uchar2 average(Plane src, uint2 origin, uint2 size, uint2 step, uint2 pos) {
    uint2 start = pos * step;
    uint2 end = min(start + step, size);
    uint2 sum = 0;
    for (uint j = start.y; j < end.y; j++)
        for (uint i = start.x; i < end.x; i++)
            sum += uint2(src.read(origin + uint2(i,j)).rg * 255.0f + 0.5f);
    uint n = (end.x-start.x) * (end.y-start.y);
    return uchar2((sum + n/2) / n);
}

// Average each plane at its own resolution. The second component of
// each luma block is unused, chroma blocks hold Cb and Cr together.
kernel void averageBlocks(Plane y [[texture(0)]], Plane uv [[texture(1)]],
                          constant Plan &p [[buffer(0)]], device uchar2 *blocks [[buffer(1)]],
                          uint2 pos [[thread_position_in_grid]]) {
    uint2 size(p.sw,p.sh), origin(p.left,p.top), step(p.fx,p.fy);
    uint2 b = blockSize(size, step);
    if (any(pos >= b)) return;
    blocks[pos.y*b.x+pos.x] = average(y, origin, size, step, pos);
    uint2 c = blockSize(size/2, step);
    if (all(pos < c))
        blocks[b.x*b.y + pos.y*c.x+pos.x] = average(uv, origin/2, size/2, step, pos);
}

float cubic(float x) {
    x = abs(x);
    if (x < 1) return (1.5f*x - 2.5f)*x*x + 1;
    if (x < 2) return ((-0.5f*x + 2.5f)*x - 4)*x + 2;
    return 0;
}

float2 filtered(device const uchar2 *src, uint2 size, uint2 dest, uint2 pos, bool linear) {
    float2 scale = float2(size) / float2(dest);
    float2 center = (float2(pos) + 0.5f) * scale - 0.5f;
    if (linear) {
        float2 at = clamp(center, 0.0f, float2(size-1));
        uint2 lo = uint2(at), hi = min(lo+1, size-1);
        float2 k = at - float2(lo);
        return mix(mix(float2(src[lo.y*size.x+lo.x]), float2(src[lo.y*size.x+hi.x]), k.x),
                   mix(float2(src[hi.y*size.x+lo.x]), float2(src[hi.y*size.x+hi.x]), k.x), k.y);
    }
    float2 stretch = max(scale, 1.0f);
    int2 lo = max(int2(floor(center-2*stretch))+1, 0);
    int2 hi = min(int2(floor(center+2*stretch)), int2(size)-1);
    float2 sum = 0;
    float total = 0;
    for (int j = lo.y; j <= hi.y; j++) {
        float wy = cubic((j-center.y)/stretch.y);
        for (int i = lo.x; i <= hi.x; i++) {
            float weight = wy * cubic((i-center.x)/stretch.x);
            sum += weight * float2(src[j*size.x+i]);
            total += weight;
        }
    }
    return sum / total;
}

kernel void scaleRGBA(Plane y [[texture(0)]], Plane uv [[texture(1)]],
                      constant Plan &p [[buffer(0)]], device const uchar2 *blocks [[buffer(1)]],
                      device uchar4 *pixels [[buffer(2)]], uint2 pos [[thread_position_in_grid]]) {
    uint2 dest(p.w,p.h);
    if (any(pos >= dest)) return;
    float luma;
    float2 chroma;
    if (p.same) {
        uint2 at = pos + uint2(p.left,p.top);
        luma = round(y.read(at).r * 255.0f);
        chroma = round(uv.read(at/2).rg * 255.0f);
    } else {
        uint2 size(p.sw,p.sh), step(p.fx,p.fy);
        uint2 b = blockSize(size, step);
        luma = filtered(blocks, b, dest, pos, p.linear).x;
        chroma = filtered(blocks+b.x*b.y, blockSize(size/2, step), dest, pos, p.linear);
    }
    chroma -= 128;
    float3 rgb = (luma-p.black)*p.gain + float3(p.rv*chroma.y,
        -p.gu*chroma.x-p.gv*chroma.y, p.bu*chroma.x);
    pixels[pos.y*p.w+pos.x] = uchar4(uchar3(clamp(rgb,0.0f,255.0f)+0.5f),255);
}
