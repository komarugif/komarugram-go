// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"slices"
	"strings"

	"gio-mw/token"
	"gio-mw/widget/toggle"

	"gioui.org/layout"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/preferences"
	"komarugram/internal/messenger/settingrules"
)

// translateChatsKey is the switch of Translate Entire Chats.
const translateChatsKey = "translate.chats"

// translationSettings is the card of the chats' translation, as Telegram
// Desktop's language box has it (docs/TRANSLATION.md): Translate Entire
// Chats, which needs Premium unless the device translates, and is on by default, the language the
// chats are translated into, and the Do Not Translate list, the same for
// every account. For You's translation is the feed's own, in its
// settings.
type translationSettings struct {
	get     func() preferences.Translation
	set     func(preferences.Translation) error
	premium func() bool
	// device tells whether the device translates, which needs no Premium.
	device func() bool
	toast  *toast

	switches *toggle.Toggle[string]
	// shown is the switch's state as it was built: a change of the
	// settings or of Premium builds it again.
	shown            bool
	toItem, skipItem surface
	picker           languagePicker
	pickSkip         bool
}

func (s *translationSettings) available() bool { return s != nil && s.get != nil && s.set != nil }

// on is Translate Entire Chats as it acts: on, with Premium.
func (s *translationSettings) on() bool { return !s.get().Off && s.allowed() }

func (s *translationSettings) allowed() bool {
	return s.premium != nil && s.premium() || s.device != nil && s.device()
}

func (s *translationSettings) update(gtx layout.Context, l localization.Catalog) {
	if s.switches == nil || s.shown != s.on() {
		s.shown = s.on()
		var selected []string
		if s.shown {
			selected = []string{translateChatsKey}
		}
		s.switches = toggle.NewToggle([]string{translateChatsKey}, selected, func(values []string) {
			on := slices.Contains(values, translateChatsKey)
			if on && !s.allowed() {
				// Locked without Premium, as Telegram Desktop's switch.
				s.toast.Show(l.T("translate.premium"))
				s.switches = nil
				return
			}
			t := s.get()
			t.Off = !on
			if err := s.set(t); err != nil {
				s.toast.Show(err.Error())
			}
		})
	}
	if s.toItem.Clicked(gtx) {
		s.pickSkip = false
		s.picker.OpenOne(gtx, l.T("translate.choose_to"), s.to(l))
	}
	if s.skipItem.Clicked(gtx) {
		s.pickSkip = true
		s.picker.OpenMany(gtx, l.T("translate.skip"), settingrules.TranslateSkip(s.get(), l))
	}
}

// to is the language the chats are translated into.
func (s *translationSettings) to(l localization.Catalog) string {
	if to := s.get().To; to != "" {
		return to
	}
	return settingrules.DefaultTranslateTo(l, "")
}

// Layout draws the card's content.
func (s *translationSettings) Layout(gtx layout.Context, l localization.Catalog) layout.Dimensions {
	s.update(gtx, l)
	sc := scheme(gtx)
	skip := settingrules.TranslateSkip(s.get(), l)
	names := make([]string, 0, len(skip))
	for _, code := range skip {
		names = append(names, settingrules.LanguageName(l, code))
	}
	row := func(item *surface, title, value string) layout.FlexChild {
		return layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			size := image.Pt(gtx.Constraints.Max.X, gtx.Dp(56))
			style := surfaceStyle{radius: gtx.Dp(12), background: sc.Surface.OnColor.SetOpacity(0), content: sc.Surface.OnColor, button: title}
			return item.Layout(gtx, size, style, func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints = layout.Exact(size)
				return layout.Inset{Left: 4, Right: 4}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.W.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						gtx.Constraints.Min = image.Point{}
						return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return label(gtx, title, token.TypestyleBodyLarge, sc.Surface.OnColor, 1)
							}),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return label(gtx, value, token.TypestyleBodySmall, sc.SurfaceVariant.OnColor, 1)
							}))
					})
				})
			})
		})
	}
	children := []layout.FlexChild{
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return label(gtx, l.T("translate.title"), token.TypestyleTitleMedium, sc.Surface.OnColor, 1)
		}),
		vspace(8),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return s.switches.LayoutNamed(gtx, l.T, func(gtx layout.Context, key string) layout.Dimensions {
				return label(gtx, l.T(key), token.TypestyleBodyLarge, sc.Surface.OnColor, 0)
			})
		}),
	}
	if s.shown {
		children = append(children,
			row(&s.toItem, l.T("translate.choose_to"), settingrules.LanguageName(l, s.to(l))),
			row(&s.skipItem, l.T("translate.skip"), strings.Join(names, ", ")))
	}
	about := "translate.chats_about"
	if s.device != nil && s.device() {
		about = "translation.chats_about"
	}
	children = append(children, vspace(8), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
		return label(gtx, l.T(about), token.TypestyleBodySmall, sc.SurfaceVariant.OnColor, 0)
	}))
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
}

// layoutDialog draws the language picker over the window, and keeps what
// it chose.
func (s *translationSettings) layoutDialog(gtx layout.Context, l localization.Catalog) {
	if !s.available() {
		return
	}
	codes, ok := s.picker.Layout(gtx, l)
	if !ok {
		return
	}
	t := s.get()
	if s.pickSkip {
		if len(codes) == 0 {
			s.toast.Show(l.T("translate.skip_one"))
			return
		}
		t.Skip = codes
	} else if len(codes) > 0 {
		t.To = codes[0]
	}
	if err := s.set(t); err != nil {
		s.toast.Show(err.Error())
	}
}
