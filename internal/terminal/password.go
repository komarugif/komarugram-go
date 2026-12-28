// SPDX-License-Identifier: Unlicense OR MIT

package terminal

import (
	"errors"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	xterm "golang.org/x/term"
)

// ErrNoTerminal is what ReadPassword returns when the standard input is not a
// terminal.
var ErrNoTerminal = errors.New("terminal: the standard input is not one")

// ReadPassword asks for a line with prompt, outside of a Screen, and does not
// show it as it is written. The standard output stays free for what the
// program prints.
func ReadPassword(prompt string) (string, error) {
	fd := int(os.Stdin.Fd())
	state, err := xterm.GetState(fd)
	if err != nil {
		return "", ErrNoTerminal
	}
	// Interrupted, the program would leave a terminal that shows nothing of
	// what is written.
	interrupted, done := make(chan os.Signal, 1), make(chan struct{})
	signal.Notify(interrupted, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	go func() {
		select {
		case <-interrupted:
			xterm.Restore(fd, state)
			fmt.Fprintln(os.Stderr)
			os.Exit(1)
		case <-done:
		}
	}()
	defer close(done)
	defer signal.Stop(interrupted)
	fmt.Fprint(os.Stderr, prompt)
	password, err := xterm.ReadPassword(fd)
	fmt.Fprintln(os.Stderr)
	return string(password), err
}
