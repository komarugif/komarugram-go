// SPDX-License-Identifier: Unlicense OR MIT

package ui

import "komarugram/internal/messenger/model"

type mediaLease struct {
	key     string
	release func()
}

func (l *mediaLease) drop() {
	if l.release != nil {
		l.release()
		*l = mediaLease{}
	}
}

func (a *App) trackMedia(activity *model.MediaActivity) {
	var current [3]model.Message
	if v := a.viewer; v != nil && v.open {
		v.mu.Lock()
		if i := v.currentIndex(v.items); i >= 0 && i < len(v.items) {
			current[0] = v.items[i]
		}
		v.mu.Unlock()
	}
	for i, p := range []*chatPage{a.history, a.comments} {
		if p != nil {
			if m, _, _, ok := p.audio.current(); ok {
				current[i+1] = m
			}
		}
	}
	for i, m := range current {
		key := ""
		if m.Media != nil {
			key = m.Media.ID
		}
		l := &a.mediaLeases[i]
		if l.key != key {
			l.drop()
			if key != "" {
				l.key, l.release = key, activity.Hold(key)
			}
		}
	}
	if rev := activity.Revision(); rev != a.mediaRevision {
		a.images.Release()
		a.effects = effects{}
		a.mediaRevision = rev
	}
}
