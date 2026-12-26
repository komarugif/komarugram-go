// SPDX-License-Identifier: Unlicense OR MIT

package chatmedia

import (
	"context"
	"image"
	"math"
	"sync"
	"time"

	"komarugram/pkg/lottie"
	"komarugram/pkg/resample"
	"komarugram/pkg/vp9"
)

// A short video sticker can be decoded once, then played from immutable,
// tile-sized frames. The cap covers host pixels separately from the WASM
// decoder's own memory limit. Longer or larger files keep using streaming.
const (
	maxStickerClipBytes    = 16 << 20
	maxStickerClipFrames   = 120
	maxStickerClipDuration = 4 * time.Second
	// maxVideoStickerFrames is three seconds, as long as a video sticker
	// is, at 60 frames a second.
	maxVideoStickerFrames = 180
)

// stickerClip is a loop decoded once. A video sticker's loop too large as
// pictures is kept in planes, 2.5 bytes a pixel in place of 4, and a
// picture is made of the frame to show: a message's sticker of 60 frames a
// second fits so, which otherwise is decoded and scaled for every frame it
// shows.
type stickerClip struct {
	frames []*image.RGBA
	// planes are the frames of a loop kept in planes, colors how each
	// becomes a picture; frames is empty then.
	planes        []*image.NYCbCrA
	colors        []resample.Colors
	frameDuration time.Duration
	bytes         int64
}

func (c *stickerClip) FrameAt(elapsed time.Duration) *image.RGBA {
	index := int(elapsed/c.frameDuration) % len(c.frames)
	return c.frames[index]
}

// clipPictures gives the picture of clip, a loop of e, at a time. The
// pictures of a loop kept in planes are made over the pixels of a ring, as
// those of a sticker decoded for every frame are.
func (m *Manager) clipPictures(e *entry, clip *stickerClip) func(time.Duration) (image.Image, error) {
	if len(clip.planes) == 0 {
		return func(t time.Duration) (image.Image, error) { return clip.FrameAt(t), nil }
	}
	shown := -1
	var last *image.RGBA
	var ring pictureRing
	return func(t time.Duration) (image.Image, error) {
		index := int(t/clip.frameDuration) % len(clip.planes)
		if index == shown {
			return last, nil
		}
		planes := clip.planes[index]
		dst := ring.next(m, e, planes.Rect.Size())
		if dst == nil {
			dst = image.NewRGBA(planes.Rect)
		}
		resample.ConvertAlpha(dst, planes, clip.colors[index])
		shown, last = index, dst
		return dst, nil
	}
}

// stickerClipFits reports whether the loop of sticker, shown in box, is
// within the limits of a decoded loop as pictures.
func stickerClipFits(sticker *vp9.Sticker, box image.Point) bool {
	size := resample.Fit(sticker.Size.X, sticker.Size.Y, box, false)
	return stickerLoopFits(sticker, int64(size.X)*int64(size.Y)*4)
}

// stickerPlanesFit is stickerClipFits for a loop kept in planes.
func stickerPlanesFit(sticker *vp9.Sticker, box image.Point) bool {
	size := resample.Fit(sticker.Size.X, sticker.Size.Y, box, false)
	return stickerLoopFits(sticker, planesBytes(size))
}

// planesBytes is what a frame of size takes in planes.
func planesBytes(size image.Point) int64 {
	return 2 * (int64(size.X)*int64(size.Y) + int64((size.X+1)/2)*int64((size.Y+1)/2))
}

// stickerLoopFits reports whether the loop of sticker, a frame of which
// takes frameBytes, is within the limits of a decoded loop.
func stickerLoopFits(sticker *vp9.Sticker, frameBytes int64) bool {
	count := sticker.FrameCount()
	if count == 0 || count > maxVideoStickerFrames || sticker.File.FrameDuration <= 0 ||
		sticker.File.FrameDuration > maxStickerClipDuration/time.Duration(count) {
		return false
	}
	return frameBytes > 0 && int64(count)*frameBytes <= maxStickerClipBytes
}

// decodeStickerClip decodes the loop of sticker at the size it has in box,
// in planes if so asked, and gives first its first picture as soon as it
// is there.
func decodeStickerClip(ctx context.Context, sticker *vp9.Sticker, box image.Point, planes bool, first func(*image.RGBA)) (*stickerClip, error) {
	clip := &stickerClip{frameDuration: sticker.File.FrameDuration}
	size := resample.Fit(sticker.Size.X, sticker.Size.Y, box, false)
	for i := range sticker.FrameCount() {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		at := time.Duration(i) * clip.frameDuration
		if planes {
			frame, colors, err := sticker.FramePlanes(ctx, at, size)
			if err != nil {
				return nil, err
			}
			clip.planes, clip.colors = append(clip.planes, frame), append(clip.colors, colors)
			clip.bytes += planesBytes(size)
			if i == 0 {
				picture := image.NewRGBA(frame.Rect)
				resample.ConvertAlpha(picture, frame, colors)
				first(picture)
			}
			continue
		}
		frame, err := sticker.FrameSized(ctx, at, size)
		if err != nil {
			return nil, err
		}
		clip.frames = append(clip.frames, frame)
		clip.bytes += int64(len(frame.Pix))
		if i == 0 {
			first(frame)
		}
	}
	return clip, nil
}

