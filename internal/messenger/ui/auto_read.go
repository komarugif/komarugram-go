// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"slices"
	"time"

	"gio-mw/token"

	"gioui.org/layout"
	"gioui.org/op"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/preferences"
)

const (
	// autoReadPace is how soon a chat read by itself may be read so again:
	// the mentions and reactions that come one after another go together.
	autoReadPace = 3 * time.Second
	// autoReadRetry is how long everything waits after a read that failed,
	// as when Telegram asks to slow down, and the chat it failed in, twice
	// as long each time, up to autoReadRetryMax.
	autoReadRetry    = 30 * time.Second
	autoReadRetryMax = 5 * time.Minute
)

// autoRead marks the mentions and the reactions of every chat read, when the
// settings ask for that. A read shows the account online: it is made only
// while the window is active, where the account shows so anyway, and never
// while Ghost Mode hides that. One read goes at a time, and what allows it is
// looked at again before the next.
type autoRead struct {
	result chan error
	doing  autoReadKey
	chats  map[autoReadKey]autoReadChat
	// paused is until when nothing is read after a failure.
	paused time.Time
	// seen is the list of chats looked through last, with what was asked for:
	// until it changes, or next comes, if set, it has nothing to read.
	seen  []model.Chat
	kinds preferences.AutoRead
	next  time.Time
}

type autoReadKey struct {
	chat int64
	kind model.UnreadMark
}

// autoReadChat is when a chat was read last, when it may be again, and how
// many times in a row that failed.
type autoReadChat struct {
	at, next time.Time
	failed   int
}

// retry has what failed tried again at once, as the user comes back.
func (r *autoRead) retry() {
	r.paused, r.seen = time.Time{}, nil
	for key, c := range r.chats {
		if c.failed > 0 {
			delete(r.chats, key)
		}
	}
}

// autoReads is what is marked read by itself, and whether it may be now.
func (a *App) autoReads() (preferences.AutoRead, bool) {
	kinds := a.preferences.Global().AutoRead
	return kinds, kinds != (preferences.AutoRead{}) && a.focused && a.visibility().Ghost.Tells().Online && !a.frozen.Frozen()
}

func (r *autoRead) update(gtx layout.Context, a *App) {
	if r.result != nil {
		select {
		case err := <-r.result:
			r.result = nil
			r.finished(gtx.Now, err)
		default:
			return
		}
	}
	kinds, ok := a.autoReads()
	if !ok {
		return
	}
	marker, ok := a.store.(model.UnreadMarker)
	if !ok {
		return
	}
	if c, ok := a.store.(model.Connected); ok && !c.Connected() {
		return
	}
	if gtx.Now.Before(r.paused) {
		gtx.Execute(op.InvalidateCmd{At: r.paused})
		return
	}
	chats := a.folderDialogs()
	if len(chats) == 0 {
		return
	}
	if len(r.seen) == len(chats) && &r.seen[0] == &chats[0] && r.kinds == kinds && (r.next.IsZero() || gtx.Now.Before(r.next)) {
		r.wake(gtx)
		return
	}
	key, next, found := r.choose(gtx.Now, chats, kinds)
	if !found {
		r.seen, r.kinds, r.next = chats, kinds, next
		r.wake(gtx)
		return
	}
	r.seen = nil
	r.doing = key
	result, invalidate := make(chan error, 1), a.window.Invalidate
	r.result = result
	go func() {
		defer invalidate()
		defer crash.Recover("auto read", func(e *crash.Panic) { result <- e })
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		result <- marker.ReadMarked(ctx, key.chat, key.kind)
	}()
}

// wake asks for a frame when there is something to read next. A frame drawn
// meanwhile forgets what the one before asked for: each asks again.
func (r *autoRead) wake(gtx layout.Context) {
	if !r.next.IsZero() {
		gtx.Execute(op.InvalidateCmd{At: r.next})
	}
}

// choose is what to read of chats: of what may be read now, what was longest
// ago. With nothing, next is when there is something, zero for not.
func (r *autoRead) choose(now time.Time, chats []model.Chat, kinds preferences.AutoRead) (key autoReadKey, next time.Time, found bool) {
	var oldest time.Time
	for i := range chats {
		for _, kind := range [...]model.UnreadMark{model.UnreadMentions, model.UnreadReactions} {
			if chats[i].Marks(kind) == 0 || kind == model.UnreadMentions && !kinds.Mentions || kind == model.UnreadReactions && !kinds.Reactions {
				continue
			}
			one := autoReadKey{chats[i].ID, kind}
			was := r.chats[one]
			switch {
			case now.Before(was.next):
				if next.IsZero() || was.next.Before(next) {
					next = was.next
				}
			case !found || was.at.Before(oldest):
				key, oldest, found = one, was.at, true
			}
		}
	}
	return key, next, found
}

// finished notes how the read of r.doing ended.
func (r *autoRead) finished(now time.Time, err error) {
	if r.chats == nil {
		r.chats = map[autoReadKey]autoReadChat{}
	}
	c := r.chats[r.doing]
	c.at = now
	if err == nil {
		c.failed, c.next = 0, now.Add(autoReadPace)
	} else {
		c.next = now.Add(min(autoReadRetry<<min(c.failed, 8), autoReadRetryMax))
		c.failed++
		r.paused = now.Add(autoReadRetry)
	}
	r.chats[r.doing] = c
}

// updateAutoRead follows the setting, which another window may have changed,
// and Ghost Mode, which takes the boxes out of use and leaves what they say.
func (p *settingsPage) updateAutoRead(gtx layout.Context) {
	if p.autoRead == nil {
		return
	}
	r := p.autoRead()
	var want []string
	if r.Mentions {
		want = append(want, "mentions")
	}
	if r.Reactions {
		want = append(want, "reactions")
	}
	if !slices.Equal(want, p.autoReadBoxes.GetValues()) {
		p.autoReadBoxes.SetValues(want)
	}
	if p.autoReadBlocked() {
		p.autoReadBoxes.Disable()
	} else {
		p.autoReadBoxes.Enable()
	}
	p.autoReadBoxes.Update(gtx)
}

// layoutAutoRead draws the card of what is marked read by itself.
func (p *settingsPage) layoutAutoRead(gtx layout.Context, l localization.Catalog) layout.Dimensions {
	return settingsChoiceCard(gtx, p.cardHeight("choice-auto-read"), l.T("settings.auto_read"), l.T("settings.auto_read_hint"), func(gtx layout.Context) layout.Dimensions {
		boxes := layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return p.autoReadBoxes.Layout(gtx, map[string]string{"mentions": l.T("settings.auto_read_mentions"), "reactions": l.T("settings.auto_read_reactions")})
		})
		if !p.autoReadBlocked() {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx, boxes)
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, boxes, vspace(4), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return label(gtx, l.T("settings.auto_read_blocked"), token.TypestyleBodyMedium, scheme(gtx).Primary.Color, 0)
		}))
	})
}
