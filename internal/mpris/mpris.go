// SPDX-License-Identifier: Unlicense OR MIT

// Package mpris shows what the application plays to the desktop's media
// controls and lets them control it: an org.mpris.MediaPlayer2 player on the
// session bus, which KDE Plasma's media applet and lock screen, GNOME's
// shell, media keys and playerctl talk to. It is the Linux and FreeBSD
// counterpart of Windows' System Media Transport Controls and macOS's Now
// Playing, which are not implemented. The player knows nothing of what plays:
// it asks a Player for its State, and hands it the Commands the desktop
// sends. See docs/MPRIS.md.
package mpris

import (
	"errors"
	"time"
)

// ErrUnsupported is returned by Start where there is no MPRIS.
var ErrUnsupported = errors.New("mpris: not supported on this platform")

// Status is whether something plays.
type Status int

const (
	// None is nothing to show: the player leaves the bus, and the desktop's
	// controls forget it, as Telegram Desktop's do when its player stops.
	None Status = iota
	Playing
	Paused
	Stopped
)

// State is what plays, as the desktop is shown it.
type State struct {
	Status Status
	// Track tells the tracks apart: it changes when another starts, also
	// when the same one plays again after another. Zero is no track.
	Track uint64
	// Title, Artist and Album describe the track; empty ones are left out.
	Title, Artist, Album string
	// ArtURL is the URL of the track's picture, "" for none: a data: URL
	// or a file.
	ArtURL string
	// Length is how long the track is, zero when it is not known, and
	// Position how far it played.
	Length, Position time.Duration
	// Rate is how fast it plays, from MinRate to MaxRate; 1 is the speed
	// it was recorded at.
	Rate, MinRate, MaxRate float64
	// Volume is how loud it plays, from 0 to 1.
	Volume float64
	// CanNext and CanPrevious tell whether there is a track to go to;
	// CanSeek whether it can be moved through.
	CanNext, CanPrevious, CanSeek bool
	// Loop is what repeats, and Shuffle whether the tracks play in a
	// random order; CanOrder tells whether the desktop may change them.
	Loop     Loop
	Shuffle  bool
	CanOrder bool
}

// Loop is what repeats when a track ends.
type Loop int

const (
	LoopNone Loop = iota
	LoopTrack
	LoopPlaylist
)

// CommandKind is what the desktop asks.
type CommandKind int

const (
	Play CommandKind = iota + 1
	Pause
	PlayPause
	Stop
	Next
	Previous
	// SetPosition moves the track to Command.Position. The desktop's
	// relative Seek arrives as one, worked out from the State.
	SetPosition
	// SetRate makes it play Command.Value times as fast.
	SetRate
	// SetVolume makes it as loud as Command.Value, from 0 to 1.
	SetVolume
	// Raise shows the window of what plays.
	Raise
	// SetLoop makes Command.Loop repeat.
	SetLoop
	// SetShuffle shuffles the tracks, or plays them in order, as
	// Command.Shuffle says.
	SetShuffle
)

// Command is what the desktop asks of the track of the State last given.
type Command struct {
	Kind     CommandKind
	Position time.Duration
	Value    float64
	Loop     Loop
	Shuffle  bool
}

// Player is what plays. Both methods are called from the player's own
// goroutine, never from a window's, one at a time; they must not block on
// a window.
type Player interface {
	State() State
	Do(Command)
}

// Options describe the application to the desktop.
type Options struct {
	// Name is the end of the bus name, org.mpris.MediaPlayer2.Name; a
	// second instance of the application takes Name.instance<pid>.
	Name string
	// Identity is the application's name as people know it.
	Identity string
	// DesktopEntry is the name of the application's .desktop file, without
	// its extension.
	DesktopEntry string
	// CanRaise tells whether Raise can show a window, which a Wayland
	// compositor does not let an application do without being asked.
	CanRaise bool
}
