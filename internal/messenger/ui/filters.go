// SPDX-License-Identifier: Unlicense OR MIT

package ui

import "komarugram/internal/messenger/model"

// filterMessages drops what the page's filter hides, unless the chat shows
// it; filtered counts what was dropped.
func (p *chatPage) filterMessages(msgs []model.Message, chat int64) []model.Message {
	p.filtered = 0
	if !p.filter.Enabled() {
		return msgs
	}
	var blocked func(int64) bool
	if b, ok := p.source.(model.BlockedSource); ok {
		blocked = b.Blocked
	}
	out := make([]model.Message, 0, len(msgs))
	for _, m := range msgs {
		if p.filter.Hides(m, chat, p.kind, blocked) {
			p.filtered++
			if !p.showFiltered[chat] {
				continue
			}
		}
		out = append(out, m)
	}
	return out
}
