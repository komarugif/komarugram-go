// SPDX-License-Identifier: Unlicense OR MIT

//go:build !js && (!darwin || !cgo) && (!android || !cgo)

package roundvideo

func authorized() bool { return true }
