// SPDX-License-Identifier: Unlicense OR MIT

//go:build !js

package opus

import (
	"context"
	"fmt"
)

func (d *Decoder) decodePacket(ctx context.Context, packet []byte) ([]byte, error) {
	if !d.module.Memory().Write(uint32(d.in), packet) {
		return nil, fmt.Errorf("opus: packet does not fit in sandbox memory")
	}
	n, err := d.call(ctx, "opusw_decode", d.handle, d.in, uint64(len(packet)), d.out, maxSamples)
	if err != nil {
		return nil, err
	}
	count := int32(n)
	if count < 0 || count > maxSamples {
		return nil, fmt.Errorf("opus: decode failed with status %d", count)
	}
	raw, ok := d.module.Memory().Read(uint32(d.out), uint32(2*count))
	if !ok {
		return nil, fmt.Errorf("opus: samples lie outside sandbox memory")
	}
	return raw, nil
}
