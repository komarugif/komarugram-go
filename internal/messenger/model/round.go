// SPDX-License-Identifier: Unlicense OR MIT

package model

// RoundShape describes the mask of a video message. The video itself
// stays square, including during transitions.
type RoundShape uint8

const (
	RoundCircle RoundShape = iota
	RoundHeart
	RoundHexagon
	RoundSquircle
)

// RoundShapeEvent changes the mask at PTS, in ticks of the video track.
type RoundShapeEvent struct {
	PTS     int64
	Shape   RoundShape
	Instant bool
}
