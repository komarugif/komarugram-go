// SPDX-License-Identifier: Unlicense OR MIT

package litehtml

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math"
)

// CanvasOp is one step of a canvas's drawing, resolved by twidget's canvas
// interpreter (core/src/canvas_ops.h): geometry in canvas pixels with the
// transform applied, so that a backend only fills, strokes, clears, clips
// and copies. A batch is checked as a display list is before a backend gets
// it, and a step that names a font, an image or a canvas the Backend does
// not have is left out.
type CanvasOp struct {
	Kind    CanvasKind
	Path    Geometry
	EvenOdd bool
	Paint   CanvasPaint
	// Matrix maps user space onto canvas pixels (a, b, c, d, e, f); a
	// stroke's width and a text's or an image's place are in user space.
	Matrix      [6]float32
	LineWidth   float32
	LineCap     int // 0 butt, 1 round, 2 square
	LineJoin    int // 0 miter, 1 round, 2 bevel
	MiterLimit  float32
	Dashes      []float32
	DashOffset  float32
	Alpha       float32
	Composite   Composite
	ShadowColor Color
	ShadowX     float32
	ShadowY     float32
	ShadowBlur  float32
	// Clips are intersected in order, in canvas pixels; none is no clip.
	Clips []CanvasClip
	// A Text: Text in Font, its baseline at (X, Y), drawn at TextDX under ScaleX.
	Font          int
	Text          string
	X, Y          float32
	ScaleX        float32
	TextDX        float32
	StrokeText    bool
	Image, Canvas int
	// Src is what an Image takes of its image (a negative width for all of
	// it), Dst where it goes, in user space.
	Src, Dst  Rect
	Smoothing bool
	// A PutImage: RGBA of straight alpha, W × H at Dst's X, Y in canvas pixels.
	RGBA []byte
	W, H int
}

// CanvasKind is what a CanvasOp does.
type CanvasKind uint8

// The kinds of a CanvasOp.
const (
	CanvasReset    CanvasKind = iota // the bitmap anew, transparent
	CanvasFill                       // Path with Paint
	CanvasStroke                     // Path with Paint and the line's style
	CanvasClear                      // Path to transparent
	CanvasText                       // Text with Paint, stroked when StrokeText
	CanvasImage                      // an image or a canvas, Src into Dst
	CanvasPutImage                   // RGBA, W × H
	numCanvasKinds
)

// CanvasPaint is how a fill, a stroke or a text is painted: Kind 0 Color, 1
// linear from (Args[0], Args[1]) to (Args[2], Args[3]), 2 radial from
// (Args[0], Args[1]) of Args[2] to (Args[3], Args[4]) of Args[5], 3 conic
// from the angle Args[0] (radians) about (Args[1], Args[2]); in user space.
type CanvasPaint struct {
	Kind  int
	Color Color
	Args  [6]float32
	Stops []Stop
}

// CanvasClip is a clip of a canvas, in canvas pixels.
type CanvasClip struct {
	Path    Geometry
	EvenOdd bool
}

// Composite is a canvas's globalCompositeOperation, in the spec's order:
// source-over first.
type Composite uint8

const numComposites = 26

// The bounds of a canvas: twidget's (Canvas::MAX_PIXELS, a side of 4096),
// and the steps of one batch.
const (
	MaxCanvasSide   = 4096
	MaxCanvasPixels = 4096 * 4096
	MaxCanvasOps    = 1 << 16
	MaxCanvasClips  = 256
)

