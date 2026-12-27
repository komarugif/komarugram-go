// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"errors"
	"fmt"
	"image"
	"log"
	"strings"
	"time"

	"gio-mw/token"
	"gio-mw/wdk"

	"gioui.org/io/event"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/unit"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
	"komarugram/pkg/phone"
	"komarugram/pkg/voice"
)

// callCard is the call with a person, over everything at the top of the
// window, whatever it shows: who it is with, how it stands, the emoji of its
// key, and its buttons.
type callCard struct {
	source model.Caller
	avatar func(gtx layout.Context, id int64, kind model.ChatKind, title string, size unit.Dp) layout.Dimensions
	ffmpeg func() string

	answer, end, mute, speaker surface
	press                      byte
	shown                      model.Call
}

const (
	callCardWidth  = unit.Dp(420)
	callCardHeight = unit.Dp(76)
	callButton     = unit.Dp(48)
	callAvatar     = unit.Dp(48)
)

// answerColor is the green of taking a call, which the scheme has none of.
var answerColor = token.NewMatColorFromHexRGB(0x2e9e4f)

// update takes the clicks, and reads how the call stands.
func (c *callCard) update(gtx layout.Context) {
	if c.source == nil {
		return
	}
	if c.answer.Clicked(gtx) {
		c.source.AnswerCall(c.ffmpeg())
	}
	if c.end.Clicked(gtx) {
		c.source.EndCall()
	}
	if c.mute.Clicked(gtx) {
		c.source.SetCallMuted(!c.shown.Muted)
	}
	if c.speaker.Clicked(gtx) {
		if err := phone.SetSpeaker(!phone.Speaker()); err != nil {
			log.Printf("call: speaker: %v", err)
		}
	}
	c.shown = c.source.Call()
}

// visible reports whether the card is over the window.
func (c *callCard) visible() bool { return c.shown.State != model.CallNone }

func (c *callCard) layout(gtx layout.Context, l localization.Catalog) {
	c.update(gtx)
	if !c.visible() {
		return
	}
	gtx.Constraints.Min = image.Point{}
	sc, margin := scheme(gtx), gtx.Dp(8)
	size := image.Pt(min(gtx.Dp(callCardWidth), gtx.Constraints.Max.X-2*margin), gtx.Dp(callCardHeight))
	at := image.Pt((gtx.Constraints.Max.X-size.X)/2, margin)
	defer op.Offset(at).Push(gtx.Ops).Pop()
	drawShadow(gtx, image.Rectangle{Max: size}, gtx.Dp(16), menuShadow)
	defer clip.UniformRRect(image.Rectangle{Max: size}, gtx.Dp(16)).Push(gtx.Ops).Pop()
	fillRounded(gtx, sc.SurfaceContainerHigh, size, gtx.Dp(16))
	// What is under it gets no clicks.
	event.Op(gtx.Ops, &c.press)
	for {
		if _, ok := gtx.Event(pointer.Filter{Target: &c.press, Kinds: pointer.Press | pointer.Release | pointer.Drag}); !ok {
			break
		}
	}

	pad, px := gtx.Dp(12), gtx.Dp(callAvatar)
	title := c.shown.Name
	offset(gtx, image.Pt(pad, (size.Y-px)/2), func(gtx layout.Context) layout.Dimensions {
		return c.avatar(gtx, c.shown.Peer, model.KindUser, title, callAvatar)
	})

	right, button := size.X-pad, gtx.Dp(callButton)
	place := func(s *surface, icon wdk.IconWidget, name string, fill, content token.MatColor) {
		right -= button
		offset(gtx, image.Pt(right, (size.Y-button)/2), func(gtx layout.Context) layout.Dimensions {
			box := image.Pt(button, button)
			style := surfaceStyle{radius: button / 2, background: fill, content: content, button: name}
			return s.Layout(gtx, box, style, func(gtx layout.Context) layout.Dimensions {
				icpx := gtx.Dp(24)
				return offset(gtx, image.Pt((button-icpx)/2, (button-icpx)/2), func(gtx layout.Context) layout.Dimensions {
					return exact(gtx, image.Pt(icpx, icpx), func(gtx layout.Context) layout.Dimensions { return icon(gtx, content) })
				})
			})
		})
		right -= gtx.Dp(8)
	}
	switch c.shown.State {
	case model.CallEnded:
		place(&c.end, iconClose, l.T("call.close"), token.MatColor{}, sc.SurfaceVariant.OnColor)
	case model.CallIncoming:
		place(&c.answer, iconPhone, l.T("call.answer"), answerColor, token.NewMatColorFromHexRGB(0xffffff))
		place(&c.end, iconCallEnd, l.T("call.decline"), sc.Error.Color, sc.Error.OnColor)
	default:
		place(&c.end, iconCallEnd, l.T("call.end"), sc.Error.Color, sc.Error.OnColor)
		icon, name, fill, content := iconMic, l.T("call.mute"), sc.SurfaceContainerHighest, sc.Surface.OnColor
		if c.shown.Muted {
			icon, name, fill, content = iconMicOff, l.T("call.unmute"), sc.SecondaryContainer.Color, sc.SecondaryContainer.OnColor
		}
		place(&c.mute, icon, name, fill, content)
		if phone.HasSpeaker() {
			name, fill, content := l.T("call.speaker"), sc.SurfaceContainerHighest, sc.Surface.OnColor
			if phone.Speaker() {
				name, fill, content = l.T("call.earpiece"), sc.SecondaryContainer.Color, sc.SecondaryContainer.OnColor
			}
			place(&c.speaker, iconVolumeUp, name, fill, content)
		}
	}

	left := 2*pad + px
	width := max(0, right-left)
	line := func(gtx layout.Context, text string, style token.Typestyle, color token.MatColor, lines int) layout.Dimensions {
		gtx.Constraints = layout.Constraints{Max: image.Pt(width, size.Y)}
		return label(gtx, text, style, color, lines)
	}
	macro := op.Record(gtx.Ops)
	dims := layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return line(gtx, title, token.TypestyleTitleMedium, sc.Surface.OnColor, 1)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			color := sc.SurfaceVariant.OnColor
			if c.shown.MicError != nil || c.shown.State == model.CallEnded && c.shown.End == model.CallFailed {
				color = sc.Error.Color
			}
			return line(gtx, c.status(gtx, l), token.TypestyleBodyMedium, color, 2)
		}),
	)
	call := macro.Stop()
	defer op.Offset(image.Pt(left, (size.Y-dims.Size.Y)/2)).Push(gtx.Ops).Pop()
	call.Add(gtx.Ops)
}

