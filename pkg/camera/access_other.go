// SPDX-License-Identifier: Unlicense OR MIT

//go:build !js && (!darwin || !cgo) && (!android || !cgo)

package camera

// Authorized reports whether the system lets the client use the camera and the
// microphone, as far as it tells beforehand.
func Authorized() bool { return true }
