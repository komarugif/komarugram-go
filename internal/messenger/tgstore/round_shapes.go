// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"sort"

	"github.com/gotd/td/tg"

	"komarugram/internal/messenger/model"
)

// Bound the input before filtering, as Telegram Desktop does. Camera
// changes can share a timestamp with a shape and do not reset it.
func roundShapes(events []tg.VideoMessageTrackEvent) []model.RoundShapeEvent {
	var out []model.RoundShapeEvent
	shaped := false
	for _, event := range events[:min(len(events), 1024)] {
		data, ok := event.Data.(*tg.VideoMessageTrackEventDataShape)
		if !ok || data == nil {
			continue
		}
		var shape model.RoundShape
		switch data.Shape.(type) {
		case *tg.VideoMessageShapeCircle:
			shape = model.RoundCircle
		case *tg.VideoMessageShapeHeart:
			shape = model.RoundHeart
		case *tg.VideoMessageShapeHexagon:
			shape = model.RoundHexagon
		case *tg.VideoMessageShapeSquircle:
			shape = model.RoundSquircle
		default:
			continue
		}
		shaped = shaped || shape != model.RoundCircle
		out = append(out, model.RoundShapeEvent{PTS: event.Pts, Shape: shape, Instant: event.Instant})
	}
	if !shaped {
		return nil
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].PTS < out[j].PTS })
	return out
}
