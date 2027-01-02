// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"errors"
	"fmt"
	"image"
	"log"
	"math"
	"os"
	"time"

	"gio-mw/token"

	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
	"komarugram/pkg/voice"
)

// voiceRecorder is a recording of the microphone, a voice.Recorder.
type voiceRecorder interface {
	Level() float32
	Duration() time.Duration
	Full() bool
	Failed() error
	Stop() ([]int16, error)
	Cancel()
}

// voiceTools record the microphone and encode what it recorded, with the
// FFmpeg the user set or one found on the system, or with the browser; without
// one, they choose an audio file to send instead. Tests replace them.
type voiceTools struct {
	// record fails with voice.ErrNoFFmpeg when there is no FFmpeg.
	record func(ctx context.Context, ffmpeg string) (voiceRecorder, error)
	encode func(ctx context.Context, ffmpeg string, pcm []int16, path string) error
	// choose asks for an audio file in the system's chooser.
	choose func(ctx context.Context, name string) fileChoice
}

// ffmpegVoice records and encodes with ffmpeg.
var ffmpegVoice = voiceTools{
	record: func(ctx context.Context, custom string) (voiceRecorder, error) {
		ffmpeg, err := voice.FFmpeg(custom)
		if err != nil {
			return nil, err
		}
		return voice.Start(ctx, ffmpeg), nil
	},
	encode: func(ctx context.Context, custom string, pcm []int16, path string) error {
		ffmpeg, err := voice.FFmpeg(custom)
		if err != nil {
			return err
		}
		return voice.Encode(ctx, ffmpeg, pcm, path)
	},
	choose: func(ctx context.Context, name string) fileChoice {
		return chooseFile(ctx, &fileFilter{name: name, extensions: voice.FileExtensions})
	},
}

// voicePick is an audio file chosen to be sent as a voice message, or why
// it cannot be.
type voicePick struct {
	chat int64
	path string
	note model.VoiceNote
	err  error
	// queued is set for one chosen on the page of scheduled messages.
	queued bool
}

// voiceRecording holds one voice or video message, as Telegram Desktop's
// locked recording: the composer shows its time and loudness, the cross
// drops it and Send sends it.
type voiceRecording struct {
	// Stop capture before asking for a date. Dismissing the menu leaves
	// the finished recording here for the ordinary Send and Cancel buttons.
	menu    *sendMenu
	waiting bool
	ready   *voiceResult
	round   *roundSession
	rec     voiceRecorder
	chat    int64
	// levels are the loudness of the latest moments, oldest first, and
	// sampled when the last was taken.
	levels  []float32
	sampled time.Time
	// dictation is the recording as text; taken is set once it is to be the
	// text of a message, and the recording not sent.
	dictation *dictation
	taken     bool
}

// voiceResult is a recording encoded for sending, or why it was not.
type voiceResult struct {
	review *voiceRecording
	chat   int64
	path   string
	note   model.VoiceNote
	err    error
}

// canRecord reports whether the composer offers to record: its text is
// empty and nothing is on its way.
func (c *messageComposer) canRecord(d *messageDraft) bool {
	return c.permissions(c.chat).Any(model.SendVoice|model.SendRoundVideo) && !c.choosing && d.editing == nil && c.voice.record != nil && c.source != nil && c.recording == nil && !d.sending && d.pending == nil && d.editor.Text() == ""
}

// ffmpegPath is the FFmpeg the user set, or "" for automatic discovery.
func (c *messageComposer) ffmpegPath() string {
	if c.ffmpeg == nil {
		return ""
	}
	return c.ffmpeg()
}

// startRecording starts the selected recording for the open chat.
// Without an FFmpeg, it asks for an audio file to send instead.
func (c *messageComposer) startRecording(l localization.Catalog) {
	if c.videoMode() {
		c.draft(c.chat).err = nil
		c.startRound()
		return
	}
	if !c.permissions(c.chat).Allows(model.SendVoice) {
		return
	}
	d := c.draft(c.chat)
	rec, err := c.voice.record(c.ctx, c.ffmpegPath())
	if errors.Is(err, voice.ErrNoFFmpeg) {
		c.chooseVoiceFile(l)
		return
	}
	if err != nil {
		log.Printf("record voice: %v", err)
		d.err = errors.New(l.T("record.problem"))
		return
	}
	d.err = nil
	c.pickerOpen, c.attachOpen, c.form = false, false, 0
	c.control.phase = recordActive
	c.recording = &voiceRecording{rec: rec, chat: c.chat}
	if c.permissions(c.chat).Allows(model.SendText) {
		c.recording.dictation = c.speech.dictate(c.ctx, rec)
	}
}

