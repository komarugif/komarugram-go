// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"gioui.org/layout"

	"komarugram/internal/messenger/model"
)

// The info of a profile opens another's from a gift it shows, in its own
// place: one dialog, not one over another. It keeps the steps back, as the
// chats do (chat_return.go), and its header has a button that goes back a
// step, which Escape does too; the cross and a click around the dialog close
// it whole. A gift of a chat, or of the account's page, steps aside for the
// info it opens the same way.
//
// A step holds what it needs to be shown again and nothing decoded. The
// steps are dropped with the last way to them: when the dialog closes,
// however it does, when it is opened for something else, and, a gift's step,
// once what showed the gift is gone.

// infoStepsMax is how many steps back the info keeps: each has the messages
// its section had loaded.
const infoStepsMax = 16

// infoStep is what the info showed before the profile it shows now.
type infoStep struct {
	manage *managePage
	// host has the gift of a step the info was not open at: a chat's, or
	// the account's page's. The rest is the info's.
	host giftHost

	gift     *giftDialog
	chat     model.Chat
	openChat func()
	section  model.SharedKind
	position layout.Position
	messages []model.Message
	counts   map[model.SharedKind]int
	next     model.MessageID
	cursor   string
	more     bool
}

// giftHost is what shows the dialog of a gift outside the info: valid tells
// whether it still could, and show puts the dialog there, nil to take it
// away.
type giftHost struct {
	valid func() bool
	show  func(*giftDialog)
}

// step is what the info shows, to come back to.
func (p *chatInfo) step() infoStep {
	return infoStep{manage: p.manage, gift: p.gift, chat: p.chat, openChat: p.openChat, section: p.section, position: p.list.Position,
		messages: p.messages, counts: p.counts, next: p.next, cursor: p.cursor, more: p.more}
}

// openStep opens the info of c in place of what from was, by open, which is
// Open, OpenOver or OpenClosed, and keeps from as the step back.
func (p *chatInfo) openStep(from infoStep, open func()) {
	steps := p.steps
	inPlace := p.stepping(open)
	if !inPlace {
		steps = nil
	}
	if len(steps) == infoStepsMax {
		// Copied, for the array not to hold the step dropped.
		steps = append([]infoStep(nil), steps[1:]...)
	}
	p.steps = append(steps, from)
}

// stepping runs open, which opens the info of another profile, and reports
// whether the dialog was open: it then stays where it is rather than
// animating in anew, and what it decoded for the profile it leaves goes.
func (p *chatInfo) stepping(open func()) bool {
	inPlace := p.visible && p.modal.Shown() && !p.modal.closing
	dialog := p.modal
	open()
	if !inPlace {
		return false
	}
	p.renderer.media.Clear()
	toast := p.modal.toast
	p.modal = dialog
	// What open told stays; what was told of the profile before does not.
	p.modal.toast, p.modal.focus = toast, true
	return true
}

// stepBack goes back a step; false when there is none.
func (p *chatInfo) stepBack() bool {
	p.trimSteps()
	n := len(p.steps)
	if n == 0 {
		return false
	}
	s, rest := p.steps[n-1], p.steps[:n-1]
	p.steps[n-1] = infoStep{}
	if s.host.show != nil {
		p.Close()
		s.gift.modal.Open()
		s.host.show(s.gift)
		p.invalidate()
		return true
	}
	p.stepping(func() { p.Open(s.chat) })
	p.steps, p.openChat, p.manage = rest, s.openChat, s.manage
	if s.section != "" {
		// Open asked for the counts, which the step may have.
		p.stop()
	}
	p.section, p.messages, p.next, p.cursor, p.more = s.section, s.messages, s.next, s.cursor, s.more
	if s.counts != nil {
		p.counts = s.counts
	}
	if p.section != "" && len(p.messages) == 0 {
		p.load(false)
	}
	p.list.Position = s.position
	if s.gift != nil {
		p.gift = s.gift
		p.gift.manage = p.giftManager(s.gift.message.Gift)
		p.gift.convert.manage = p.gift.manage
		p.gift.modal.Open()
	}
	p.invalidate()
	return true
}

// trimSteps drops the step of a gift whose chat or page is no longer there
// to show it: it is the first, as the info was not open at it.
func (p *chatInfo) trimSteps() {
	if len(p.steps) > 0 && p.steps[0].host.valid != nil && !p.steps[0].host.valid() {
		p.steps = append([]infoStep(nil), p.steps[1:]...)
	}
}

// giftStep is where the dialog of a gift is, to come back to from a profile
// opened from it, and takes it from there; false when it is nowhere.
func (a *App) giftStep(d *giftDialog) (infoStep, bool) {
	if a.info.visible && a.info.gift == d {
		return a.info.step(), true
	}
	for _, page := range []*chatPage{a.history, a.comments} {
		if page == nil || page.gift != d {
			continue
		}
		chat := page.chat
		page.gift = nil
		return infoStep{gift: d, host: giftHost{
			valid: func() bool { return page.chat == chat && a.section.showsChats() },
			show:  func(d *giftDialog) { page.gift = d },
		}}, true
	}
	if m := a.market; m != nil && m.listing == d {
		m.listing = nil
		return infoStep{gift: d, host: giftHost{
			valid: func() bool { return a.section.kind == sectionMarket },
			show:  func(d *giftDialog) { m.listing = d },
		}}, true
	}
	if own := a.profile.info; own != nil && own.gift == d {
		own.gift = nil
		return infoStep{gift: d, host: giftHost{
			valid: func() bool { return a.section.kind == sectionProfile },
			show:  func(d *giftDialog) { own.gift = d },
		}}, true
	}
	return infoStep{}, false
}
