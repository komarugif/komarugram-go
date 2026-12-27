// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"errors"
	"image"
	"image/color"
	"image/draw"
	"os"
	"path/filepath"
	"testing"
	"time"

	"gio-mw/token"

	"gioui.org/layout"
	"gioui.org/unit"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
	"komarugram/pkg/camera"
	"komarugram/pkg/voice"
)

// oneCall is a caller whose call is what a test says.
type oneCall struct {
	model.Caller
	call model.Call
}

func (c *oneCall) Call() model.Call             { return c.call }
func (c *oneCall) SetCallSound(model.CallSound) {}

func (c *oneCall) CallPictures() (own, peer *image.RGBA) {
	picture := func(size image.Point, light color.NRGBA) *image.RGBA {
		im := image.NewRGBA(image.Rectangle{Max: size})
		draw.Draw(im, im.Rect, image.NewUniform(light), image.Point{}, draw.Src)
		draw.Draw(im, image.Rectangle{Max: size.Div(3)}, image.White, image.Point{}, draw.Src)
		return im
	}
	if c.call.Camera {
		own = picture(image.Pt(240, 320), color.NRGBA{0x40, 0x80, 0x60, 255})
	}
	if c.call.PeerCamera {
		peer = picture(image.Pt(640, 480), color.NRGBA{0x90, 0x50, 0x40, 255})
	}
	return own, peer
}

// A person is called from the header of their chat, over whatever the window
// then shows; a group has no such button.
func TestCallFromTheHeader(t *testing.T) {
	skipFrames(t)
	h := newColumnHarness(t, phoneSize)
	h.tap("Команда разработки")
	if !h.shows("Поиск сообщений") || h.shows("Позвонить") {
		t.Error("a group can be called")
	}
	h.tap("Назад")
	h.tap("Анна Смирнова")
	h.tap("Позвонить")
	call := func() model.Call { return h.a.store.(model.Caller).Call() }
	if c := call(); !c.Ongoing() || c.Name != "Анна Смирнова" || !h.shows("Завершить звонок") {
		t.Fatalf("no call: %+v", c)
	}
	h.tap("Выключить микрофон")
	if !call().Muted {
		t.Error("the microphone is on")
	}
	// The card stays over the list of chats.
	h.tap("Назад")
	h.tap("Включить микрофон")
	if call().Muted {
		t.Error("the microphone is off")
	}
	h.tap("Завершить звонок")
	if c := call(); c.State != model.CallEnded {
		t.Errorf("the call goes on: %+v", c)
	}
	h.tap("Закрыть")
	if c := call(); c.State != model.CallNone || h.shows("Закрыть") {
		t.Errorf("the card stays: %+v", c)
	}
}

// The camera opens the pictures over the window; they can be made the card
// again, and go with the camera.
func TestPicturesOfACall(t *testing.T) {
	skipFrames(t)
	h := newColumnHarness(t, phoneSize)
	h.tap("Анна Смирнова")
	h.tap("Позвонить")
	call := func() model.Call { return h.a.store.(model.Caller).Call() }
	if h.shows("Свернуть") {
		t.Error("a call without pictures is over the whole window")
	}
	h.tap("Включить камеру")
	if !call().Camera || !h.shows("Другая камера") || !h.shows("Свернуть") {
		t.Fatalf("no pictures: %+v", call())
	}
	// Nothing under the pictures is to be pressed.
	h.tap("Свернуть")
	if !h.shows("Развернуть") || !call().Camera {
		t.Error("the pictures are not made the card")
	}
	h.tap("Развернуть")
	h.tap("Выключить микрофон")
	h.tap("Выключить камеру")
	if c := call(); c.Camera || !c.Muted || !c.Ongoing() {
		t.Errorf("%+v", c)
	}
	h.tap("Завершить звонок")
	if h.shows("Другая камера") {
		t.Error("the pictures of a call that ended")
	}
	h.tap("Закрыть")
	h.tap("Ещё")
	h.tap("Видеозвонок")
	if c := call(); !c.Video || !c.Camera || !h.shows("Свернуть") {
		t.Errorf("a call with video: %+v", c)
	}
}

// The devices of a call are chosen in the middle of it, and kept.
func TestSoundOfACall(t *testing.T) {
	skipFrames(t)
	h := newColumnHarness(t, image.Pt(1100, 800))
	h.a.call.sound.devices = twoDevices
	h.tap("Анна Смирнова")
	h.tap("Позвонить")
	h.tap("Звук звонка")
	for deadline := time.Now().Add(5 * time.Second); !h.shows("Гарнитура USB"); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the devices are not listed")
		}
		h.frame()
	}
	h.tap("Гарнитура USB")
	h.tap("Колонки")
	if g := h.a.preferences.Global(); g.CallMicrophone != "usb" || g.CallSpeaker != "loud" {
		t.Errorf("%q and %q are kept", g.CallMicrophone, g.CallSpeaker)
	}
	h.tap("Звук звонка")
	if h.shows("Гарнитура USB") {
		t.Error("the panel stays")
	}
}