// chooseVoiceFile asks for an audio file and sends it as a voice message,
// its duration read from its headers. It has no waveform: Telegram Desktop
// draws one itself once it has the file.
func (c *messageComposer) chooseVoiceFile(l localization.Catalog) {
	if c.choosing {
		return
	}
	c.choosing = true
	ctx, chat, choose, queued := c.ctx, c.chat, c.voice.choose, c.queue != nil
	name, noFFmpeg, badFile := l.T("record.audio_files"), l.T("record.no_ffmpeg"), l.T("record.bad_file")
	go func() {
		defer crash.Recover("choose voice file", func(e *crash.Panic) {
			select {
			case c.voicePicks <- voicePick{chat: chat, err: e}:
				c.invalidate()
			case <-ctx.Done():
			}
		})
		f := choose(ctx, name)
		pick := voicePick{chat: chat, path: f.path, queued: queued}
		switch {
		case errors.Is(f.err, errNoChooser):
			pick.err = errors.New(noFFmpeg)
		case f.err != nil:
			pick.err = f.err
		case f.path != "":
			d, err := voice.FileDuration(f.path)
			if err != nil {
				log.Printf("voice file: %v", err)
				pick.err = errors.New(badFile)
			}
			pick.note = model.VoiceNote{Duration: d}
		}
		select {
		case c.voicePicks <- pick:
			c.invalidate()
		case <-ctx.Done():
		}
	}()
}

// cancelRecording drops the recording.
func (c *messageComposer) cancelRecording() {
	c.control.cancelHold()
	if r := c.recording; r != nil {
		c.control.phase = recordIdle
		c.recording = nil
		r.dictation.stop()
		if s := r.round; s != nil {
			s.cancel()
			if s.ready != nil {
				c.recorded[s.ready.Path] = true
				c.removeRecording(s.ready.Path)
			}
		} else if r.ready != nil {
			c.removeRecording(r.ready.path)
		} else if !r.waiting {
			recordingWorkers.Go(func() { defer crash.Recover("cancel microphone", nil); r.rec.Cancel() })
		}
	}
}

// finishRecording encodes the recording for immediate delivery or review.
// Shorter than voice.MinDuration, it is dropped, as in Telegram Desktop.
func (c *messageComposer) finishRecording() {
	r := c.recording
	if r == nil {
		return
	}
	r.dictation.stop()
	r.dictation = nil
	var review *voiceRecording
	if r.waiting {
		review = r
		c.control.phase = recordFinalizing
	} else {
		c.recording = nil
	}
	ctx, ffmpeg := c.ctx, c.ffmpegPath()
	encode := func(ctx context.Context, pcm []int16, path string) error {
		return c.voice.encode(ctx, ffmpeg, pcm, path)
	}
	go func() {
		defer crash.Recover("voice message", func(e *crash.Panic) {
			select {
			case c.voiceResults <- voiceResult{chat: r.chat, err: e, review: review}:
				c.invalidate()
			case <-ctx.Done():
			}
		})
		res := voiceResult{chat: r.chat, review: review}
		pcm, err := r.rec.Stop()
		switch {
		case err != nil:
			res.err = err
		case voice.Duration(pcm) < voice.MinDuration:
		default:
			res.path, res.err = encodeVoice(ctx, encode, pcm)
			res.note = model.VoiceNote{Duration: voice.Duration(pcm), Waveform: voice.Waveform(pcm)}
		}
		select {
		case c.voiceResults <- res:
			c.invalidate()
		case <-ctx.Done():
			if res.path != "" {
				os.Remove(res.path)
			}
		}
	}()
}