type wireCanvasOp struct {
	K   *int             `json:"k"`
	O   []int            `json:"o"`
	V   []float32        `json:"v"`
	E   int              `json:"e"`
	M   []float32        `json:"m"`
	A   *float32         `json:"a"`
	CM  int              `json:"cm"`
	SHC *uint32          `json:"shc"`
	SH  []float32        `json:"sh"`
	PK  int              `json:"pk"`
	C   *uint32          `json:"c"`
	PA  []float32        `json:"pa"`
	S   []float64        `json:"s"`
	LW  float32          `json:"lw"`
	LC  int              `json:"lc"`
	LJ  int              `json:"lj"`
	ML  float32          `json:"ml"`
	D   []float32        `json:"d"`
	DO  float32          `json:"do"`
	F   int              `json:"f"`
	T   string           `json:"t"`
	TP  []float32        `json:"tp"`
	ST  int              `json:"st"`
	I   int              `json:"i"`
	CV  int              `json:"cv"`
	IR  []float32        `json:"ir"`
	NS  int              `json:"ns"`
	X   float32          `json:"x"`
	Y   float32          `json:"y"`
	W   int              `json:"w"`
	H   int              `json:"h"`
	PX  *string          `json:"px"`
	CL  []wireCanvasClip `json:"cl"`
}

type wireCanvasClip struct {
	O []int     `json:"o"`
	V []float32 `json:"v"`
	E int       `json:"e"`
}

// decodeCanvasOps reads and checks a canvas's batch.
func decodeCanvasOps(data []byte, known refs) ([]CanvasOp, error) {
	var wire []wireCanvasOp
	if err := json.Unmarshal(data, &wire); err != nil {
		return nil, listError("%v", err)
	}
	if len(wire) > MaxCanvasOps {
		return nil, listError("%d canvas steps", len(wire))
	}
	ops := make([]CanvasOp, 0, len(wire))
	for i := range wire {
		op, err := decodeCanvasOp(&wire[i], known)
		if errors.Is(err, errUnknown) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("canvas step %d: %w", i, err)
		}
		ops = append(ops, op)
	}
	return ops, nil
}

