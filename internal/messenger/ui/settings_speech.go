// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"gio-mw/token"
	"gio-mw/widget/radio"

	"gioui.org/layout"
	"gioui.org/op"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/langnames"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/preferences"
	"komarugram/internal/messenger/speech"
)

// speechSettings is the part of the external integrations that downloads the
// models that recognize speech and chooses one, and says what recognizes voice
// messages: Telegram, or the device once it has a model.
type speechSettings struct {
	tools *speechTools
	save  func(preferences.Speech)

	models, voice heightTransition
	rows          map[string]*speechModelRow
	events        chan speechModelEvent
	// all shows every model, not those of the likely languages alone.
	all     surface
	showAll bool
	// have are the models on the disk, as asked at haveAt, and sizes how much
	// each is to download.
	have   map[string]speech.State
	sizes  map[string]int64
	haveAt time.Time
	// languages are of the model chosen, languagesOf.
	languages   *radio.Radios[string]
	languagesOf string
	where       *radio.Radios[string]
	invalidate  func()
}

type speechModelRow struct {
	use, download, remove, cancel surface
	stop                          context.CancelFunc
	done, total                   int64
	err                           error
}

// speechModelEvent is what a download came to.
type speechModelEvent struct {
	id          string
	done, total int64
	finished    bool
	err         error
}

// The values of the two choices that are not codes of languages.
const (
	speechAuto     = ""
	speechTelegram = "telegram"
)

func newSpeechSettings(invalidate func()) *speechSettings {
	s := &speechSettings{rows: map[string]*speechModelRow{}, events: make(chan speechModelEvent, 64), invalidate: invalidate}
	s.where = radio.NewRadios([]string{speechTelegram, preferences.SpeechDevice}, speechTelegram, func(value string) {
		v := s.tools.prefs()
		if v.Voice = ""; value == preferences.SpeechDevice {
			v.Voice = value
		}
		s.save(v)
	})
	return s
}

func (s *speechSettings) available() bool { return s.tools != nil && s.save != nil }

func (s *speechSettings) row(id string) *speechModelRow {
	r := s.rows[id]
	if r == nil {
		r = new(speechModelRow)
		s.rows[id] = r
	}
	return r
}

// look asks the disk what is there, once a second and after a change.
func (s *speechSettings) look() {
	if now := time.Now(); s.haveAt.IsZero() || now.Sub(s.haveAt) > time.Second {
		s.have, s.sizes, s.haveAt = map[string]speech.State{}, map[string]int64{}, now
		for _, m := range s.tools.service.Catalog().Models {
			s.have[m.ID], s.sizes[m.ID] = s.tools.service.State(m), s.tools.service.DownloadSize(m)
		}
	}
}

// changed has the disk asked again, by the recognizer too.
func (s *speechSettings) changed() {
	s.haveAt = time.Time{}
	s.tools.mu.Lock()
	s.tools.readyAt = time.Time{}
	s.tools.mu.Unlock()
}

// shown are the models listed: those of the interface's language and of English,
// those there and on their way, the one chosen; and all of them, asked for.
func (s *speechSettings) shown() (out []speech.Model, more int) {
	catalog := s.tools.service.Catalog().Models
	chosen, likely := s.tools.prefs().Model, s.tools.likely()
	first := func(m speech.Model) bool {
		return m.Has(likely) || m.ID == chosen || s.have[m.ID].Installed || s.row(m.ID).stop != nil || s.row(m.ID).err != nil
	}
	for _, m := range catalog {
		if first(m) {
			out = append(out, m)
		}
	}
	if len(out) == 0 && len(catalog) > 0 {
		// The interface speaks a language no model does.
		out = append(out, catalog[0])
	}
	// Those of its own language before the rest.
	slices.SortStableFunc(out, func(a, b speech.Model) int {
		return int(boolFloat(b.Has(likely))) - int(boolFloat(a.Has(likely)))
	})
	if !s.showAll {
		return out, len(catalog) - len(out)
	}
	for _, m := range catalog {
		if !slices.ContainsFunc(out, func(o speech.Model) bool { return o.ID == m.ID }) {
			out = append(out, m)
		}
	}
	return out, 0
}