// encodeVoice writes pcm to a temporary file, removed once it is sent.
func encodeVoice(ctx context.Context, encode func(context.Context, []int16, string) error, pcm []int16) (string, error) {
	f, err := os.CreateTemp("", "komarugram-voice-*"+voice.Extension())
	if err != nil {
		return "", err
	}
	path := f.Name()
	f.Close()
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	if err := encode(ctx, pcm, path); err != nil {
		os.Remove(path)
		return "", err
	}
	return path, nil
}

// updateRecording follows the recording: it ends when the chat changes,
// the microphone fails or the time is up, and the cross and Escape drop it.
func (c *messageComposer) updateRecording(gtx layout.Context, l localization.Catalog) {
	c.updateButton(gtx, l)
	r := c.recording
	if r == nil {
		return
	}
	defer func() {
		if c.recording == nil && r.chat == c.chat {
			gtx.Execute(key.FocusCmd{Tag: &c.draft(c.chat).editor})
		}
	}()
	if r.chat != c.chat {
		c.cancelRecording()
		return
	}

	if c.voiceCancel.Clicked(gtx) {
		c.cancelRecording()
		return
	}
	for {
		ev, ok := gtx.Event(key.Filter{Name: key.NameEscape})
		if !ok {
			break
		}
		if e, ok := ev.(key.Event); ok && e.State == key.Press {
			c.cancelRecording()
			return
		}
	}
	if c.updateWords(gtx, l) {
		return
	}
	send := c.send.Clicked(gtx) && !c.slow.active
	var level float32
	if r.round != nil {
		c.updateRound(gtx, l, send)
		if c.recording == nil {
			return
		}
		level = r.round.frame.Level
	} else {
		if r.waiting {
			return
		}
		if r.ready != nil {
			if send {
				c.sendRecording(gtx, delivery{})
			}
			return
		}
		if err := r.rec.Failed(); err != nil {
			log.Printf("record voice: %v", err)
			c.cancelRecording()
			c.control.phase = recordError
			c.draft(r.chat).err = errors.New(l.T(voiceError(err)))
			return
		}
		if send || r.rec.Full() {
			r.waiting = c.queue != nil || c.slow.active
			c.finishRecording()
			return
		}
		level = r.rec.Level()
	}
	// The bars move on every 50 ms.
	if gtx.Now.Sub(r.sampled) >= 50*time.Millisecond {
		r.sampled = gtx.Now
		r.levels = append(r.levels, level)
		if len(r.levels) > 200 {
			r.levels = r.levels[len(r.levels)-200:]
		}
	}
	gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(50 * time.Millisecond)})
}

// voiceError is the text of why the microphone gives no sound.
func voiceError(err error) string {
	for _, known := range []error{voice.ErrAccess, voice.ErrMic, voice.ErrBusy} {
		if errors.Is(err, known) {
			return roundError(err)
		}
	}
	return "record.problem"
}

// loudnessShown is how much of its height a bar of level, a peak from 0 to 1,
// fills. It goes by decibels, as the ear does: the microphone of a phone gives
// speech peaks of a sixteenth, which would not rise above the lowest bar.
func loudnessShown(level float32) float32 {
	const quietest = -50
	if level <= 0 {
		return 0
	}
	return min(1, max(0, 1-float32(20*math.Log10(float64(level)))/quietest))
}

// voiceTime is how long a recording is, as Telegram Desktop shows it:
// minutes, seconds and tenths.
func voiceTime(d time.Duration) string {
	tenths := int(d / (100 * time.Millisecond))
	return fmt.Sprintf("%d:%02d,%d", tenths/600, tenths/10%60, tenths%10)
}

