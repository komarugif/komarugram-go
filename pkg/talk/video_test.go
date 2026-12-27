// SPDX-License-Identifier: Unlicense OR MIT

package talk

import (
	"context"
	"errors"
	"image"
	"image/color"
	"math/rand/v2"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pion/rtp"
	"github.com/pion/rtp/codecs"

	"komarugram/pkg/camera"
	"komarugram/pkg/tgcall"
)

func packets(t *testing.T, seq uint16, frames ...[]byte) []*rtp.Packet {
	t.Helper()
	var out []*rtp.Packet
	payloader := &codecs.VP8Payloader{EnablePictureID: true}
	for _, f := range frames {
		parts := payloader.Payload(100, f)
		for i, part := range parts {
			out = append(out, &rtp.Packet{Header: rtp.Header{SequenceNumber: seq, Marker: i == len(parts)-1}, Payload: part})
			seq++
		}
	}
	return out
}

func noTurn(*rtp.Packet) (int, bool) { return 0, false }

func TestFramesOfPackets(t *testing.T) {
	data := func(n byte) []byte {
		b := make([]byte, 450)
		for i := range b {
			b[i] = n
		}
		return b
	}
	all := packets(t, 65530, data(1), data(2), data(3), data(4))
	now := time.Now()
	f := newFrames(noTurn)
	var got []frame
	// The second and the third frame's packets are out of order, and one of
	// the third's never comes.
	per := len(all) / 4
	order := append([]*rtp.Packet{}, all[:per]...)
	order = append(order, all[per+3], all[per], all[per+2], all[per+1])
	order = append(order, all[per+4:2*per]...)
	order = append(order, all[2*per:2*per+1]...)
	order = append(order, all[2*per+2:]...)
	for _, p := range order {
		got = append(got, f.put(p, now)...)
	}
	if len(got) != 2 || got[0].data[9] != 1 || got[1].data[9] != 2 || len(got[1].data) != 450 {
		t.Fatalf("%d frames before the loss", len(got))
	}
	got = append(got, f.take(now.Add(lateVideo/2))...)
	if len(got) != 2 {
		t.Fatal("a late packet is not waited for")
	}
	got = append(got, f.take(now.Add(lateVideo*2))...)
	if len(got) != 4 || !got[2].lost || got[3].lost || got[3].data[0] != 4 {
		t.Fatalf("after the loss: %+v", got[2:])
	}
	// Padding between frames counts, and shows nothing.
	next := all[len(all)-1].SequenceNumber + 1
	if out := f.put(&rtp.Packet{Header: rtp.Header{SequenceNumber: next}}, now); len(out) != 0 {
		t.Error("padding is a frame")
	}
	more := packets(t, next+1, data(5))
	got = nil
	for _, p := range more {
		got = append(got, f.put(p, now)...)
	}
	if len(got) != 1 || got[0].data[0] != 5 {
		t.Errorf("after padding: %+v", got)
	}
	for range 5000 {
		junk := make([]byte, rand.IntN(40))
		for i := range junk {
			junk[i] = byte(rand.Uint32())
		}
		f.put(&rtp.Packet{Header: rtp.Header{SequenceNumber: uint16(rand.Uint32()), Marker: rand.IntN(2) == 0}, Payload: junk}, now)
		if len(f.waiting) > 2*maxPackets+1 {
			t.Fatalf("%d packets are kept", len(f.waiting))
		}
	}
}

func TestTurned(t *testing.T) {
	// 2 by 3: the corners tell where each went.
	im := image.NewRGBA(image.Rect(0, 0, 2, 3))
	im.SetRGBA(0, 0, color.RGBA{1, 0, 0, 255})
	im.SetRGBA(1, 0, color.RGBA{2, 0, 0, 255})
	im.SetRGBA(0, 2, color.RGBA{3, 0, 0, 255})
	im.SetRGBA(1, 2, color.RGBA{4, 0, 0, 255})
	for _, c := range []struct {
		degrees int
		mirror  bool
		corners [4]uint8 // left top, right top, left bottom, right bottom
	}{
		{0, false, [4]uint8{1, 2, 3, 4}}, {90, false, [4]uint8{3, 1, 4, 2}}, {180, false, [4]uint8{4, 3, 2, 1}},
		{270, false, [4]uint8{2, 4, 1, 3}}, {0, true, [4]uint8{2, 1, 4, 3}}, {90, true, [4]uint8{1, 3, 2, 4}},
	} {
		out := turned(im, c.degrees, c.mirror)
		r, b := out.Rect.Dx()-1, out.Rect.Dy()-1
		if got := [4]uint8{out.RGBAAt(0, 0).R, out.RGBAAt(r, 0).R, out.RGBAAt(0, b).R, out.RGBAAt(r, b).R}; got != c.corners {
			t.Errorf("%d, mirror %v: %v, not %v", c.degrees, c.mirror, got, c.corners)
		}
	}
}

