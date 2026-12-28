// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"slices"
	"strings"

	"gio-mw/token"
	"gio-mw/widget/toggle"

	"gioui.org/layout"

	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/settingrules"
)

// newsTranslateKey is the settings' switch of For You's translation.
const newsTranslateKey = "news.translate_posts"

// newsTranslateDraft is what the feed's settings show of For You's
// translation, as both clients' News settings: Translate Posts, the
// language, and the languages not translated as chips, with More for
// the whole list. It goes to Telegram as the settings close, as the
// sources do; dirty marks a change.
type newsTranslateDraft struct {
	switches *toggle.Toggle[string]
	on       bool
	to       string
	skip     []string
	// offered are the chips: those not translated, the languages of the
	// feed's posts and the interface's, never the target.
	offered  []string
	chips    languageChips
	more     surface
	toItem   surface
	dirty    bool
	picker   languagePicker
	pickSkip bool
}

// openTranslation fills the draft from the kept copy of Telegram's
// settings.
func (p *newsPage) openTranslation(a *App) {
	d := &p.translateDraft
	s, ok := newsSettingsOf(a)
	if _, translator := a.store.(model.NewsTranslator); !ok || !translator {
		d.switches = nil
		return
	}
	d.on, d.dirty = s.TranslateTo != "", false
	d.to = s.TranslateTo
	if d.to == "" {
		d.to = settingrules.DefaultTranslateTo(a.catalog(), "")
	}
	d.skip = slices.Clone(s.DoNotTranslate)
	var selected []string
	if d.on {
		selected = []string{newsTranslateKey}
	}
	d.switches = toggle.NewToggle([]string{newsTranslateKey}, selected, func(values []string) {
		d.on = slices.Contains(values, newsTranslateKey)
		d.dirty = true
	})
	d.offer(p, a)
}

// offer makes the chips: the languages not translated first, then the
// feed's, the interface's and English; never the target.
func (d *newsTranslateDraft) offer(p *newsPage, a *App) {
	var codes []string
	add := func(code string) {
		if code != "" && code != d.to && !slices.Contains(codes, code) {
			codes = append(codes, code)
		}
	}
	for _, code := range d.skip {
		add(code)
	}
	for _, code := range p.offerLanguages("") {
		add(code)
	}
	add(string(a.catalog().Language()))
	add("en")
	d.offered = codes
}

// saveTranslation sends the draft to Telegram, if it changed.
func (p *newsPage) saveTranslation(a *App) {
	d := &p.translateDraft
	if !d.dirty {
		return
	}
	d.dirty = false
	to := ""
	if d.on {
		to = d.to
	}
	p.saveNewsTranslation(a, to, d.skip, "", false)
}

// updateTranslation takes the clicks of the draft.
func (p *newsPage) updateTranslation(gtx layout.Context, a *App) {
	d := &p.translateDraft
	if d.switches == nil || !d.on {
		return
	}
	l := a.catalog()
	if d.toItem.Clicked(gtx) {
		d.pickSkip = false
		d.picker.OpenOne(gtx, l.T("translate.choose_to"), d.to)
	}
	if d.more.Clicked(gtx) {
		d.pickSkip = true
		d.picker.OpenMany(gtx, l.T("news.translate_skip"), d.skip)
	}
	if code, ok := d.chips.Clicked(gtx, d.offered); ok {
		if i := slices.Index(d.skip, code); i >= 0 {
			d.skip = slices.Delete(d.skip, i, i+1)
		} else {
			d.skip = append(d.skip, code)
		}
		d.dirty = true
	}
}

// layoutTranslatePicker draws the picker over the settings, and takes
// what it chose.
func (p *newsPage) layoutTranslatePicker(gtx layout.Context, a *App) {
	d := &p.translateDraft
	codes, ok := d.picker.Layout(gtx, a.catalog())
	if !ok {
		return
	}
	if d.pickSkip {
		d.skip = slices.DeleteFunc(codes, func(code string) bool { return code == d.to })
	} else if len(codes) > 0 {
		d.to = codes[0]
		d.skip = slices.DeleteFunc(d.skip, func(code string) bool { return code == d.to })
	}
	d.dirty = true
	d.offer(p, a)
}

// translationRows are the draft's rows in the settings.
func (p *newsPage) translationRows(a *App) []layout.FlexChild {
	d := &p.translateDraft
	if d.switches == nil {
		return nil
	}
	l := a.catalog()
	rows := []layout.FlexChild{
		vspace(16),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return label(gtx, l.T("news.for_you"), token.TypestyleTitleSmall, scheme(gtx).Primary.Color, 1)
		}),
		vspace(4),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			sc := scheme(gtx)
			return d.switches.LayoutNamed(gtx, l.T, func(gtx layout.Context, key string) layout.Dimensions {
				return label(gtx, l.T(key), token.TypestyleBodyLarge, sc.Surface.OnColor, 0)
			})
		}),
	}
	if !d.on {
		return rows
	}
	return append(rows,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			sc := scheme(gtx)
			title := strings.ReplaceAll(l.T("news.translate_to"), "{language}", settingrules.LanguageInText(l, d.to))
			size := image.Pt(gtx.Constraints.Max.X, gtx.Dp(48))
			style := surfaceStyle{radius: gtx.Dp(12), background: sc.Surface.OnColor.SetOpacity(0), content: sc.Surface.OnColor, button: title}
			return d.toItem.Layout(gtx, size, style, func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints = layout.Exact(size)
				return layout.Inset{Left: 4, Right: 4}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.W.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						// W keeps the row's height as the least: the line
						// would stand at the top instead of in the middle.
						gtx.Constraints.Min = image.Point{}
						return label(gtx, title, token.TypestyleBodyLarge, sc.Primary.Color, 1)
					})
				})
			})
		}),
		vspace(4),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return label(gtx, l.T("news.translate_skip"), token.TypestyleBodyMedium, scheme(gtx).SurfaceVariant.OnColor, 0)
		}),
		vspace(8),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return d.chips.Layout(gtx, l, d.offered, func(code string) bool { return slices.Contains(d.skip, code) }, func(gtx layout.Context) layout.Dimensions {
				return choiceChip(gtx, &d.more, l.T("news.translate_more"), false, nil)
			})
		}),
	)
}
