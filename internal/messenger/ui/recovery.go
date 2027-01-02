// SPDX-License-Identifier: Unlicense OR MIT

package ui

import "komarugram/internal/messenger/model"

// RecoverFrame runs after appwindow has discarded a frame whose Update or
// Layout panicked, and reports whether to draw again at once. It closes the
// media viewer, or leaves the settings subsection, whose layout panicked.
// A panic elsewhere is tried once more as it was, then the window leaves
// for its list of chats: what panics in every frame cannot keep the window
// on its panic screen.
func (a *App) RecoverFrame() bool {
	if a.secrets.screen != "" {
		a.secrets.clear()
		a.chats.toast.Show(a.catalog().T("window.recovered"))
		return true
	}
	a.cancelRecordings()
	if a.panel.reading {
		// A section of the settings that is not shown.
		a.panel.reading = false
		a.panel.modal.Hide()
		a.chats.toast.Show(a.catalog().T("window.recovered"))
		return true
	}
	if a.info != nil && a.info.manage != nil && a.info.manage.drawing {
		a.info.stopManagement()
		a.info.modal.Toast(a.catalog().T("window.recovered"))
		return true
	}
	a.slide.forget()
	a.news.slide.forget()
	if a.wallet != nil && a.wallet.dismissOverlays() {
		return true
	}
	if a.stats.recoverFrame() || a.boosts.recoverFrame() || a.gifts.recoverFrame() {
		a.chats.toast.Show(a.catalog().T("window.recovered"))
		return true
	}
	if a.market.recoverFrame() {
		a.market.toast.Show(a.catalog().T("window.recovered"))
		return true
	}
	if a.viewer != nil && a.viewer.recoverFrame() {
		a.chats.toast.Show(a.catalog().T("viewer.recovered"))
		return true
	}
	// Closed so, it goes in the next frame's layoutBoxViewer.
	if a.boxViewer != nil && a.boxViewer.recoverFrame() {
		a.chats.toast.Show(a.catalog().T("viewer.recovered"))
		return true
	}
	if a.recoverSettings() {
		return true
	}
	// The messages leaving a history go at once.
	for _, p := range []*chatPage{a.history, a.comments} {
		if p != nil && p.composer != nil && p.composer.wallet.Shown() {
			p.composer.wallet.close()
			return true
		}
		if p != nil && p.recoverLeaving() {
			return true
		}
		if p != nil && p.recoverEdits() {
			return true
		}
	}
	a.panics++
	switch a.panics {
	case 1:
		// What panicked may have been passing, as a store changing under
		// the frame.
		return true
	case 2:
		a.leaveToChats()
		a.chats.toast.Show(a.catalog().T("window.recovered"))
		return true
	}
	// The list of chats panics too: the panic screen stays, and the next
	// event tries again.
	return false
}

// recoverSettings leaves a settings subsection whose layout panicked.
func (a *App) recoverSettings() bool {
	p := a.settings
	if p == nil || !p.layingOut {
		return false
	}
	p.layingOut = false
	if p.section == settingsMain {
		return false
	}
	p.section = settingsMain
	// The main page opens at its top, not where the subsection was scrolled.
	p.scrollPage = scrollPage{}
	p.confirmingLogOut = false
	if p.sessions != nil {
		p.sessions.dialog = modal{}
	}
	p.toast.Show(a.catalog().T("settings.recovered"))
	return true
}

// leaveToChats closes all the window shows over its list of chats: the
// open chat with what is open over it, its comments and info, and a
// section other than the chats.
func (a *App) leaveToChats() {
	if a.info != nil {
		a.info.Close()
	}
	a.removal.modal.Hide()
	if a.chats != nil {
		a.chats.selection.reset()
	}
	a.secretRemoval.modal.Hide()
	if a.blocking != nil {
		a.blocking.modal.Hide()
	}
	a.closeComments()
	if a.history != nil {
		a.history.closeEdits()
	}
	for _, p := range []*chatPage{a.history, a.comments} {
		if p != nil {
			p.abandon()
		}
	}
	a.selected, a.found, a.returns = 0, model.Chat{}, nil
	a.section = section{kind: sectionAll}
}
