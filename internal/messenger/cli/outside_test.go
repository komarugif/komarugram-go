// SPDX-License-Identifier: Unlicense OR MIT

package cli

import (
	"errors"
	"testing"

	"komarugram/internal/messenger/extplayer"
	"komarugram/internal/messenger/mockstore"
	"komarugram/internal/messenger/model"
	"komarugram/pkg/player"
)

// played is what a client gave to the external players of a test.
type played struct {
	*harness
	windows int
	kinds   []player.Kind
	report  func(error)
}

// newPlayed opens a chat of a video, with or without a viewer, where the players
// are installed.
func newPlayed(t *testing.T, viewer bool, installed ...player.Kind) *played {
	p := new(played)
	store := &oneStore{Store: mockstore.New(testNow, 0), messages: []model.Message{
		{Key: model.MessageKey{MessageID: 1}, Date: testNow, Kind: model.MessageVideo, Media: &model.MessageMedia{ID: "demo/video", Width: 720, Height: 1280}},
	}}
	p.harness = newHarness(t, store, func(o *Options) {
		o.Viewable = nil
		if viewer {
			o.View = func(Store, model.Message, []model.Message) error { p.windows++; return nil }
		}
	})
	p.a.players = func(map[player.Kind]string) []player.Kind { return installed }
	p.a.play = func(_ *extplayer.Driver, m model.Message, kind player.Kind, _ string, report func(error)) {
		p.kinds, p.report = append(p.kinds, kind), report
	}
	p.open("Мама")
	return p
}

// A video opens in the viewer, or in the external player where that is chosen or
// there is no viewer.
func TestVideoOpensWhereItIsChosen(t *testing.T) {
	for _, c := range []struct {
		name    string
		viewer  bool
		chosen  string
		outside bool
	}{
		{"by itself", true, "", false}, {"in the viewer", true, "internal", false}, {"outside", true, "external", true},
		{"without a viewer", false, "", true}, {"without the viewer chosen", false, "internal", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			p := newPlayed(t, c.viewer, player.VLC)
			p.a.Preferences.SetVideoPlayer(c.chosen)
			p.press(up, enter)
			if c.outside {
				p.wait("no player is started", func() bool { return len(p.kinds) == 1 })
			}
			if outside := len(p.kinds) == 1 && p.kinds[0] == player.VLC; outside != c.outside || (p.windows == 1) == c.outside {
				t.Errorf("%d windows, players %v", p.windows, p.kinds)
			}
		})
	}
}

// A video the viewer cannot play goes to the external player.
func TestVideoTheViewerDoesNotPlay(t *testing.T) {
	p := newPlayed(t, true, player.VLC)
	p.a.View = func(Store, model.Message, []model.Message) error { return ErrNotPlayed }
	p.press(up, enter)
	p.wait("no player is started", func() bool { return len(p.kinds) == 1 })
}

// Of several players the user is asked for one, which is kept; and what fails, or
// that there is none, is told.
func TestPlayerIsAskedFor(t *testing.T) {
	p := newPlayed(t, false, player.MPV, player.VLC, player.Chromium)
	p.press(up, enter)
	p.wait("no question", func() bool { return p.a.dialog != nil })
	p.want(p.draw(), "Чем открывать видео?", "mpv", "VLC")
	p.press(down, enter)
	p.wait("no player is started", func() bool { return len(p.kinds) == 1 })
	if p.kinds[0] != player.VLC || p.a.Preferences.Global().Player != player.VLC {
		t.Errorf("started %v, kept %v", p.kinds, p.a.Preferences.Global().Player)
	}
	go p.report(errors.New("it broke"))
	p.wait("the failure is not told", func() bool { return p.a.toast == "it broke" })

	none := newPlayed(t, false)
	none.press(up, enter)
	none.wait("nothing is told", func() bool { return none.a.toast != "" && none.a.toast != "Открываю плеер…" })
	none.want(none.a.toast, "mpv")

	none.a.Display = func() bool { return false }
	if none.press(enter); none.a.shown != nil {
		t.Error("a video without a still is shown")
	}
	none.want(none.draw(), "Нет графического окружения")
}
