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

	"gioui.org/f32"
	"gioui.org/io/event"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
	"komarugram/pkg/camera"
	"komarugram/pkg/phone"
	"komarugram/pkg/voice"
)

// callCard is the call with a person, over everything the window shows: a card
// at the top, with who it is, how it stands, the emoji of its key and the
// buttons; or, once a side films, the pictures over the whole window, which can
// be made the card again.
type callCard struct {
	source model.Caller
	avatar func(gtx layout.Context, id int64, kind model.ChatKind, title string, size unit.Dp) layout.Dimensions
	ffmpeg func() string

	buttons [callButtons]surface
	press   byte
	shown   model.Call
	// small is set once the user made the pictures small, until a call that
	// follows.
	small bool
	// hidden is the camera of a phone that went off with the window, to come
	// on with it.
	hidden bool

	own, peer callPicture

	sound callSoundPanel
}

// callPicture is a picture of a camera, kept for the GPU while it is the one.
type callPicture struct {
	im *image.RGBA
	op paint.ImageOp
}

func (p *callPicture) set(im *image.RGBA) {
	if im != p.im {
		p.im = im
		if im != nil {
			p.op = paint.NewImageOp(im)
			p.op.Filter = paint.FilterLinear
		} else {
			p.op = paint.ImageOp{}
		}
	}
}

type callButton int

const (
	callAnswer callButton = iota
	callAnswerVideo
	callEnd
	callMute
	callSpeaker
	callCamera
	callFlip
	callSize
	callSettings
	callButtons
)

const (
	callCardWidth   = unit.Dp(460)
	callCardHeight  = unit.Dp(76)
	callRowHeight   = unit.Dp(60)
	callButtonSize  = unit.Dp(48)
	callButtonSpace = unit.Dp(8)
	callAvatar      = unit.Dp(48)
)

// answerColor is the green of taking a call, which the scheme has none of.
var answerColor = token.NewMatColorFromHexRGB(0x2e9e4f)

// update takes the clicks, and reads how the call stands.
func (c *callCard) update(gtx layout.Context) {
	if c.source == nil {
		return
	}
	for b := range c.buttons {
		if !c.buttons[b].Clicked(gtx) {
			continue
		}
		switch callButton(b) {
		case callAnswer, callAnswerVideo:
			c.source.AnswerCall(callButton(b) == callAnswerVideo, c.ffmpeg())
		case callEnd:
			c.source.EndCall()
		case callMute:
			c.source.SetCallMuted(!c.shown.Muted)
		case callCamera:
			c.source.SetCallCamera(!c.shown.Camera)
			c.small = false
		case callFlip:
			c.source.NextCallCamera()
		case callSize:
			c.small = !c.small
		case callSettings:
			c.sound.toggle()
		case callSpeaker:
			if err := phone.SetSpeaker(!phone.Speaker()); err != nil {
				log.Printf("call: speaker: %v", err)
			}
		}
	}
	c.shown = c.source.Call()
	if !c.shown.Ongoing() {
		c.small, c.hidden = false, false
		c.sound.reset(c.source)
	}
	var own, peer *image.RGBA
	if c.films() {
		own, peer = c.source.CallPictures()
	}
	c.own.set(own)
	c.peer.set(peer)
	c.watch(c.films() && !c.small)
}

func (c *callCard) watch(on bool) {
	if err := phone.Watch(on); err != nil {
		log.Printf("call: watch: %v", err)
	}
}

// films reports whether a side's camera is on.
func (c *callCard) films() bool {
	return c.shown.Ongoing() && c.shown.State != model.CallIncoming && (c.shown.Camera || c.shown.PeerCamera)
}

// visible reports whether the card is over the window.
func (c *callCard) visible() bool { return c.shown.State != model.CallNone }

// suspend turns the camera of a phone off while the window is out of sight: the
// other side is not to see a table or a pocket.
func (c *callCard) suspend(hidden bool) {
	if c.source == nil || !phone.Rings {
		return
	}
	if hidden {
		c.watch(false)
		if c.source.Call().Camera {
			c.hidden = true
			c.source.SetCallCamera(false)
		}
		return
	}
	if c.hidden {
		c.hidden = false
		c.source.SetCallCamera(true)
	}
}

// wanted are the buttons of the call as it stands, from the last to the first.
func (c *callCard) wanted() []callButton {
	switch c.shown.State {
	case model.CallEnded:
		return []callButton{callEnd}
	case model.CallIncoming:
		if c.shown.Video {
			return []callButton{callAnswerVideo, callAnswer, callEnd}
		}
		return []callButton{callAnswer, callEnd}
	}
	out := []callButton{callEnd, callMute, callCamera}
	if c.shown.Camera && c.shown.Cameras > 1 {
		out = append(out, callFlip)
	}
	if phone.HasSpeaker() {
		out = append(out, callSpeaker)
	}
	// A phone has keys for the volume, and a button for the loudspeaker.
	if !phone.Rings {
		out = append(out, callSettings)
	}
	if c.films() {
		out = append(out, callSize)
	}
	return out
}

