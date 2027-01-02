// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"slices"
	"strings"

	"gio-mw/token"

	"gioui.org/layout"
	"gioui.org/op"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/settingrules"
)

// newsTranslateOffer is the card For You shows before its fourth post
// while its translation is off, as Telegram Desktop's
// NewsTranslationBlock: "Translate posts in other languages into
// {language}?", with Translate and Not now. Translate turns it into
// "Don't translate posts in" with the languages its posts were told in
// as chips, the commonest first, and Save. Either answer is kept on the
// device (preferences.Account.NewsTranslateAnswered), and the card never
// comes back; the feed's settings change it after.
type newsTranslateOffer struct {
	// choosing: the languages are shown; closed: gone for the session.
	choosing, closed, saving bool
	target                   string
	languages                []string
	picked                   map[string]bool
	chips                    languageChips
	translate, notNow        surface
	save                     surface
	// height is the card's, with the gap under it, as last drawn.
	height int
}

// languageChips are a row of languages to tick, wrapped.
type languageChips struct {
	chips map[string]*surface
}

func (c *languageChips) chip(code string) *surface {
	if c.chips == nil {
		c.chips = map[string]*surface{}
	}
	s := c.chips[code]
	if s == nil {
		s = new(surface)
		c.chips[code] = s
	}
	return s
}

// Clicked reports the language whose chip was clicked.
func (c *languageChips) Clicked(gtx layout.Context, codes []string) (string, bool) {
	for _, code := range codes {
		if s := c.chips[code]; s != nil && s.Clicked(gtx) {
			return code, true
		}
	}
	return "", false
}

// Layout draws the chips wrapped to the width, those in picked ticked;
// extra is drawn after them, a chip of its own (More), when not nil.
func (c *languageChips) Layout(gtx layout.Context, l localization.Catalog, codes []string, picked func(string) bool, extra layout.Widget) layout.Dimensions {
	width := gtx.Constraints.Max.X
	gtx.Constraints.Min = image.Point{}
	x, y, rowHeight := 0, 0, 0
	gap := gtx.Dp(8)
	n := len(codes)
	if extra != nil {
		n++
	}
	for i := range n {
		record := op.Record(gtx.Ops)
		var dims layout.Dimensions
		if i < len(codes) {
			dims = choiceChip(gtx, c.chip(codes[i]), settingrules.LanguageName(l, codes[i]), picked(codes[i]), nil)
		} else {
			dims = extra(gtx)
		}
		call := record.Stop()
		if x > 0 && x+dims.Size.X > width {
			x = 0
			y += rowHeight + gap
			rowHeight = 0
		}
		at := op.Offset(image.Pt(x, y)).Push(gtx.Ops)
		call.Add(gtx.Ops)
		at.Pop()
		x += dims.Size.X + gap
		rowHeight = max(rowHeight, dims.Size.Y)
	}
	return layout.Dimensions{Size: image.Pt(width, y+rowHeight)}
}

// offerAllowed tells whether For You may offer its translation: the
// account may have it, it is off on Telegram, never answered, not closed
// now.
func (p *newsPage) offerAllowed(a *App, s model.NewsSettings) bool {
	o := &p.auto.offer
	if !newsTranslationAllowed(a) || o.closed || s.TranslateTo != "" || p.searching || a.preferences == nil {
		return false
	}
	if _, ok := a.store.(model.NewsSettingsSource); !ok {
		return false
	}
	return !a.preferences.NewsTranslateAnswered(a.accountID())
}

// offerCollecting tells whether the posts' languages are told for the
// offer: while it may be shown and is not showing its languages.
func (p *newsPage) offerCollecting(a *App, s model.NewsSettings) bool {
	return p.offerAllowed(a, s) && !p.auto.offer.choosing
}

// offerTarget is the language the offer translates into: the
// interface's.
func (p *newsPage) offerTarget(a *App) string {
	if t := p.auto.offer.target; t != "" {
		return t
	}
	return settingrules.DefaultTranslateTo(a.catalog(), "")
}

// offerLanguages are the languages of For You's posts told, but the
// target, the commonest first.
func (p *newsPage) offerLanguages(target string) []string {
	counts := map[string]int{}
	var codes []string
	for _, post := range p.lists[model.NewsForYou].posts {
		if post.langState != newsLangKnown || post.lang == "" || post.lang == target {
			continue
		}
		if counts[post.lang] == 0 {
			codes = append(codes, post.lang)
		}
		counts[post.lang]++
	}
	slices.SortStableFunc(codes, func(a, b string) int { return counts[b] - counts[a] })
	return codes
}

// offerIndex is the post the offer stands before, -1 while it is not
// shown: For You's list, once one of its posts is in another language.
func (p *newsPage) offerIndex(a *App) int {
	v := &p.lists[model.NewsForYou]
	if p.tab != model.NewsForYou || p.searching || len(v.posts) == 0 {
		return -1
	}
	s, ok := newsSettingsOf(a)
	if !ok || !p.offerAllowed(a, s) {
		return -1
	}
	o := &p.auto.offer
	if !o.choosing && len(p.offerLanguages(p.offerTarget(a))) == 0 {
		return -1
	}
	return min(newsOfferAt, len(v.posts))
}

// updateOffer takes the offer's clicks.
func (p *newsPage) updateOffer(gtx layout.Context, a *App) {
	o := &p.auto.offer
	if o.saving || p.offerIndex(a) < 0 {
		return
	}
	switch {
	case !o.choosing && o.translate.Clicked(gtx):
		o.target = p.offerTarget(a)
		o.languages = p.offerLanguages(o.target)
		o.picked = map[string]bool{}
		o.choosing = true
	case !o.choosing && o.notNow.Clicked(gtx):
		o.closed = true
		if a.preferences != nil {
			_ = a.preferences.AnswerNewsTranslate(a.accountID())
		}
	case o.choosing && o.save.Clicked(gtx):
		var skip []string
		for _, code := range o.languages {
			if o.picked[code] {
				skip = append(skip, code)
			}
		}
		o.saving = true
		p.saveNewsTranslation(a, o.target, skip, "", true)
	case o.choosing:
		if code, ok := o.chips.Clicked(gtx, o.languages); ok {
			o.picked[code] = !o.picked[code]
		}
	}
}

// layoutOffer draws the offer's card.
func (p *newsPage) layoutOffer(gtx layout.Context, a *App) layout.Dimensions {
	o := &p.auto.offer
	l := a.catalog()
	sc := scheme(gtx)
	gtx.Constraints.Min.Y = 0
	return card(gtx, func(gtx layout.Context) layout.Dimensions {
		if !o.choosing {
			title := strings.ReplaceAll(l.T("news.translate_offer"), "{language}", settingrules.LanguageInText(l, p.offerTarget(a)))
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return label(gtx, title, token.TypestyleTitleMedium, sc.Surface.OnColor, 0)
				}),
				vspace(12),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return tonalButton(gtx, &o.translate, l.T("menu.translate"), 0)
						}),
						layout.Rigid(layout.Spacer{Width: 8}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return textButton(gtx, &o.notNow, l.T("news.translate_not_now"))
						}))
				}))
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return label(gtx, l.T("news.translate_skip"), token.TypestyleTitleMedium, sc.Surface.OnColor, 0)
			}),
			vspace(12),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return o.chips.Layout(gtx, l, o.languages, func(code string) bool { return o.picked[code] }, nil)
			}),
			vspace(12),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.E.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return tonalButton(gtx, &o.save, l.T("news.translate_save"), 0)
				})
			}))
	}, 16)
}
