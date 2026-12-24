// SPDX-License-Identifier: Unlicense OR MIT

//go:build !android || !cgo

package mediacodec

const supported = false

func open(format) (backend, error) { return nil, unsupported("no decoders of the system's here") }

func openSurface(int, int) (surface, error) { return nil, unsupported("no surfaces here") }

func openEncoder(EncoderFormat) (encoder, error) {
	return nil, unsupported("no encoders of the system's here")
}
