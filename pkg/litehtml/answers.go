// SPDX-License-Identifier: Unlicense OR MIT

package litehtml

import (
	"encoding/json"
	"fmt"
	"math"
)

// Message is one renderer → host message of widget-sandbox's protocol
// (docs/protocol.md). The renderer answers a query with a "result", sends
// the widget its "event"s, the host its "size", and the arbiter's "gesture"
// and "bubble"; "resize", "violation", "paint" and "limit" besides.
//
// Raw is the message as it came, a JSON object of at most Limits.Output
// bytes whose type is Type: what goes on to the widget's script goes as
// Raw, and is as untrusted there as anything the script sees. What the host
// acts on itself is read here, and checked.
type Message struct {
	Type string
	Raw  json.RawMessage
	// Size is a "size" message's.
	Size *Size
	// Gesture is a "gesture" message's: what the widget claims of a press.
	Gesture *Gesture
	// Bubble is a "bubble" message's: what the bubble does with a press the
	// widget did not keep.
	Bubble *Bubble
	// Limit is a "limit" message's: a paint limit passed, which stops the widget.
	Limit *Limit
	// Detail is a "violation" message's.
	Detail string
}

// Size is the size of a widget's document, in CSS px.
type Size struct {
	// Width and Height are the document's.
	Width, Height float64
	// InnerWidth and InnerHeight are the viewport's, the height being what
	// the document converged to.
	InnerWidth, InnerHeight float64
	DPR                     float64
}

// Gesture is what a widget claims of a press, by the gesture policy
// (widget-sandbox's WidgetGestureClaim): horizontal drags (X), holds and a
// mouse's right click (Hold). Y, and Wants with it, is false since the
// policy's v0.1.3: vertical drags are the chat's.
type Gesture struct {
	Wants bool `json:"wants"`
	X     bool `json:"x"`
	Y     bool `json:"y"`
	Hold  bool `json:"hold"`
}

// Bubble is a press the bubble takes from the widget.
type Bubble struct {
	Action  string  `json:"action"`
	Gesture string  `json:"gesture"`
	X       float64 `json:"x"`
	Y       float64 `json:"y"`
	Edge    bool    `json:"edge"`
}

// Limit is the paint limit a widget passed: "paint-limit" with the heavy
// boxes counted, or "backdrop-limit" with those with a backdrop filter.
type Limit struct {
	Code  string `json:"code"`
	Count int    `json:"count"`
}

// maxWord bounds a type, a code or a policy's word in a message.
const maxWord = 64

// maxDetail bounds a violation's detail.
const maxDetail = 1024

// decodeMessages reads an answer of renderer → host messages.
func decodeMessages(data []byte) ([]Message, error) {
	var raw []json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("messages: %w", err)
	}
	out := make([]Message, 0, len(raw))
	for _, r := range raw {
		m, err := decodeMessage(r)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, nil
}

func decodeMessage(raw json.RawMessage) (Message, error) {
	var head struct {
		Type   *string `json:"type"`
		Detail string  `json:"detail"`
	}
	if err := json.Unmarshal(raw, &head); err != nil || head.Type == nil || len(*head.Type) == 0 || len(*head.Type) > maxWord {
		return Message{}, fmt.Errorf("a message without its type: %.64s", raw)
	}
	m := Message{Type: *head.Type, Raw: raw}
	bad := func(err error) (Message, error) {
		return Message{}, fmt.Errorf("a %q message: %w", m.Type, err)
	}
	switch m.Type {
	case "size":
		var s struct {
			Width, Height, InnerWidth, InnerHeight, DPR *float64
		}
		if err := json.Unmarshal(raw, &s); err != nil {
			return bad(err)
		}
		for _, v := range []*float64{s.Width, s.Height, s.InnerWidth, s.InnerHeight} {
			if v == nil || !(*v >= 0 && *v <= MaxCoord) {
				return bad(fmt.Errorf("a size out of range"))
			}
		}
		if s.DPR == nil || !(*s.DPR > 0 && *s.DPR <= 16) {
			return bad(fmt.Errorf("a pixel ratio out of range"))
		}
		m.Size = &Size{Width: *s.Width, Height: *s.Height, InnerWidth: *s.InnerWidth, InnerHeight: *s.InnerHeight, DPR: *s.DPR}
	case "gesture":
		var g Gesture
		if err := json.Unmarshal(raw, &g); err != nil {
			return bad(err)
		}
		m.Gesture = &g
	case "bubble":
		var b Bubble
		if err := json.Unmarshal(raw, &b); err != nil {
			return bad(err)
		}
		if !word(b.Action) || !word(b.Gesture) || !(math.Abs(b.X) <= MaxCoord && math.Abs(b.Y) <= MaxCoord) {
			return bad(fmt.Errorf("a press out of range"))
		}
		m.Bubble = &b
	case "limit":
		var l Limit
		if err := json.Unmarshal(raw, &l); err != nil {
			return bad(err)
		}
		if l.Code != "paint-limit" && l.Code != "backdrop-limit" || l.Count < 0 || l.Count > MaxCommands {
			return bad(fmt.Errorf("a limit %q of %d", l.Code, l.Count))
		}
		m.Limit = &l
	case "violation":
		if len(head.Detail) > maxDetail {
			head.Detail = head.Detail[:maxDetail]
		}
		m.Detail = head.Detail
	}
	return m, nil
}

