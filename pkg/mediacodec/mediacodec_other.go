// SPDX-License-Identifier: Unlicense OR MIT

//go:build !android || !cgo

package mediacodec

const supported = false

func open(format) (backend, error) { return nil, unsupported("no decoders of the system's here") }
