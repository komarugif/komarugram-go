// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"errors"
	"image"
	"os"
	"path/filepath"
	"testing"
	"time"

	"gio-mw/token"

	"gioui.org/layout"
	"gioui.org/unit"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
	"komarugram/pkg/voice"
)

// oneCall is a caller whose call is what a test says.
type oneCall struct {
	model.Caller
	call model.Call
}

func (c *oneCall) Call() model.Call { return c.call }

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
		{State: model.CallIncoming}, {State: model.CallRinging, Outgoing: true}, {State: model.CallActive, Since: since, Emoji: emoji},
		{State: model.CallActive, Since: since, Emoji: emoji, Muted: true, PeerMuted: true}, {State: model.CallActive, Since: since, MicError: voice.ErrAccess},
		{State: model.CallEnded, Duration: 83 * time.Second}, {State: model.CallEnded, End: model.CallFailed, Err: errors.Join(model.ErrCallPrivacy)},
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
				cards[i] = callCard{source: &oneCall{call: c}, avatar: func(gtx layout.Context, _ int64, _ model.ChatKind, _ string, size unit.Dp) layout.Dimensions {
					px := image.Pt(gtx.Dp(size), gtx.Dp(size))
					fillRounded(gtx, token.NewMatColorFromHexRGB(0x7a9fd6), px, px.X/2)
					return layout.Dimensions{Size: px}
				}}
			}
			renderToast(t, filepath.Join(dir, "call-"+name+".png"), image.Pt(width*5/4, 125*len(calls)), dark, func(gtx layout.Context) {
				for i := range cards {
					offset(gtx, image.Pt(0, i*gtx.Dp(100)), func(gtx layout.Context) layout.Dimensions {
						cards[i].layout(gtx, localization.For("ru"))
						return layout.Dimensions{}
					})
				}
			})
		}
	}
}
