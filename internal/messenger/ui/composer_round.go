// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"errors"
	"image"
	"io"
	"log"
	"math"
	"os"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"gio-mw/token"
	"gio-mw/wdk"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/widget"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
	"komarugram/internal/pagevideo"
	"komarugram/pkg/audio"
	"komarugram/pkg/roundvideo"
)

// The host exits with os.Exit after its last window closes. Let cancelled
// encoders release their devices and remove temporary files first.
var recordingWorkers sync.WaitGroup

// WaitForRecordings runs only after all application windows have closed.
func WaitForRecordings() { recordingWorkers.Wait() }

// recordHoldDelay is how long the record button is held to start recording;
// a shorter press switches between voice and video.
const recordHoldDelay = 500 * time.Millisecond

type recordPhase uint8

const (
	recordIdle recordPhase = iota
	recordHolding
	recordStarting
	recordActive
	recordFinalizing
	recordReview
	recordSending
	recordError
)

type roundCapture func(context.Context, string, <-chan roundvideo.Command, func(roundvideo.Frame)) (roundvideo.Result, error)

// The composer is laid out in history coordinates, but a recording covers
// the whole window. Replay its controls once, above the viewer backdrop.
type recordingLayer struct {
	controls op.CallOp
	body     image.Point
	opacity  float32
}

func (r *recordingLayer) draw(gtx layout.Context) {
	if r.opacity <= 0 {
		return
	}
	defer func() { *r = recordingLayer{} }()
	size := gtx.Constraints.Max
	defer clip.Rect{Max: size}.Push(gtx.Ops).Pop()
	fill := viewerBackdropClear
	fill.A = uint8(float32(fill.A) * r.opacity)
	paint.Fill(gtx.Ops, fill)
	// Keep clicks on the backdrop from reaching messages under the preview.
	both := pointer.ScrollRange{Min: math.MinInt32, Max: math.MaxInt32}
	for {
		if _, ok := gtx.Event(pointer.Filter{Target: r, Kinds: pointer.Press | pointer.Scroll, ScrollX: both, ScrollY: both}); !ok {
			break
		}
	}
	event.Op(gtx.Ops, r)
	// The history ends at the lower right, below the header and pinned bars.
	defer op.Offset(size.Sub(r.body)).Push(gtx.Ops).Pop()
	defer clip.Rect{Max: r.body}.Push(gtx.Ops).Pop()
	r.controls.Add(gtx.Ops)
}

// roundDeparture follows the same sendFlight through the local and server IDs.
// Its image stays in the overlay while the history scrolls to the new row.
type roundDeparture struct {
	chat     int64
	until    time.Time
	from     image.Rectangle
	flight   *sendFlight
	index    int
	progress float32
}

type recordControl struct {
	preview                     image.Rectangle
	departure                   roundDeparture
	window                      *recordingLayer
	local                       recordingLayer
	dim                         wdk.FloatTween
	shade                       float32
	video, visible              bool
	save                        func(bool)
	capture                     roundCapture
	released                    <-chan struct{}
	phase                       recordPhase
	held                        time.Time
	pointer                     pointer.ID
	suppressed                  bool
	holdVideo                   bool
	menu                        contextMenu
	open                        bool
	dismiss, choice, flip, play surface
	tips                        tooltips
	fade                        wdk.FloatTween
	still                       *image.RGBA
}

func newRecordControl() recordControl {
	return recordControl{capture: roundvideo.Record}
}

type roundSession struct {
	cancel   context.CancelFunc
	commands chan roundvideo.Command
	latest   atomic.Pointer[roundvideo.Frame]
	done     chan roundResult
	frame    roundvideo.Frame
	ready    *roundvideo.Result
	review   *roundReview
	ctx      context.Context
}

type roundResult struct {
	result roundvideo.Result
	err    error
}

func (r *voiceRecording) kind() model.SendKind {
	if r.round != nil {
		return model.SendRoundVideo
	}
	return model.SendVoice
}

func (c *messageComposer) videoMode() bool {
	p := c.permissions(c.chat)
	return p.Allows(model.SendRoundVideo) && (c.control.video || !p.Allows(model.SendVoice))
}

func (c *messageComposer) toggleMode() {
	p := c.permissions(c.chat)
	if !p.Allows(model.SendVoice) || !p.Allows(model.SendRoundVideo) {
		return
	}
	b := &c.control
	b.video = !b.video
	if b.save != nil {
		b.save(b.video)
	}
}

