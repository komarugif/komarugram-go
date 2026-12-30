// SPDX-License-Identifier: Unlicense OR MIT
package ui

import (
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/system"
	"gioui.org/layout"
	"komarugram/internal/crash"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/shortcuts"
)

type shortcutPreferences func() shortcuts.Bindings

func (get shortcutPreferences) bindings() shortcuts.Bindings {
	if get == nil {
		return nil
	}
	return get()
}
func (get shortcutPreferences) next(gtx layout.Context, focus event.Tag, ids ...string) (string, key.Event, bool) {
	return nextShortcut(gtx, focus, get.bindings(), shortcuts.Select(ids...))
}

// nextShortcut is shared by application, article, viewer and focused selection routes.
// A binding is matched by hardware position; text editing still uses Name.
func nextShortcut(gtx layout.Context, focus event.Tag, bindings shortcuts.Bindings, commands []shortcuts.Command) (string, key.Event, bool) {
	var filters []event.Filter
	for _, c := range commands {
		for _, b := range bindings.For(c) {
			filters = append(filters, key.Filter{Focus: focus, Physical: key.Name(b.Key), Required: key.Modifiers(b.Modifiers)})
		}
	}
	if len(filters) == 0 {
		return "", key.Event{}, false
	}
	ev, ok := gtx.Event(filters...)
	if !ok {
		return "", key.Event{}, false
	}
	e, ok := ev.(key.Event)
	if !ok {
		return "", key.Event{}, true
	}
	position := e.Physical
	if position == "" {
		position = e.Name
	}
	for _, c := range commands {
		for _, b := range bindings.For(c) {
			if key.Name(b.Key) == position && key.Modifiers(b.Modifiers) == e.Modifiers {
				return c.ID, e, true
			}
		}
	}
	return "", e, true
}
func (a *App) shortcutPrefs() shortcuts.Bindings { return a.preferences.Global().Shortcuts }
func (a *App) shortcutCatalog() []shortcuts.Command {
	return shortcuts.Commands()
}

// quitShortcut also works over sign-in, lock screens and modal dialogs.
func (a *App) quitShortcut(gtx layout.Context) bool {
	if a.section.kind == sectionSettings && a.settings.shortcuts.Capturing() {
		return false
	}
	for {
		id, e, ok := shortcutPreferences(a.shortcutPrefs).next(gtx, nil, "app.quit")
		if !ok {
			return false
		}
		if id != "app.quit" || e.State != key.Press {
			continue
		}
		a.quitClient()
		return true
	}
}

// quitClient ends the client, or closes the window where that is all of it.
func (a *App) quitClient() {
	if a.quit != nil {
		go func() {
			defer crash.Recover("quit from keyboard", nil)
			a.quit()
		}()
	} else if a.window != nil {
		a.window.PerformLater(system.ActionClose)
	}
}

// composerShown is the composer whose field the window shows, nil for none.
func (a *App) composerShown() *messageComposer {
	p := a.history
	if a.thread != nil {
		p = a.comments
	} else if !a.section.showsChats() || !a.chatOpen() {
		return nil
	}
	if p == nil || p.composer == nil || !p.composer.editorLaid || p.composer.editorChat != p.composer.chat {
		return nil
	}
	return p.composer
}

func (a *App) shortcutEvents(gtx layout.Context) {
	if a.section.kind == sectionSettings && a.settings.shortcuts.Capturing() {
		a.settings.shortcuts.UpdateCapture(gtx)
		return
	}
	for {
		id, e, ok := shortcutPreferences(a.shortcutPrefs).next(gtx, nil, "app.commands", "app.picker", "app.settings", "app.search", "app.saved", "app.profile", "app.theme")
		if !ok {
			break
		}
		if e.State != key.Press {
			continue
		}
		if a.viewer != nil && a.viewer.open {
			a.viewer.Close()
		}
		if id != "app.commands" {
			a.panel.modal.Close()
		}
		switch id {
		case "app.commands":
			a.panel.toggle(gtx)
		case "app.picker":
			if c := a.composerShown(); c != nil {
				c.togglePicker(gtx)
			}
		case "app.settings":
			a.openSection(gtx, section{kind: sectionSettings})
		case "app.search":
			a.openSection(gtx, section{kind: sectionSearch})
		case "app.saved":
			a.openSection(gtx, section{kind: sectionSaved})
		case "app.profile":
			a.openSection(gtx, section{kind: sectionProfile})
		case "app.theme":
			a.toggleTheme()
		}
	}
}
func (p *chatPage) selectionShortcutEvents(gtx layout.Context, l localization.Catalog) {
	for {
		id, e, ok := p.shortcuts.next(gtx, &p.keyboard, "history.copy", "history.select_all", "chat.search")
		if !ok {
			break
		}
		if e.State != key.Press {
			continue
		}
		switch id {
		case "chat.search":
			if p.canSearchChat() {
				p.openChatSearch(gtx)
			}
		case "history.copy":
			if p.activeText != nil {
				copySelection(gtx, p.activeText)
			}
		case "history.select_all":
			if r := p.activeText; r != nil {
				r.text.anchor, r.text.caret = 0, 0
				for _, run := range r.runs {
					r.text.caret += len([]rune(run.Text))
				}
			}
		}
	}
	// The message field holds the keyboard most of the time, as in Telegram
	// Desktop, whose chat search opens while typing too.
	if p.composer == nil {
		return
	}
	d := p.composer.drafts[p.chat]
	if d == nil {
		return
	}
	for {
		_, e, ok := p.shortcuts.next(gtx, &d.editor, "chat.search")
		if !ok {
			break
		}
		if e.State == key.Press && p.canSearchChat() {
			p.openChatSearch(gtx)
		}
	}
}