// look is how a button is drawn. over is set over the pictures, where the
// scheme's surfaces are not.
func (c *callCard) look(gtx layout.Context, b callButton, over bool, l localization.Catalog) (icon wdk.IconWidget, name string, fill, content token.MatColor) {
	sc := scheme(gtx)
	white := token.NewMatColorFromHexRGB(0xffffff)
	fill, content = sc.SurfaceContainerHighest, sc.Surface.OnColor
	pressed := func(on bool) {
		if over {
			fill, content = token.NewMatColorFromHexRGBA(0x000000a0), white
			if on {
				fill, content = white, token.NewMatColorFromHexRGB(0x1a1c1e)
			}
		} else if on {
			fill, content = sc.SecondaryContainer.Color, sc.SecondaryContainer.OnColor
		}
	}
	either := func(on bool, a, b string) string {
		if on {
			return l.T(a)
		}
		return l.T(b)
	}
	switch b {
	case callAnswer:
		return iconPhone, l.T("call.answer"), answerColor, white
	case callAnswerVideo:
		return iconVideoNote, l.T("call.answer_video"), answerColor, white
	case callEnd:
		switch c.shown.State {
		case model.CallEnded:
			return iconClose, l.T("call.close"), token.MatColor{}, sc.SurfaceVariant.OnColor
		case model.CallIncoming:
			return iconCallEnd, l.T("call.decline"), sc.Error.Color, sc.Error.OnColor
		}
		return iconCallEnd, l.T("call.end"), sc.Error.Color, sc.Error.OnColor
	case callMute:
		pressed(c.shown.Muted)
		icon = iconMic
		if c.shown.Muted {
			icon = iconMicOff
		}
		return icon, either(c.shown.Muted, "call.unmute", "call.mute"), fill, content
	case callCamera:
		pressed(c.shown.Camera)
		icon = iconVideoOff
		if c.shown.Camera {
			icon = iconVideoNote
		}
		return icon, either(c.shown.Camera, "call.camera_off", "call.camera"), fill, content
	case callSpeaker:
		on := phone.Speaker()
		pressed(on)
		return iconVolumeUp, either(on, "call.earpiece", "call.speaker"), fill, content
	case callFlip:
		pressed(false)
		return iconSwitchCamera, l.T("call.flip"), fill, content
	case callSettings:
		pressed(c.sound.open)
		return iconSettings, l.T("call.sound"), fill, content
	}
	pressed(false)
	icon = iconExpandLess
	if c.small {
		icon = iconFullscreen
	}
	return icon, either(c.small, "call.large", "call.small"), fill, content
}

// row draws the buttons, the last with its right side at x, and returns the
// left side of the first.
func (c *callCard) row(gtx layout.Context, buttons []callButton, x, y int, over bool, l localization.Catalog) int {
	side := gtx.Dp(callButtonSize)
	for i, b := range buttons {
		if i > 0 {
			x -= gtx.Dp(callButtonSpace)
		}
		x -= side
		icon, name, fill, content := c.look(gtx, b, over, l)
		offset(gtx, image.Pt(x, y), func(gtx layout.Context) layout.Dimensions {
			style := surfaceStyle{radius: side / 2, background: fill, content: content, button: name}
			return c.buttons[b].Layout(gtx, image.Pt(side, side), style, func(gtx layout.Context) layout.Dimensions {
				px := gtx.Dp(24)
				return offset(gtx, image.Pt((side-px)/2, (side-px)/2), func(gtx layout.Context) layout.Dimensions {
					return exact(gtx, image.Pt(px, px), func(gtx layout.Context) layout.Dimensions { return icon(gtx, content) })
				})
			})
		})
	}
	return x
}

// swallow keeps the clicks on the current clip from what is under it.
func (c *callCard) swallow(gtx layout.Context) {
	event.Op(gtx.Ops, &c.press)
	for {
		if _, ok := gtx.Event(pointer.Filter{Target: &c.press, Kinds: pointer.Press | pointer.Release | pointer.Drag}); !ok {
			break
		}
	}
}

func (c *callCard) layout(gtx layout.Context, l localization.Catalog) {
	c.update(gtx)
	if !c.visible() {
		return
	}
	gtx.Constraints.Min = image.Point{}
	if c.films() && !c.small {
		c.layoutPictures(gtx, l)
		return
	}
	c.layoutCard(gtx, l)
}

