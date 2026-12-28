// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"os"
	"slices"
	"testing"

	"gioui.org/layout"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/mockstore"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/settingrules"
	"komarugram/pkg/player"
)

func TestPlayerFor(t *testing.T) {
	both := []player.Kind{player.MPV, player.VLC}
	for _, c := range []struct {
		name      string
		chosen    player.Kind
		installed []player.Kind
		kind      player.Kind
		ask       bool
	}{
		{"none installed", player.VLC, nil, "", false},
		{"only one", "", []player.Kind{player.VLC}, player.VLC, false},
		{"chosen one removed", player.MPV, []player.Kind{player.VLC}, player.VLC, false},
		{"both, not chosen", "", both, "", true},
		{"both, chosen", player.VLC, both, player.VLC, false},
		{"only the browser", "", []player.Kind{player.Chromium}, player.Chromium, false},
		{"a player before the browser", "", []player.Kind{player.VLC, player.Chromium}, player.VLC, false},
		{"both before the browser", "", []player.Kind{player.MPV, player.VLC, player.Chromium}, "", true},
		{"the browser, chosen", player.Chromium, []player.Kind{player.MPV, player.VLC, player.Chromium}, player.Chromium, false},
		{"the browser chosen, then gone", player.Chromium, []player.Kind{player.VLC}, player.VLC, false},
	} {
		kind, ask := settingrules.PlayerFor(c.chosen, c.installed)
		if kind != c.kind || ask != c.ask {
			t.Errorf("%s: got %q, ask %t; want %q, ask %t", c.name, kind, ask, c.kind, c.ask)
		}
	}
}

// TestRenderPlayerChoice saves the dialog that asks which player to open
// videos in, for looking at it:
//
//	PLAYER_PNG=/tmp/player.png go test ./internal/messenger/ui -run RenderPlayerChoice
func TestRenderPlayerChoice(t *testing.T) { rendering(t, playerChoiceRender) }

func playerChoiceRender(t *testing.T) {
	path := os.Getenv("PLAYER_PNG")
	if path == "" {
		t.Skip("set PLAYER_PNG to a file name")
	}
	p := &chatPage{}
	p.playerChoice.kinds = []player.Kind{player.MPV, player.VLC}
	p.playerChoice.modal.Open()
	renderFrames(t, image.Pt(700, 500), path, func(gtx layout.Context) {
		p.playerDialog(gtx, localization.For("ru"))
	})
}

// A viewer that asks for a player lies over the page: the choice is over the
// viewer, and takes Back and clicks before it.
func TestPlayerChoiceOverViewer(t *testing.T) {
	h := newColumnHarness(t, phoneSize)
	messages := h.a.store.(*mockstore.Store).History(mockstore.LandmarkChat).Messages
	msg := messages[slices.IndexFunc(messages, func(m model.Message) bool { return m.Kind == model.MessageVideo })]
	h.a.viewer.Open(mockstore.LandmarkChat, msg, []model.Message{msg})
	h.frames(30)
	c := &h.a.history.playerChoice
	for _, dismiss := range []func(){
		h.escape,
		func() { clickLabel(t, &h.router, localization.For("ru").T("history.cancel"), 0) },
	} {
		c.kinds, c.viewer = []player.Kind{player.MPV, player.VLC}, h.a.viewer
		c.modal.Open()
		h.frames(30)
		dismiss()
		h.frames(30)
		if c.modal.Shown() || !h.a.viewer.open {
			t.Fatalf("the choice is shown: %v, the viewer is open: %v", c.modal.Shown(), h.a.viewer.open)
		}
	}
	h.escape()
	h.frames(60)
	if h.a.viewer.open {
		t.Error("the viewer has no keyboard after the choice")
	}
}