// lamp is a camera that sees one light, half of the picture dark.
func lamp(light byte, front bool) func(context.Context, string) ([]camera.Source, error) {
	see := func(ctx context.Context, size image.Point, take func(*image.YCbCr)) error {
		tick := time.NewTicker(time.Second / 24)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-tick.C:
			}
			p := image.NewYCbCr(image.Rectangle{Max: size}, image.YCbCrSubsampleRatio420)
			for i := range p.Y {
				p.Y[i] = 16
				if i%p.YStride < size.X/2 {
					p.Y[i] = light + byte(rand.IntN(3))
				}
			}
			for i := range p.Cb {
				p.Cb[i], p.Cr[i] = 128, 128
			}
			take(p)
		}
	}
	return func(context.Context, string) ([]camera.Source, error) {
		return []camera.Source{camera.Fake(front, see), camera.Fake(!front, see)}, nil
	}
}

// One side films, over a network that loses packets and brings none back: the
// other sees it all the same, after each key frame it asks for.
func TestPicturesOverLosses(t *testing.T) {
	if testing.Short() {
		t.Skip("it films for seconds")
	}
	var shown, asked, own atomic.Int32
	var from, to *Video
	var last atomic.Pointer[image.RGBA]
	to = NewVideo(VideoConfig{
		Rotation:    func(*rtp.Packet) (int, bool) { return 90, true },
		Send:        func(*rtp.Packet) error { return nil },
		AskKeyFrame: func() { asked.Add(1); from.KeyFrame() },
		Picture:     func(im *image.RGBA) { shown.Add(1); last.Store(im) },
	})
	defer to.Close()
	var once sync.Once
	mirrored := make(chan bool, 1)
	from = NewVideo(VideoConfig{
		Bitrate: 500_000, cameras: lamp(200, true), Rotation: noTurn, AskKeyFrame: func() {},
		Send: func(p *rtp.Packet) error {
			if rand.IntN(100) > 0 {
				to.Receive(p)
			}
			return nil
		},
		Own: func(im *image.RGBA) {
			if im != nil {
				own.Add(1)
				once.Do(func() { mirrored <- im.RGBAAt(im.Rect.Dx()-10, 50).R > 150 && im.RGBAAt(10, 50).R < 50 })
			}
		},
	})
	defer from.Close()
	from.Camera(true)
	time.Sleep(4 * time.Second)
	if n := shown.Load(); n < 30 {
		t.Errorf("%d pictures in 4 seconds, %d key frames asked for", n, asked.Load())
	}
	im := last.Load()
	if im == nil {
		t.Fatal("no picture")
	}
	// It is turned: what was at the left is at the top.
	if im.Rect.Size() != image.Pt(480, 640) || im.RGBAAt(200, 50).R < 180 || im.RGBAAt(200, 600).R > 40 {
		t.Errorf("a picture of %v, %v over %v", im.Rect.Size(), im.RGBAAt(200, 50), im.RGBAAt(200, 600))
	}
	if own.Load() < 20 || !<-mirrored {
		t.Errorf("%d own pictures", own.Load())
	}
	// On a bad network they are smaller, and go on over a change of the camera.
	from.SetBitrate(100_000)
	from.NextCamera()
	deadline := time.Now().Add(10 * time.Second)
	for last.Load().Rect.Size() != image.Pt(240, 320) {
		if time.Now().After(deadline) {
			t.Fatalf("the pictures are still of %v", last.Load().Rect.Size())
		}
		time.Sleep(20 * time.Millisecond)
	}
	from.Camera(false)
	time.Sleep(200 * time.Millisecond)
	n := shown.Load()
	time.Sleep(500 * time.Millisecond)
	if shown.Load() > n+1 {
		t.Error("the camera is still on")
	}
	if from.Err() != nil || from.Cameras() != 2 {
		t.Errorf("%v, %d cameras", from.Err(), from.Cameras())
	}
}

func TestNoCamera(t *testing.T) {
	changed := make(chan struct{}, 1)
	v := NewVideo(VideoConfig{
		Rotation: noTurn, Changed: func() { changed <- struct{}{} },
		cameras: func(context.Context, string) ([]camera.Source, error) { return nil, camera.ErrBusy },
	})
	defer v.Close()
	v.Camera(true)
	select {
	case <-changed:
	case <-time.After(5 * time.Second):
		t.Fatal("it is not told")
	}
	if !errors.Is(v.Err(), camera.ErrBusy) {
		t.Errorf("%v", v.Err())
	}
}

