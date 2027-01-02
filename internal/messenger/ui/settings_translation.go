// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"slices"
	"strconv"
	"strings"

	"gio-mw/token"
	"gio-mw/widget/radio"

	"gioui.org/layout"
	"gioui.org/op"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/settingrules"
	"komarugram/internal/messenger/translation"
)

// deviceTranslationSettings is the part of the external integrations that downloads
// the languages translated on the device, and says what translates messages: Telegram,
// or the device once it has a language.
type deviceTranslationSettings struct {
	tools *translateTools
	save  func(device bool)

	languages, by heightTransition
	rows          map[string]*translationRow
	add           surface
	picker        languagePicker
	where         *radio.Radios[string]
	// likely are the languages listed before they are there.
	likely []string
}

type translationRow struct {
	download, remove, cancel surface
	err                      error
}

const (
	translateByTelegram = "telegram"
	translateByDevice   = "device"
)

func newDeviceTranslationSettings() *deviceTranslationSettings {
	s := &deviceTranslationSettings{rows: map[string]*translationRow{}}
	s.where = radio.NewRadios([]string{translateByTelegram, translateByDevice}, translateByTelegram, func(value string) {
		s.save(value == translateByDevice)
	})
	return s
}

func (s *deviceTranslationSettings) available() bool { return s.tools != nil && s.save != nil }

func (s *deviceTranslationSettings) row(code string) *translationRow {
	r := s.rows[code]
	if r == nil {
		r = new(translationRow)
		s.rows[code] = r
	}
	return r
}

// shown are the languages listed: the one translated into and English, those there,
// on their way and failed.
func (s *deviceTranslationSettings) shown(l localization.Catalog) []string {
	downloads := s.tools.service.Downloads()
	s.likely = []string{settingrules.DefaultTranslateTo(l, ""), "en"}
	if to := s.tools.prefs().To; to != "" {
		s.likely = append([]string{to}, s.likely...)
	}
	var out, rest []string
	for _, code := range s.likely {
		if _, ok := s.tools.service.Catalog().Language(code); ok && !slices.Contains(out, code) {
			out = append(out, code)
		}
	}
	for _, v := range s.tools.service.Catalog().Languages {
		_, coming := downloads[v.Code]
		if (coming || s.tools.service.State(v.Code).Installed) && !slices.Contains(out, v.Code) {
			rest = append(rest, v.Code)
		}
	}
	return append(out, settingrules.SortedLanguages(l, rest)...)
}

func (s *deviceTranslationSettings) update(gtx layout.Context, l localization.Catalog) {
	if !s.available() {
		return
	}
	service := s.tools.service
	shown := s.shown(l)
	for _, code := range shown {
		r := s.row(code)
		if r.download.Clicked(gtx) {
			r.err = nil
			service.Download(code)
		}
		if r.cancel.Clicked(gtx) {
			service.Cancel(code)
		}
		if r.remove.Clicked(gtx) {
			r.err = service.Remove(code)
			gtx.Execute(op.InvalidateCmd{})
		}
	}
	if s.add.Clicked(gtx) {
		s.picker.codes = nil
		for _, v := range service.Catalog().Languages {
			if !slices.Contains(shown, v.Code) {
				s.picker.codes = append(s.picker.codes, v.Code)
			}
		}
		s.picker.OpenMany(gtx, l.T("translation.add_title"), nil)
	}
	if s.where.SetValue(translateByTelegram); s.tools.ready() {
		s.where.Enable()
		if s.tools.device() {
			s.where.SetValue(translateByDevice)
		}
	} else {
		s.where.Disable()
	}
	s.where.Update(gtx)
}

// layoutDialog draws the picker of languages over the window, and downloads what it
// chose.
func (s *deviceTranslationSettings) layoutDialog(gtx layout.Context, l localization.Catalog) {
	if !s.available() {
		return
	}
	codes, _ := s.picker.Layout(gtx, l)
	for _, code := range codes {
		s.tools.service.Download(code)
	}
}

func (s *deviceTranslationSettings) layoutLanguages(gtx layout.Context, l localization.Catalog) layout.Dimensions {
	if !s.available() {
		return layout.Dimensions{}
	}
	sc := scheme(gtx)
	return settingsChoiceCard(gtx, &s.languages, l.T("translation.languages"), "", func(gtx layout.Context) layout.Dimensions {
		about := "translation.languages_about"
		if !translation.Supported() {
			about = "translation.unsupported"
		}
		rows := []layout.FlexChild{layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return label(gtx, l.T(about), token.TypestyleBodyMedium, sc.SurfaceVariant.OnColor, 0)
		})}
		if !translation.Supported() {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...)
		}
		for _, code := range s.shown(l) {
			rows = append(rows, vspace(12), layout.Rigid(func(gtx layout.Context) layout.Dimensions { return s.layoutLanguage(gtx, code, l) }))
		}
		rows = append(rows, vspace(4), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return textButton(gtx, &s.add, l.T("translation.add"))
		}))
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...)
	})
}

func (s *deviceTranslationSettings) layoutLanguage(gtx layout.Context, code string, l localization.Catalog) layout.Dimensions {
	r, service := s.row(code), s.tools.service
	state, d := service.State(code), service.Downloads()[code]
	size := service.DownloadSize(code)
	if state.Installed && !state.Outdated {
		v, _ := service.Catalog().Language(code)
		size = v.Words.Size + v.In.Size + v.Out.Size
	}
	lines := []string{sizeText(l, size) + " · tinytranslate · Apache-2.0"}
	var buttons []emojiPackButton
	switch {
	case d.Active:
		percent := 0
		if d.Total > 0 {
			percent = int(d.Done * 100 / d.Total)
		}
		lines = append(lines, l.Format("emojipacks.progress", map[string]string{"percent": strconv.Itoa(percent)}))
		buttons = append(buttons, emojiPackButton{&r.cancel, l.T("emojipacks.cancel")})
	case !state.Installed:
		buttons = append(buttons, emojiPackButton{&r.download, l.T("emojipacks.download")})
	default:
		if state.Outdated {
			lines = append(lines, l.T("speech.outdated"))
			buttons = append(buttons, emojiPackButton{&r.download, l.T("emojipacks.update")})
		}
		buttons = append(buttons, emojiPackButton{&r.remove, l.T("emojipacks.remove")})
	}
	var failed []string
	if d.Err != nil {
		failed = append(failed, l.T("translation.failed")+": "+mediaErrorText(d.Err))
	}
	if r.err != nil {
		failed = append(failed, mediaErrorText(r.err))
	}
	title := settingrules.LanguageName(l, code)
	if native := settingrules.NativeLanguageName(code); !strings.EqualFold(native, title) && native != code {
		title += " · " + native
	}
	return settingsPackRow(gtx, title, lines, failed, false, nil, buttons, "", l)
}

// layoutBy draws what translates messages, locked without a language.
func (s *deviceTranslationSettings) layoutBy(gtx layout.Context, l localization.Catalog) layout.Dimensions {
	if !s.available() || !translation.Supported() {
		return layout.Dimensions{}
	}
	hint := "translation.by_about"
	if !s.tools.ready() {
		hint = "translation.by_locked"
	}
	return settingsChoiceCard(gtx, &s.by, l.T("translation.by"), l.T(hint), func(gtx layout.Context) layout.Dimensions {
		return s.where.Layout(gtx, radio.LeadingKind, map[string]string{
			translateByTelegram: l.T("translation.by_telegram"),
			translateByDevice:   l.T("translation.by_device"),
		})
	})
}
