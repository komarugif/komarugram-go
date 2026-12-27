// SPDX-License-Identifier: Unlicense OR MIT

package terminal

import (
	"os"
	"time"

	"golang.org/x/sys/windows"

	"komarugram/internal/crash"
)

// makeRaw has the console give each key as it is pressed, as the sequences
// of a terminal, and act on those written to it: Windows 10 and later.
func makeRaw(in, out *os.File) (restore func(), err error) {
	ih, oh := windows.Handle(in.Fd()), windows.Handle(out.Fd())
	var im, om uint32
	if windows.GetConsoleMode(ih, &im) != nil || windows.GetConsoleMode(oh, &om) != nil {
		return nil, ErrNotTerminal
	}
	raw := im &^ (windows.ENABLE_ECHO_INPUT | windows.ENABLE_LINE_INPUT | windows.ENABLE_PROCESSED_INPUT)
	if err := windows.SetConsoleMode(ih, raw|windows.ENABLE_VIRTUAL_TERMINAL_INPUT); err != nil {
		return nil, ErrUnsupported
	}
	if err := windows.SetConsoleMode(oh, om|windows.ENABLE_PROCESSED_OUTPUT|windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING); err != nil {
		windows.SetConsoleMode(ih, im)
		return nil, ErrUnsupported
	}
	return func() {
		windows.SetConsoleMode(ih, im)
		windows.SetConsoleMode(oh, om)
	}, nil
}

func size(out *os.File) (w, h int, err error) {
	var info windows.ConsoleScreenBufferInfo
	if err := windows.GetConsoleScreenBufferInfo(windows.Handle(out.Fd()), &info); err != nil {
		return 0, 0, err
	}
	return int(info.Window.Right-info.Window.Left) + 1, int(info.Window.Bottom-info.Window.Top) + 1, nil
}

// watchSize asks for the size: the console tells of a change among its
// input's records alone, which reading it as text leaves out.
func watchSize(t *Terminal) {
	go func() {
		defer crash.Recover("terminal size", nil)
		tick := time.NewTicker(500 * time.Millisecond)
		defer tick.Stop()
		w, h := t.Size()
		for {
			select {
			case <-tick.C:
				if nw, nh := t.Size(); nw != w || nh != h {
					w, h = nw, nh
					t.tellResized()
				}
			case <-t.done:
				return
			}
		}
	}()
}

// RedirectStderr has what the process writes to os.Stderr go to file, and
// returns what gives it back.
func RedirectStderr(file *os.File) (restore func(), err error) {
	kept := os.Stderr
	os.Stderr = file
	return func() { os.Stderr = kept }, nil
}
