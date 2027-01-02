// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"path/filepath"
	"slices"

	"gioui.org/layout"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/settingrules"
	"komarugram/pkg/mediacodec"
	"komarugram/pkg/miniapp"
	"komarugram/pkg/player"
)

// integrationSections are the pages of the external integrations, in the
// order of their rows.
var integrationSections = []settingsSection{settingsPlayers, settingsBrowser, settingsRecognition}

func (s settingsSection) integration() bool { return slices.Contains(integrationSections, s) }

// playersTitle names the page of the players: where the system's decoders
// stand in FFmpeg's place, there is none on it.
func playersTitle(l localization.Catalog) string {
	if mediacodec.Supported {
		return l.T("settings.players_only")
	}
	return l.T("settings.players")
}

// refreshPlayers looks for the players and FFmpeg again.
func (p *settingsPage) refreshPlayers() {
	p.players.invalidate = p.invalidate
	p.players.refresh()
	for _, program := range p.players.programs {
		program.refresh(context.Background(), p.invalidate)
	}
	p.decoders.program.refresh(context.Background(), p.invalidate)
}

// refreshBrowsers looks for the browsers of Mini Apps again.
func (p *settingsPage) refreshBrowsers() {
	p.browser.refresh(context.Background(), p.invalidate)
	p.browsers.refresh(context.Background(), p.invalidate)
}

// updateIntegrations handles the input of the external integrations' page
// shown, and takes what the programs on it answered.
func (p *settingsPage) updateIntegrations(gtx layout.Context, l localization.Catalog) {
	switch p.section {
	case settingsIntegrations:
		// Its row tells the browser.
		p.browser.Update(gtx)
	case settingsPlayers:
		p.players.Update(gtx)
		p.decoders.Update(gtx)
	case settingsBrowser:
		p.browser.Update(gtx)
	case settingsRecognition:
		p.speech.update(gtx)
		p.deviceTranslation.update(gtx, l)
	}
}

// layoutIntegrations draws the rows that open the pages of the external
// integrations.
func (p *settingsPage) layoutIntegrations(gtx layout.Context, l localization.Catalog) layout.Dimensions {
	titles := settingsTitles(l)
	subtitles := map[settingsSection]string{
		settingsPlayers:     p.players.subtitle(l),
		settingsBrowser:     p.browser.subtitle(l),
		settingsRecognition: l.T("settings.recognition_hint"),
	}
	if gtx.Constraints.Max.X < gtx.Dp(420) {
		// Its title takes two lines on a phone, the whole height of the row.
		subtitles[settingsRecognition] = ""
	}
	return card(gtx, func(gtx layout.Context) layout.Dimensions {
		var rows []layout.FlexChild
		for _, section := range integrationSections {
			rows = append(rows, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				item := p.items[section]
				item.wrapTitle = true
				return item.Layout(gtx, settingsIcons[section], titles[section], subtitles[section])
			}))
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...)
	}, 6)
}

// layoutCards draws cards one under another.
func layoutCards(gtx layout.Context, l localization.Catalog, cards ...func(layout.Context, localization.Catalog) layout.Dimensions) layout.Dimensions {
	var children []layout.FlexChild
	for i, draw := range cards {
		if i > 0 {
			children = append(children, vspace(12))
		}
		children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions { return draw(gtx, l) }))
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
}

// layoutPlayers draws what plays media, and the programs that do.
func (p *settingsPage) layoutPlayers(gtx layout.Context, l localization.Catalog) layout.Dimensions {
	cards := []func(layout.Context, localization.Catalog) layout.Dimensions{
		p.players.Layout, p.decoders.stickers.Layout, p.decoders.animations.Layout, p.decoders.audio.Layout, p.decoders.video.Layout,
	}
	for _, kind := range []player.Kind{player.VLC, player.MPV} {
		// Where it does not run, as mpv on Windows 7, it is not offered, and
		// an app has no file to point at.
		if player.HandsOver || !slices.Contains(player.Kinds, kind) {
			continue
		}
		cards = append(cards, p.players.programs[kind].Layout)
	}
	if !mediacodec.Supported {
		// Where the system's decoders stand in its place, no FFmpeg runs.
		cards = append(cards, p.decoders.program.Layout)
	}
	return layoutCards(gtx, l, cards...)
}

// layoutBrowser draws the browser of Mini Apps.
func (p *settingsPage) layoutBrowser(gtx layout.Context, l localization.Catalog) layout.Dimensions {
	p.browser.title = l.T("program.browser")
	p.browser.only = miniapp.OnlyBrowser()
	if p.browser.only {
		return p.browser.Layout(gtx, l)
	}
	// The choice of which browser runs Mini Apps, under the card of the
	// browser found: it tells what the automatic one is.
	p.browsers.chosen, p.browsers.save = p.browser.custom, p.browser.save
	p.browsers.Update(gtx)
	return layoutCards(gtx, l, p.browser.Layout, p.browsers.Layout)
}

// layoutRecognition draws the speech recognized and the texts translated on
// the device.
func (p *settingsPage) layoutRecognition(gtx layout.Context, l localization.Catalog) layout.Dimensions {
	return layoutCards(gtx, l, p.speech.layoutModels, p.speech.layoutVoice, p.deviceTranslation.layoutLanguages, p.deviceTranslation.layoutBy)
}

// subtitle is the line under the row that opens the program's page: what
// the program said it is, or where it is.
func (s *programSetting) subtitle(l localization.Catalog) string {
	answer := s.detected
	if custom := s.custom(); custom != "" {
		answer = s.customAbout
		if answer == nil || answer.path != custom || answer.err != nil || answer.about == "" {
			return filepath.Base(custom)
		}
	}
	switch {
	case answer == nil:
		return l.T("program.searching")
	case answer.path == "":
		return l.T("program.not_found")
	case answer.err != nil:
		return settingrules.ProgramErrorText(answer.err, s.title, l)
	case answer.about == "":
		return answer.path
	}
	return answer.about
}
