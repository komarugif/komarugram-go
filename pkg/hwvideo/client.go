// SPDX-License-Identifier: Unlicense OR MIT

package hwvideo

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"komarugram/pkg/mp4"
	"komarugram/pkg/program"
	"komarugram/pkg/resample"
)

// ErrHelper is the error of everything asked of a helper that ended on
// its own: a fault of a driver, most likely. Nothing is decoded in
// hardware after it.
var ErrHelper = errors.New("hwvideo: the decoding process ended")

// ErrStopped is the error of what is asked of a helper the client stopped
// itself (Close): nothing failed, and a video opened again decodes on a
// new one.
var ErrStopped = errors.New("hwvideo: the decoding process was stopped")

// idleStop is how long the helper lives with no stream to decode.
const idleStop = 10 * time.Second

// Client decodes videos in a helper, a process of its own it starts when
// a video is opened and stops once none has been open for a while.
//
// It may have several helpers, each of its own devices (a tier), tried in
// order: the GPU the windows draw with first, awake already, then the
// others. A tier whose helper finds no decoder, or ends on its own, is
// tried no more; a stream its device refuses goes on to the next one.
type Client struct {
	mu     sync.Mutex
	tiers  []*tier
	stream uint32
	// opened counts the videos opened.
	opened int
}

// tier is a helper the client starts, and the streams open in it.
type tier struct {
	// name tells the helper's profiles apart.
	name string
	// command makes the command that starts the helper.
	command func() *exec.Cmd
	helper *helper
	idle   *time.Timer
	// failed is why nothing is decoded in it any more: the helper ended
	// on its own, or found no decoder.
	failed error
}

// NewClient makes a client whose helper command starts; nil for the
// client's own binary with Flag.
func NewClient(command func() *exec.Cmd) *Client {
	if command == nil {
		command = selfCommand
	}
	return &Client{tiers: []*tier{{name: "video-decoder", command: command}}}
}

// Opened is how many videos the helper has opened so far.
func (c *Client) Opened() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.opened
}

// DeviceEnv is the variable that tells the helper which GPU to decode on:
// "VENDOR:DEVICE" (the ids, in hexadecimal) for that one alone,
// "!VENDOR:DEVICE" for any but it. On Windows, "default" and "!default"
// name the system's default adapter, DXGI's first.
const DeviceEnv = "KOMARUGRAM_HWVIDEO_DEVICE"

// The choices of DeviceEnv.
const (
	pickAny = iota
	pickOnly
	pickOthers
)

// parsePick reads DeviceEnv: any GPU, the one of the ids alone, or any but
// it; the ids are zero for the system's default.
func parsePick() (pick int, vendor, device uint32) {
	v := os.Getenv(DeviceEnv)
	pick = pickOnly
	if strings.HasPrefix(v, "!") {
		pick, v = pickOthers, v[1:]
	}
	if v == "default" {
		return pick, 0, 0
	}
	if _, err := fmt.Sscanf(v, "%x:%x", &vendor, &device); err != nil || vendor == 0 && device == 0 {
		return pickAny, 0, 0
	}
	return pick, vendor, device
}

// NewClientFor is NewClient whose helpers, on Linux, try the GPU the
// windows draw with first, and the others after: driver is the manifest of
// its Vulkan driver (app.VulkanDevice.Driver), vendor and device its ids.
// The first helper loads that driver alone, so that it wakes no other GPU;
// the second, started only when the first decodes nothing or refuses a
// stream, every driver, and leaves that GPU out. Where the ids are not
// known, one helper tries every GPU, an integrated one first.
//
// On Windows the GPU is a Direct3D 11 adapter, the system's default where
// the ids are zero, and both helpers list the adapters without loading a
// driver, then make a device on the one they take alone.
func NewClientFor(driver string, vendor, device uint32) *Client {
	return clientFor(runtime.GOOS, driver, vendor, device)
}

