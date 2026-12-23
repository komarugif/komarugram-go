// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"syscall/js"

	"komarugram/internal/messenger/localization"

	"gio-mw/wdk"
)

// Only the main UI publishes preferences. Child windows have their own
// motion settings and some, like the media viewer, always draw in dark.
type pageWindows struct {
	ready, dark, animate bool
	// language is the one the page's own words are in.
	language localization.Language
}

func (a *App) syncPageWindows(dark bool) {
	a.syncPageTexts()
	animate := a.window.Motion.AnimationEnabled(wdk.AnimationDialog)
	next := pageWindows{ready: true, dark: dark, animate: animate, language: a.pageWindows.language}
	if next == a.pageWindows {
		return
	}
	a.pageWindows = next
	tellPage("gioPreferences", dark, animate)
}

// tellPage calls a function of the page's windows, where it has it.
func tellPage(name string, args ...any) {
	doc := js.Global().Get("document")
	if !doc.Truthy() {
		return
	}
	root := doc.Call("getElementById", "giowindow")
	if root.Truthy() && root.Get(name).Type() == js.TypeFunction {
		root.Call(name, args...)
	}
}

// syncPageTexts gives the page the words of its title bars and of its
// support of screen readers in the client's language.
func (a *App) syncPageTexts() {
	l := a.catalog()
	if l.Language() == a.pageWindows.language {
		return
	}
	a.pageWindows.language = l.Language()
	texts := map[string]any{"lang": string(l.Language())}
	for _, name := range []string{"back", "fold", "restore", "maximize", "close", "reader_on", "reader_off", "earlier", "later", "space", "line", "end"} {
		texts[name] = l.T("page." + name)
	}
	tellPage("gioTexts", texts)
}

// announces tells that announce does something here.
const announces = true

// announce has a screen reader say text, when the user has turned on what
// the page does for one (web/semantics.js).
func announce(text string) { tellPage("gioAnnounce", text) }
