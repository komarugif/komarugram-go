// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"reflect"
	"testing"

	"github.com/gotd/td/tg"

	"komarugram/internal/messenger/model"
)

func TestRoundShapeMetadata(t *testing.T) {
	shape := func(pts int64, s tg.VideoMessageShapeClass) tg.VideoMessageTrackEvent {
		return tg.VideoMessageTrackEvent{Pts: pts, Data: &tg.VideoMessageTrackEventDataShape{Shape: s}}
	}
	events := make([]tg.VideoMessageTrackEvent, 1025)
	events[0] = shape(90, &tg.VideoMessageShapeHexagon{})
	events[1] = shape(0, &tg.VideoMessageShapeHeart{})
	events[1].Instant = true
	events[2] = tg.VideoMessageTrackEvent{Data: &tg.VideoMessageTrackEventDataLayout{}}
	events[3] = shape(90, &tg.VideoMessageShapeSquircle{})
	events[1023] = shape(120, &tg.VideoMessageShapeCircle{})
	events[1024] = shape(0, &tg.VideoMessageShapeHexagon{})
	a := &tg.DocumentAttributeVideo{RoundMessage: true}
	a.SetDisplayMetadata(tg.VideoMessageDisplayMetadata{Events: events})
	d := &tg.Document{Attributes: []tg.DocumentAttributeClass{a}}
	kind, media, _ := documentMedia(d)
	want := []model.RoundShapeEvent{{Shape: model.RoundHeart, Instant: true}, {PTS: 90, Shape: model.RoundHexagon}, {PTS: 90, Shape: model.RoundSquircle}, {PTS: 120, Shape: model.RoundCircle}}
	if kind != model.MessageRound || !reflect.DeepEqual(media.RoundShapes, want) {
		t.Fatalf("round shapes %v", media.RoundShapes)
	}
	a.RoundMessage = false
	if _, media, _ := documentMedia(d); media.RoundShapes != nil {
		t.Fatal("shaped an ordinary video")
	}
	if roundShapes(events[1023:1024]) != nil {
		t.Fatal("unnecessary circle metadata")
	}
}
