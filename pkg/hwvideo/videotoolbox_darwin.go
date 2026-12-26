// SPDX-License-Identifier: Unlicense OR MIT

//go:build darwin && !ios && cgo && !nometal

package hwvideo

/*
#cgo LDFLAGS: -framework Foundation -framework CoreMedia -framework CoreVideo -framework VideoToolbox -framework Metal
#include <stdlib.h>
#include "hwvt_darwin.h"
*/
import "C"

import (
	_ "embed"
	"encoding/binary"
	"image"
	"sync"
	"unsafe"

	"komarugram/pkg/planes"
	"komarugram/pkg/resample"
)

//go:embed shaders/scale.metal
var metalSource string

// Available reports whether this build can try VideoToolbox. Only the
// helper probes the hardware.
func Available() bool { return true }

type vtDevice struct {
	// All streams share the pipelines and scratch buffers.
	mu     sync.Mutex
	scaler *C.HWScaler
}

func newDevice() (device, error) {
	if C.hwvt_available() == 0 {
		return nil, unsupported("VideoToolbox has no hardware H.264 decoder")
	}
	source := C.CString(metalSource)
	defer C.free(unsafe.Pointer(source))
	return &vtDevice{scaler: C.hwvt_scaler(source)}, nil
}

func (d *vtDevice) close() { C.hwvt_release(d.scaler) }

func (*vtDevice) streamSpecificSessions() {}

func (d *vtDevice) open(_ *SPS, surfaces int) (session, error) {
	return &vtSession{device: d, surfaces: surfaces}, nil
}

type vtSession struct {
	device   *vtDevice
	surfaces int
	decoder  *C.HWDecoder
	sps      *SPS
	pps      *PPS
	sample   []byte
}

func (s *vtSession) reset() {
	C.hwvt_destroy(s.decoder)
	s.decoder = nil
	s.sps, s.pps = nil, nil
}

func (s *vtSession) close() { s.reset() }

func (s *vtSession) decode(p *picture) error {
	if s.decoder == nil {
		s.decoder = C.hwvt_create(C.int(s.surfaces))
		if s.decoder == nil {
			return unsupported("VideoToolbox allocation failed")
		}
	}
	if p.sps != s.sps || p.pps != s.pps {
		a, b := p.sps.raw, p.pps.raw
		status := C.hwvt_configure(s.decoder,
			unsafe.Pointer(&a[0]), C.size_t(len(a)),
			unsafe.Pointer(&b[0]), C.size_t(len(b)))
		if status != 0 {
			return unsupported("VideoToolbox format: %d", status)
		}
		s.sps, s.pps = p.sps, p.pps
	}
	// Core Media takes one AVCC access unit, including every slice.
	s.sample = s.sample[:0]
	for _, nal := range p.slices {
		s.sample = binary.BigEndian.AppendUint32(s.sample, uint32(len(nal)))
		s.sample = append(s.sample, nal...)
	}
	status := C.hwvt_decode(s.decoder, C.int(p.surface),
		unsafe.Pointer(&s.sample[0]), C.size_t(len(s.sample)),
		C.int(p.sps.Width()+p.sps.CropLeft), C.int(p.sps.Height()+p.sps.CropTop))
	if status != 0 {
		return unsupported("VideoToolbox decode: %d", status)
	}
	return nil
}

func (s *vtSession) read(surface int, a *SPS, dst *image.YCbCr) error {
	planes.Size(dst, a.Width(), a.Height())
	status := C.hwvt_read(s.decoder, C.int(surface),
		C.int(a.CropLeft), C.int(a.CropTop), C.int(a.Width()), C.int(a.Height()),
		(*C.uint8_t)(unsafe.Pointer(&dst.Y[0])),
		(*C.uint8_t)(unsafe.Pointer(&dst.Cb[0])),
		(*C.uint8_t)(unsafe.Pointer(&dst.Cr[0])))
	if status != 0 {
		return unsupported("VideoToolbox pixel buffer unavailable")
	}
	return nil
}

func (s *vtSession) render(surface int, a *SPS, plan resample.Plan, dst *image.RGBA) error {
	d := s.device
	if d.scaler == nil {
		return noRender("Metal unavailable")
	}
	p := C.HWPlan{
		left: C.uint32_t(a.CropLeft), top: C.uint32_t(a.CropTop),
		sw: C.uint32_t(a.Width()), sh: C.uint32_t(a.Height()),
		w: C.uint32_t(dst.Rect.Dx()), h: C.uint32_t(dst.Rect.Dy()),
		fx: C.uint32_t(plan.BlockX), fy: C.uint32_t(plan.BlockY),
		gain: C.float(plan.Gain), black: C.float(plan.Black),
		rv: C.float(plan.RV), gu: C.float(plan.GU), gv: C.float(plan.GV), bu: C.float(plan.BU),
	}
	if plan.Linear {
		p.linear = 1
	}
	if plan.Same {
		p.same = 1
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if C.hwvt_render(d.scaler, s.decoder, C.int(surface), p, unsafe.Pointer(&dst.Pix[0]), C.size_t(dst.Stride)) != 0 {
		return noRender("Metal scaling failed")
	}
	return nil
}