// clientFor is NewClientFor on the system goos.
func clientFor(goos, driver string, vendor, device uint32) *Client {
	ids := fmt.Sprintf("%04x:%04x", vendor, device)
	switch {
	case goos == "windows":
		if vendor == 0 && device == 0 {
			ids = "default"
		}
		return &Client{tiers: []*tier{
			{name: "video-decoder-window-gpu", command: envCommand(DeviceEnv + "=" + ids)},
			{name: "video-decoder-other-gpus", command: envCommand(DeviceEnv + "=!" + ids)},
		}}
	case goos != "linux" || vendor == 0 && device == 0:
		return NewClient(nil)
	}
	manifest := driverManifest(driver)
	own := func() *exec.Cmd {
		cmd := selfCommand()
		cmd.Env = append(os.Environ(), DeviceEnv+"="+ids)
		if manifest != "" {
			// VK_DRIVER_FILES is the loader's since 1.3.207, VK_ICD_FILENAMES before.
			cmd.Env = append(cmd.Env, "VK_DRIVER_FILES="+manifest, "VK_ICD_FILENAMES="+manifest)
		}
		return cmd
	}
	others := func() *exec.Cmd {
		cmd := selfCommand()
		cmd.Env = append(os.Environ(), DeviceEnv+"=!"+ids)
		return cmd
	}
	return &Client{tiers: []*tier{
		{name: "video-decoder-window-gpu", command: own},
		{name: "video-decoder-other-gpus", command: others},
	}}
}

// envCommand starts the client's own binary as the helper with env set.
func envCommand(env ...string) func() *exec.Cmd {
	return func() *exec.Cmd {
		cmd := selfCommand()
		cmd.Env = append(os.Environ(), env...)
		return cmd
	}
}

// ParseDeviceEnv reads DeviceEnv: the ids of a GPU, and whether it is the
// one to decode on (only) or one to leave out. ok is false where it is not
// set or not read.
func ParseDeviceEnv() (vendor, device uint32, only, ok bool) {
	v := os.Getenv(DeviceEnv)
	only = !strings.HasPrefix(v, "!")
	if _, err := fmt.Sscanf(strings.TrimPrefix(v, "!"), "%x:%x", &vendor, &device); err != nil {
		return 0, 0, false, false
	}
	return vendor, device, only, true
}

// selfCommand starts the client's own binary as the helper.
func selfCommand() *exec.Cmd {
	self, err := os.Executable()
	if err != nil {
		self = os.Args[0]
	}
	return program.Command(self, "-"+Flag)
}