func (b *recordControl) cancelHold() {
	if b.phase == recordHolding {
		b.phase = recordIdle
	}
	b.open = false
}

func (c *messageComposer) updateButton(gtx layout.Context, l localization.Catalog) {
	b := &c.control
	b.visible = true
	clicked := false
	for c.micClick.Clicked(gtx) {
		clicked = true
	}
	allowed := c.canRecord(c.draft(c.chat))
	if !allowed || b.phase == recordHolding && b.holdVideo != c.videoMode() {
		b.cancelHold()
	}
	if b.choice.Clicked(gtx) && b.open && allowed {
		c.toggleMode()
		b.open = false
	}
	if b.dismiss.Clicked(gtx) {
		b.open = false
	}
	if b.open {
		if e, ok := gtx.Event(key.Filter{Name: key.NameEscape}); ok && e != nil {
			b.open = false
		}
	}
	start := false
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: b, Kinds: pointer.Press | pointer.Release | pointer.Leave | pointer.Cancel})
		if !ok {
			break
		}
		e, ok := ev.(pointer.Event)
		if !ok || !allowed || start {
			continue
		}
		switch e.Kind {
		case pointer.Press:
			if secondaryPress(e) {
				b.cancelHold()
				p := c.permissions(c.chat)
				b.open = p.Allows(model.SendVoice) && p.Allows(model.SendRoundVideo)
			} else if primaryPress(e) && b.phase != recordHolding {
				b.held, b.pointer, b.holdVideo = gtx.Now, e.PointerID, c.videoMode()
				b.phase = recordHolding
				b.suppressed = true
			}
		case pointer.Leave, pointer.Cancel:
			if e.PointerID == b.pointer && b.phase == recordHolding {
				b.cancelHold()
			}
		case pointer.Release:
			if b.phase == recordHolding && e.PointerID == b.pointer {
				b.phase = recordIdle
				if gtx.Now.Sub(b.held) >= recordHoldDelay {
					start = true
				} else {
					c.toggleMode()
				}
			}
		}
	}
	if b.phase == recordHolding {
		if gtx.Now.Sub(b.held) >= recordHoldDelay {
			start = true
		} else {
			gtx.Execute(op.InvalidateCmd{})
		}
	}
	// Programmatic and accessibility activations have no pointer sequence.
	if clicked && !b.suppressed && allowed && !b.open {
		start = true
	}
	if !c.micClick.click.Pressed() && b.phase != recordHolding {
		b.suppressed = false
	}
	if start {
		b.phase = recordIdle
		c.startRecording(l)
		if c.recording != nil {
			gtx.Execute(key.FocusCmd{})
		}
	}
}

func (c *messageComposer) startRound() {
	ctx, cancel := context.WithCancel(c.ctx)
	s := &roundSession{ctx: ctx, cancel: cancel, commands: make(chan roundvideo.Command, 1), done: make(chan roundResult)}
	c.recording = &voiceRecording{chat: c.chat, round: s}
	c.control.phase = recordStarting
	c.pickerOpen, c.attachOpen, c.form = false, false, 0
	capture, ff := c.control.capture, c.ffmpegPath()
	previous := c.control.released
	released := make(chan struct{})
	c.control.released = released
	recordingWorkers.Go(func() {
		defer close(released)
		deliver := func(r roundResult) {
			select {
			case s.done <- r:
			case <-ctx.Done():
				if r.result.Path != "" {
					os.Remove(r.result.Path)
				}
			}
		}
		defer crash.Recover("record video", func(p *crash.Panic) { deliver(roundResult{err: p}) })
		// A quick restart must wait for the cancelled FFmpeg to exit.
		if previous != nil {
			<-previous
			if ctx.Err() != nil {
				return
			}
		}
		result, err := capture(ctx, ff, s.commands, func(f roundvideo.Frame) { s.latest.Store(&f) })
		deliver(roundResult{result, err})
	})
}