func (c *callCard) layoutCard(gtx layout.Context, l localization.Catalog) {
	sc, margin, pad := scheme(gtx), gtx.Dp(8), gtx.Dp(12)
	size := image.Pt(min(gtx.Dp(callCardWidth), gtx.Constraints.Max.X-2*margin), gtx.Dp(callCardHeight))
	buttons := c.wanted()
	px := gtx.Dp(callAvatar)
	taken := 2*pad + px + pad + len(buttons)*gtx.Dp(callButtonSize+callButtonSpace)
	// Where the buttons leave no room for a name they go under it.
	under := size.X-taken < gtx.Dp(130)
	head := size.Y
	if under {
		size.Y += gtx.Dp(callRowHeight)
	}
	at := image.Pt((gtx.Constraints.Max.X-size.X)/2, margin)
	defer op.Offset(at).Push(gtx.Ops).Pop()
	drawShadow(gtx, image.Rectangle{Max: size}, gtx.Dp(16), menuShadow)
	area := clip.UniformRRect(image.Rectangle{Max: size}, gtx.Dp(16)).Push(gtx.Ops)
	fillRounded(gtx, sc.SurfaceContainerHigh, size, gtx.Dp(16))
	c.swallow(gtx)

	offset(gtx, image.Pt(pad, (head-px)/2), func(gtx layout.Context) layout.Dimensions {
		return c.avatar(gtx, c.shown.Peer, model.KindUser, c.shown.Name, callAvatar)
	})
	side, right := gtx.Dp(callButtonSize), size.X-pad
	if under {
		width := len(buttons)*side + (len(buttons)-1)*gtx.Dp(callButtonSpace)
		c.row(gtx, buttons, (size.X+width)/2, head-gtx.Dp(2), false, l)
	} else {
		right = c.row(gtx, buttons, right, (head-side)/2, false, l) - gtx.Dp(callButtonSpace)
	}

	left := 2*pad + px
	macro := op.Record(gtx.Ops)
	inner := gtx
	inner.Constraints.Max = image.Pt(max(0, right-left), head)
	dims := c.words(inner, sc.Surface.OnColor, sc.SurfaceVariant.OnColor, sc.Error.Color, l)
	call := macro.Stop()
	offset(gtx, image.Pt(left, (head-dims.Size.Y)/2), func(gtx layout.Context) layout.Dimensions {
		call.Add(gtx.Ops)
		return dims
	})
	area.Pop()
	c.sound.layout(gtx, c.source, size.X, gtx.Constraints.Max.Y-at.Y-size.Y-2*margin, l, func(image.Point) image.Point { return image.Pt(0, size.Y+gtx.Dp(8)) })
}

// words are the name and how the call stands.
func (c *callCard) words(gtx layout.Context, title, plain, bad token.MatColor, l localization.Catalog) layout.Dimensions {
	text, wrong := c.status(gtx, l)
	if wrong {
		plain = bad
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return label(gtx, c.shown.Name, token.TypestyleTitleMedium, title, 1)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return label(gtx, text, token.TypestyleBodyMedium, plain, 2)
		}),
	)
}

// layoutPictures draws the call over the whole window: the other side's
// picture, or its avatar while there is none, this side's in a corner, and the
// buttons along the bottom.
func (c *callCard) layoutPictures(gtx layout.Context, l localization.Catalog) {
	size := gtx.Constraints.Max
	defer clip.Rect{Max: size}.Push(gtx.Ops).Pop()
	paint.Fill(gtx.Ops, token.NewMatColorFromHexRGB(0x101316).AsNRGBA())
	c.swallow(gtx)
	pad := gtx.Dp(16)
	white, faint := token.NewMatColorFromHexRGB(0xffffff), token.NewMatColorFromHexRGBA(0xffffffcc)

	if c.peer.im != nil {
		c.peer.draw(gtx, image.Rectangle{Max: size}, 0, false)
	} else {
		px := gtx.Dp(120)
		offset(gtx, size.Sub(image.Pt(px, px)).Div(2), func(gtx layout.Context) layout.Dimensions {
			return c.avatar(gtx, c.shown.Peer, model.KindUser, c.shown.Name, 120)
		})
	}

	// The words and the buttons have a plate of their own: a picture may be
	// of any color.
	plate := token.NewMatColorFromHexRGBA(0x000000a0)
	macro := op.Record(gtx.Ops)
	inner := gtx
	inner.Constraints.Max = image.Pt(max(0, size.X-4*pad), size.Y)
	dims := c.words(inner, white, faint, token.NewMatColorFromHexRGB(0xffb4ab), l)
	words := macro.Stop()
	offset(gtx, image.Pt(pad, pad), func(gtx layout.Context) layout.Dimensions {
		fillRounded(gtx, plate, dims.Size.Add(image.Pt(2*gtx.Dp(12), 2*gtx.Dp(8))), gtx.Dp(12))
		defer op.Offset(image.Pt(gtx.Dp(12), gtx.Dp(8))).Push(gtx.Ops).Pop()
		words.Add(gtx.Ops)
		return layout.Dimensions{}
	})

	side := gtx.Dp(callButtonSize)
	bottom := size.Y - side - gtx.Dp(24)
	if im := c.own.im; im != nil {
		// A quarter of the shorter side of the window.
		wide := min(size.X, size.Y) * 3 / 10
		box := image.Pt(wide, wide*im.Rect.Dy()/max(im.Rect.Dx(), 1))
		if box.Y > box.X {
			box = image.Pt(wide*im.Rect.Dx()/max(im.Rect.Dy(), 1), wide)
		}
		at := image.Pt(size.X-pad-box.X, bottom-pad-box.Y)
		rect := image.Rectangle{Min: at, Max: at.Add(box)}
		drawShadow(gtx, rect, gtx.Dp(12), menuShadow)
		c.own.draw(gtx, rect, gtx.Dp(12), true)
	}
	buttons := c.wanted()
	width := len(buttons)*side + (len(buttons)-1)*gtx.Dp(callButtonSpace)
	c.row(gtx, buttons, (size.X+width)/2, bottom, true, l)
	panel := min(gtx.Dp(callCardWidth), size.X-2*pad)
	c.sound.layout(gtx, c.source, panel, bottom-2*pad, l, func(p image.Point) image.Point { return image.Pt((size.X-p.X)/2, bottom-pad-p.Y) })
}

