// SPDX-License-Identifier: Unlicense OR MIT

//go:build linux || darwin || freebsd || netbsd || openbsd || dragonfly

package terminal

import (
	"os"
	"os/signal"

	"golang.org/x/sys/unix"

	"komarugram/internal/crash"
)

// makeRaw has the terminal give each key as it is pressed, unechoed, and
// make no signals of Ctrl+C and Ctrl+Z.
func makeRaw(in, out *os.File) (restore func(), err error) {
	if _, err := unix.IoctlGetTermios(int(out.Fd()), getTermios); err != nil {
		return nil, ErrNotTerminal
	}
	fd := int(in.Fd())
	old, err := unix.IoctlGetTermios(fd, getTermios)
	if err != nil {
		return nil, ErrNotTerminal
	}
	raw := *old
	raw.Iflag &^= unix.IGNBRK | unix.BRKINT | unix.PARMRK | unix.ISTRIP | unix.INLCR | unix.IGNCR | unix.ICRNL | unix.IXON
	raw.Oflag &^= unix.OPOST
	raw.Lflag &^= unix.ECHO | unix.ECHONL | unix.ICANON | unix.ISIG | unix.IEXTEN
	raw.Cflag &^= unix.CSIZE | unix.PARENB
	raw.Cflag |= unix.CS8
	raw.Cc[unix.VMIN], raw.Cc[unix.VTIME] = 1, 0
	if err := unix.IoctlSetTermios(fd, setTermios, &raw); err != nil {
		return nil, err
	}
	return func() { unix.IoctlSetTermios(fd, setTermios, old) }, nil
}

func size(out *os.File) (w, h int, err error) {
	ws, err := unix.IoctlGetWinsize(int(out.Fd()), unix.TIOCGWINSZ)
	if err != nil {
		return 0, 0, err
	}
	return int(ws.Col), int(ws.Row), nil
}

func watchSize(t *Terminal) {
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, unix.SIGWINCH)
	go func() {
		defer crash.Recover("terminal size", nil)
		defer signal.Stop(signals)
		for {
			select {
			case <-signals:
				t.tellResized()
			case <-t.done:
				return
			}
		}
	}()
}

// RedirectStderr has what the process writes to the standard error, C
// libraries too, go to file, and returns what gives it back: written to the
// terminal, it would come over the screen.
func RedirectStderr(file *os.File) (restore func(), err error) {
	kept, err := unix.Dup(unix.Stderr)
	if err != nil {
		return nil, err
	}
	unix.CloseOnExec(kept)
	if err := unix.Dup2(int(file.Fd()), unix.Stderr); err != nil {
		unix.Close(kept)
		return nil, err
	}
	return func() {
		unix.Dup2(kept, unix.Stderr)
		unix.Close(kept)
	}, nil
}
