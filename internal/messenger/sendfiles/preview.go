// SPDX-License-Identifier: Unlicense OR MIT

package sendfiles

import (
	"context"
	"image"
	"time"

	"komarugram/pkg/video"
)

// Preview is what a file shows before it is sent.
type Preview struct {
	// Picture is a photo or a GIF as it is, a video by its first frame when there
	// is something to decode it, music by its cover; nil for none.
	Picture *image.RGBA
	// Shape and Duration are a video's or a GIF's.
	Shape    image.Point
	Duration time.Duration
}

// previewPatience is how long a video's first frame is looked for.
const previewPatience = 15 * time.Second

// PreviewOf reads the preview of f, which Inspect told of, its picture to fit a
// square of side pixels. ffmpeg is one to run, "" for none.
func PreviewOf(ctx context.Context, ffmpeg string, f File, side int) Preview {
	p := Preview{Picture: previewPicture(ctx, ffmpeg, f, side)}
	if f.Kind == KindVideo || f.Kind == KindAnimation {
		if c, err := video.ReadContainer(f.Path); err == nil {
			p.Shape, p.Duration = image.Pt(c.Width, c.Height), c.Duration
		} else if m, err := video.ProbeChosenFile(ctx, f.Path, ffmpeg); err == nil {
			p.Shape, p.Duration = image.Pt(m.Width, m.Height), m.Duration
		}
	}
	return p
}

func previewPicture(ctx context.Context, ffmpeg string, f File, side int) *image.RGBA {
	var picture *image.RGBA
	var err error
	switch f.Kind {
	case KindMusic:
		picture, err = CoverThumbnail(f.Cover, side)
	case KindPhoto, KindAnimation:
		picture, err = Thumbnail(f.Path, side)
	case KindVideo:
		ctx, cancel := context.WithTimeout(ctx, previewPatience)
		defer cancel()
		picture, err = VideoThumbnail(ctx, ffmpeg, f.Path, side)
	}
	if err != nil {
		return nil
	}
	return picture
}
