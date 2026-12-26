// SPDX-License-Identifier: Unlicense OR MIT

package vp9

import (
	"context"
	"errors"
	"fmt"
	"image"
	"time"

	"komarugram/pkg/resample"
	"komarugram/pkg/sandbox"
	"komarugram/pkg/webm"
)

// Sticker plays a WebM sticker: the container is demuxed in Go, the colour and
// alpha streams are decoded in two sandboxes, and the result is composed into
// an image Gio can paint. In a browser that decodes VP9 itself, a worker does
// all of it but the demuxing (page).
type Sticker struct {
	Name string
	File *webm.File
	Size image.Point

	runtime *Runtime
	// page, in a browser, plays the sticker in place of the decoders, which
	// are opened only when it cannot.
	page *page
	// system makes the decoders in place of the sandbox's, nil without:
	// until one of them fails.
	system func() (FrameDecoder, error)
	colour FrameDecoder
	alpha  FrameDecoder
	// planes and mask are frame index as decoded, in the decoders' buffers;
	// mask is nil for an opaque frame.
	planes, mask *image.YCbCr
	// index is the frame decoded last; -1 before the first one.
	index int
	// frame is composed at the sticker's size for FrameAt, which allocates
	// it; composed is the index it holds.
	frame    *image.RGBA
	composed int
	scaler   resample.VideoScaler
}

// FrameDecoder decodes a stream of VP9 a frame at a time: Decoder, or one of
// the system's. The picture holds until the next call.
type FrameDecoder interface {
	Decode(ctx context.Context, packet []byte) (*image.YCbCr, error)
	Close(ctx context.Context)
}

// OpenSticker demuxes data and prepares its streams for playback.
func (r *Runtime) OpenSticker(ctx context.Context, name string, data []byte) (*Sticker, error) {
	return r.OpenStickerWith(ctx, name, data, nil)
}