// driverManifest is the path of the Vulkan driver manifest named name, in
// the directories the loader looks in, or "".
func driverManifest(name string) string {
	if runtime.GOOS != "linux" || name == "" || strings.ContainsAny(name, `/\`) && !filepath.IsAbs(name) {
		return ""
	}
	if filepath.IsAbs(name) {
		if _, err := os.Stat(name); err == nil {
			return name
		}
		return ""
	}
	var dirs []string
	if home := os.Getenv("XDG_DATA_HOME"); home != "" {
		dirs = append(dirs, home)
	} else if home, err := os.UserHomeDir(); err == nil {
		dirs = append(dirs, filepath.Join(home, ".local", "share"))
	}
	dirs = append(dirs, "/etc")
	data := os.Getenv("XDG_DATA_DIRS")
	if data == "" {
		data = "/usr/local/share:/usr/share"
	}
	dirs = append(dirs, filepath.SplitList(data)...)
	for _, dir := range dirs {
		path := filepath.Join(dir, "vulkan", "icd.d", name)
		if _, err := os.Stat(path); err == nil {
			return path
		}
	}
	return ""
}

// Failed is why the client decodes nothing any more, nil while it does:
// while one of its tiers has not failed.
func (c *Client) Failed() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.failed()
}

// failed is Failed with c.mu held: the failures of every tier.
func (c *Client) failed() error {
	var errs []error
	for _, t := range c.tiers {
		if t.failed == nil {
			return nil
		}
		errs = append(errs, t.failed)
	}
	if len(errs) == 1 {
		return errs[0]
	}
	return errors.Join(errs...)
}

// helper is a running helper.
type helper struct {
	cmd   *exec.Cmd
	in    io.WriteCloser
	inMu  sync.Mutex
	mu    sync.Mutex
	next  uint32
	calls map[uint32]*pending
	// err is why the helper answers no more, once it does not.
	err error
	// stopped is set when the client stopped it itself.
	stopped bool
	// streams counts its streams open, under the client's mu.
	streams int
}

// start starts the helper of t; c.mu is held.
func (c *Client) start(t *tier) (*helper, error) {
	cmd := t.command()
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	h := &helper{cmd: cmd, in: in, calls: map[uint32]*pending{}}
	go func() {
		r := bufio.NewReaderSize(out, 1<<16)
		var err error
		for {
			var call *pending
			var m message
			m, err = readAnswer(r, maxResponse, func(id uint32, status uint8, n int) []byte {
				h.mu.Lock()
				call = h.calls[id]
				delete(h.calls, id)
				h.mu.Unlock()
				if call != nil && status == statusOK {
					return call.into
				}
				return nil
			})
			if err != nil {
				break
			}
			if call != nil {
				call.answer <- m
			}
		}
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		h.mu.Lock()
		h.err = fmt.Errorf("%w: %v", ErrHelper, err)
		stopped := h.stopped
		if stopped {
			h.err = ErrStopped
		}
		h.mu.Unlock()
		if !stopped {
			log.Printf("hwvideo: a decoding process ended on its own (%v): its GPU decodes nothing from now on", cmd.ProcessState)
			c.mu.Lock()
			if t.helper == h {
				t.helper = nil
			}
			if t.failed == nil {
				t.failed = h.err
			}
			c.mu.Unlock()
		}
		// Those waiting are told last: the client has failed by then.
		h.mu.Lock()
		for id, call := range h.calls {
			close(call.answer)
			delete(h.calls, id)
		}
		h.mu.Unlock()
	}()
	return h, nil
}

// stop ends the helper: its input closed, it ends itself.
func (h *helper) stop() {
	h.mu.Lock()
	h.stopped = true
	if h.err == nil {
		h.err = ErrStopped
	}
	h.mu.Unlock()
	h.inMu.Lock()
	h.in.Close()
	h.inMu.Unlock()
}

// pending is a call waiting for its answer.
type pending struct {
	answer chan message
	// into is where the body of an answer OK is read, if large enough.
	into []byte
}

// call asks the helper for kind of stream and waits for its answer.
func (h *helper) call(kind uint8, stream uint32, body []byte) ([]byte, error) {
	return h.callInto(context.Background(), kind, stream, body, nil)
}

// callContext is call that stops waiting when ctx is done: the answer,
// when it comes, is dropped.
func (h *helper) callContext(ctx context.Context, kind uint8, stream uint32, body []byte) ([]byte, error) {
	return h.callInto(ctx, kind, stream, body, nil)
}

// callInto is callContext whose answer is read into into where it fits.
// With into, ctx must be one that is never done: the answer may be read
// into it after the call stopped waiting.
func (h *helper) callInto(ctx context.Context, kind uint8, stream uint32, body, into []byte) ([]byte, error) {
	answer := make(chan message, 1)
	h.mu.Lock()
	if h.err != nil {
		h.mu.Unlock()
		return nil, h.err
	}
	h.next++
	id := h.next
	h.calls[id] = &pending{answer: answer, into: into}
	h.mu.Unlock()
	h.inMu.Lock()
	err := writeMessage(h.in, message{id: id, kind: kind, stream: stream, body: body}, true)
	h.inMu.Unlock()
	if err != nil {
		h.mu.Lock()
		defer h.mu.Unlock()
		delete(h.calls, id)
		if h.stopped {
			return nil, ErrStopped
		}
		return nil, fmt.Errorf("%w: %v", ErrHelper, err)
	}
	var m message
	var ok bool
	select {
	case m, ok = <-answer:
	case <-ctx.Done():
		h.mu.Lock()
		delete(h.calls, id)
		h.mu.Unlock()
		return nil, ctx.Err()
	}
	if !ok {
		h.mu.Lock()
		defer h.mu.Unlock()
		return nil, h.err
	}
	switch m.kind {
	case statusOK:
		return m.body, nil
	case statusUnsupported:
		return nil, remoteError{ErrUnsupported, nil, string(m.body)}
	case statusRefused:
		return nil, remoteError{ErrUnsupported, errRefused, string(m.body)}
	case statusNoDevice:
		return nil, remoteError{errNoDevice, nil, string(m.body)}
	}
	return nil, fmt.Errorf("hwvideo: %s", m.body)
}

// remoteError is an error the helper answered with: its text, as the
// helper's error gave it, is what errors.Is matches.
type remoteError struct {
	kind, also error
	text       string
}

func (e remoteError) Error() string { return e.text }

func (e remoteError) Is(target error) bool {
	return target == e.kind || e.also != nil && target == e.also
}

// Video plays the H.264 track of an MP4 file in a loop, one picture at a
// time in the order they show, as h264.Video does, decoded by the helper.
type Video struct {
	File   *mp4.File
	client *Client
	tier   *tier
	helper *helper
	id     uint32
	// next is the next sample to send; shown counts the pictures put out
	// in this loop; ended is set once the end of the stream was sent.
	next, shown int
	ended       bool
	rough       bool
	sample      []byte
	closed      bool
	// err is why a picture could not be rendered.
	err error
}

// Open starts decoding file in a helper, started if it is not running:
// in the first tier that has not failed and whose device does not refuse
// the stream. It fails with ErrUnsupported for a file not decoded in
// hardware, and with the client's failure once it decodes nothing any
// more.
func (c *Client) Open(file *mp4.File) (*Video, error) {
	if file.Codec != mp4.H264 {
		return nil, unsupported("not H.264")
	}
	if file.Width > MaxSide || file.Height > MaxSide {
		return nil, unsupported("%dx%d", file.Width, file.Height)
	}
	colors := resample.Colors{Limited: !file.FullRange}
	switch file.Matrix {
	case 1, 7:
		colors.Matrix = resample.BT709
	case 4, 5, 6:
		colors.Matrix = resample.BT601
	case 9, 10:
		colors.Matrix = resample.BT2020
	default:
		colors.Matrix = resample.GuessMatrix(file.Width, file.Height)
	}
	body := []byte{byte(colors.Matrix), 0}
	if colors.Limited {
		body[1] = 1
	}
	body = append(body, file.Config...)

	// refused is why the devices tried so far did not decode the stream.
	var refused []error
	for i := 0; ; i++ {
		c.mu.Lock()
		if i >= len(c.tiers) {
			err := c.failed()
			c.mu.Unlock()
			if len(refused) > 0 {
				return nil, errors.Join(refused...)
			}
			return nil, err
		}
		t := c.tiers[i]
		if t.failed != nil {
			c.mu.Unlock()
			continue
		}
		if t.helper == nil {
			h, err := c.start(t)
			if err != nil {
				t.failed = fmt.Errorf("%w: %v", ErrHelper, err)
				c.mu.Unlock()
				continue
			}
			t.helper = h
		}
		if t.idle != nil {
			t.idle.Stop()
			t.idle = nil
		}
		h := t.helper
		c.stream++
		id := c.stream
		h.streams++
		c.mu.Unlock()

		_, err := h.call(opOpen, id, body)
		if err == nil {
			c.mu.Lock()
			c.opened++
			c.mu.Unlock()
			return &Video{File: file, client: c, tier: t, helper: h, id: id}, nil
		}
		next := false
		switch {
		case errors.Is(err, errNoDevice), errors.Is(err, ErrHelper):
			c.mu.Lock()
			if t.failed == nil {
				t.failed = err
			}
			c.mu.Unlock()
			next = true
		case errors.Is(err, errRefused):
			refused = append(refused, err)
			next = true
		}
		c.closed(t, h)
		if !next {
			return nil, err
		}
	}
}

// closed counts a stream of h, a helper of t, that ended, and stops h
// once none has been open for idleStop. The streams are counted by helper:
// those of one stopped (Close) end after a new one started.
func (c *Client) closed(t *tier, h *helper) {
	c.mu.Lock()
	defer c.mu.Unlock()
	h.streams--
	if h.streams > 0 || t.helper != h {
		return
	}
	if t.failed != nil {
		// A helper without a decoder is needed no more.
		t.helper.stop()
		t.helper = nil
		return
	}
	t.idle = time.AfterFunc(idleStop, func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		if h.streams == 0 && t.helper == h {
			h.stop()
			t.helper = nil
		}
	})
}

// Close stops the helpers at once, as when every window is hidden: they
// draw nothing then. The client goes on: the next video opened starts a
// helper again, and the videos of those stopped fail with ErrStopped.
func (c *Client) Close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, t := range c.tiers {
		if t.idle != nil {
			t.idle.Stop()
			t.idle = nil
		}
		if t.helper != nil {
			t.helper.stop()
			t.helper = nil
		}
	}
}

// Profile is a profile of a helper (Client.Profile).
type Profile struct {
	// Name tells the helper: its GPUs.
	Name string
	PID  int
	Data []byte
	Err  error
}

// Profile records kind (cpu, trace, heap, allocs, goroutine) in every
// helper that runs, for d where it lasts, at once, and returns once they
// are done or ctx is. A helper that does not run is not started: there is
// nothing of it to see.
func (c *Client) Profile(ctx context.Context, kind string, d time.Duration) []Profile {
	type running struct {
		name string
		h    *helper
	}
	var helpers []running
	c.mu.Lock()
	for _, t := range c.tiers {
		if t.helper != nil {
			helpers = append(helpers, running{t.name, t.helper})
		}
	}
	c.mu.Unlock()
	out := make([]Profile, len(helpers))
	var wg sync.WaitGroup
	for i, r := range helpers {
		wg.Go(func() {
			body := binary.LittleEndian.AppendUint32(nil, uint32(min(d, maxProfile)/time.Millisecond))
			data, err := r.h.callContext(ctx, opProfile, 0, append(body, kind...))
			out[i] = Profile{Name: r.name, PID: r.h.cmd.Process.Pid, Data: data, Err: err}
		})
	}
	wg.Wait()
	return out
}

// Size is the size the container gives the pictures.
func (v *Video) Size() image.Point { return image.Pt(v.File.Width, v.File.Height) }

// Pictures is how many pictures one loop shows.
func (v *Video) Pictures() int { return len(v.File.Times) }

// Time is when picture i of the loop shows.
func (v *Video) Time(i int) time.Duration {
	if i < 0 || i >= len(v.File.Times) {
		return v.File.Duration
	}
	return v.File.Times[i]
}

// Duration returns the total duration of the video stream.
func (v *Video) Duration() time.Duration {
	return v.File.Duration
}

// Next decodes the next picture and returns its index in the loop,
// starting the loop again after its last picture. The picture is read with
// Picture.
func (v *Video) Next(ctx context.Context) (int, error) {
	for {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		got, err := v.helper.call(opReceive, v.id, nil)
		if err != nil {
			return 0, err
		}
		if len(got) == 1 && got[0] == 1 {
			v.shown++
			return v.shown - 1, nil
		}
		switch {
		case v.next < v.File.Len():
			sample, err := v.File.Sample(v.next, v.sample)
			if err != nil {
				return 0, err
			}
			v.sample = sample
			v.next++
			if len(sample) == 0 {
				continue
			}
			if _, err := v.helper.call(opSend, v.id, sample); err != nil {
				return 0, err
			}
		case !v.ended:
			v.ended = true
			if _, err := v.helper.call(opSend, v.id, nil); err != nil {
				return 0, err
			}
		case v.shown == 0:
			return 0, fmt.Errorf("hwvideo: the stream holds no pictures")
		default:
			// The first sample is a keyframe: the loop starts over there.
			if _, err := v.helper.call(opFlush, v.id, nil); err != nil {
				return 0, err
			}
			v.next, v.shown, v.ended = 0, 0, false
		}
	}
}

// Seek makes Next go on from the last keyframe that shows at t or before
// it, and returns the index Next gives that keyframe, as h264.Video.Seek
// does.
func (v *Video) Seek(ctx context.Context, t time.Duration) (int, error) {
	shown := sort.Search(len(v.File.Times), func(i int) bool { return v.File.Times[i] > t })
	k := 0
	for i := min(shown, v.File.Len()) - 1; i > 0; i-- {
		if v.File.Keyframe(i) {
			k = i
			break
		}
	}
	if _, err := v.helper.call(opFlush, v.id, nil); err != nil {
		return 0, err
	}
	v.next, v.shown, v.ended = k, k, false
	return k, nil
}

// SetFast scales the pictures to come with the cheaper filter, as
// h264.Video.SetFast does; the hardware decodes them all the same.
func (v *Video) SetFast(ctx context.Context, fast bool) error {
	v.rough = fast
	return nil
}

// Picture returns the last picture decoded, scaled to size, as a new
// image; nil if it could not be had, Err telling why.
func (v *Video) Picture(size image.Point) *image.RGBA {
	if size.X <= 0 || size.Y <= 0 {
		return nil
	}
	return v.PictureInto(image.NewRGBA(image.Rectangle{Max: size}))
}

// PictureInto is Picture scaled into dst, an image at the origin of the
// size to scale to.
func (v *Video) PictureInto(dst *image.RGBA) *image.RGBA {
	w, h := dst.Rect.Dx(), dst.Rect.Dy()
	body := binary.LittleEndian.AppendUint32(nil, uint32(w))
	body = binary.LittleEndian.AppendUint32(body, uint32(h))
	if v.rough {
		body = append(body, 1)
	} else {
		body = append(body, 0)
	}
	// A picture whose rows follow one another is read where it goes.
	var into []byte
	if dst.Stride == w*4 && len(dst.Pix) >= w*h*4 {
		into = dst.Pix[:w*h*4]
	}
	pix, err := v.helper.callInto(context.Background(), opRender, v.id, body, into)
	if err == nil && len(pix) != w*h*4 {
		err = fmt.Errorf("hwvideo: a picture of %d bytes for %dx%d", len(pix), w, h)
	}
	if err != nil {
		v.err = err
		return nil
	}
	if into != nil && &pix[0] == &into[0] {
		return dst
	}
	for y := range h {
		copy(dst.Pix[y*dst.Stride:y*dst.Stride+w*4], pix[y*w*4:])
	}
	return dst
}

// Err is why Picture last gave none.
func (v *Video) Err() error { return v.err }

// Close ends the stream in the helper.
func (v *Video) Close(ctx context.Context) {
	if v.closed {
		return
	}
	v.closed = true
	_, _ = v.helper.call(opClose, v.id, nil)
	v.client.closed(v.tier, v.helper)
}
