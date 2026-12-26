// SPDX-License-Identifier: Unlicense OR MIT

package aac

func (d *Decoder) decodeUnit(unit []byte) ([]byte, error) {
	return d.module.PCM(d.ctx, "aac", d.handle, unit, d.in, d.out, maxOut, 1)
}