// OpenStickerWith is OpenSticker with decoders that system makes for streams
// of a size, where it is not nil; those of the sandbox decode a sticker that
// they fail on.
func (r *Runtime) OpenStickerWith(ctx context.Context, name string, data []byte, system func(size image.Point) (FrameDecoder, error)) (*Sticker, error) {
	file, err := webm.Demux(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	if !Supported(file) {
		return nil, fmt.Errorf("%s: codec %q is not VP9", name, file.CodecID)
	}
	// The composed frame is allocated here, outside the sandbox, at the size
	// the container claims; the claim is checked before anything is allocated.
	if file.Width <= 0 || file.Height <= 0 || file.Width > r.maxSide || file.Height > r.maxSide {
		return nil, fmt.Errorf("%s: size %dx%d is over the limit of %d", name, file.Width, file.Height, r.maxSide)
	}

	sticker := &Sticker{
		Name:     name,
		runtime:  r,
		File:     file,
		Size:     image.Pt(file.Width, file.Height),
		index:    -1,
		composed: -1,
	}
	if sticker.page = openPage(file, r.maxSide); sticker.page != nil {
		return sticker, nil
	}
	if system != nil {
		sticker.system = func() (FrameDecoder, error) { return system(sticker.Size) }
	}
	if err := sticker.open(ctx); err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	return sticker, nil
}

// open makes the sticker's decoders, the sandbox's where the system has none.
func (s *Sticker) open(ctx context.Context) error {
	if s.system != nil {
		if s.openWith(ctx, s.system) == nil {
			return nil
		}
		s.system = nil
	}
	return s.openWith(ctx, func() (FrameDecoder, error) {
		d, err := s.runtime.NewDecoder(ctx)
		if err != nil {
			return nil, err // Not a nil *Decoder in an interface.
		}
		return d, nil
	})
}

func (s *Sticker) openWith(ctx context.Context, decoder func() (FrameDecoder, error)) error {
	colour, err := decoder()
	if err != nil {
		return err
	}
	if s.File.HasAlpha() {
		alpha, err := decoder()
		if err != nil {
			colour.Close(ctx)
			return err
		}
		s.alpha = alpha
	}
	s.colour = colour
	return nil
}

// InSystem reports whether the system's decoders decode the sticker.
func (s *Sticker) InSystem() bool { return s.system != nil }

// InPage reports whether the browser decodes the sticker: its frames then
// come ready to show, and one kept in planes would cost more than another.
func (s *Sticker) InPage() bool { return s.page != nil }

// pageFrame has the browser put the frame belonging at elapsed in dst; done
// is false when the decoders here are to do it. A sticker the browser fails
// on is theirs from then on.
func (s *Sticker) pageFrame(ctx context.Context, elapsed time.Duration, dst *image.RGBA) (done bool, err error) {
	if s.page == nil {
		return false, nil
	}
	index := s.indexAt(elapsed)
	if err := s.page.frame(ctx, index, dst); err == nil || ctx.Err() != nil {
		return true, err
	}
	return false, s.leavePage(ctx)
}

// leavePage goes from the browser's decoder to those here.
func (s *Sticker) leavePage(ctx context.Context) error {
	s.page.close()
	s.page = nil
	if err := s.open(ctx); err != nil {
		return fmt.Errorf("%s: %w", s.Name, err)
	}
	return nil
}

// indexAt is the frame belonging at elapsed.
func (s *Sticker) indexAt(elapsed time.Duration) int {
	if s.File.FrameDuration <= 0 {
		return 0
	}
	return int(elapsed/s.File.FrameDuration) % len(s.File.Frames)
}

// HasAlpha reports whether this sticker carries transparency.
func (s *Sticker) HasAlpha() bool { return s.File.HasAlpha() }

// FrameCount is how many frames one loop holds.
func (s *Sticker) FrameCount() int { return len(s.File.Frames) }

// FrameAt returns the frame belonging at elapsed, looping forever, at the
// sticker's size. The image is reused by the next call.
func (s *Sticker) FrameAt(ctx context.Context, elapsed time.Duration) (*image.RGBA, error) {
	if s.page != nil {
		if s.frame == nil {
			s.frame = image.NewRGBA(image.Rectangle{Max: s.Size})
		}
		if done, err := s.pageFrame(ctx, elapsed, s.frame); done || err != nil {
			return s.frame, err
		}
	}
	if err := s.seek(ctx, elapsed); err != nil {
		return nil, err
	}
	if s.composed != s.index {
		if s.frame == nil {
			s.frame = image.NewRGBA(image.Rectangle{Max: s.Size})
		}
		resample.Convert(s.frame, s.planes, s.scaler.Colors)
		if s.mask != nil {
			applyAlpha(s.frame, s.mask)
		}
		s.composed = s.index
	}
	return s.frame, nil
}

// FrameSized returns the frame belonging at elapsed, looping forever, scaled
// to size, as a new image. Scaled down, it never composes the frame at the
// sticker's own size: a grid cell is a small part of it.
func (s *Sticker) FrameSized(ctx context.Context, elapsed time.Duration, size image.Point) (*image.RGBA, error) {
	if s.page != nil {
		return s.FrameSizedInto(ctx, elapsed, image.NewRGBA(image.Rectangle{Max: size}))
	}
	if size == s.Size {
		frame, err := s.FrameAt(ctx, elapsed)
		if err != nil {
			return nil, err
		}
		out := image.NewRGBA(frame.Rect)
		copy(out.Pix, frame.Pix)
		return out, nil
	}
	if err := s.seek(ctx, elapsed); err != nil {
		return nil, err
	}
	return s.scaler.Resize(s.planes, s.mask, size.X, size.Y), nil
}

// FramePlanes is FrameSized kept in planes, luma and alpha at size and
// chroma at half of it, for a loop held in memory: 2.5 bytes a pixel, not
// 4. resample.ConvertAlpha makes the picture of it, with the colors
// returned.
func (s *Sticker) FramePlanes(ctx context.Context, elapsed time.Duration, size image.Point) (*image.NYCbCrA, resample.Colors, error) {
	if err := s.seek(ctx, elapsed); err != nil {
		return nil, resample.Colors{}, err
	}
	return s.scaler.ResizePlanes(s.planes, s.mask, size.X, size.Y), s.scaler.Colors, nil
}

// FrameSizedInto is FrameSized into dst, an image at the origin of the size
// to scale to, instead of a new image; it returns dst.
func (s *Sticker) FrameSizedInto(ctx context.Context, elapsed time.Duration, dst *image.RGBA) (*image.RGBA, error) {
	if done, err := s.pageFrame(ctx, elapsed, dst); done || err != nil {
		return dst, err
	}
	if dst.Rect.Size() == s.Size {
		frame, err := s.FrameAt(ctx, elapsed)
		if err != nil {
			return nil, err
		}
		copy(dst.Pix, frame.Pix)
		return dst, nil
	}
	if err := s.seek(ctx, elapsed); err != nil {
		return nil, err
	}
	return s.scaler.ResizeInto(dst, s.planes, s.mask), nil
}

// seek decodes up to the frame belonging at elapsed. VP9 frames depend on
// their predecessors, so this decodes forward; wrapping around restarts from
// frame zero, which is a keyframe. Only the frame reached is composed, by
// the caller.
func (s *Sticker) seek(ctx context.Context, elapsed time.Duration) error {
	if len(s.File.Frames) == 0 {
		return fmt.Errorf("%s: no frames", s.Name)
	}
	if s.page != nil {
		if err := s.leavePage(ctx); err != nil {
			return err
		}
	}
	if s.colour == nil {
		// Closed, or its decoders could not be made again (reopen).
		return fmt.Errorf("%s: closed", s.Name)
	}
	target := s.indexAt(elapsed)
	if target == s.index {
		return nil
	}
	start := s.index + 1
	if target < s.index || s.index < 0 {
		start = 0
	}
	retried := false
	for {
		err := s.decodeTo(ctx, start, target)
		if err == nil {
			s.index = target
			return nil
		}
		// The planes are those of no frame now.
		s.index, s.composed = -1, -1
		// An operation over the time limit closed its decoder. On a slow
		// machine, under other work, an ordinary frame can take that long:
		// it is decoded once more, from the first frame, in new decoders. A
		// hostile file takes the limit twice, no more.
		if s.system != nil && ctx.Err() == nil {
			// The system's decoder failed: the sandbox decodes it.
			s.system = nil
		} else if retried || !errors.Is(err, sandbox.ErrSlow) {
			return err
		} else {
			retried = true
		}
		if reopenErr := s.reopen(ctx); reopenErr != nil {
			return err
		}
		start = 0
	}
}

// decodeTo decodes frames from start to target, in order.
func (s *Sticker) decodeTo(ctx context.Context, start, target int) error {
	for i := start; i <= target; i++ {
		if err := s.decode(ctx, i); err != nil {
			return err
		}
	}
	return nil
}

// reopen replaces the sticker's decoders with new ones, of the same runtime.
func (s *Sticker) reopen(ctx context.Context) error {
	s.Close(ctx)
	return s.open(ctx)
}

// decode decodes frame i of both streams into planes and mask.
func (s *Sticker) decode(ctx context.Context, i int) error {
	frame := s.File.Frames[i]
	if colors, ok := PacketColors(frame.Data, s.Size.X, s.Size.Y); ok {
		s.scaler.Colors = colors
	}
	colour, err := s.colour.Decode(ctx, frame.Data)
	if err != nil {
		return fmt.Errorf("%s: colour frame %d: %w", s.Name, i, err)
	}
	s.planes, s.mask = colour, nil
	if s.alpha == nil || len(frame.Alpha) == 0 {
		return nil
	}
	mask, err := s.alpha.Decode(ctx, frame.Alpha)
	if err != nil {
		return fmt.Errorf("%s: alpha frame %d: %w", s.Name, i, err)
	}
	s.mask = mask
	return nil
}

// applyAlpha folds the alpha stream's luma into the colour frame. Gio paints
// premultiplied images, so the colours are scaled as the alpha is applied.
func applyAlpha(dst *image.RGBA, mask *image.YCbCr) {
	width := min(dst.Rect.Dx(), mask.Rect.Dx())
	height := min(dst.Rect.Dy(), mask.Rect.Dy())
	for y := range height {
		row := dst.Pix[y*dst.Stride:]
		luma := mask.Y[y*mask.YStride:]
		for x := range width {
			alpha := uint32(luma[x])
			pixel := row[x*4 : x*4+4 : x*4+4]
			if alpha == 0xff {
				pixel[3] = 0xff
				continue
			}
			pixel[0] = byte(uint32(pixel[0]) * alpha / 0xff)
			pixel[1] = byte(uint32(pixel[1]) * alpha / 0xff)
			pixel[2] = byte(uint32(pixel[2]) * alpha / 0xff)
			pixel[3] = byte(alpha)
		}
	}
}

// Close releases both sandboxes, or the browser's decoder.
func (s *Sticker) Close(ctx context.Context) {
	// The planes lie in the decoders' sandbox memory.
	s.planes, s.mask, s.index = nil, nil, -1
	if s.page != nil {
		s.page.close()
		s.page = nil
	}
	if s.colour != nil {
		s.colour.Close(ctx)
		s.colour = nil
	}
	if s.alpha != nil {
		s.alpha.Close(ctx)
		s.alpha = nil
	}
}
