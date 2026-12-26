// SPDX-License-Identifier: Unlicense OR MIT

//go:build !js

package aac

import (
	"errors"
)

func (d *Decoder) decodeUnit(unit []byte) ([]byte, error) {
	if !d.module.Memory().Write(uint32(d.in), unit) {
		return nil, errors.New("aac: unit does not fit in sandbox memory")
	}
	res, err := d.call("aacw_decode", d.handle, d.in, uint64(len(unit)), d.out)
	if err != nil {
		return nil, err
	}
	total := int(int32(res))
	if total <= 0 || total > maxOut {
		return nil, nil
	}
	raw, ok := d.module.Memory().Read(uint32(d.out), uint32(2*total))
	if !ok {
		return nil, errors.New("aac: samples lie outside sandbox memory")
	}
	return raw, nil
}
