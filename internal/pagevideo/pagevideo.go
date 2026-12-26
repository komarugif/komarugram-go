// SPDX-License-Identifier: Unlicense OR MIT

// Package pagevideo plays videos with the <video> elements of the page a
// window is in. They lie under the window's canvas, which is cleared where
// they show: what the window draws after that is drawn over them. Only a
// browser has a page (Supported); elsewhere nothing opens.
//
// Laying a frame out does not tell where in the window a picture lands. A
// Hole is asked as the frame is drawn, when its place is known, and moves the
// video there. Under it the frame always has a still picture, which is seen
// whenever the hole is not made: until the video has a picture to show, inside
// a layer that fades or is blurred, and while the place moves. The page and
// the canvas do not move together to the pixel, so a list that scrolls shows
// stills, and its videos play on once it stands.
//
// All of it runs on the one thread of the page and takes no locks.
package pagevideo

import (
	"errors"
	"image"
	"image/color"
	"math"
	"slices"
	"time"

	"gioui.org/f32"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
)

const (
	// settle is how long a place has to stand for its video to play there.
	settle = 200 * time.Millisecond
	// linger is how long a video out of sight is kept, paused, for a list
	// scrolled back.
	linger = 3 * time.Second
)

// element is a <video> of the page.
type element interface {
	Resume()
	Pause()
	Time() time.Duration
	SeekTime(at time.Duration)
	// Ready tells whether the page shows a picture of it where it was put.
	Ready() bool
	Still(size image.Point) image.Image
	show(h *Host, at placing)
	hide()
	Close()
}

// Sound is a video that plays with its sound, as its owner asks. Its
// positions are in samples of audio.Rate, as those of the client's own output.
type Sound interface {
	Pause()
	Resume()
	Playing() bool
	Ended() bool
	Position() int64
	SeekSample(pos int64) error
	SetVolume(volume float64)
	SetTempo(speed float64)
	Tempo() float64
	Length() time.Duration
	Close()
}

// ErrFormat is of a video the browser does not play, or not its picture.
var ErrFormat = errors.New("the page does not play the video")

// placing is where in the window, in pixels, an element is put.
type placing struct {
	rect image.Rectangle
	// radius is that of its corners, and above puts it over the others: a
	// video that floats over a list of them.
	radius int
	above  bool
}

// now and after are the clock; tests have their own.
var (
	now   = time.Now
	after = func(d time.Duration, do func()) { time.AfterFunc(d, do) }
)

// Host is a window of the page.
type Host struct {
	hostPage
	// frame numbers the frame being laid out and drawn.
	frame   uint64
	drawing bool
	// covered is set while what is laid out has a shade drawn over it.
	covered bool
	views   []*view
}

// NewHost returns the host of a window.
func NewHost() *Host { return &Host{frame: 1} }

const hostKey = "pagevideo.host"

// With makes h the window the frame of gtx is laid out for. A frame drawn
// elsewhere, off the screen, has none and no holes.
func With(gtx layout.Context, h *Host) {
	if Supported {
		gtx.Values[hostKey] = h
	}
}

// Cover tells that what is laid out from here on, in the frame of gtx, has a
// shade drawn over all of it, or no longer. Its videos stand still then: the
// page mixes a shade with what is under the window in its own way, darker than
// the window does with the rest.
func Cover(gtx layout.Context, covered bool) {
	if h, _ := gtx.Values[hostKey].(*Host); h != nil {
		h.covered = covered
	}
}

// Begin and End are called around the drawing of a frame. A window that was
// not opened has no host, and they do nothing.
func (h *Host) Begin() {
	if h != nil {
		h.drawing = true
	}
}

// End hides the videos that have no place in the frame.
func (h *Host) End() {
	if h == nil {
		return
	}
	h.drawing = false
	for _, v := range slices.Clone(h.views) {
		if v.frame != h.frame {
			v.vanish(v.clip.asked == h.frame)
		}
	}
	h.frame++
}

// Close takes the videos out of a window that is gone.
func (h *Host) Close() {
	for _, v := range slices.Clone(h.views) {
		v.remove()
	}
}

// Clip is a video the page plays, in any number of places at once.
type Clip struct {
	// make makes another element of the video, playing from at.
	make func(at time.Duration) element
	// own is the one element of a video with a sound, which its owner plays,
	// pauses and closes; it shows in one place at a time.
	own element
	// spare is an element no place has.
	spare element
	size  image.Point
	bytes int64
	// changed draws the window again; kept takes each still.
	changed func()
	kept    func(image.Image)
	views   []*view
	// at is where in the video it was seen last.
	at time.Duration
	// asked is the last frame that had a hole of it.
	asked  uint64
	waking bool
	closed bool
	// drop gives back the file.
	drop func()
}

