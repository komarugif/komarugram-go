// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"runtime"
	"slices"

	"gio-mw/token"
	"gio-mw/widget/button"
	"gio-mw/widget/toggle"

	"gioui.org/layout"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/preferences"
	"komarugram/internal/notify"
)

// notifyAndroid has Android's words in place of a browser's and a desktop's.
var notifyAndroid = runtime.GOOS == "android"

// notifyText is the text of key, one of those Android has words of its own
// for.
func notifyText(l localization.Catalog, key string) string {
	if notifyAndroid {
		key += "_android"
	}
	return l.T(key)
}

// notifySwitch is what the switch named by key turns on and off; its text
// is "notify." and the key.
func notifySwitch(n *preferences.Notify, key string) *bool {
	switch key {
	case "desktop":
		return &n.Desktop
	case "sound":
		return &n.Sound
	case "name":
		return &n.Name
	case "text":
		return &n.Text
	case "private":
		return &n.Private
	case "groups":
		return &n.Groups
	case "channels":
		return &n.Channels
	case "all_accounts":
		return &n.AllAccounts
	case "background":
		return &n.Background
	}
	return new(bool)
}

// notifyGroup is a card of switches, as Telegram Desktop's section has
// them; title and hint are keys of texts.
type notifyGroup struct {
	title, hint string
	keys        []string
	// accounts shows the card only with more than one account.
	accounts bool
	toggle   *toggle.Toggle[string]
	height   heightTransition
}

type notifySettings struct {
	get    func() preferences.Notify
	set    func(preferences.Notify)
	groups []*notifyGroup
	// allowed is what the browser, or Android, lets the client show, and ask
	// has it ask the user; elsewhere all is allowed.
	allowed      func() notify.Permission
	ask          func()
	allow        *button.Button
	permitHeight heightTransition
	// texts are the switches' texts in language.
	texts   map[string]string
	catalog localization.Catalog
}

func newNotifySettings() *notifySettings {
	groups := []notifyGroup{
		{title: "notify.global", keys: []string{"desktop", "sound"}},
		{title: "notify.shown", keys: []string{"name", "text"}},
		{title: "notify.chats", hint: "notify.chats_hint", keys: []string{"private", "groups", "channels"}},
		{title: "notify.from", hint: "notify.all_accounts_hint", keys: []string{"all_accounts"}, accounts: true},
	}
	if notifyAndroid {
		groups = slices.Insert(groups, 1, notifyGroup{title: "notify.background_title", hint: "notify.background_hint", keys: []string{"background"}})
	}
	s := &notifySettings{allowed: notify.Allowed, ask: func() { notify.Ask(func() {}) }, allow: button.Filled()}
	for _, g := range groups {
		g.toggle = toggle.NewToggle(g.keys, nil, func(values []string) {
			if s.get == nil || s.set == nil {
				return
			}
			n := s.get()
			for _, key := range g.keys {
				*notifySwitch(&n, key) = slices.Contains(values, key)
			}
			s.set(n)
		})
		s.groups = append(s.groups, &g)
	}
	return s
}

func (s *notifySettings) subtitle(l localization.Catalog) string {
	if s.get != nil && (!s.get().Desktop || s.allowed() != notify.Granted) {
		return l.T("notify.off")
	}
	return l.T("notify.on")
}

// Layout draws the section. The switches follow the settings, which
// another window may have changed since the last frame.
func (s *notifySettings) Layout(gtx layout.Context, l localization.Catalog, accounts int) layout.Dimensions {
	if s.get == nil {
		return layout.Dimensions{}
	}
	if s.texts == nil || s.catalog != l {
		s.texts, s.catalog = map[string]string{}, l
		for _, g := range s.groups {
			for _, key := range g.keys {
				s.texts[key] = l.T("notify." + key)
			}
		}
		s.texts["desktop"] = notifyText(l, "notify.desktop")
	}
	if p := s.allowed(); p != notify.Granted {
		// The switches change nothing until it is allowed.
		return s.layoutPermission(gtx, p, l)
	}
	n := s.get()
	var children []layout.FlexChild
	for _, g := range s.groups {
		if g.accounts && accounts < 2 {
			continue
		}
		var want []string
		for _, key := range g.keys {
			if *notifySwitch(&n, key) {
				want = append(want, key)
			}
		}
		if !slices.Equal(want, g.toggle.GetValues()) {
			g.toggle.SetValues(want)
		}
		hint := ""
		if g.hint != "" {
			hint = l.T(g.hint)
		}
		if len(children) > 0 {
			children = append(children, vspace(12))
		}
		children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return settingsChoiceCard(gtx, &g.height, l.T(g.title), hint, func(gtx layout.Context) layout.Dimensions {
				return g.toggle.Layout(gtx, s.texts)
			})
		}))
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
}

// layoutPermission says that the browser, or Android, shows no notifications of the
// client, and what can be done about it.
func (s *notifySettings) layoutPermission(gtx layout.Context, p notify.Permission, l localization.Catalog) layout.Dimensions {
	text := l.T("notify.unsupported")
	switch p {
	case notify.Askable:
		text = notifyText(l, "notify.askable")
		if s.allow.Clicked(gtx) {
			s.ask()
		}
	case notify.Denied:
		text = l.T("notify.denied")
	}
	return settingsChoiceCard(gtx, &s.permitHeight, notifyText(l, "notify.browser"), "", func(gtx layout.Context) layout.Dimensions {
		rows := []layout.FlexChild{layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return label(gtx, text, token.TypestyleBodyMedium, scheme(gtx).SurfaceVariant.OnColor, 0)
		})}
		if p == notify.Askable {
			rows = append(rows, vspace(12), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return s.allow.Layout(gtx, l.T("notify.allow"))
			}))
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...)
	})
}
