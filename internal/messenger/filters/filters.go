// SPDX-License-Identifier: Unlicense OR MIT

// Package filters hides messages as the settings' filters ask, for every
// client that shows a history.
package filters

import (
	"regexp"
	"slices"
	"strings"

	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/preferences"
)

// Filter hides others' messages as AyuGram's message filters do:
// those of blocked users in every chat, and those a pattern matches, or a
// reversed one does not, in channels, or in every chat with InChats.
type Filter struct {
	source preferences.Filters
	shared []pattern
	byChat map[int64][]pattern
}

type pattern struct {
	re       *regexp.Regexp
	reversed bool
}

// Compile compiles f's patterns; one that does not compile hides
// nothing.
func Compile(f preferences.Filters) *Filter {
	out := &Filter{source: f, byChat: map[int64][]pattern{}}
	for _, p := range f.Patterns {
		text := p.Text
		if p.CaseInsensitive {
			text = "(?i)" + text
		}
		re, err := regexp.Compile(text)
		if err != nil || p.Text == "" {
			continue
		}
		fp := pattern{re: re, reversed: p.Reversed}
		if p.Chat == 0 {
			out.shared = append(out.shared, fp)
		} else {
			out.byChat[p.Chat] = append(out.byChat[p.Chat], fp)
		}
	}
	return out
}

// Same reports whether f was compiled from g.
func (f *Filter) Same(g preferences.Filters) bool {
	a := f.source
	return a.Enabled == g.Enabled && a.InChats == g.InChats && a.HideBlocked == g.HideBlocked && slices.Equal(a.Patterns, g.Patterns)
}

// Enabled reports whether f may hide anything.
func (f *Filter) Enabled() bool { return f != nil && f.source.Enabled }

// Hides reports whether m, a message of chat, of kind, is hidden; blocked
// tells the peers the account blocked.
func (f *Filter) Hides(m model.Message, chat int64, kind model.ChatKind, blocked func(int64) bool) bool {
	if f == nil || !f.source.Enabled || m.Outgoing || m.Kind == model.MessageService {
		return false
	}
	if f.source.HideBlocked && blocked != nil {
		// A private chat with a blocked user still shows its messages.
		if m.SenderID != 0 && m.SenderID != chat && blocked(m.SenderID) || m.ForwardFromID != 0 && blocked(m.ForwardFromID) {
			return true
		}
	}
	if kind != model.KindChannel && !f.source.InChats {
		return false
	}
	text := filterText(m)
	if text == "" {
		return false
	}
	for _, p := range append(f.byChat[chat], f.shared...) {
		if p.re.MatchString(text) != p.reversed {
			return true
		}
	}
	return false
}

// filterText is all the text of m that filters look at: its text or
// caption, a poll, a checklist, a file's name and a link's preview.
func filterText(m model.Message) string {
	parts := []string{m.Text}
	if m.Poll != nil {
		parts = append(parts, m.Poll.Question)
		for _, a := range m.Poll.Answers {
			parts = append(parts, a.Text)
		}
	}
	if m.Todo != nil {
		parts = append(parts, m.Todo.Title)
		for _, item := range m.Todo.Items {
			parts = append(parts, item.Text)
		}
	}
	if m.Media != nil && m.Media.FileName != "" {
		parts = append(parts, m.Media.FileName)
	}
	if w := m.WebPage; w != nil {
		parts = append(parts, w.Title, w.Description)
	}
	for _, part := range m.Attachments {
		parts = append(parts, part.Text)
	}
	return strings.TrimSpace(strings.Join(parts, "\n"))
}