// view is a place the clip is seen in.
type view struct {
	clip    *Clip
	host    *Host
	el      element
	at      placing
	size    image.Point
	frame   uint64
	movedAt time.Time
	moving  bool
	playing bool
	// open is set while the window is clear over it.
	open bool
	// hidden numbers the times it went out of sight; out is set while it is.
	hidden int
	out    bool
}

// Size is how large the video is, in its own pixels.
func (c *Clip) Size() image.Point { return c.size }

// Bytes is how much memory its file takes.
func (c *Clip) Bytes() int64 { return c.bytes }

// Position is where in the video it is.
func (c *Clip) Position() time.Duration {
	if c.own != nil {
		return c.own.Time()
	}
	for _, v := range c.views {
		if v.el != nil && v.playing {
			return v.el.Time()
		}
	}
	return c.at
}

// Seek moves it to at, playing or not. The still of one that does not play is
// of there once the page has it.
func (c *Clip) Seek(at time.Duration) {
	if c.closed {
		return
	}
	c.at = at
	moved := false
	for _, v := range c.views {
		if v.el != nil {
			v.el.SeekTime(at)
			moved = true
		}
	}
	if moved || c.own != nil {
		return
	}
	if c.spare == nil {
		c.spare = c.make(at)
		return
	}
	c.spare.SeekTime(at)
}

// seeked is told by an element that it shows another place of the video.
func (c *Clip) seeked(el element) {
	if c.closed || el == nil {
		return
	}
	size := c.size
	for _, v := range c.views {
		if v.el == el {
			if v.playing {
				return
			}
			size = v.size
		}
	}
	c.keep(el, size)
}

// keep takes the still of el, for a place of size.
func (c *Clip) keep(el element, size image.Point) {
	c.at = el.Time()
	if im := el.Still(cover(c.size, size)); im != nil {
		c.kept(im)
	}
	c.changed()
}

// Keep takes a still, for a place of size, of what a clip with an element of
// its own shows now.
func (c *Clip) Keep(size image.Point) {
	if c.own != nil && !c.closed {
		c.keep(c.own, size)
	}
}

// cover is the size video is scaled to, to cover a place, no larger than it is.
func cover(video, place image.Point) image.Point {
	if video.X <= 0 || video.Y <= 0 {
		return place
	}
	s := min(1, max(float64(place.X)/float64(video.X), float64(place.Y)/float64(video.Y)))
	return image.Pt(max(1, int(math.Round(float64(video.X)*s))), max(1, int(math.Round(float64(video.Y)*s))))
}

// Close gives back the elements and the file.
func (c *Clip) Close() {
	if c.closed {
		return
	}
	c.closed = true
	for _, v := range slices.Clone(c.views) {
		v.remove()
	}
	if c.spare != nil {
		c.spare.Close()
		c.spare = nil
	}
	if c.drop != nil {
		c.drop()
	}
}

// wake has the window drawn once wait passed.
func (c *Clip) wake(wait time.Duration) {
	if c.waking {
		return
	}
	c.waking = true
	after(wait, func() {
		c.waking = false
		if !c.closed {
			c.changed()
		}
	})
}

// Hole returns what shows the clip where a still of it is drawn, unless it is
// to stand still, with play unset. A clip with a sound goes on being heard.
func (c *Clip) Hole(play bool) Hole {
	if c == nil {
		return Hole{}
	}
	return Hole{clip: c, play: play}
}

// Hole shows a clip in place of its still. The zero Hole shows nothing.
type Hole struct {
	clip *Clip
	play bool
}

// Style is how a place shows its video.
type Style struct {
	// Contain fits the video in the place, which it covers otherwise.
	Contain bool
	// Radius is that of the place's corners. It matters only where the place
	// lies over another video: what shows is cut by the clip of the frame.
	Radius int
	// Above puts it over the other videos of the window.
	Above bool
}

// Draw opens the window over the clip in an area of size at the origin, if it
// is to show there. It is called just after its still was drawn there.
func (h Hole) Draw(gtx layout.Context, size image.Point, style Style) {
	host, _ := gtx.Values[hostKey].(*Host)
	if h.clip == nil || host == nil || size.X <= 0 || size.Y <= 0 {
		return
	}
	h.clip.asked = host.frame
	if video := h.clip.size; style.Contain && video.X > 0 && video.Y > 0 {
		s := min(float64(size.X)/float64(video.X), float64(size.Y)/float64(video.Y))
		fit := image.Pt(int(math.Round(float64(video.X)*s)), int(math.Round(float64(video.Y)*s)))
		defer op.Offset(size.Sub(fit).Div(2)).Push(gtx.Ops).Pop()
		size = fit
	}
	h.play = h.play && !host.covered
	mask := paint.PushWindowHole(gtx.Ops, size, &opening{Hole: h, host: host, style: style})
	paint.FillShape(gtx.Ops, color.NRGBA{}, clip.Rect{Max: size}.Op())
	mask.Pop()
}

