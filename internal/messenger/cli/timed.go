// SPDX-License-Identifier: Unlicense OR MIT

package cli

import (
	"strings"
	"time"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/secretview"
	"komarugram/internal/terminal"
)

// Some attachments go a while after they are opened, or once they are closed:
// in secret chats, and those sent so in ordinary ones. They stay covered in the
// history, open one by one, and the time they have left shows on them. Nothing of
// one is kept after.

// isTimed reports whether m has media that are opened for a while.
func isTimed(m model.Message) bool {
	return m.TimedMedia() || m.MediaSpoiler && model.IsSecretDialog(m.Key.ChatID)
}

// timerText is how long the media of m are there once opened, or still are, "" for
// good.
func (a *App) timerText(m model.Message, l localization.Catalog) string {
	if a.chat == nil || m.Media == nil {
		return ""
	}
	if p := a.chat.private; p != nil {
		raw, ok := p.message(m.Key.MessageID)
		if !ok || !raw.TimedMedia() || raw.Expires == 0 {
			// How long it will be there is told after the message.
			return ""
		}
		return "◷ " + a.countdown(time.Unix(raw.Expires, 0), l)
	}
	if m.MediaTTL <= 0 || m.Deleted {
		return ""
	}
	if s, ok := storeAs[model.MediaTimers](a); ok {
		if until, active := s.MediaDeadline(m.Key); active && !until.IsZero() {
			return "◷ " + a.countdown(until, l)
		}
	}
	return "◷ " + secretview.MediaDuration(l, m.MediaTTL)
}

// countdown is the time left to until, and has a frame follow as it changes.
func (a *App) countdown(until time.Time, l localization.Catalog) string {
	left := max(until.Sub(a.Now()), 0)
	if day := 24 * time.Hour; left > day {
		return l.Count("duration.days", int((left+day-1)/day), nil)
	}
	a.counting = true
	return playLength((left + time.Second - 1).Truncate(time.Second))
}

// openTimed opens the media of m, which isTimed.
func (a *App) openTimed(m model.Message) {
	if a.chat.private != nil {
		a.openPrivate(m)
		return
	}
	a.showTimed(m)
}

// showTimed shows them alone. The store is told of an ordinary chat's as it is
// seen; the viewer tells of what it shows itself.
func (a *App) showTimed(m model.Message) {
	l := a.catalog()
	picture := m.Kind == model.MessagePhoto || a.plays(m)
	switch {
	case picture && (a.View == nil || !a.Preferences.Global().Terminal.PicturesInWindow):
		if _, ok := still(m, 1, 1); ok || a.plays(m) {
			a.shown = &shownPicture{chat: a.chat.chat.ID, items: []model.Message{m}, timed: true}
			return
		}
		a.tell(l.T("cli.picture_none"))
	case a.playsOutside(m):
		a.tell(l.T("secret_chat.internal_player"))
	default:
		a.openWindow(m, []model.Message{m})
	}
}

// seeTimed starts the time of the picture open over the chat, which a frame
// shows, and closes it once that is out.
func (a *App) seeTimed(s *shownPicture) {
	m := s.message()
	if a.chat.private != nil {
		if raw, ok := a.chat.private.message(m.Key.MessageID); ok && raw.Expires > 0 {
			s.until = time.Unix(raw.Expires, 0)
		}
	} else if timers, ok := storeAs[model.MediaTimers](a); ok && m.TimedMedia() && !s.seen {
		if s.until, ok = timers.OpenTimedMedia(m); !ok {
			a.tell(a.catalog().Format("cli.picture_failed", map[string]string{"error": errMediaGone.Error()}))
			a.later(func() { a.closeShown(s) })
			return
		}
	}
	s.seen = true
	if !s.until.IsZero() && !a.Now().Before(s.until) {
		a.later(func() { a.closeShown(s) })
	}
}

func (a *App) closeShown(s *shownPicture) {
	if a.shown == s {
		a.closePicture()
		a.setFocus()
	}
}

// forgetTimed is told that the picture open over the chat closes.
func (a *App) forgetTimed(s *shownPicture) {
	if !s.timed {
		return
	}
	m := s.message()
	if timers, ok := storeAs[model.MediaTimers](a); ok && s.seen && m.TimedMedia() {
		timers.CloseTimedMedia(m.Key)
	}
	a.pictures.dropMedia(m)
}

// dropMedia lets go of the pictures of m, in all their sizes.
func (p *pictures) dropMedia(m model.Message) {
	if m.Media == nil {
		return
	}
	of := map[string]bool{}
	var add func(*model.MessageMedia)
	add = func(media *model.MessageMedia) {
		if media == nil {
			return
		}
		of[media.ID] = true
		for i := range media.Variants {
			add(&media.Variants[i])
		}
		add(media.Thumbnail)
	}
	add(m.Media)
	for key := range p.kept {
		if of[strings.TrimSuffix(key.media, "/moving")] {
			p.drop(key)
		}
	}
}

// dropPrivate lets go of those of secret chats.
func (p *pictures) dropPrivate() {
	for key, one := range p.kept {
		if one.private {
			p.drop(key)
		}
	}
}

// timerTitle is the time left of the picture open over the chat.
func (a *App) timerTitle(s *shownPicture, l localization.Catalog) string {
	switch {
	case !s.timed:
		return ""
	case !s.until.IsZero():
		return " · ◷ " + a.countdown(s.until, l)
	}
	return " · " + terminal.CleanLine(a.timerText(s.message(), l))
}