func roundError(err error) string {
	switch {
	case errors.Is(err, roundvideo.ErrCamera):
		return "record.camera_missing"
	case errors.Is(err, roundvideo.ErrMic):
		return "record.mic_missing"
	case errors.Is(err, roundvideo.ErrBusy):
		return "record.busy"
	case errors.Is(err, roundvideo.ErrAccess):
		if pagevideo.Supported {
			return "record.access_browser"
		}
		return "record.access"
	case errors.Is(err, roundvideo.ErrEncoder):
		return "record.encoder"
	case errors.Is(err, roundvideo.ErrShort):
		return "record.short"
	case errors.Is(err, roundvideo.ErrUnsupported):
		return "record.unsupported"
	case errors.Is(err, io.ErrShortWrite), errors.Is(err, syscall.ENOSPC):
		return "record.space"
	}
	return "record.video_problem"
}

func (c *messageComposer) sendRound(gtx layout.Context, s *roundSession, choice delivery) {
	result := s.ready
	s.ready = nil
	s.cancel()
	c.recording = nil
	c.control.phase = recordSending
	c.recorded[result.Path] = true
	c.submit(c.chat, model.OutgoingMessage{Schedule: choice.when, Silent: choice.silent, Path: result.Path, Round: &model.RoundNote{Side: roundvideo.Side, Duration: result.Duration, Thumbnail: result.Thumbnail}})
	if c.draft(c.chat).sending {
		b := &c.control
		if choice.when.IsZero() && b.still != nil && !b.preview.Empty() && wdk.AnimationEnabled(gtx, wdk.AnimationMessageSend) {
			b.departure = roundDeparture{chat: c.chat, from: b.preview, until: gtx.Now.Add(token.DurationMedium4)}
		}
	} else {
		c.removeRecording(result.Path)
		c.control.phase = recordError
	}
}

func (c *messageComposer) updateRound(gtx layout.Context, l localization.Catalog, send bool) {
	s := c.recording.round
	b := &c.control
	if f := s.latest.Load(); f != nil && s.ready == nil {
		s.frame = *f
		if b.phase == recordStarting {
			b.phase = recordActive
		}
	}
	select {
	case done := <-s.done:
		if done.err != nil {
			log.Printf("record video: %v", done.err)
			c.cancelRecording()
			b.phase = recordError
			c.draft(c.chat).err = errors.New(l.T(roundError(done.err)))
			return
		}
		s.ready = &done.result
		if !c.recording.waiting && (!done.result.Full || b.phase == recordFinalizing) {
			c.sendRound(gtx, s, delivery{})
			return
		}
		b.phase = recordReview
		s.frame.Duration = done.result.Duration
		s.frame.Level = 0
	default:
	}
	if send && s.ready != nil {
		c.sendRound(gtx, s, delivery{})
		return
	}
	if b.phase == recordReview {
		c.updateReview(gtx, l, s)
		return
	}
	flip := b.flip.Clicked(gtx)
	if b.phase == recordActive {
		if send || c.recording.waiting {
			select {
			case s.commands <- roundvideo.Finish:
				b.phase = recordFinalizing
			default:
			}
		} else if flip && s.frame.Multiple {
			select {
			case s.commands <- roundvideo.Switch:
			default:
			}
		}
	}
}

func (c *messageComposer) removeRecording(path string) {
	if !c.recorded[path] {
		return
	}
	delete(c.recorded, path)
	recordingWorkers.Go(func() {
		defer crash.Recover("remove recording", nil)
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			log.Printf("remove recording: %v", err)
		}
	})
}

func (c *messageComposer) layoutRecordButton(gtx layout.Context, circle image.Rectangle) {
	b := &c.control
	pass := pointer.PassOp{}.Push(gtx.Ops)
	area := clip.Rect{Max: gtx.Constraints.Max}.Push(gtx.Ops)
	event.Op(gtx.Ops, b)
	area.Pop()
	pass.Pop()
	if b.phase == recordHolding {
		offset(gtx, circle.Min, func(gtx layout.Context) layout.Dimensions {
			arc(gtx, circle.Dx(), 0, float32(gtx.Dp(2)), -math.Pi/2, 2*math.Pi*min(1, gtx.Now.Sub(b.held).Seconds()/recordHoldDelay.Seconds()), scheme(gtx).Primary.Color.AsNRGBA())
			return layout.Dimensions{Size: circle.Size()}
		})
	}
}

