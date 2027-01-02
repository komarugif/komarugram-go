// SPDX-License-Identifier: Unlicense OR MIT

package cli

import (
	"context"
	"errors"

	"komarugram/internal/messenger/extplayer"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/settingrules"
	"komarugram/internal/terminal"
	"komarugram/pkg/player"
)

// playsOutside reports whether m opens in the external player: a video, a GIF or
// a video message, where the settings choose it for videos, or there is no
// viewer.
func (a *App) playsOutside(m model.Message) bool {
	switch {
	case m.StoryOf != nil:
		if !m.StoryOf.Video {
			return false
		}
	case m.Kind != model.MessageVideo && m.Kind != model.MessageGIF && m.Kind != model.MessageRound:
		return false
	}
	return a.View == nil || settingrules.VideoDecoder().Current(a.Preferences.Global().VideoPlayer, "") == "external"
}

// playOutside plays m in the external player, asking which one first when none is
// chosen of several.
func (a *App) playOutside(m model.Message) {
	l, s := a.catalog(), a.session
	if a.Display != nil && !a.Display() {
		// Its still is better than nothing.
		if a.shown != nil || !a.showPicture(m) {
			a.tell(l.T("cli.no_display"))
		}
		return
	}
	a.tell(l.T("cli.opening_player"))
	custom := a.Preferences.Global().PlayerPaths()
	var installed []player.Kind
	a.request("find players", func(context.Context) error {
		installed = a.players(custom)
		return nil
	}, func(err error) {
		if a.session != s {
			return
		}
		kind, ask := settingrules.PlayerFor(a.Preferences.Global().Player, installed)
		switch {
		case err != nil:
			a.tell(terminal.CleanLine(err.Error()))
		case ask:
			a.toast = ""
			d := &dialog{title: l.T("player.ask")}
			for _, kind := range settingrules.DedicatedPlayers(installed) {
				d.rows = append(d.rows, choice{text: settingrules.PlayerTitle(kind, l), act: func() {
					if err := a.Preferences.SetPlayer(kind); err != nil {
						a.tell(terminal.CleanLine(err.Error()))
					}
					a.playWith(m, kind, custom[kind])
				}})
			}
			d.rows = append(d.rows, choice{text: l.T("history.cancel")})
			a.ask(d)
			a.setFocus()
		case kind == "":
			a.tell(settingrules.PlayerText(l, "player.none"))
		default:
			a.playWith(m, kind, custom[kind])
		}
	})
}

// playWith plays m in the player of kind, at a path of the user's or the one
// found, in place of what plays.
func (a *App) playWith(m model.Message, kind player.Kind, path string) {
	s, before := a.session, a.session.player
	if before != nil {
		if key, on := before.Playing(); on && key == m.Key {
			return
		}
	}
	d := extplayer.New(a.shownStore())
	s.player = d
	failed := func(err error) {
		if a.session == s && s.player == d {
			a.tell(terminal.CleanLine(settingrules.PlayerError(a.catalog(), err).Error()))
		}
	}
	play := a.play
	a.do("play a video", failed, func() func() {
		if before != nil {
			before.Close()
		}
		play(d, m, kind, kind.Resolve(path), func(err error) {
			if err != nil && !errors.Is(err, context.Canceled) {
				a.later(func() { failed(err) })
			}
		})
		return func() {}
	})
}

func playFromStart(d *extplayer.Driver, m model.Message, kind player.Kind, path string, report func(error)) {
	d.PlayFrom(m, kind, path, -1, report)
}
