// SPDX-License-Identifier: Unlicense OR MIT

package tgcall

import (
	"math/rand/v2"
	"strings"
)

// The payload types and the header extensions the client offers, by the
// numbers tgcalls gives them.
const (
	payloadOpus = 111
	payloadVP8  = 100
	payloadRTX  = 101

	extensionTime      = 2
	extensionTransport = 3
	extensionRotation  = 13

	uriTime      = "http://www.webrtc.org/experiments/rtp-hdrext/abs-send-time"
	uriTransport = "http://www.ietf.org/id/draft-holmer-rmcat-transport-wide-cc-extensions-01"
	uriRotation  = "urn:3gpp:video-orientation"
)

// media is one stream of a side.
type media struct {
	video bool
	ssrc  uint32
	// rtx is the SSRC of what is sent again, 0 for none.
	rtx uint32
	// payload is the codec's payload type, Opus or VP8, and again that of
	// what is sent again.
	payload, again uint8
}

// negotiation agrees on the streams of both sides. Each side offers what it
// sends, and the other answers what of it it takes (tgcalls'
// ContentNegotiationContext).
type negotiation struct {
	outgoing bool
	// audio and video are the streams of this side; the video is offered
	// from when it is wanted.
	audio, video media
	wantVideo    bool

	needed  bool
	pending id // the exchange of the offer not answered yet

	// sends are the streams the other side takes, and takes those of its
	// taken here.
	sends, takes []media
}

func newNegotiation(outgoing bool) *negotiation {
	ssrc := func() uint32 { return rand.Uint32N(1<<31-2) + 1 }
	return &negotiation{
		outgoing: outgoing, needed: true,
		audio: media{ssrc: ssrc(), payload: payloadOpus},
		video: media{video: true, ssrc: ssrc(), rtx: ssrc(), payload: payloadVP8, again: payloadRTX},
	}
}

// offer is what to offer now, or nil.
func (n *negotiation) offer() *channels {
	if !n.needed || n.pending != 0 {
		return nil
	}
	n.needed = false
	n.pending = id(rand.Uint32N(1<<31-2) + 1)
	offer := &channels{Exchange: n.pending, Contents: []content{describe(n.audio)}}
	if n.wantVideo {
		offer.Contents = append(offer.Contents, describe(n.video))
	}
	return offer
}

// setVideo offers the video, or takes the offer back.
func (n *negotiation) setVideo(on bool) {
	if n.wantVideo != on {
		n.wantVideo, n.needed = on, true
	}
}

// receive takes the other side's offer, for which it returns the answer, or
// its answer.
func (n *negotiation) receive(m *channels) *channels {
	if n.pending != 0 && m.Exchange == n.pending {
		n.pending = 0
		n.sends = nil
		for _, c := range m.Contents {
			for _, own := range []media{n.audio, n.video} {
				if uint32(c.SSRC) == own.ssrc && (!own.video || n.wantVideo) {
					n.sends = append(n.sends, own)
				}
			}
		}
		return nil
	}
	if n.pending != 0 {
		// Both offered at once: the caller's offer goes first.
		if n.outgoing {
			return nil
		}
		n.pending, n.needed = 0, true
	}
	answer := &channels{Exchange: m.Exchange, Contents: []content{}}
	n.takes = nil
	for _, c := range m.Contents {
		took, ok := take(c)
		if !ok {
			continue
		}
		n.takes = append(n.takes, took)
		reply := describe(took)
		reply.Groups = c.Groups
		reply.PayloadTypes = pick(c.PayloadTypes, took.payload)
		reply.Extensions = known(c.Extensions, reply.Extensions)
		answer.Contents = append(answer.Contents, reply)
	}
	return answer
}

// take is the stream c offers, if it has a codec the client has.
func take(c content) (media, bool) {
	m := media{video: c.Type == "video", ssrc: uint32(c.SSRC)}
	if m.ssrc == 0 || !m.video && c.Type != "audio" {
		return m, false
	}
	name := "opus"
	if m.video {
		name = "VP8"
	}
	for _, p := range c.PayloadTypes {
		if strings.EqualFold(p.Name, name) && p.ID > 0 && p.ID < 128 {
			m.payload = uint8(p.ID)
			break
		}
	}
	for _, p := range c.PayloadTypes {
		if m.video && strings.EqualFold(p.Name, "rtx") && p.Parameters["apt"] == decimal(m.payload) && p.ID > 0 && p.ID < 128 {
			m.again = uint8(p.ID)
		}
	}
	for _, g := range c.Groups {
		if g.Semantics == "FID" && len(g.SSRCs) == 2 && uint32(g.SSRCs[0]) == m.ssrc {
			m.rtx = uint32(g.SSRCs[1])
		}
	}
	if m.again == 0 {
		m.rtx = 0
	}
	return m, m.payload != 0
}

// pick are of the payload types offered the codec chosen and what sends it
// again.
func pick(offered []payloadType, payload uint8) []payloadType {
	var out []payloadType
	for _, p := range offered {
		if p.ID == int(payload) || strings.EqualFold(p.Name, "rtx") && p.Parameters["apt"] == decimal(payload) {
			out = append(out, p)
		}
	}
	return out
}

// known are the extensions offered that the client has, by its own numbers,
// which every client of Telegram gives them.
func known(offered, own []extension) []extension {
	out := []extension{}
	for _, e := range offered {
		for _, o := range own {
			if e == o {
				out = append(out, e)
			}
		}
	}
	return out
}

func describe(m media) content {
	extensions := []extension{{extensionTime, uriTime}, {extensionTransport, uriTransport}}
	if !m.video {
		return content{
			Type: "audio", SSRC: id(m.ssrc), Extensions: extensions,
			PayloadTypes: []payloadType{{
				ID: int(m.payload), Name: "opus", Clock: 48000, Channels: 2,
				Feedback:   []feedback{{Type: "transport-cc"}},
				Parameters: map[string]string{"minptime": "10", "useinbandfec": "1"},
			}},
		}
	}
	return content{
		Type: "video", SSRC: id(m.ssrc),
		Extensions: append(extensions, extension{extensionRotation, uriRotation}),
		Groups:     []ssrcGroup{{Semantics: "FID", SSRCs: []id{id(m.ssrc), id(m.rtx)}}},
		PayloadTypes: []payloadType{
			{
				ID: int(m.payload), Name: "VP8", Clock: 90000,
				Feedback: []feedback{
					{Type: "goog-remb"}, {Type: "transport-cc"}, {Type: "ccm", Subtype: "fir"},
					{Type: "nack"}, {Type: "nack", Subtype: "pli"},
				},
			},
			{ID: payloadRTX, Name: "rtx", Clock: 90000, Parameters: map[string]string{"apt": decimal(m.payload)}},
		},
	}
}

func decimal(v uint8) string {
	b, _ := id(v).MarshalJSON()
	return string(b[1 : len(b)-1])
}