func (p *chatPage) layoutComposer(gtx layout.Context, chat int64, l localization.Catalog, animate bool, backdrop *blurBackdrop, top int) {
	c := p.composer
	b := &c.control
	draw := func() {
		c.Layout(gtx, chat, l, p, animate, backdrop)
		c.layoutRecordOverlay(gtx, p, l, top)
		b.tips.layout(gtx)
		// Video controls are replayed above the chat and its dialogs.
		if r := c.recording; r != nil && r.menu != nil {
			r.menu.layout(gtx, p.menuBackdrop(), image.Pt(gtx.Constraints.Max.X-gtx.Dp(16), c.top-gtx.Dp(4)), l)
			if r.menu.dialog.modal.Shown() {
				r.menu.dialog.layout(gtx, l)
			}
		}
	}
	if (c.recording == nil || c.recording.round == nil) && b.shade == 0 {
		draw()
		return
	}
	controls := op.Record(gtx.Ops)
	draw()
	call := controls.Stop()
	if b.dim.Duration == 0 {
		b.dim.Animate(gtx, 0)
	}
	b.dim.Duration = token.DurationShort4
	b.shade = b.dim.Animate(gtx, boolFloat(c.recording != nil && c.recording.round != nil))
	if b.shade <= 0 {
		call.Add(gtx.Ops)
		return
	}
	layer := b.window
	if layer == nil || p.newsDiscussion {
		layer = &b.local
	}
	*layer = recordingLayer{controls: call, body: gtx.Constraints.Max, opacity: b.shade}
}

func (c *messageComposer) layoutRecordOverlay(gtx layout.Context, p *chatPage, l localization.Catalog, top int) {
	b := &c.control
	size := gtx.Constraints.Max
	radius := gtx.Dp(12)
	if b.open {
		b.dismiss.click.Layout(gtx, func(gtx layout.Context) layout.Dimensions { return layout.Dimensions{Size: size} })
	}
	width := min(size.X, gtx.Dp(264))
	right := max(width, size.X-gtx.Dp(16))
	bottom := max(0, c.top-gtx.Dp(8))
	rect := image.Rect(right-width, max(0, bottom-gtx.Dp(48)), right, bottom)
	b.menu.Layout(gtx, b.open, rect, menuFromBottomRight, radius, func(gtx layout.Context) layout.Dimensions {
		size := gtx.Constraints.Max
		defer clip.UniformRRect(image.Rectangle{Max: size}, radius).Push(gtx.Ops).Pop()
		overlayFill(gtx, p.menuBackdrop(), size, b.menu.bounds.Min, scheme(gtx).SurfaceContainerHigh, radius)
		if b.video {
			return menuRow(gtx, &b.choice, iconMic, l.T("record.to_voice"), false)
		}
		return menuRow(gtx, &b.choice, iconVideoNote, l.T("record.to_video"), false)
	})
	var s *roundSession
	if c.recording != nil {
		s = c.recording.round
	}
	target := float32(0)
	if s != nil && s.frame.Image != nil {
		b.still = s.frame.Image
		target = 1
	}
	b.fade.Duration = token.DurationShort4
	alpha := b.fade.Animate(gtx, target)
	if b.departure.chat != 0 {
		if s == nil && p.animate && b.phase != recordError && b.drawDeparture(gtx, p, top) {
			return
		}
		b.departure = roundDeparture{}
	}
	if alpha == 0 {
		b.still = nil
		return
	}
	margin := gtx.Dp(12)
	height := c.top - top
	// Unlike the strip, the recording has no neighbouring circles. Leave
	// breathing room around it and keep at least the history size when it fits.
	available := min(size.X, height)
	d := min(gtx.Dp(activeRoundSize), available-2*margin, max(gtx.Dp(roundSize), available*4/5))
	if d <= 0 || b.still == nil {
		return
	}
	if alpha < 1 {
		// The page's video shows in no layer, even one of full opacity.
		defer paint.PushOpacity(gtx.Ops, alpha).Pop()
	}
	pos := image.Pt((size.X-d)/2, top+(height-d)/2)
	b.preview = image.Rectangle{Max: image.Pt(d, d)}.Add(pos)
	offset(gtx, pos, func(gtx layout.Context) layout.Dimensions {
		box := image.Pt(d, d)
		circle := clip.Ellipse{Max: box}.Push(gtx.Ops)
		gtx.Constraints = layout.Exact(box)
		var picture image.Image = b.still
		var hole pagevideo.Hole
		if s != nil && s.ready == nil {
			hole = s.frame.Page.Hole(true)
		}
		if s != nil && s.review != nil {
			if page := s.review.page.Load(); page != nil {
				picture, hole = page.still, page.clip.Hole(true)
			}
			if v := s.review.video.Load(); v != nil {
				if frame := v.take(gtx.Now, d); frame != nil {
					picture = frame
				}
			}
		}
		widget.Image{Src: p.images.Op(picture), Fit: widget.Cover, Position: layout.Center}.Layout(gtx)
		hole.Draw(gtx, box, pagevideo.Style{Radius: d / 2, Above: true})
		circle.Pop()
		line := float32(gtx.Dp(4))
		sc := scheme(gtx)
		arc(gtx, d, 0, line, -math.Pi/2, 2*math.Pi, sc.SurfaceContainerHigh.AsNRGBA())
		if s != nil {
			left := max(0, 1-s.frame.Duration.Seconds()/roundvideo.Limit.Seconds())
			arc(gtx, d, 0, line, -math.Pi/2, left*2*math.Pi, sc.Primary.Color.AsNRGBA())
			if b.phase == recordReview {
				side := min(d, gtx.Dp(48))
				icon, name := iconPlayFile, l.T("audio.play")
				if s.review != nil && !s.review.paused.Load() {
					icon, name = iconPauseFile, l.T("audio.pause")
				}
				offset(gtx, image.Pt((d-side)/2, (d-side)/2), func(gtx layout.Context) layout.Dimensions {
					return boxIconButton(gtx, &b.tips, &b.play, side, name, icon)
				})
			}
			if s.frame.Multiple && b.phase == recordActive && d >= gtx.Dp(64) {
				side := gtx.Dp(40)
				offset(gtx, image.Pt(d-side, d-side), func(gtx layout.Context) layout.Dimensions {
					return boxIconButton(gtx, &b.tips, &b.flip, side, l.T("record.camera"), iconSwitchCamera)
				})
			}
		}
		return layout.Dimensions{Size: box}
	})
}

