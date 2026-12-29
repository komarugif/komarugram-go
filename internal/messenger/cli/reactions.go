// SPDX-License-Identifier: Unlicense OR MIT

package cli

import (
	"image"
	"slices"
	"strconv"

	"github.com/gdamore/tcell/v2"

	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/settingrules"
	"komarugram/internal/terminal"
)

// The reactions to a message are chosen as its links are, and Enter or a click
// puts the account's own beside those of others, or takes it back. The paid one
// is left to clients that pay.

// canReact reports whether the account may react to m, as far as is known: the
// chat may yet refuse.
func (a *App) canReact(m model.Message) bool {
	if _, ok := storeAs[model.Reactor](a); !ok || m.Kind == model.MessageService || m.Key.MessageID <= 0 || m.Deleted {
		return false
	}
	f, ok := storeAs[model.FreezeSource](a)
	return !ok || !f.Freeze().Frozen()
}

// bare is r by itself, whatever its count.
func bare(r model.Reaction) model.Reaction {
	return model.Reaction{Emoji: r.Emoji, DocumentID: r.DocumentID, Paid: r.Paid}
}

// reactionsTo are the reactions to m, in the order they show. The one chosen
// stays, with none of it, once the last was taken back: Enter puts it again.
func (v *chatView) reactionsTo(m model.Message) []model.Reaction {
	list := m.Reactions
	if s := v.stop; s.reacts() && v.selected == s.part && m.Key.MessageID == s.part && !slices.ContainsFunc(list, s.reaction.Same) {
		list = append(slices.Clone(list), s.reaction)
	}
	return model.ShownReactions(nil, list, v.rank)
}

// reactionStops are the reactions to m there are to choose.
func (v *chatView) reactionStops(m model.Message) (out []stopPlace) {
	if v.reacts == nil || !v.reacts(m) {
		return nil
	}
	for _, r := range v.reactionsTo(m) {
		if !r.Paid {
			out = append(out, stopPlace{part: m.Key.MessageID, reaction: bare(r)})
		}
	}
	return out
}

// chosenReaction is the reaction chosen, as it is now, and the message it is
// to; false for none.
func (v *chatView) chosenReaction() (model.Message, model.Reaction, bool) {
	if v.selected == 0 || !v.stop.reacts() || v.stop.part != v.selected {
		return model.Message{}, model.Reaction{}, false
	}
	m, ok := v.part(v.selected)
	if !ok || v.reacts == nil || !v.reacts(m) {
		return model.Message{}, model.Reaction{}, false
	}
	list := v.reactionsTo(m)
	return m, list[slices.IndexFunc(list, v.stop.reaction.Same)], true
}

// react puts r on m, or takes it back when it is the account's. The store shows
// it at once, and undoes it where Telegram refuses.
func (a *App) react(m model.Message, r model.Reaction) {
	if a.ReadOnly {
		a.tell(a.catalog().T("cli.read_only_react"))
		return
	}
	reactor, ok := storeAs[model.Reactor](a)
	if !ok {
		return
	}
	session := a.session
	reactor.ToggleReaction(m, bare(r), func(err error) {
		a.later(func() {
			if err != nil && a.session == session {
				a.tell(a.catalog().Format("cli.react_failed", map[string]string{"error": terminal.CleanLine(settingrules.ErrorText(err))}))
			}
		})
	})
}

// reactionEmoji is the cells of r's emoji in style.
func (a *App) reactionEmoji(r model.Reaction, style tcell.Style) line {
	words := terminal.CleanLine(r.Emoji)
	switch {
	case r.Paid:
		words = "⭐"
	case words == "":
		words = "◆"
	}
	if r.DocumentID == 0 || !a.drawsEmoji() {
		return styled(words, style)
	}
	return a.emojiSpans(emojiAt{id: r.DocumentID, words: words}, style)
}

// reactionRows are the reactions to m in rows of w cells, none of them broken
// between two, and where those to choose are. The account's own stand out.
func (a *App) reactionRows(v *chatView, m model.Message, w int) (rows []line, areas []stopArea) {
	const gap = 2
	x, reacts := 0, a.canReact(m)
	for _, r := range v.reactionsTo(m) {
		place := stopPlace{part: m.Key.MessageID, reaction: bare(r)}
		style := dim
		if r.Chosen {
			style = accent.Bold(true)
		}
		chip := append(slices.Clone(a.reactionEmoji(r, style)), span{" " + strconv.Itoa(r.Count), style})
		if v.selected == place.part && v.stop == place {
			for i := range chip {
				chip[i].style = chip[i].style.Reverse(true)
			}
		}
		n := chip.width()
		if len(rows) == 0 || x+gap+n > w {
			rows, x = append(rows, nil), 0
		} else {
			rows[len(rows)-1] = append(rows[len(rows)-1], span{repeat(" ", gap), plain})
			x += gap
		}
		y := len(rows) - 1
		rows[y] = append(rows[y], chip...)
		if reacts && !r.Paid {
			areas = append(areas, stopArea{place: place, at: image.Rect(x, y, x+n, y+1)})
		}
		x += n
	}
	return rows, areas
}

// reactionHint tells what Enter does with r, the reaction chosen.
func (a *App) reactionHint(r model.Reaction) line {
	key := "cli.react_add"
	switch {
	case a.refusal(a.catalog()) == "" && a.composer().GetText() != "":
		// Enter sends what is written.
		key = "cli.react"
	case r.Chosen:
		key = "cli.react_remove"
	}
	return append(styled(" "+a.catalog().T(key)+" ", dim), a.reactionEmoji(r, plain)...)
}