// Both sides film over a connection of a call, encrypted and measured as it is:
// each sees the other, upright as it was, and the camera that goes on in the
// middle of the call.
func TestPicturesOverACall(t *testing.T) {
	if testing.Short() {
		t.Skip("it films for seconds")
	}
	type side struct {
		conn  *tgcall.Conn
		video atomic.Pointer[Video]
		shown atomic.Int32
		last  atomic.Pointer[image.RGBA]
		up    chan struct{}
	}
	key := make([]byte, 256)
	for i := range key {
		key[i] = byte(i * 7)
	}
	sides := [2]*side{{up: make(chan struct{}, 8)}, {up: make(chan struct{}, 8)}}
	signals := [2]chan []byte{make(chan []byte, 256), make(chan []byte, 256)}
	for i, s := range sides {
		do := func(f func(*Video)) {
			if v := s.video.Load(); v != nil {
				f(v)
			}
		}
		conn, err := tgcall.Dial(tgcall.Config{
			Key: key, Outgoing: i == 0, Direct: true,
			Signal: func(p []byte) { signals[1-i] <- append([]byte(nil), p...) },
			State: func(st tgcall.State) {
				if st == tgcall.Connected {
					s.up <- struct{}{}
				}
			},
			Media: func(tgcall.MediaState) {}, Audio: func(*rtp.Packet) {},
			Video:    func(p *rtp.Packet) { do(func(v *Video) { v.Receive(p) }) },
			KeyFrame: func() { do((*Video).KeyFrame) },
			Bitrate:  func(bits int) { do(func(v *Video) { v.SetBitrate(bits) }) },
		})
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		s.conn = conn
		v := NewVideo(VideoConfig{
			Bitrate: tgcall.StartBitrate, Send: conn.WriteVideo, AskKeyFrame: conn.AskKeyFrame, Rotation: tgcall.Rotation,
			Picture: func(im *image.RGBA) { s.shown.Add(1); s.last.Store(im) },
			cameras: lamp([2]byte{120, 220}[i], false),
		})
		defer v.Close()
		s.video.Store(v)
	}
	stop := make(chan struct{})
	defer close(stop)
	for i, s := range sides {
		go func() {
			for {
				select {
				case p := <-signals[i]:
					_ = s.conn.Receive(p)
				case <-stop:
					return
				}
			}
		}()
	}
	for i, s := range sides {
		select {
		case <-s.up:
		case <-time.After(20 * time.Second):
			t.Fatalf("side %d is not connected", i)
		}
	}
	film := func(i int) {
		sides[i].conn.SetMedia(tgcall.MediaState{Video: tgcall.VideoOn})
		sides[i].video.Load().Camera(true)
	}
	sees := func(i, n int) {
		t.Helper()
		from := sides[i].shown.Load()
		for deadline := time.Now().Add(10 * time.Second); sides[i].shown.Load() < from+int32(n); time.Sleep(20 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatalf("side %d saw %d pictures", i, sides[i].shown.Load()-from)
			}
		}
	}
	film(0)
	sees(1, 24)
	if sides[0].shown.Load() != 0 {
		t.Error("a camera that is off is seen")
	}
	film(1)
	sees(0, 24)
	sees(1, 24)
	for i, light := range [2]uint8{220, 120} {
		im := sides[i].last.Load()
		// 16 to 235 are black to white.
		want := int(float64(light-16) * 255 / 219)
		if got := int(im.RGBAAt(60, 60).R); im.Rect.Dx() < im.Rect.Dy() || got < want-12 || got > want+12 {
			t.Errorf("side %d sees %v of light %d, not %d", i, im.Rect, got, want)
		}
	}
}

// Of two streams, as a camera and a screen, one is shown, and the other once
// that one is over: their packets are not made one picture.
func TestTwoStreams(t *testing.T) {
	if testing.Short() {
		t.Skip("it films for seconds")
	}
	var last atomic.Int32
	var mixed atomic.Bool
	to := NewVideo(VideoConfig{
		Rotation: noTurn, AskKeyFrame: func() {},
		Picture: func(im *image.RGBA) {
			light := int32(im.RGBAAt(60, 60).R)
			if before := last.Swap(light); before != 0 && max(before-light, light-before) > 40 {
				mixed.Store(true)
			}
		},
	})
	defer to.Close()
	film := func(ssrc uint32, light byte) *Video {
		v := NewVideo(VideoConfig{
			Bitrate: 500_000, cameras: lamp(light, false), Rotation: noTurn, AskKeyFrame: func() {},
			Send: func(p *rtp.Packet) error { p.SSRC = ssrc; to.Receive(p); return nil },
		})
		v.Camera(true)
		return v
	}
	first := film(1, 100)
	defer first.Close()
	sees := func(from, to int32) {
		t.Helper()
		for deadline := time.Now().Add(10 * time.Second); last.Load() < from || last.Load() > to; time.Sleep(10 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatalf("a light of %d is seen", last.Load())
			}
		}
	}
	sees(80, 120)
	second := film(2, 220)
	defer second.Close()
	time.Sleep(time.Second)
	if mixed.Load() {
		t.Error("the streams are mixed")
	}
	first.Camera(false)
	// The one asked for a key frame: here it is told by hand.
	time.Sleep(silentFor + 200*time.Millisecond)
	second.KeyFrame()
	sees(200, 255)
}