// Read the final list position after layout, including the reply and avatar
// slots. The list also measures rows that never reach the screen.
func (b *recordControl) drawDeparture(gtx layout.Context, p *chatPage, top int) bool {
	a := &b.departure
	if a.chat != p.chat || b.still == nil || !gtx.Now.Before(a.until) || !wdk.AnimationEnabled(gtx, wdk.AnimationMessageSend) {
		return false
	}
	at, d := a.from.Min, a.from.Dx()
	if a.flight == nil {
		// Give the outbox a bounded wait to publish the local message.
		gtx.Execute(op.InvalidateCmd{At: a.until})
	} else {
		if a.progress >= 1 || a.index >= len(p.messages) || p.heights == nil {
			return false
		}
		m := p.messages[a.index]
		r := p.rows[m.Key.MessageID]
		pos := p.list.Position
		row := len(p.above) + a.index
		if r == nil || p.flights[m.Key.MessageID] != a.flight || row < pos.First || row >= pos.First+pos.Count {
			return false
		}
		y := top + int(p.heights.Prefix(row)-p.heights.Prefix(pos.First)) - pos.Offset
		side := int(2 * r.audio.round.radius)
		pad := gtx.Dp(roundPad)
		x := r.bodyLeft + pad
		if m.Outgoing {
			x = r.bodyLeft + r.bodySize.X - pad - side
		}
		if p.avatar != nil && p.senderAvatar(m) != 0 {
			slot := gtx.Dp(34) + gtx.Dp(8)
			if m.Outgoing {
				x -= slot
			} else {
				x += slot
			}
		}
		lerp := func(from, to int) int { return from + int(math.Round(float64(to-from)*float64(a.progress))) }
		at = image.Pt(lerp(at.X, x), lerp(at.Y, y+r.bodyTop+pad))
		d = lerp(d, side)
		defer paint.PushOpacity(gtx.Ops, 1-a.reveal()).Pop()
	}
	defer op.Offset(at).Push(gtx.Ops).Pop()
	box := image.Pt(d, d)
	defer clip.Ellipse{Max: box}.Push(gtx.Ops).Pop()
	gtx.Constraints = layout.Exact(box)
	widget.Image{Src: p.images.Op(b.still), Fit: widget.Cover, Position: layout.Center}.Layout(gtx)
	return true
}

