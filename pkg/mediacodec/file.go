// SPDX-License-Identifier: Unlicense OR MIT

package mediacodec

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"sort"
	"time"

	"komarugram/pkg/h264"
	"komarugram/pkg/mp4"
	"komarugram/pkg/resample"
	"komarugram/pkg/vp9"
	"komarugram/pkg/webm"
)

// File plays the video of a file in a loop, one picture at a time, in the
// order they show, as h264.Video and vp9.Video do in their sandboxes.
type File struct {
	track  track
	video  *Video
	scaler resample.VideoScaler
	// next is the next sample to send; shown, the next picture expected;
	// ended is set once the end of the stream was sent, and fresh until a
	// sample was, after a start.
	next, shown  int
	ended, fresh bool
	// peeked is set while the picture decoded last is one Next has not told
	// of yet: the first, decoded as the file is opened.
	peeked  bool
	picture *image.YCbCr
	sample  []byte
}

// track is what a container tells of the video.
type track struct {
	format   VideoFormat
	duration time.Duration
	// times are when the pictures show, in that order.
	times []time.Duration
	// at is when the picture of sample i shows, key tells a keyframe, and
	// read reads sample i into buf, grown as needed.
	at   func(i int) time.Duration
	key  func(i int) bool
	read func(i int, buf []byte) ([]byte, error)
	// bitstream makes the bitstream of a sample, headers before it at a
	// start; nil for a sample that is it. colors reads the colors of a
	// sample that tells them.
	bitstream func(sample []byte, start bool) ([]byte, error)
	colors    func(sample []byte) (resample.Colors, bool)
}

// OpenMP4 starts a decoder for the video of file, and decodes its first
// picture: a decoder that cannot play it most often tells so only there.
func OpenMP4(ctx context.Context, file *mp4.File) (*File, error) {
	t := track{
		format:   VideoFormat{Width: file.Width, Height: file.Height, MaxSample: file.MaxSample()},
		duration: file.Duration, times: file.Times, at: file.SampleTime, key: file.Keyframe, read: file.Sample,
	}
	colors := h264.FileColors(file)
	switch file.Codec {
	case mp4.H264:
		if told, ok := mp4.ReadAVCFormat(file.Config); ok && (told.Chroma != 1 || told.Depth != 8) {
			return nil, unsupported("H.264 of chroma format %d and %d bits", told.Chroma, told.Depth)
		}
		sets, err := readAVCConfig(file.Config)
		if err != nil {
			return nil, err
		}
		t.format.MIME, t.format.Config = H264, [][]byte{sets.sps, sets.pps}
		if sets.length < len(startCode) {
			// Each of its units grows.
			t.format.MaxSample *= 2
		}
		t.bitstream = sets.annexB
	case mp4.MPEG4:
		t.format.MIME, t.format.Config = MPEG4, [][]byte{file.Config}
		var buf []byte
		t.bitstream = func(sample []byte, start bool) ([]byte, error) {
			if !start {
				return sample, nil
			}
			buf = append(append(buf[:0], file.Config...), sample...)
			return buf, nil
		}
	case mp4.VP9:
		t.vp9()
	default:
		return nil, mp4.ErrUnsupported
	}
	return openFile(ctx, t, colors)
}

// OpenWebM is OpenMP4 for the video of index.
func OpenWebM(ctx context.Context, index *webm.Index) (*File, error) {
	if index.CodecID != vp9.CodecID {
		return nil, unsupported("%s", index.CodecID)
	}
	t := track{
		format:   VideoFormat{Width: index.Width, Height: index.Height},
		duration: index.Duration, times: index.Times,
		at:   func(i int) time.Duration { return index.Times[i] },
		key:  func(i int) bool { return index.Video[i].Key },
		read: func(i int, buf []byte) ([]byte, error) { return index.Read(index.Video[i], buf) },
	}
	for _, u := range index.Video {
		t.format.MaxSample = max(t.format.MaxSample, int(u.Size))
	}
	t.vp9()
	return openFile(ctx, t, resample.Colors{})
}

func (t *track) vp9() {
	t.format.MIME = VP9
	t.colors = func(sample []byte) (resample.Colors, bool) {
		return vp9.PacketColors(sample, t.format.Width, t.format.Height)
	}
}

func openFile(ctx context.Context, t track, colors resample.Colors) (*File, error) {
	if len(t.times) == 0 {
		return nil, unsupported("a video of no pictures")
	}
	video, err := OpenVideo(t.format)
	if err != nil {
		return nil, err
	}
	return startFile(ctx, t, colors, video)
}

func startFile(ctx context.Context, t track, colors resample.Colors, video *Video) (*File, error) {
	f := &File{track: t, video: video, fresh: true}
	f.scaler.Colors = colors
	if _, err := f.Next(ctx); err != nil {
		f.Close(ctx)
		return nil, err
	}
	f.peeked = true
	return f, nil
}

// Size is the size the container gives the pictures.
func (f *File) Size() image.Point { return image.Pt(f.track.format.Width, f.track.format.Height) }

// Duration is how long one loop lasts.
func (f *File) Duration() time.Duration { return f.track.duration }

// Pictures is how many pictures one loop shows.
func (f *File) Pictures() int { return len(f.track.times) }

// Time is when picture i shows.
func (f *File) Time(i int) time.Duration {
	if i < 0 || i >= len(f.track.times) {
		return f.track.duration
	}
	return f.track.times[i]
}