func (s *speechSettings) drain() {
	for {
		select {
		case e := <-s.events:
			r := s.row(e.id)
			if !e.finished {
				r.done, r.total = e.done, e.total
				continue
			}
			r.stop, r.err = nil, e.err
			if errors.Is(e.err, context.Canceled) {
				r.err = nil
			}
			s.changed()
			if v := s.tools.prefs(); e.err == nil && v.Model == "" {
				// The first one downloaded is the one wanted.
				v.Model, v.Language = e.id, ""
				s.save(v)
			}
		default:
			return
		}
	}
}

func (s *speechSettings) update(gtx layout.Context) {
	if !s.available() {
		return
	}
	s.drain()
	s.look()
	if s.all.Clicked(gtx) {
		s.showAll = true
	}
	models, _ := s.shown()
	for _, m := range models {
		r := s.row(m.ID)
		have := s.have[m.ID].Installed
		if r.use.Clicked(gtx) && have {
			if v := s.tools.prefs(); v.Model != m.ID {
				v.Model, v.Language = m.ID, ""
				s.save(v)
			}
			gtx.Execute(op.InvalidateCmd{})
		}
		if r.download.Clicked(gtx) && r.stop == nil {
			s.download(m)
		}
		if r.cancel.Clicked(gtx) && r.stop != nil {
			r.stop()
		}
		if r.remove.Clicked(gtx) && have && r.stop == nil {
			if v := s.tools.prefs(); v.Model == m.ID {
				// What recognizes voice messages is kept, for another model.
				v.Model, v.Language = "", ""
				s.save(v)
			}
			r.err = s.tools.service.Remove(m)
			s.changed()
			gtx.Execute(op.InvalidateCmd{})
		}
	}
	if m, ok := s.chosen(); ok && len(m.Languages) > 1 {
		if s.languages == nil || s.languagesOf != m.ID {
			s.languagesOf = m.ID
			s.languages = radio.NewRadios(append([]string{speechAuto}, m.Languages...), speechAuto, func(code string) {
				v := s.tools.prefs()
				v.Language = code
				s.save(v)
			})
		}
		s.languages.SetValue(s.tools.prefs().Language)
		s.languages.Update(gtx)
	}
	_, ready := s.tools.choice()
	if s.where.SetValue(speechTelegram); ready {
		s.where.Enable()
		if s.tools.voice() {
			s.where.SetValue(preferences.SpeechDevice)
		}
	} else {
		s.where.Disable()
	}
	s.where.Update(gtx)
}

// chosen is the model in use, if it is there.
func (s *speechSettings) chosen() (speech.Model, bool) {
	c, ready := s.tools.choice()
	if !ready {
		return speech.Model{}, false
	}
	return s.tools.service.Catalog().Model(c.Model)
}

func (s *speechSettings) download(m speech.Model) {
	ctx, stop := context.WithCancel(context.Background())
	r := s.row(m.ID)
	r.stop, r.err, r.done, r.total = stop, nil, 0, s.tools.service.DownloadSize(m)
	service := s.tools.service
	go func() {
		defer stop()
		end := func(err error) {
			s.events <- speechModelEvent{id: m.ID, finished: true, err: err}
			s.invalidate()
		}
		defer crash.Recover("download speech model", func(p *crash.Panic) { end(p) })
		var told time.Time
		end(service.Install(ctx, m, func(done, total int64) {
			if now := time.Now(); now.Sub(told) > 100*time.Millisecond {
				told = now
				select {
				case s.events <- speechModelEvent{id: m.ID, done: done, total: total}:
					s.invalidate()
				default:
				}
			}
		}))
	}()
}

// speechLanguage is the name of the language of a model's code, with its script or
// its region where it has one: "Uzbek (Cyrl)".
func speechLanguage(l localization.Catalog, code string) string {
	base := speech.Base(code)
	name := speechBase(l, code)
	if _, variant, ok := strings.Cut(code, "-"); ok && base != "" {
		if text := l.T("speech.variant_" + strings.ToLower(variant)); !strings.HasPrefix(text, "speech.") {
			variant = text
		}
		name += " (" + variant + ")"
	}
	return name
}

