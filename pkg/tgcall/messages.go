// SPDX-License-Identifier: Unlicense OR MIT

package tgcall

import (
	"encoding/json"
	"fmt"
	"strconv"
)

// The messages of signaling, in JSON, as tgcalls' v2/Signaling.cpp reads and
// writes them. It takes no message with a field missing that it expects, so
// none of theirs is left out here.

type message struct {
	Type string `json:"@type"`

	*setup
	*candidates
	*channels
	*MediaState
}

const (
	typeSetup      = "InitialSetup"
	typeCandidates = "Candidates"
	typeChannels   = "NegotiateChannels"
	typeMedia      = "MediaState"
)

// setup is how to reach a side: its ICE credentials and the fingerprint of
// its DTLS certificate.
type setup struct {
	Ufrag        string          `json:"ufrag"`
	Pwd          string          `json:"pwd"`
	Renomination bool            `json:"renomination"`
	Fingerprints []fingerprintOf `json:"fingerprints"`
}

type fingerprintOf struct {
	Hash        string `json:"hash"`
	Setup       string `json:"setup"`
	Fingerprint string `json:"fingerprint"`
}

type candidates struct {
	Candidates []candidate `json:"candidates"`
}

type candidate struct {
	SDP string `json:"sdpString"`
}

// channels offer the media a side sends, or answer what of it is taken: an
// answer has the exchange and the SSRCs of its offer.
type channels struct {
	Exchange id        `json:"exchangeId"`
	Contents []content `json:"contents"`
}

type content struct {
	Type         string        `json:"type"`
	SSRC         id            `json:"ssrc"`
	Groups       []ssrcGroup   `json:"ssrcGroups,omitempty"`
	PayloadTypes []payloadType `json:"payloadTypes,omitempty"`
	Extensions   []extension   `json:"rtpExtensions"`
}

type ssrcGroup struct {
	Semantics string `json:"semantics"`
	SSRCs     []id   `json:"ssrcs"`
}

type payloadType struct {
	ID         int               `json:"id"`
	Name       string            `json:"name"`
	Clock      int               `json:"clockrate"`
	Channels   int               `json:"channels"`
	Feedback   []feedback        `json:"feedbackTypes,omitempty"`
	Parameters map[string]string `json:"parameters,omitempty"`
}

type feedback struct {
	Type    string `json:"type"`
	Subtype string `json:"subtype"`
}

type extension struct {
	ID  int    `json:"id"`
	URI string `json:"uri"`
}

// VideoState is what a side does with its camera or its screen.
type VideoState string

const (
	VideoOff    VideoState = "inactive"
	VideoPaused VideoState = "suspended"
	VideoOn     VideoState = "active"
)

// MediaState is what a side tells of its microphone and its camera.
type MediaState struct {
	Muted      bool       `json:"muted"`
	LowBattery bool       `json:"lowBattery"`
	Video      VideoState `json:"videoState"`
	// Rotation is by how many degrees the picture is to be turned.
	Rotation int        `json:"videoRotation"`
	Screen   VideoState `json:"screencastState"`
}

// id is an unsigned number written as a string; tgcalls takes a number for
// some of them as well.
type id uint32

func (v id) MarshalJSON() ([]byte, error) {
	return []byte(`"` + strconv.FormatUint(uint64(v), 10) + `"`), nil
}

func (v *id) UnmarshalJSON(data []byte) error {
	if n := len(data); n >= 2 && data[0] == '"' {
		data = data[1 : n-1]
	}
	n, err := strconv.ParseUint(string(data), 10, 32)
	*v = id(n)
	return err
}

// parse reads a message, and returns nil for one of a type not known.
func parse(data []byte) (any, error) {
	var kind struct {
		Type string `json:"@type"`
	}
	if err := json.Unmarshal(data, &kind); err != nil {
		return nil, fmt.Errorf("%w: %w", errSignal, err)
	}
	var m any
	switch kind.Type {
	case typeSetup:
		m = new(setup)
	case typeCandidates:
		m = new(candidates)
	case typeChannels:
		m = new(channels)
	case typeMedia:
		m = new(MediaState)
	default:
		return nil, nil
	}
	if err := json.Unmarshal(data, m); err != nil {
		return nil, fmt.Errorf("%w: %w", errSignal, err)
	}
	return m, nil
}

// encode writes a message.
func encode(m any) []byte {
	var out message
	switch m := m.(type) {
	case *setup:
		out = message{Type: typeSetup, setup: m}
	case *candidates:
		out = message{Type: typeCandidates, candidates: m}
	case *channels:
		out = message{Type: typeChannels, channels: m}
	case *MediaState:
		out = message{Type: typeMedia, MediaState: m}
	}
	data, err := json.Marshal(out)
	if err != nil {
		panic(err) // they are plain
	}
	return data
}