// draw draws the picture in rect: whole, or if fill is set as much of it as
// fills it.
func (p *callPicture) draw(gtx layout.Context, rect image.Rectangle, radius int, fill bool) {
	defer clip.UniformRRect(rect, radius).Push(gtx.Ops).Pop()
	from, to := layout.FPt(p.im.Rect.Size()), layout.FPt(rect.Size())
	if from.X <= 0 || from.Y <= 0 {
		return
	}
	scale := min(to.X/from.X, to.Y/from.Y)
	if fill {
		scale = max(to.X/from.X, to.Y/from.Y)
	}
	at := layout.FPt(rect.Min).Add(to.Sub(from.Mul(scale)).Mul(.5))
	defer op.Affine(f32.AffineId().Scale(f32.Point{}, f32.Pt(scale, scale)).Offset(at)).Push(gtx.Ops).Pop()
	defer clip.Rect{Max: p.im.Rect.Size()}.Push(gtx.Ops).Pop()
	p.op.Add(gtx.Ops)
	paint.PaintOp{}.Add(gtx.Ops)
}

// status is how the call stands, and whether that is a problem.
func (c *callCard) status(gtx layout.Context, l localization.Catalog) (text string, wrong bool) {
	call := c.shown
	switch call.State {
	case model.CallRequesting:
		return l.T("call.requesting"), false
	case model.CallRinging:
		return l.T("call.ringing"), false
	case model.CallIncoming:
		if call.Video {
			return l.T("call.rings_video"), false
		}
		return l.T("call.rings"), false
	case model.CallConnecting:
		return l.T("call.connecting"), false
	case model.CallLost:
		return l.T("call.lost"), false
	case model.CallEnded:
		return callEnding(call, l), call.End == model.CallFailed
	}
	if call.MicError != nil {
		return l.T(callMicError(call.MicError)), true
	}
	if call.CameraError != nil {
		return l.T(callCameraError(call.CameraError)), true
	}
	long := gtx.Now.Sub(call.Since)
	gtx.Execute(op.InvalidateCmd{At: call.Since.Add(long.Truncate(time.Second) + time.Second)})
	text = callTime(long) + " · " + strings.Join(call.Emoji[:], " ")
	if call.Weak {
		text += "\n" + l.T("call.weak")
	} else if call.PeerMuted {
		text += "\n" + l.T("call.peer_muted")
	}
	return text, false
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

func callCameraError(err error) string {
	switch {
	case errors.Is(err, camera.ErrAccess):
		return "call.camera_access"
	case errors.Is(err, camera.ErrBusy):
		return "call.camera_busy"
	case errors.Is(err, camera.ErrCamera):
		return "call.camera_missing"
	case errors.Is(err, voice.ErrNoFFmpeg):
		return "call.camera_ffmpeg"
	}
	return "call.camera_problem"
}

// callTime is a call's length: minutes and seconds, with hours once there are.
func callTime(d time.Duration) string {
	s := max(0, int(d/time.Second))
	if s >= 3600 {
		return fmt.Sprintf("%d:%02d:%02d", s/3600, s/60%60, s%60)
	}
	return fmt.Sprintf("%d:%02d", s/60, s%60)
}