func twoDevices() (microphones, speakers []voice.Device, err error) {
	return []voice.Device{{ID: "in", Name: "Микрофон ноутбука"}, {ID: "usb", Name: "Гарнитура USB"}}, []voice.Device{{ID: "loud", Name: "Колонки"}}, nil
}

// TestRenderCalls draws the card of a call as it goes, into CALL_PNG_DIR:
//
//	CALL_PNG_DIR=/tmp/calls go test ./internal/messenger/ui -run RenderCalls
func TestRenderCalls(t *testing.T) { rendering(t, callsRender) }

func callsRender(t *testing.T) {
	dir := os.Getenv("CALL_PNG_DIR")
	if dir == "" {
		t.Skip("set CALL_PNG_DIR to a directory")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir("../../..")
	emoji := [4]string{"🐱", "🌵", "🎸", "🍀"}
	since := time.Now().Add(-83 * time.Second)
	calls := []model.Call{
		{State: model.CallIncoming}, {State: model.CallIncoming, Video: true}, {State: model.CallRinging, Outgoing: true}, {State: model.CallActive, Since: since, Emoji: emoji},
		{State: model.CallActive, Since: since, Emoji: emoji, Muted: true, PeerMuted: true}, {State: model.CallActive, Since: since, MicError: voice.ErrAccess},
		{State: model.CallActive, Since: since, CameraError: camera.ErrBusy}, {State: model.CallEnded, Duration: 83 * time.Second}, {State: model.CallEnded, End: model.CallFailed, Err: errors.Join(model.ErrCallPrivacy)},
	}
	avatar := func(gtx layout.Context, _ int64, _ model.ChatKind, _ string, size unit.Dp) layout.Dimensions {
		px := image.Pt(gtx.Dp(size), gtx.Dp(size))
		fillRounded(gtx, token.NewMatColorFromHexRGB(0x7a9fd6), px, px.X/2)
		return layout.Dimensions{Size: px}
	}
	for name, size := range map[string]image.Point{"wide": image.Pt(1100, 700), "phone": image.Pt(450, 900)} {
		for which, c := range map[string]model.Call{
			"both": {Camera: true, PeerCamera: true, Cameras: 2, PeerMuted: true}, "own": {Camera: true, Cameras: 1}, "peer": {PeerCamera: true},
		} {
			c.State, c.Since, c.Emoji, c.Name = model.CallActive, since, emoji, "Анна Смирнова-Константинопольская"
			card := callCard{source: &oneCall{call: c}, avatar: avatar}
			renderToast(t, filepath.Join(dir, "video-"+name+"-"+which+".png"), size, false, func(gtx layout.Context) { card.layout(gtx, localization.For("ru")) })
		}
	}
	for name, c := range map[string]model.Call{"card": {}, "pictures": {PeerCamera: true, Weak: true}} {
		c.State, c.Since, c.Emoji, c.Name = model.CallActive, since, emoji, "Анна Смирнова"
		card := callCard{source: &oneCall{call: c}, avatar: avatar}
		card.sound.devices, card.sound.chosen = twoDevices, model.CallSound{Speaker: "loud", Volume: 130}
		done := make(chan struct{})
		card.sound.invalidate = func() { close(done) }
		card.sound.toggle()
		<-done
		renderToast(t, filepath.Join(dir, "sound-"+name+".png"), image.Pt(700, 750), name == "card", func(gtx layout.Context) { card.layout(gtx, localization.For("ru")) })
	}
	for _, dark := range []bool{false, true} {
		for _, width := range []int{560, 360} {
			name := map[bool]string{false: "light", true: "dark"}[dark]
			if width < 400 {
				name += "-phone"
			}
			cards := make([]callCard, len(calls))
			for i, c := range calls {
				c.Name = "Анна Смирнова-Константинопольская"
				cards[i] = callCard{source: &oneCall{call: c}, avatar: avatar}
			}
			renderToast(t, filepath.Join(dir, "call-"+name+".png"), image.Pt(width*5/4, 188*len(calls)), dark, func(gtx layout.Context) {
				for i := range cards {
					offset(gtx, image.Pt(0, i*gtx.Dp(150)), func(gtx layout.Context) layout.Dimensions {
						cards[i].layout(gtx, localization.For("ru"))
						return layout.Dimensions{}
					})
				}
			})
		}
	}
}
