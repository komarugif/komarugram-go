// SPDX-License-Identifier: Unlicense OR MIT

// Command uinput-pointer moves the pointer to points of the screen and
// clicks there, for live checks of the client under a Wayland compositor,
// where no program may warp the pointer: it makes a mouse of absolute
// position through /dev/uinput, which the compositor takes for a real one,
// carries out the actions given, and takes the mouse away. It is the
// user's own pointer that moves.
//
//	go run ./cmd/uinput-pointer move 600 400 click
//	go run ./cmd/uinput-pointer -origin 360,87 move 250 258 click sleep 300 wheel -3
//
// The actions, in order:
//
//	move X Y        the pointer to X, Y at once
//	glide X Y MS    the pointer to X, Y over MS milliseconds, step by step
//	click [BUTTON]  a press and a release; BUTTON is left (the default),
//	                right or middle
//	down [BUTTON]   a press, held until up: down, glide, up drags
//	up [BUTTON]     the release
//	wheel N         N notches of the wheel, up for N > 0, down for N < 0
//	sleep MS        a wait
//
// Points are the screen's, in its logical pixels, plus -origin: the
// client's origin on the screen, for points of the client's own. The
// screen's size is -size, or the box around the outputs `kscreen-doctor -o`
// tells of (KDE Plasma). The compositor misses what the mouse does while
// it adds it: it waits -settle before the first action (KWin took nothing
// sent at once, and all of it after 100 ms).
//
// It needs write access to /dev/uinput (getfacl /dev/uinput), and Linux.
// Checked on KDE Plasma 6.8 under Wayland, with one output.
package main

import (
	"flag"
	"fmt"
	"os"
	"time"
)

// action is one of the actions given on the command line.
type action struct {
	name string
	args []int
	// button is click's, down's and up's.
	button string
}

// arity is how many numbers each action takes.
var arity = map[string]int{"move": 2, "glide": 3, "click": 0, "down": 0, "up": 0, "wheel": 1, "sleep": 1}

func main() {
	size := flag.String("size", "", "the screen's size, WIDTHxHEIGHT; by default from kscreen-doctor -o")
	origin := flag.String("origin", "0,0", "X,Y added to every point: the client's origin on the screen")
	settle := flag.Duration("settle", 500*time.Millisecond, "the wait for the compositor to add the mouse")
	flag.Usage = func() {
		fmt.Fprintln(flag.CommandLine.Output(), "usage: uinput-pointer [flags] action...\n\nactions: move X Y, glide X Y MS, click [left|right|middle], down [BUTTON], up [BUTTON], wheel N, sleep MS\n\nflags:")
		flag.PrintDefaults()
	}
	flag.Parse()
	actions, err := parse(flag.Args())
	if err != nil {
		fmt.Fprintln(os.Stderr, "uinput-pointer:", err)
		flag.Usage()
		os.Exit(2)
	}
	var ox, oy int
	if _, err := fmt.Sscanf(*origin, "%d,%d", &ox, &oy); err != nil {
		fmt.Fprintln(os.Stderr, "uinput-pointer: -origin is X,Y:", err)
		os.Exit(2)
	}
	if err := run(*size, ox, oy, *settle, actions); err != nil {
		fmt.Fprintln(os.Stderr, "uinput-pointer:", err)
		os.Exit(1)
	}
}

// parse reads the actions.
func parse(words []string) ([]action, error) {
	if len(words) == 0 {
		return nil, fmt.Errorf("no action")
	}
	var actions []action
	for i := 0; i < len(words); {
		a := action{name: words[i]}
		n, ok := arity[a.name]
		if !ok {
			return nil, fmt.Errorf("unknown action %q", a.name)
		}
		i++
		for range n {
			if i >= len(words) {
				return nil, fmt.Errorf("%s takes %d numbers", a.name, n)
			}
			var v int
			if _, err := fmt.Sscanf(words[i], "%d", &v); err != nil {
				return nil, fmt.Errorf("%s: %q is not a number", a.name, words[i])
			}
			a.args = append(a.args, v)
			i++
		}
		switch a.name {
		case "click", "down", "up":
			a.button = "left"
			if i < len(words) {
				switch words[i] {
				case "left", "right", "middle":
					a.button = words[i]
					i++
				}
			}
		case "glide", "sleep":
			if a.args[len(a.args)-1] < 0 {
				return nil, fmt.Errorf("%s: a negative time", a.name)
			}
		}
		actions = append(actions, a)
	}
	return actions, nil
}