// lottieClipSteps is how long each picture of a's loop lasts, 30 a second
// at most, as Telegram Desktop plays emoji, and how many there are; none
// for an animation without frames.
func lottieClipSteps(a *lottie.Animation) (time.Duration, int) {
	if a.FrameCount <= 0 || a.FPS <= 0 {
		return 0, 0
	}
	step := max(time.Duration(float64(time.Second)/a.FPS), 2*frameTick)
	length := time.Duration(float64(a.FrameCount) / a.FPS * float64(time.Second))
	return step, int((length + step - 1) / step)
}

// lottieClipFits reports whether the loop of a, drawn at its size, fits the
// limits of a decoded loop.
func lottieClipFits(a *lottie.Animation) bool {
	step, count := lottieClipSteps(a)
	return count > 0 && count <= maxStickerClipFrames && step*time.Duration(count) <= maxStickerClipDuration &&
		int64(count)*int64(a.Size.X)*int64(a.Size.Y)*4 <= maxStickerClipBytes
}

// maxSmallLoopBytes is the largest loop of a Lottie animation drawn at once
// for a view that is not on uiClips: less than what the sandbox playing it
// takes, 2.5 to 8 MB, for as long as it plays. A custom emoji of a text is a
// quarter of a megabyte, and a channel shows dozens of them at a time.
const maxSmallLoopBytes = 2 << 20

// smallLottieLoop reports whether a's loop, which fits a clip, is one of
// maxSmallLoopBytes at most.
func smallLottieLoop(a *lottie.Animation) bool {
	_, count := lottieClipSteps(a)
	return int64(count)*int64(a.Size.X)*int64(a.Size.Y)*4 <= maxSmallLoopBytes
}

// decodeLottieLoop draws the loop of a, of data, into e's clip: the first
// picture at once, and the others once e is to animate, a few loops at a
// time. The sandbox of a is closed while it waits, and another opened then:
// left open, those of all the animations on screen were there together.
// release gives up the decoding slot.
func (m *Manager) decodeLottieLoop(ctx context.Context, e *entry, rt *lottie.Runtime, a *lottie.Animation, data []byte, release func(), publish func(image.Image, error)) (*stickerClip, error) {
	im, _, err := a.FrameAt(ctx, 0)
	a.Close(context.Background())
	if err != nil {
		return nil, err
	}
	first := cloneRGBA(im)
	publish(first, nil)
	release()
	drawn, err := waitPlayback(ctx, e, m.loops)
	if err != nil {
		return nil, nil // Not asked for any more.
	}
	defer drawn()
	e.mu.Lock()
	e.animated, e.caching = true, true
	e.mu.Unlock()
	clip, err := func() (*stickerClip, error) {
		a, err := rt.Open(ctx, a.Name, data, a.Size.X)
		if err != nil {
			return nil, err
		}
		defer a.Close(context.Background())
		return drawLottieClip(ctx, a, first)
	}()
	if m.drewLoop != nil {
		m.drewLoop()
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.caching = false
	if err != nil || ctx.Err() != nil {
		return nil, err
	}
	e.clip = clip
	return clip, nil
}

// drawLottieClip draws every picture of a's loop, first being the first.
func drawLottieClip(ctx context.Context, a *lottie.Animation, first *image.RGBA) (*stickerClip, error) {
	step, count := lottieClipSteps(a)
	clip := &stickerClip{frames: make([]*image.RGBA, 0, count), frameDuration: step}
	for i := range count {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		frame := first
		if i > 0 {
			// The middle of the animation's frame shown then: a time at its
			// edge may round to the frame before.
			index := int(math.Round(float64(i)*step.Seconds()*a.FPS)) % a.FrameCount
			im, _, err := a.FrameAt(ctx, time.Duration((float64(index)+0.5)/a.FPS*float64(time.Second)))
			if err != nil {
				return nil, err
			}
			frame = cloneRGBA(im)
		}
		clip.frames = append(clip.frames, frame)
		clip.bytes += int64(len(frame.Pix))
	}
	return clip, nil
}

// stickerFrame is the frame of sticker at elapsed, as a new image fitting
// box. It is scaled from the decoded planes, never composed at the
// sticker's own size, which is a grid cell's many times over.
func stickerFrame(ctx context.Context, sticker *vp9.Sticker, elapsed time.Duration, box image.Point) (*image.RGBA, error) {
	return sticker.FrameSized(ctx, elapsed, resample.Fit(sticker.Size.X, sticker.Size.Y, box, false))
}

// stickerPreview copies the first frame before closing both colour/alpha
// instances. Only the compiled module remains available for the next sticker.
func (m *Manager) stickerPreview(ctx context.Context, name string, data []byte, box image.Point) (image.Image, error) {
	rt, done, err := m.vp9.acquire(ctx)
	defer done()
	if err != nil {
		return nil, err
	}
	sticker, err := rt.OpenSticker(ctx, name, data)
	if err != nil {
		return nil, err
	}
	defer sticker.Close(context.Background())
	return stickerFrame(ctx, sticker, 0, box)
}

// waitStickerPlayback returns a decoder slot only while playback is requested.
func (m *Manager) waitStickerPlayback(ctx context.Context, e *entry) (func(), error) {
	return waitPlayback(ctx, e, m.sem)
}

// waitPlayback returns a slot of slots once e is to animate.
func waitPlayback(ctx context.Context, e *entry, slots chan struct{}) (func(), error) {
	for {
		e.mu.Lock()
		animate := e.animate
		e.mu.Unlock()
		if animate {
			select {
			case slots <- struct{}{}:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
			e.mu.Lock()
			animate = e.animate
			e.mu.Unlock()
			if animate {
				return sync.OnceFunc(func() { <-slots }), nil
			}
			<-slots
		}
		select {
		case <-e.wake:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}