func speechBase(l localization.Catalog, code string) string {
	base := speech.Base(code)
	if name := langnames.Name(string(l.Language()), base); name != "" {
		return name
	}
	switch base {
	case "as", "ba", "yue":
		return l.T("speech.language_" + base)
	}
	return base
}

// speechTitle names a model by its languages.
func speechTitle(l localization.Catalog, m speech.Model) string {
	var names []string
	for _, code := range m.Spoken() {
		names = append(names, speechBase(l, code))
	}
	return capitalized(strings.Join(names, ", "))
}

func (s *speechSettings) layoutModels(gtx layout.Context, l localization.Catalog) layout.Dimensions {
	if !s.available() {
		return layout.Dimensions{}
	}
	sc := scheme(gtx)
	return settingsChoiceCard(gtx, &s.models, l.T("speech.models"), "", func(gtx layout.Context) layout.Dimensions {
		about := "speech.models_about"
		if !speech.Supported() {
			about = "speech.unsupported"
		}
		rows := []layout.FlexChild{layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return label(gtx, l.T(about), token.TypestyleBodyMedium, sc.SurfaceVariant.OnColor, 0)
		})}
		if !speech.Supported() {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...)
		}
		s.look()
		models, more := s.shown()
		for _, m := range models {
			rows = append(rows, vspace(12), layout.Rigid(func(gtx layout.Context) layout.Dimensions { return s.layoutModel(gtx, m, l) }))
		}
		if more > 0 {
			rows = append(rows, vspace(4), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return textButton(gtx, &s.all, l.Count("speech.more", more, nil))
			}))
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...)
	})
}

func (s *speechSettings) layoutModel(gtx layout.Context, m speech.Model, l localization.Catalog) layout.Dimensions {
	r, state := s.row(m.ID), s.have[m.ID]
	size := s.sizes[m.ID]
	if state.Installed && !state.Outdated {
		size = m.File.Size
	}
	lines := []string{sizeText(l, size) + " · tinyasr · Apache-2.0"}
	var buttons []emojiPackButton
	switch {
	case r.stop != nil:
		percent := 0
		if r.total > 0 {
			percent = int(r.done * 100 / r.total)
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
	if r.err != nil {
		failed = append(failed, l.T("speech.failed")+": "+mediaErrorText(r.err))
	}
	var use *surface
	if state.Installed {
		use = &r.use
	}
	chosen := state.Installed && s.tools.prefs().Model == m.ID
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return settingsPackRow(gtx, speechTitle(l, m), lines, failed, chosen, use, buttons, l.T("speech.used"), l)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if !chosen || s.languages == nil || s.languagesOf != m.ID || len(m.Languages) < 2 {
				return layout.Dimensions{}
			}
			labels := map[string]string{speechAuto: l.T("speech.auto")}
			for _, code := range m.Languages {
				labels[code] = capitalized(speechLanguage(l, code))
			}
			return layout.Inset{Top: 4}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return label(gtx, l.T("speech.language"), token.TypestyleTitleSmall, scheme(gtx).Surface.OnColor, 1)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return s.languages.Layout(gtx, radio.LeadingKind, labels)
					}),
				)
			})
		}),
	)
}

// layoutVoice draws what recognizes voice messages, locked without a model.
func (s *speechSettings) layoutVoice(gtx layout.Context, l localization.Catalog) layout.Dimensions {
	if !s.available() || !speech.Supported() {
		return layout.Dimensions{}
	}
	hint := "speech.voice_about"
	if _, ready := s.tools.choice(); !ready {
		hint = "speech.voice_locked"
	}
	return settingsChoiceCard(gtx, &s.voice, l.T("speech.voice"), l.T(hint), func(gtx layout.Context) layout.Dimensions {
		return s.where.Layout(gtx, radio.LeadingKind, map[string]string{
			speechTelegram:           l.T("speech.voice_telegram"),
			preferences.SpeechDevice: l.T("speech.voice_device"),
		})
	})
}