// layoutRecording draws the recording in the composer's middle: a red dot,
// its time, and bars of its loudness.
func (c *messageComposer) layoutRecording(gtx layout.Context) layout.Dimensions {
	r := c.recording
	sc := scheme(gtx)
	size := gtx.Constraints.Max
	dot := gtx.Dp(10)
	// The dot fades in and out each second while it records.
	phase := float32(gtx.Now.UnixMilli()%1000) / 1000
	alpha := 0.4 + 0.6*(1-2*min(phase, 1-phase))
	offset(gtx, image.Pt(0, (size.Y-dot)/2), func(gtx layout.Context) layout.Dimensions {
		if c.control.phase == recordReview || c.control.phase == recordFinalizing {
			fillRounded(gtx, sc.Primary.Color, image.Pt(dot, dot), gtx.Dp(2))
		} else {
			fillRounded(gtx, sc.Error.Color.SetOpacity(token.OpacityLevel(alpha)), image.Pt(dot, dot), dot/2)
		}
		return layout.Dimensions{Size: image.Pt(dot, dot)}
	})
	x := dot + gtx.Dp(10)
	var timeWidth int
	offset(gtx, image.Pt(x, 0), func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Min = image.Pt(0, size.Y)
		return layout.W.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min = image.Point{}
			var duration time.Duration
			if r.round != nil {
				duration = r.round.frame.Duration
			} else if r.ready != nil {
				duration = r.ready.note.Duration
			} else if !r.waiting {
				duration = r.rec.Duration()
			}
			text := voiceTime(duration)
			switch c.control.phase {
			case recordStarting, recordFinalizing:
				text = c.recordLabel
			}
			dims := label(gtx, text, token.TypestyleBodyLarge, sc.Surface.OnColor, 1)
			timeWidth = dims.Size.X
			return dims
		})
	})
	x += timeWidth + gtx.Dp(16)
	// The bars, newest at the end, as many as fit.
	bar, gap := gtx.Dp(3), gtx.Dp(2)
	height := size.Y - gtx.Dp(24)
	n := max(0, (size.X-x)/(bar+gap))
	levels := r.levels[max(0, len(r.levels)-n):]
	for i, level := range levels {
		h := max(bar, int(float32(height)*loudnessShown(level)))
		offset(gtx, image.Pt(x+i*(bar+gap), (size.Y-h)/2), func(gtx layout.Context) layout.Dimensions {
			fillRounded(gtx, sc.Primary.Color, image.Pt(bar, h), bar/2)
			return layout.Dimensions{Size: image.Pt(bar, h)}
		})
	}
	return layout.Dimensions{Size: size}
}

// takeVoiceReview discards a late result if the user closed the recording
// or switched chats during encoding. It can never become an immediate send.
func (c *messageComposer) takeVoiceReview(res voiceResult) {
	r := res.review
	if res.path != "" {
		c.recorded[res.path] = true
	}
	if c.recording != r {
		c.removeRecording(res.path)
		return
	}
	if res.err != nil || res.path == "" {
		c.cancelRecording()
		c.draft(res.chat).err = res.err
		return
	}
	res.review = nil
	r.ready = &res
	c.control.phase = recordReview
}

func (c *messageComposer) sendRecording(gtx layout.Context, choice delivery) {
	if choice.when.IsZero() && c.slow.block() {
		return
	}
	r := c.recording
	if r.round != nil {
		c.sendRound(gtx, r.round, choice)
		return
	}
	note := r.ready
	c.recording = nil
	c.control.phase = recordIdle
	c.submit(r.chat, model.OutgoingMessage{Voice: &note.note, Path: note.path, Schedule: choice.when, Silent: choice.silent})
}

// recordDelivery finishes capture on the menu gesture. Only a recording
// ready for review can open its menu, including a video at its time limit.
func (c *messageComposer) recordDelivery(gtx layout.Context, p *chatPage, l localization.Catalog, r *voiceRecording) bool {
	target := c.targetFor(p, true, true)
	if !target.allowed {
		return false
	}
	if r.menu == nil {
		r.menu = new(sendMenu)
	}
	m := r.menu
	switch c.control.phase {
	case recordReview:
		if r.waiting {
			r.waiting = false
			if target.asks {
				m.want = true
			} else {
				m.show(gtx, target)
			}
		}
		return m.update(gtx, target, l, &c.send, func(choice delivery) { c.sendRecording(gtx, choice) })
	case recordActive:
		m.hold.input = c.touch
		if _, pressed := m.hold.Update(gtx, &m.hit); pressed || target.asks && c.send.Clicked(gtx) {
			c.send.Clicked(gtx)
			r.waiting = true
			if r.round == nil {
				c.finishRecording()
			} else {
				c.updateRound(gtx, l, true)
			}
			return true
		}
	}
	return false
}