func decodeCanvasOp(w *wireCanvasOp, known refs) (CanvasOp, error) {
	if w.K == nil || *w.K < 0 || *w.K >= int(numCanvasKinds) {
		return CanvasOp{}, listError("no such canvas step")
	}
	op := CanvasOp{Kind: CanvasKind(*w.K), Alpha: 1, Matrix: [6]float32{1, 0, 0, 1, 0, 0}, ScaleX: 1, Smoothing: true}
	var err error
	switch op.Kind {
	case CanvasReset:
		return op, nil
	case CanvasPutImage:
		if w.W <= 0 || w.H <= 0 || w.W > MaxCanvasSide || w.H > MaxCanvasSide || w.PX == nil {
			return op, listError("pixels of %d × %d", w.W, w.H)
		}
		if op.Dst.X, err = coord(w.X); err != nil {
			return op, err
		}
		if op.Dst.Y, err = coord(w.Y); err != nil {
			return op, err
		}
		if base64.StdEncoding.DecodedLen(len(*w.PX)) > w.W*w.H*4+2 {
			return op, listError("pixels longer than %d × %d", w.W, w.H)
		}
		if op.RGBA, err = base64.StdEncoding.DecodeString(*w.PX); err != nil || len(op.RGBA) != w.W*w.H*4 {
			return op, listError("pixels that are not %d × %d", w.W, w.H)
		}
		op.W, op.H = w.W, w.H
		return op, nil
	}
	if op.Kind == CanvasFill || op.Kind == CanvasStroke || op.Kind == CanvasClear {
		if op.Path, err = geometry(w.O, w.V); err != nil {
			return op, err
		}
	}
	if len(w.CL) > MaxCanvasClips {
		return op, listError("%d clips", len(w.CL))
	}
	for _, c := range w.CL {
		g, err := geometry(c.O, c.V)
		if err != nil {
			return op, err
		}
		op.Clips = append(op.Clips, CanvasClip{Path: g, EvenOdd: c.E != 0})
	}
	if op.Kind == CanvasClear {
		return op, nil
	}
	op.EvenOdd = w.E != 0
	if len(w.M) != 6 {
		return op, listError("a matrix of %d numbers", len(w.M))
	}
	for i, v := range w.M {
		if op.Matrix[i], err = coord(v); err != nil {
			return op, err
		}
	}
	if w.A != nil {
		if !(*w.A >= 0 && *w.A <= 1) {
			return op, listError("an alpha of %v", *w.A)
		}
		op.Alpha = *w.A
	}
	if w.CM < 0 || w.CM >= numComposites {
		return op, listError("a composite of %d", w.CM)
	}
	op.Composite = Composite(w.CM)
	if w.SHC != nil {
		if len(w.SH) != 3 {
			return op, listError("a shadow of %d numbers", len(w.SH))
		}
		op.ShadowColor = argb(*w.SHC)
		if op.ShadowX, err = coord(w.SH[0]); err != nil {
			return op, err
		}
		if op.ShadowY, err = coord(w.SH[1]); err != nil {
			return op, err
		}
		if op.ShadowBlur, err = size(w.SH[2]); err != nil {
			return op, err
		}
	}
	if op.Kind == CanvasFill || op.Kind == CanvasStroke || op.Kind == CanvasText {
		if op.Paint, err = canvasPaint(w); err != nil {
			return op, err
		}
	}
	if op.Kind == CanvasStroke || (op.Kind == CanvasText && w.ST != 0) {
		if op.LineWidth, err = size(w.LW); err != nil {
			return op, err
		}
		if op.MiterLimit, err = size(w.ML); err != nil {
			return op, err
		}
		if w.LC < 0 || w.LC > 2 || w.LJ < 0 || w.LJ > 2 || len(w.D) > MaxDashes {
			return op, listError("a line cap %d, join %d, %d dashes", w.LC, w.LJ, len(w.D))
		}
		op.LineCap, op.LineJoin = w.LC, w.LJ
		for _, v := range w.D {
			if _, err := size(v); err != nil {
				return op, err
			}
		}
		op.Dashes = w.D
		if op.DashOffset, err = coord(w.DO); err != nil {
			return op, err
		}
	}
	switch op.Kind {
	case CanvasText:
		if len(w.T) > MaxText || len(w.TP) != 4 {
			return op, listError("a text of %d bytes", len(w.T))
		}
		if !known.font(w.F) {
			return op, errUnknown
		}
		op.Font, op.Text, op.StrokeText = w.F, w.T, w.ST != 0
		for _, v := range w.TP {
			if _, err := coord(v); err != nil {
				return op, err
			}
		}
		op.X, op.Y, op.ScaleX, op.TextDX = w.TP[0], w.TP[1], w.TP[2], w.TP[3]
	case CanvasImage:
		switch {
		case w.CV != 0 && known.canvas(w.CV):
			op.Canvas = w.CV
		case w.CV == 0 && known.image(w.I):
			op.Image = w.I
		default:
			return op, errUnknown
		}
		if len(w.IR) != 8 {
			return op, listError("an image's place of %d numbers", len(w.IR))
		}
		for _, v := range w.IR {
			if _, err := coord(v); err != nil {
				return op, err
			}
		}
		op.Src = Rect{w.IR[0], w.IR[1], w.IR[2], w.IR[3]}
		op.Dst = Rect{w.IR[4], w.IR[5], w.IR[6], w.IR[7]}
		op.Smoothing = w.NS == 0
	}
	return op, nil
}

func canvasPaint(w *wireCanvasOp) (CanvasPaint, error) {
	p := CanvasPaint{Kind: w.PK}
	switch w.PK {
	case 0:
		if w.C == nil {
			return p, listError("a paint without its colour")
		}
		p.Color = argb(*w.C)
		return p, nil
	case 1, 2, 3:
	default:
		return p, listError("a paint of kind %d", w.PK)
	}
	if len(w.PA) != 6 {
		return p, listError("a paint of %d numbers", len(w.PA))
	}
	for i, v := range w.PA {
		if !(math.Abs(float64(v)) <= MaxCoord) {
			return p, listError("a paint's %v", v)
		}
		p.Args[i] = v
	}
	var err error
	p.Stops, err = stops(w.S)
	return p, err
}
