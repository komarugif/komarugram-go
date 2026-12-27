// SPDX-License-Identifier: Unlicense OR MIT

package tgcall

// Versions are the versions of tgcalls to offer, the best first.
var Versions = []string{"9.0.0", "8.0.0"}

// MinLayer and MaxLayer are of an older protocol, and the same everywhere.
const (
	MinLayer = 65
	MaxLayer = 92
)

// Server is one the call may go through.
type Server struct {
	// ID is a reflector's number in the call: its place, from 1, among the
	// identifiers of all in order. Other servers have 0.
	ID   uint8
	Host string
	Port int
	// Tag is a reflector's, of 16 bytes.
	Tag []byte
	// STUN and TURN are what a server that is no reflector does, and
	// Username and Password are for its TURN.
	STUN, TURN         bool
	Username, Password string
}

// State is how the connection is.
type State int

const (
	Connecting State = iota
	Connected
	// Lost is a connection that may come back.
	Lost
	Failed
)
