// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"math"

	"komarugram/internal/messenger/model"
)

// The histories have independent revisions and page cursors. Only the list
// joins them. No message is written to another dialog's cache.
type previousGroup struct {
	chat          int64
	revision      uint64
	newer, failed bool
}

type historyReader interface {
	HistorySince(int64, uint64) (model.History, bool)
}

func (p *chatPage) historySnapshot() (model.History, bool) {
	s, ok := p.source.(historyReader)
	if !ok {
		return p.source.History(p.chat), true
	}
	h, fresh := s.HistorySince(p.chat, p.revision)
	g := &p.previous
	if p.kind != model.KindGroup || p.thread || p.queue != nil {
		return h, fresh
	}
	if h.HasOlder || h.Err != nil || h.LoadingOlder && g.chat == 0 {
		if g.chat != 0 {
			*g = previousGroup{}
			return s.HistorySince(p.chat, 0)
		}
		return h, fresh
	}
	if g.chat == 0 {
		m, ok := p.source.(interface{ MigratedFrom(int64) int64 })
		if !ok {
			return h, fresh
		}
		g.chat = m.MigratedFrom(p.chat)
		if g.chat == 0 {
			return h, fresh
		}
		// If the basic group was open far from the end, its loaded
		// window is not adjacent to the start of the supergroup.
		if ends, ok := p.source.(model.HistoryEnds); ok {
			if before, _ := s.HistorySince(g.chat, 0); before.HasNewer {
				ends.RevealLast(g.chat)
			}
		}
	}
	p.source.OpenChat(g.chat)
	old, changed := s.HistorySince(g.chat, g.revision)
	if fresh && !changed {
		old, _ = s.HistorySince(g.chat, 0)
	} else if !fresh && changed {
		h, _ = s.HistorySince(p.chat, 0)
	}
	g.revision, g.newer, g.failed = old.Revision, old.HasNewer, old.Err != nil
	h.HasOlder, h.LoadingOlder, h.Err = old.HasOlder, old.LoadingOlder || h.LoadingOlder, old.Err
	if old.HasNewer {
		// Paging back has evicted the end of the basic group. Fill
		// the gap again before showing the supergroup below it.
		h.HasNewer, h.LoadingNewer = true, old.LoadingNewer
		h.Messages = nil
	}
	if fresh || changed {
		h.Messages = prependGroup(old.Messages, h.Messages)
	}
	return h, fresh || changed
}

func (p *chatPage) olderChat() int64 {
	if p.previous.chat != 0 {
		return p.previous.chat
	}
	return p.chat
}

func (p *chatPage) newerChat() int64 {
	if p.previous.newer {
		return p.previous.chat
	}
	return p.chat
}

// The list indexes its rows by message number. Use the low end of the
// negative range for the old peer, away from sends numbered -1, -2, ...
// Keep the peer and the original id for references and media.
func previousRow(id model.MessageID) model.MessageID {
	return math.MinInt + id
}

func prependGroup(before, after []model.Message) []model.Message {
	if len(before) == 0 {
		return after
	}
	out := make([]model.Message, 0, len(before)+len(after))
	for _, m := range before {
		if m.Key.MessageID <= 0 || m.Local() {
			continue
		}
		m.MigratedID, m.Key.MessageID = m.Key.MessageID, previousRow(m.Key.MessageID)
		// A keyboard from the basic group cannot send in its successor.
		m.Keyboard, m.Buttons = nil, nil
		out = append(out, m)
	}
	return append(out, after...)
}

func originalGroupMessage(m model.Message) model.Message {
	if m.MigratedID != 0 {
		m.Key.MessageID, m.MigratedID = m.MigratedID, 0
	}
	return m
}
