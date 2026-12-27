// SPDX-License-Identifier: Unlicense OR MIT

// Package terminal draws a full screen in a terminal and reads its keys: what
// the client in a terminal (cmd/cli) needs of one, on golang.org/x/sys
// alone. It speaks the sequences common to today's terminals (xterm, VTE,
// kitty, Windows Terminal, tmux), and looks no terminfo up.
package terminal

import (
	"errors"
	"io"
	"os"
	"sync"
	"time"

	"komarugram/internal/crash"
)

// ErrNotTerminal is returned by Open when the input or the output is a file
// or a pipe.
var ErrNotTerminal = errors.New("terminal: the input and the output must be a terminal")

// ErrUnsupported is returned by Open on a system this package has no raw
// mode of.
var ErrUnsupported = errors.New("terminal: not supported on this system")

// escapeDelay is how long a lone Escape waits for the rest of a sequence.
const escapeDelay = 40 * time.Millisecond

const (
	// The alternate screen, no wrapping at the right edge, pastes marked as
	// such, focus told, no cursor.
	enter = "\x1b[?1049h\x1b[?7l\x1b[?2004h\x1b[?1004h\x1b[?25l\x1b[2J"
	leave = "\x1b[0m\x1b[?25h\x1b[?1004l\x1b[?2004l\x1b[?7h\x1b[?1049l"
)

// Terminal is the terminal in raw mode.
type Terminal struct {
	in, out *os.File
	keys    chan Key
	resized chan struct{}
	done    chan struct{}
	restore func()
	close   sync.Once
}

// Open puts the terminal of in and out in raw mode, on its alternate screen.
// Close gives it back as it was.
func Open(in, out *os.File) (*Terminal, error) {
	restore, err := makeRaw(in, out)
	if err != nil {
		return nil, err
	}
	t := &Terminal{in: in, out: out, keys: make(chan Key, 64), resized: make(chan struct{}, 1), done: make(chan struct{}), restore: restore}
	io.WriteString(out, enter)
	go func() {
		defer crash.Recover("terminal input", nil)
		readKeys(in, t.keys, t.done)
	}()
	watchSize(t)
	return t, nil
}

// Close gives the terminal back.
func (t *Terminal) Close() {
	t.close.Do(func() {
		close(t.done)
		io.WriteString(t.out, leave)
		t.restore()
	})
}

// Write writes to the terminal.
func (t *Terminal) Write(b []byte) (int, error) { return t.out.Write(b) }

// Keys brings the keys pressed. It is closed when the terminal is gone.
func (t *Terminal) Keys() <-chan Key { return t.keys }

// Resized tells that the size may have changed.
func (t *Terminal) Resized() <-chan struct{} { return t.resized }

// Size is the terminal's width and height in cells, 80×24 when it does not
// tell.
func (t *Terminal) Size() (w, h int) {
	w, h, err := size(t.out)
	if err != nil || w <= 0 || h <= 0 {
		return 80, 24
	}
	return w, h
}

func (t *Terminal) tellResized() {
	select {
	case t.resized <- struct{}{}:
	default:
	}
}

// readKeys sends the keys read from in, and closes keys at its end.
func readKeys(in io.Reader, keys chan<- Key, done <-chan struct{}) {
	defer close(keys)
	chunks := make(chan []byte)
	go func() {
		defer crash.Recover("terminal input", nil)
		defer close(chunks)
		for {
			b := make([]byte, 4096)
			n, err := in.Read(b)
			if n > 0 {
				select {
				case chunks <- b[:n]:
				case <-done:
					return
				}
			}
			if err != nil {
				return
			}
		}
	}()
	var d Decoder
	send := func(decoded []Key) bool {
		for _, k := range decoded {
			select {
			case keys <- k:
			case <-done:
				return false
			}
		}
		return true
	}
	for {
		var late <-chan time.Time
		if d.Waiting() {
			late = time.After(escapeDelay)
		}
		select {
		case b, ok := <-chunks:
			if !ok {
				send(d.Flush())
				return
			}
			if !send(d.Feed(b)) {
				return
			}
		case <-late:
			if !send(d.Flush()) {
				return
			}
		case <-done:
			return
		}
	}
}