// Next decodes the next picture and returns its index, from the first again
// after the last. The picture is read with Picture or PictureInto.
func (f *File) Next(ctx context.Context) (int, error) {
	if f.peeked {
		f.peeked = false
		return f.shown - 1, nil
	}
	for restarted := false; ; {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		picture, at, err := f.video.receive()
		switch {
		case err == nil:
			f.picture = picture
			i := f.indexAt(at)
			f.shown = i + 1
			return i, nil
		case errors.Is(err, ErrAgain):
			if err := f.feed(); err != nil {
				return 0, err
			}
		case errors.Is(err, ErrEnd):
			if restarted {
				return 0, fmt.Errorf("mediacodec: the stream holds no pictures")
			}
			restarted = true
			if err := f.start(0); err != nil {
				return 0, err
			}
		default:
			return 0, err
		}
	}
}

// indexAt is the picture that shows at at, which came through the decoder in
// microseconds: not before those given already, for a decoder that tells
// times wrong, and past those it dropped.
func (f *File) indexAt(at time.Duration) int {
	times := f.track.times
	i := sort.Search(len(times), func(i int) bool { return times[i].Microseconds() >= at.Microseconds() })
	return min(max(i, f.shown), len(times)-1)
}

// feed sends the decoder the next sample, or the end of the stream.
func (f *File) feed() error {
	if f.next >= len(f.track.times) {
		f.ended = true
		return f.video.End()
	}
	sample, err := f.track.read(f.next, f.sample)
	if err != nil {
		return err
	}
	f.sample = sample
	if f.track.colors != nil {
		if colors, ok := f.track.colors(sample); ok {
			f.scaler.Colors = colors
		}
	}
	if f.track.bitstream != nil {
		if sample, err = f.track.bitstream(sample, f.fresh); err != nil {
			return err
		}
	}
	if err := f.video.Send(sample, f.track.at(f.next)); err != nil {
		return err
	}
	f.next++
	f.fresh = false
	return nil
}

// start goes on from sample k, a keyframe.
func (f *File) start(k int) error {
	if err := f.video.Flush(); err != nil {
		return err
	}
	f.next, f.shown, f.ended, f.fresh, f.peeked = k, k, false, true, false
	return nil
}

// Seek makes Next go on from the last keyframe that shows at t or before it,
// and returns the index Next gives it, as h264.Video's does. The picture
// decoded last stays until Next decodes another.
func (f *File) Seek(_ context.Context, t time.Duration) (int, error) {
	shown := sort.Search(len(f.track.times), func(i int) bool { return f.track.times[i] > t })
	k := 0
	for i := shown - 1; i > 0; i-- {
		if f.track.key(i) {
			k = i
			break
		}
	}
	if k == 0 && f.peeked {
		// The first picture is there already.
		return 0, nil
	}
	return k, f.start(k)
}

// SetFast scales the pictures to come with a cheaper filter.
func (f *File) SetFast(_ context.Context, fast bool) error {
	f.scaler.Rough = fast
	return nil
}

// Picture is the last picture decoded, scaled to size, as a new image.
func (f *File) Picture(size image.Point) *image.RGBA {
	if f.picture == nil {
		return nil
	}
	return f.scaler.Resize(f.picture, nil, size.X, size.Y)
}

// PictureInto is Picture scaled into dst, an image at the origin of the size
// to scale to.
func (f *File) PictureInto(dst *image.RGBA) *image.RGBA {
	if f.picture == nil {
		return nil
	}
	return f.scaler.ResizeInto(dst, f.picture, nil)
}

// Close gives the decoder back to the system.
func (f *File) Close(context.Context) {
	f.picture = nil
	f.video.Close()
}

// startCode is before each NAL unit of an H.264 bitstream (Annex B).
var startCode = []byte{0, 0, 0, 1}

// avcConfig is an AVCDecoderConfigurationRecord: the parameter sets, each
// after a start code, and how long the length before each NAL unit is.
type avcConfig struct {
	sps, pps []byte
	length   int
	buf      []byte
}

var errAVCConfig = errors.New("mediacodec: a broken avcC record")

func readAVCConfig(record []byte) (*avcConfig, error) {
	if len(record) < 7 {
		return nil, errAVCConfig
	}
	c := &avcConfig{length: int(record[4]&3) + 1}
	rest := record[5:]
	sets := func(mask byte) ([]byte, error) {
		if len(rest) == 0 {
			return nil, errAVCConfig
		}
		var out []byte
		n := int(rest[0] & mask)
		rest = rest[1:]
		for range n {
			if len(rest) < 2 {
				return nil, errAVCConfig
			}
			size := int(binary.BigEndian.Uint16(rest))
			if rest = rest[2:]; size > len(rest) {
				return nil, errAVCConfig
			}
			out = append(append(out, startCode...), rest[:size]...)
			rest = rest[size:]
		}
		return out, nil
	}
	var err error
	if c.sps, err = sets(0x1f); err != nil {
		return nil, err
	}
	c.pps, err = sets(0xff)
	return c, err
}

// annexB is sample, NAL units with their lengths before them, with start
// codes in their place, after the parameter sets at a start: a decoder
// flushed before it put a picture out has forgotten those it was made with.
func (c *avcConfig) annexB(sample []byte, start bool) ([]byte, error) {
	c.buf = c.buf[:0]
	if start {
		c.buf = append(append(c.buf, c.sps...), c.pps...)
	}
	for len(sample) > 0 {
		if len(sample) < c.length {
			return nil, errors.New("mediacodec: a sample ends in a NAL unit's length")
		}
		n := 0
		for _, b := range sample[:c.length] {
			n = n<<8 | int(b)
		}
		if sample = sample[c.length:]; n > len(sample) {
			return nil, fmt.Errorf("mediacodec: a NAL unit of %d bytes in %d", n, len(sample))
		}
		if n > 0 {
			c.buf = append(append(c.buf, startCode...), sample[:n]...)
		}
		sample = sample[n:]
	}
	return c.buf, nil
}
