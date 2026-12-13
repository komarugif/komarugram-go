// SPDX-License-Identifier: Unlicense OR MIT

package ui

// The order music plays in, repeat and shuffle, belongs to the player, not
// to one queue: as Telegram Desktop keeps playerRepeatMode and
// playerOrderMode in its settings, the choice is saved, every queue takes
// it, and the music window, the bar over the chats and the desktop's media
// controls change the same one.

// repeatName is a repeat mode as the settings keep it.
func repeatName(r musicRepeat) string {
	switch r {
	case repeatAll:
		return "all"
	case repeatOne:
		return "one"
	}
	return ""
}

// repeatOf is the repeat mode the settings name.
func repeatOf(name string) musicRepeat {
	switch name {
	case "all":
		return repeatAll
	case "one":
		return repeatOne
	}
	return repeatOff
}

// order is the order music plays in.
func (v *audioPlayer) order() (musicRepeat, bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.repeat, v.shuffle
}

// setOrder takes the order the settings keep, saving nothing.
func (v *audioPlayer) setOrder(repeat musicRepeat, shuffle bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.repeat == repeat && v.shuffle == shuffle {
		return
	}
	v.repeat, v.shuffle = repeat, shuffle
	v.applyOrderLocked()
	v.notifyMusicWindowLocked()
}

// chooseOrder makes music play in the order given, from the next track on,
// and keeps the choice.
func (v *audioPlayer) chooseOrder(repeat musicRepeat, shuffle bool) {
	save := func() func(musicRepeat, bool) {
		v.mu.Lock()
		defer v.mu.Unlock()
		if v.repeat == repeat && v.shuffle == shuffle {
			return nil
		}
		v.repeat, v.shuffle = repeat, shuffle
		v.applyOrderLocked()
		v.notifyMusicWindowLocked()
		return v.saveOrder
	}()
	if save != nil {
		save(repeat, shuffle)
	}
	v.redraw(nil)
}

// toggleShuffle shuffles music, or plays it in order again.
func (v *audioPlayer) toggleShuffle() {
	repeat, shuffle := v.order()
	v.chooseOrder(repeat, !shuffle)
}

// cycleRepeat goes to the repeat mode after the one chosen: off, the
// queue, the track, as the music window's button does.
func (v *audioPlayer) cycleRepeat() {
	repeat, shuffle := v.order()
	v.chooseOrder((repeat+1)%3, shuffle)
}

// applyOrderLocked gives the queue that plays the order chosen: a shuffle
// turned on starts a bag of the tracks still to play, and one turned off
// forgets where it went.
func (v *audioPlayer) applyOrderLocked() {
	q := v.music
	if q == nil {
		return
	}
	q.repeat = v.repeat
	if q.shuffle != v.shuffle {
		q.shuffle = v.shuffle
		q.back, q.forward, q.remaining = nil, nil, nil
		if q.shuffle {
			q.fillBag(v.key, false)
		}
	}
}