func (a *roundDeparture) reveal() float32 {
	// Crossfade only at the end of the eased motion so the two circles align.
	const start = float32(.98)
	return max(0, (a.progress-start)/(1-start))
}

// Save successive clicks in order even if the previous write is still running.
func (a *App) saveRecordMode(on bool) {
	for _, p := range []*chatPage{a.history, a.comments} {
		if p != nil && p.composer != nil {
			p.composer.control.video = on
		}
	}
	previous := a.modeSaved
	done := make(chan struct{})
	a.modeSaved = done
	recordingWorkers.Go(func() {
		defer crash.Recover("recording preference", nil)
		defer close(done)
		if previous != nil {
			<-previous
		}
		if err := a.preferences.SetRoundVideo(on); err != nil {
			log.Printf("save recording mode: %v", err)
		}
	})
}

// At the time limit the camera is closed. Review plays the completed MP4 as
// the history does, with the page's <video> or the decoders, without
// inserting it into the history.
type roundReview struct {
	page   atomic.Pointer[pageRound]
	video  atomic.Pointer[roundVideo]
	paused atomic.Bool
	done   chan error
}

func (c *messageComposer) updateReview(gtx layout.Context, l localization.Catalog, s *roundSession) {
	if r := s.review; r != nil {
		select {
		case err := <-r.done:
			if err != nil {
				c.draft(c.chat).err = errors.New(l.T("record.review_problem"))
			}
			s.review = nil
		default:
		}
	}
	if !c.control.play.Clicked(gtx) {
		return
	}
	if r := s.review; r != nil {
		r.paused.Store(!r.paused.Load())
		return
	}
	r := &roundReview{done: make(chan error, 1)}
	s.review = r
	path := s.ready.Path
	recordingWorkers.Go(func() {
		defer crash.Recover("video message review", func(p *crash.Panic) { r.done <- p })
		r.done <- r.run(s.ctx, path)
	})
}

func (r *roundReview) run(parent context.Context, path string) error {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if pagevideo.Supported {
		if err := r.runPage(ctx, data); !errors.Is(err, pagevideo.ErrFormat) {
			return err
		}
		// Decoded here, then.
	}
	v, err := openRound(ctx, data)
	if err != nil {
		return err
	}
	defer v.close()
	file := fileOf(data)
	defer file.close()
	m := model.Message{Kind: model.MessageRound, Media: &model.MessageMedia{MIMEType: "video/mp4"}}
	source, samples, release, err := openAudio(ctx, m, file)
	if err != nil {
		return err
	}
	defer release()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	stretch := audio.Stretch(source)
	src := &audioSource{reader: stretch}
	defer src.close()
	failed := make(chan error, 1)
	playback, err := preparePlayback(ctx, m.Kind, source, src, stretch, samples, func(err error) {
		failed <- err
		cancel()
	})
	if err != nil {
		return err
	}
	defer playback.Close()
	playback.Resume()
	r.video.Store(v)
	paused := false
	err = v.run(ctx, func() time.Duration {
		if playback.Ended() {
			cancel()
		}
		if want := r.paused.Load(); want != paused {
			paused = want
			if paused {
				playback.Pause()
			} else {
				playback.Resume()
			}
		}
		return time.Duration(playback.Position()) * time.Second / audio.Rate
	}, func() {})
	select {
	case failure := <-failed:
		return failure
	default:
		return err
	}
}

// runPage is run with a <video> of the page.
func (r *roundReview) runPage(ctx context.Context, data []byte) error {
	failed := make(chan error, 1)
	round := &pageRound{}
	clip, sound, err := pagevideo.OpenSound(ctx, data, "video/mp4", image.Pt(pageRoundSide, pageRoundSide), 0,
		func(im image.Image) { round.still = im }, func() {}, func(err error) {
			select {
			case failed <- err:
			default:
			}
		})
	if err != nil {
		return err
	}
	defer clip.Close()
	defer sound.Close()
	round.clip = clip
	if round.still == nil {
		return pagevideo.ErrFormat
	}
	sound.Resume()
	r.page.Store(round)
	// The composer draws at this pace while there is a recording.
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	paused := false
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case err := <-failed:
			return err
		case <-tick.C:
		}
		if sound.Ended() {
			return nil
		}
		if want := r.paused.Load(); want != paused {
			paused = want
			if paused {
				sound.Pause()
			} else {
				sound.Resume()
			}
		}
	}
}