// opening is a hole of a frame, for the drawing to ask.
type opening struct {
	Hole
	host  *Host
	style Style
}

// OpenHole implements paint.WindowHole.
func (o *opening) OpenHole(min, max f32.Point, visible image.Rectangle) bool {
	if !o.host.drawing || o.clip.closed || visible.Empty() {
		return false
	}
	at := placing{rect: image.Rectangle{Min: min.Round(), Max: max.Round()}, radius: o.style.Radius, above: o.style.Above}
	return o.clip.place(o.host, at, o.play)
}

// place puts the clip at at, and tells whether it is seen there.
func (c *Clip) place(h *Host, at placing, play bool) bool {
	v := c.viewAt(h, at.rect)
	if v == nil {
		return false
	}
	if v.frame == h.frame {
		// Drawn again in the frame, in the same place.
		return v.open
	}
	v.frame, v.out = h.frame, false
	t := now()
	if v.at.rect != at.rect {
		v.movedAt, v.moving = t, true
	}
	v.at, v.size = at, at.rect.Size()
	if v.moving {
		wait := settle - t.Sub(v.movedAt)
		if wait > 0 {
			c.wake(wait)
			return v.leave()
		}
		v.moving = false
	}
	if !play {
		return v.leave()
	}
	if v.el == nil {
		v.el = c.take()
	}
	v.el.show(h, v.at)
	if !v.playing {
		v.playing = true
		if c.own == nil {
			v.el.Resume()
		}
	}
	v.open = v.el.Ready()
	return v.open
}

// viewAt is the view for a place at rect: that which is there, else the one
// that was nearest, moved, else a new one.
func (c *Clip) viewAt(h *Host, rect image.Rectangle) *view {
	var near *view
	best := math.MaxInt
	for _, v := range c.views {
		if v.host != h {
			continue
		}
		if v.at.rect == rect {
			return v
		}
		if v.frame == h.frame || v.at.rect.Size() != rect.Size() && c.own == nil {
			continue
		}
		d := rect.Min.Sub(v.at.rect.Min)
		if far := d.X*d.X + d.Y*d.Y; far < best {
			near, best = v, far
		}
	}
	if near != nil {
		return near
	}
	if c.own != nil && len(c.views) > 0 {
		if v := c.views[0]; v.host == h || !v.out {
			return nil // It shows elsewhere.
		}
		c.views[0].remove()
	}
	v := &view{clip: c, host: h, movedAt: now(), moving: true}
	v.at.rect = rect
	c.views = append(c.views, v)
	h.views = append(h.views, v)
	return v
}

// take is an element for a view.
func (c *Clip) take() element {
	if c.own != nil {
		return c.own
	}
	if el := c.spare; el != nil {
		c.spare = nil
		return el
	}
	return c.make(c.Position())
}

// leave gives the place to the still. A view that was seen stays seen in this
// frame, the video standing where the place is now: its still is of the next.
func (v *view) leave() bool {
	open := v.open
	if v.playing {
		v.playing, v.open = false, false
		if v.clip.own == nil {
			v.el.Pause()
		}
		if open {
			v.el.show(v.host, v.at)
			v.clip.keep(v.el, v.size)
		} else {
			v.clip.at = v.el.Time()
		}
	}
	return open
}

// vanish puts the view out of sight. drawn is set when the frame drew the
// clip in a layer, which shows the still.
func (v *view) vanish(drawn bool) {
	if v.out {
		return
	}
	v.out = true
	v.hidden++
	if v.el == nil {
		v.remove()
		return
	}
	open := v.open
	v.open = false
	if v.playing {
		v.playing = false
		if v.clip.own == nil {
			v.el.Pause()
		}
		v.clip.at = v.el.Time()
		if drawn && open {
			v.clip.keep(v.el, v.size)
		}
	}
	v.el.hide()
	n := v.hidden
	after(linger, func() {
		if v.out && v.hidden == n {
			v.remove()
		}
	})
}

// remove drops the view and its element.
func (v *view) remove() {
	is := func(o *view) bool { return o == v }
	v.clip.views = slices.DeleteFunc(v.clip.views, is)
	v.host.views = slices.DeleteFunc(v.host.views, is)
	if v.el != nil && v.clip.own == nil {
		v.el.Close()
	} else if v.el != nil {
		v.el.hide()
	}
	v.el, v.open, v.playing, v.out = nil, false, false, true
}