// word is a word of the gesture policy's, or empty.
func word(s string) bool {
	if len(s) > maxWord {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

// Composition is the layers above the last display list, bottom first,
// which a compositor moves on its own (twidget's core/src/compositor.h).
type Composition struct {
	// Version changes whenever anything of the layers does.
	Version uint64
	Layers  []Layer
}

// Layer is an element whose animations move it by transform and opacity
// alone.
type Layer struct {
	// ID is the widget's node.
	ID int64
	// Bounds is what the layer's content covers, in document coordinates.
	Bounds Rect
	// ContentVersion is the same while the content paints the same.
	ContentVersion uint64
	// RasterScale is how much finer than the document to raster it, 1 to 3.
	RasterScale float32
	HasClip     bool
	Clip        Rect
	// ClipRadii are the clip's corners, nil for square ones.
	ClipRadii *Radii
	// TrackVersion is the same while the track is.
	TrackVersion uint64
	Track        Track
	// Parent is the layer this one moves with, or 0.
	Parent int64
}

// Track is a layer's keyframes, resolved to be linear between them.
type Track struct {
	// Start is when the first key applies, on the renderer's clock
	// (Renderer.Clock), in seconds.
	Start    float64
	Duration float64
	Repeat   bool
	Keys     []LayerKey
}

// LayerKey is a layer's transform and opacity at T, from 0 to 1 across the
// track.
type LayerKey struct {
	T       float32
	Matrix  [6]float32
	Opacity float32
}

// The bounds of a composition.
const (
	MaxLayers    = 4096
	MaxLayerKeys = 4096
)

type wireComposition struct {
	V *uint64 `json:"v"`
	L []struct {
		ID *int64    `json:"id"`
		B  []float32 `json:"b"`
		CV uint64    `json:"cv"`
		RS float32   `json:"rs"`
		L  []float32 `json:"l"`
		Q  []float32 `json:"q"`
		TV uint64    `json:"tv"`
		TS float64   `json:"ts"`
		TD float64   `json:"td"`
		TR int       `json:"tr"`
		K  []float32 `json:"k"`
		P  int64     `json:"p"`
	} `json:"l"`
}

func decodeComposition(data []byte) (Composition, error) {
	var w wireComposition
	if err := json.Unmarshal(data, &w); err != nil {
		return Composition{}, listError("%v", err)
	}
	if w.V == nil || len(w.L) > MaxLayers {
		return Composition{}, listError("a composition of %d layers", len(w.L))
	}
	c := Composition{Version: *w.V, Layers: make([]Layer, len(w.L))}
	seen := make(map[int64]bool, len(w.L))
	for i, l := range w.L {
		if l.ID == nil {
			return Composition{}, listError("a layer without its node")
		}
		layer := Layer{ID: *l.ID, ContentVersion: l.CV, TrackVersion: l.TV, Parent: l.P}
		var err error
		if layer.Bounds, err = rect(l.B); err != nil {
			return Composition{}, err
		}
		if !(l.RS >= 1 && l.RS <= 3) {
			return Composition{}, listError("a raster scale of %v", l.RS)
		}
		layer.RasterScale = l.RS
		if l.L != nil {
			if layer.Clip, err = rect(l.L); err != nil {
				return Composition{}, err
			}
			layer.HasClip = true
		}
		if l.Q != nil {
			if len(l.Q) != 8 {
				return Composition{}, listError("radii of %d numbers", len(l.Q))
			}
			layer.ClipRadii = new(Radii)
			for i, v := range l.Q {
				if layer.ClipRadii[i], err = size(v); err != nil {
					return Composition{}, err
				}
			}
		}
		// The clock is in seconds since the renderer's steady clock began:
		// what a machine's uptime can be.
		if !(math.Abs(l.TS) <= 1e10) || !(l.TD >= 0 && l.TD <= 1e10) {
			return Composition{}, listError("a track from %v for %v", l.TS, l.TD)
		}
		if len(l.K)%8 != 0 || len(l.K)/8 > MaxLayerKeys {
			return Composition{}, listError("%d numbers of keys", len(l.K))
		}
		layer.Track = Track{Start: l.TS, Duration: l.TD, Repeat: l.TR != 0, Keys: make([]LayerKey, len(l.K)/8)}
		for k := range layer.Track.Keys {
			v := l.K[8*k : 8*k+8]
			key := LayerKey{T: v[0], Opacity: v[7]}
			if !(key.T >= 0 && key.T <= 1) || !(key.Opacity >= 0 && key.Opacity <= 1) {
				return Composition{}, listError("a key at %v of opacity %v", key.T, key.Opacity)
			}
			for j := range key.Matrix {
				if key.Matrix[j], err = coord(v[1+j]); err != nil {
					return Composition{}, err
				}
			}
			layer.Track.Keys[k] = key
		}
		// A child comes after its parent.
		if layer.Parent != 0 && !seen[layer.Parent] {
			return Composition{}, listError("layer %d before its parent %d", layer.ID, layer.Parent)
		}
		seen[layer.ID] = true
		c.Layers[i] = layer
	}
	return c, nil
}

// decodeDamage reads where the last paint differs from the one before:
// all of it when null.
func decodeDamage(data []byte) (rects []Rect, all bool, err error) {
	var w [][]float32
	if err := json.Unmarshal(data, &w); err != nil {
		return nil, false, listError("%v", err)
	}
	if w == nil {
		return nil, true, nil
	}
	if len(w) > MaxCommands {
		return nil, false, listError("%d damaged rectangles", len(w))
	}
	rects = make([]Rect, len(w))
	for i, r := range w {
		if rects[i], err = rect(r); err != nil {
			return nil, false, err
		}
	}
	return rects, false, nil
}

// Stats are timings of a renderer's builds of its document.
type Stats struct {
	SerializeMs    float64 `json:"serializeMs"`
	ParseLayoutMs  float64 `json:"parseLayoutMs"`
	Passes         int     `json:"passes"`
	HTMLBytes      int     `json:"htmlBytes"`
	Builds         int     `json:"builds"`
	Patched        int     `json:"patched"`
	ViewportHeight int     `json:"viewportHeight"`
}

// Editor is the text control a widget's user is editing, which a platform
// covers with an editor of its own (twidget's Renderer::EditorSpec).
type Editor struct {
	ID         int64  `json:"id"`
	Generation uint64 `json:"generation"`
	Multiline  bool   `json:"multiline"`
	// Frame is the control's content box, Clip a clipping ancestor's padding box.
	Frame   Rect `json:"-"`
	HasClip bool `json:"-"`
	Clip    Rect `json:"-"`
	// Color is the text's.
	Color      Color   `json:"-"`
	Font       int     `json:"font"`
	FontFamily string  `json:"fontFamily"`
	FontSize   float32 `json:"fontSize"`
	FontWeight int     `json:"fontWeight"`
	Italic     bool    `json:"italic"`
	// Align is 0 start, 1 center, 2 end.
	Align       int    `json:"align"`
	Text        string `json:"text"`
	Placeholder string `json:"placeholder"`
	// InputType is text, search, number, email, url or tel; empty for a textarea.
	InputType string `json:"inputType"`
	MaxLength int    `json:"maxLength"`
	ReadOnly  bool   `json:"readOnly"`
	// SelectionStart and SelectionEnd are what a script asked for, in UTF-16
	// code units; -1 for nothing.
	SelectionStart int `json:"selectionStart"`
	SelectionEnd   int `json:"selectionEnd"`
}

// Run is a run of text a user may select (user-select: text), as laid out:
// for a host that selects with its own handles.
type Run struct {
	// Block is the run's block; a line break is a run of "\n" with no box.
	Block int
	Box   Rect
	// Baseline is the run's, Font the Backend's font it is drawn in.
	Baseline                   float32
	Font                       int
	LetterSpacing, WordSpacing float32
	Text                       string
	// Matrix maps the box to where it shows: the transforms around it as
	// last painted, and its layer's track as of now.
	Matrix [6]float32
}

// decodeRuns reads the selectable text, [block, x, y, w, h, baseline,
// font, letter spacing, word spacing, text, matrix] for each run.
func decodeRuns(data []byte) ([]Run, error) {
	var wire [][]json.RawMessage
	if err := json.Unmarshal(data, &wire); err != nil {
		return nil, listError("%v", err)
	}
	if len(wire) > MaxCommands {
		return nil, listError("%d runs", len(wire))
	}
	runs := make([]Run, len(wire))
	for i, w := range wire {
		if len(w) != 11 {
			return nil, listError("a run of %d fields", len(w))
		}
		var n [9]float32
		for j := range n {
			if err := json.Unmarshal(w[j], &n[j]); err != nil {
				return nil, listError("a run's %s", w[j])
			}
			if _, err := coord(n[j]); err != nil {
				return nil, err
			}
		}
		r := Run{Block: int(n[0]), Baseline: n[5], Font: int(n[6]), LetterSpacing: n[7], WordSpacing: n[8]}
		var err error
		if r.Box, err = rect(n[1:5]); err != nil {
			return nil, err
		}
		var m []float32
		if json.Unmarshal(w[9], &r.Text) != nil || len(r.Text) > MaxText || json.Unmarshal(w[10], &m) != nil || len(m) != 6 {
			return nil, listError("a run's text or matrix")
		}
		for j, v := range m {
			if r.Matrix[j], err = coord(v); err != nil {
				return nil, err
			}
		}
		runs[i] = r
	}
	return runs, nil
}