// status is how the call stands, in a line.
func (c *callCard) status(gtx layout.Context, l localization.Catalog) string {
	call := c.shown
	switch call.State {
	case model.CallRequesting:
		return l.T("call.requesting")
	case model.CallRinging:
		return l.T("call.ringing")
	case model.CallIncoming:
		return l.T("call.incoming")
	case model.CallConnecting:
		return l.T("call.connecting")
	case model.CallLost:
		return l.T("call.lost")
	case model.CallEnded:
		return callEnding(call, l)
	}
	if call.MicError != nil {
		return l.T(callMicError(call.MicError))
	}
	long := gtx.Now.Sub(call.Since)
	gtx.Execute(op.InvalidateCmd{At: call.Since.Add(long.Truncate(time.Second) + time.Second)})
	text := callTime(long) + " · " + strings.Join(call.Emoji[:], " ")
	if call.PeerMuted {
		text += "\n" + l.T("call.peer_muted")
	}
	return text
}

func callEnding(call model.Call, l localization.Catalog) string {
	switch call.End {
	case model.CallBusy:
		return l.T("call.busy")
	case model.CallNoAnswer:
		return l.T("call.no_answer")
	case model.CallElsewhere:
		return l.T("call.elsewhere")
	case model.CallFailed:
		switch {
		case errors.Is(call.Err, model.ErrCallPrivacy):
			return l.T("call.privacy")
		case errors.Is(call.Err, model.ErrCallOldVersion):
			return l.T("call.old_version")
		}
		return l.T("call.failed")
	}
	if call.Duration >= time.Second {
		return l.T("call.ended") + " · " + callTime(call.Duration)
	}
	return l.T("call.ended")
}

func callMicError(err error) string {
	switch {
	case errors.Is(err, voice.ErrAccess):
		return "call.mic_access"
	case errors.Is(err, voice.ErrNoFFmpeg):
		return "call.mic_ffmpeg"
	}
	return "call.mic"
}

// callTime is a call's length: minutes and seconds, with hours once there are.
func callTime(d time.Duration) string {
	s := max(0, int(d/time.Second))
	if s >= 3600 {
		return fmt.Sprintf("%d:%02d:%02d", s/3600, s/60%60, s%60)
	}
	return fmt.Sprintf("%d:%02d", s/60, s%60)
}
