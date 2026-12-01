// SPDX-License-Identifier: Unlicense OR MIT

package litehtml

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
)

// DisplayList is one paint of a widget's document, in CSS px, for a painter
// to draw in order: twidget's DisplayList (core/src/display_list.h). It is
// read from the module's JSON and checked before it is returned: every number
// is finite and within MaxCoord, sizes and radii are not negative, a path's
// points are as many as its ops take, and every push has its pop within
// MaxNesting. A command that names a font, an image or a canvas the Backend
// does not have would draw nothing, and is left out.
type DisplayList []Command

// Cmd is what a Command draws (twidget's Cmd, in its order).
type Cmd uint8

// The kinds of a Command.
const (
	FillRect      Cmd = iota // Rect, Radii, Color; within Clip when HasClip
	StrokeRect               // Rect (the stroke's centre line), Radii, Color, Width
	FillEllipse              // Rect (the bounding box), Color
	StrokeEllipse            // Rect, Color, Width
	Text                     // Text in Font, Color, at X, Y (the baseline)
	Image                    // Image or Canvas into Rect, with Radii and Clip of the background
	Linear                   // Rect, Radii, Clip, from A to B, Stops
	Radial                   // Rect, Radii, Clip, centre A, radii B, Stops
	Conic                    // Rect, Radii, Clip, centre A, B.X the angle in degrees clockwise from the top, Stops
	ClipPush                 // Rect, Radii, or Path (a clip path, Rect its bounds): the clip until its ClipPop
	ClipPop
	PathCmd   // Path, in CSS px: SVG geometry, filled and stroked
	GroupPush // Matrix onto the transform, Opacity over the group, nothing drawn while Hidden, until its GroupPop
	GroupPop
	Shadow     // Rect (the border box, the padding box when Inset), Radii, Color, offset A, blur B.X, spread B.Y
	FilterPush // Filters over what is drawn until its FilterPop, within Rect
	FilterPop
	Backdrop // Rect, Radii, Filters: what is painted under Rect so far, filtered
	numCmds
)

// The bounds of a display list. They are well past what a widget of
// profile 1 paints (2000 nodes, 600 px tall) and well short of what would
// overflow a painter.
const (
	// MaxCoord bounds every coordinate, size, radius and matrix component.
	MaxCoord = 1 << 24
	// MaxCommands bounds the commands of a display list.
	MaxCommands = 200_000
	// MaxNesting bounds how deep pushes nest, of every kind together.
	MaxNesting = 1024
	// MaxText bounds the text of one command, in bytes.
	MaxText = 64 << 10
	// MaxPathPoints bounds the coordinates of one path.
	MaxPathPoints = 1 << 20
	// MaxStops bounds the stops of a gradient: a repeating gradient is
	// unrolled into at most 4096 (twidget's max_repeated_color_points, what
	// Android's painter takes).
	MaxStops = 4096
	// MaxFilters bounds the functions of one filter.
	MaxFilters = 64
	// MaxDashes bounds the dash pattern of a stroke.
	MaxDashes = 256
)

// Color is a colour with straight alpha.
type Color struct{ R, G, B, A uint8 }

func argb(v uint32) Color {
	return Color{R: uint8(v >> 16), G: uint8(v >> 8), B: uint8(v), A: uint8(v >> 24)}
}

// Rect is a rectangle in CSS px, empty when W or H is 0.
type Rect struct{ X, Y, W, H float32 }

// Point is a point in CSS px.
type Point struct{ X, Y float32 }

// MarshalJSON writes the rectangle as [x, y, w, h].
func (r Rect) MarshalJSON() ([]byte, error) { return json.Marshal([4]float32{r.X, r.Y, r.W, r.H}) }

// MarshalJSON writes the point as [x, y].
func (p Point) MarshalJSON() ([]byte, error) { return json.Marshal([2]float32{p.X, p.Y}) }

// Radii are a rectangle's corners, x then y each, in CSS order: top left,
// top right, bottom right, bottom left. A Command without them (nil) has
// square corners.
type Radii [8]float32

// Stop is a colour of a gradient at Offset, 0 at its start and 1 at its
// end. Offsets go in order, and may lie outside [0, 1]: a gradient's stops
// placed past its ends, a repeating gradient unrolled over the box.
type Stop struct {
	Offset float32
	Color  Color
}

// FilterKind is a CSS filter function (twidget's Filter::Kind).
type FilterKind uint8

// The filter functions.
const (
	Blur       FilterKind = iota // Amount the radius in CSS px
	Brightness                   // Amount the factor, as are the others but these two and DropShadow's
	Contrast
	Grayscale
	HueRotate // Amount in degrees
	Invert
	Opacity
	Saturate
	Sepia
	DropShadow // Amount the blur radius, X and Y the offset, Color
	numFilters
)

// Filter is one function of a filter or a backdrop filter.
type Filter struct {
	Kind   FilterKind
	Amount float32
	X, Y   float32
	Color  Color
}

// PathOp is a step of a path's geometry.
type PathOp uint8

// The steps of a path: Move and Line take one point (two coordinates), Quad
// two, Cubic three, Close none.
const (
	Move PathOp = iota
	Line
	Quad
	Cubic
	Close
	numPathOps
)

// pointsOf is how many coordinates each step takes.
var pointsOf = [numPathOps]int{Move: 2, Line: 2, Quad: 4, Cubic: 6, Close: 0}

// Geometry is a path's steps, and their points' coordinates in order.
type Geometry struct {
	Ops    []PathOp
	Points []float32
}

// Gradient is a path's or a stroke's gradient: Kind 1 linear from (X1, Y1) to
// (X2, Y2), 2 radial about (X1, Y1) of R with its focus at (FX, FY).
type Gradient struct {
	Kind                      int
	X1, Y1, X2, Y2, R, FX, FY float32
	Stops                     []Stop
}

// Path is an SVG path, or a clip path (its Geometry and EvenOdd alone).
type Path struct {
	Geometry
	EvenOdd      bool
	Fill         bool
	FillColor    Color
	FillGradient *Gradient
	Stroke       bool
	StrokeColor  Color
	// StrokeGradient, when not nil, paints the stroke in place of its colour.
	StrokeGradient *Gradient
	StrokeWidth    float32
	LineCap        int // 0 butt, 1 round, 2 square
	LineJoin       int // 0 miter, 1 round, 2 bevel
	MiterLimit     float32
	Dashes         []float32
	DashOffset     float32
}

// Command is one step of a display list; Kind says which of its fields
// mean anything.
type Command struct {
	Kind    Cmd     `json:"kind"`
	Rect    Rect    `json:"rect"`
	Radii   *Radii  `json:"radii,omitempty"`
	Clip    Rect    `json:"clip"`
	HasClip bool    `json:"hasClip,omitempty"`
	Color   Color   `json:"color"`
	Width   float32 `json:"width,omitempty"`
	// Font is the backend's font of a Text, and X, Y its baseline.
	Font  int     `json:"font,omitempty"`
	Text  string  `json:"text,omitempty"`
	X     float32 `json:"x,omitempty"`
	Y     float32 `json:"y,omitempty"`
	Image int     `json:"image,omitempty"` // an image the backend decoded, or
	// Canvas is a canvas's bitmap (Backend.CanvasRun) in place of an Image.
	Canvas  int      `json:"canvas,omitempty"`
	A       Point    `json:"a"`
	B       Point    `json:"b"`
	Stops   []Stop   `json:"stops,omitempty"`
	Path    *Path    `json:"path,omitempty"`
	Filters []Filter `json:"filters,omitempty"`
	// Matrix maps a group's coordinates onto those around it:
	// x' = a·x + c·y + e, y' = b·x + d·y + f, as a, b, c, d, e, f.
	Matrix  [6]float32 `json:"matrix"`
	Opacity float32    `json:"opacity"`
	Hidden  bool       `json:"hidden,omitempty"`
	Inset   bool       `json:"inset,omitempty"`
}

var cmdNames = [numCmds]string{"FillRect", "StrokeRect", "FillEllipse", "StrokeEllipse", "Text", "Image", "Linear", "Radial",
	"Conic", "ClipPush", "ClipPop", "Path", "GroupPush", "GroupPop", "Shadow", "FilterPush", "FilterPop", "Backdrop"}

func (c Cmd) String() string {
	if c < numCmds {
		return cmdNames[c]
	}
	return fmt.Sprintf("Cmd(%d)", uint8(c))
}

// MarshalText names the command.
func (c Cmd) MarshalText() ([]byte, error) { return []byte(c.String()), nil }

// MarshalText names the step: M, L, Q, C or Z, as SVG does.
func (op PathOp) MarshalText() ([]byte, error) {
	if op < numPathOps {
		return []byte{"MLQCZ"[op]}, nil
	}
	return nil, fmt.Errorf("no path step %d", uint8(op))
}

// MarshalText writes the colour as CSS does, #rrggbbaa.
func (c Color) MarshalText() ([]byte, error) {
	return []byte(fmt.Sprintf("#%02x%02x%02x%02x", c.R, c.G, c.B, c.A)), nil
}

// The JSON a display list comes as (twidget's to_json in core/src/encode.cpp).
type wireCommand struct {
	K  *int        `json:"k"`
	R  []float32   `json:"r"`
	Q  []float32   `json:"q"`
	L  []float32   `json:"l"`
	C  *uint32     `json:"c"`
	W  float32     `json:"w"`
	F  int         `json:"f"`
	X  float32     `json:"x"`
	Y  float32     `json:"y"`
	T  string      `json:"t"`
	I  int         `json:"i"`
	CV int         `json:"cv"`
	A  []float32   `json:"a"`
	S  []float64   `json:"s"`
	P  *wirePath   `json:"p"`
	M  []float32   `json:"m"`
	O  *float32    `json:"o"`
	H  int         `json:"h"`
	N  int         `json:"n"`
	FL [][]float64 `json:"fl"`
}

type wirePath struct {
	O   []int     `json:"o"`
	V   []float32 `json:"v"`
	E   int       `json:"e"`
	F   *uint32   `json:"f"`
	G   int       `json:"g"`
	GA  []float32 `json:"ga"`
	S   []float64 `json:"s"`
	SC  *uint32   `json:"sc"`
	SG  int       `json:"sg"`
	SGA []float32 `json:"sga"`
	SS  []float64 `json:"ss"`
	SW  *float32  `json:"sw"`
	LC  int       `json:"lc"`
	LJ  int       `json:"lj"`
	ML  *float32  `json:"ml"`
	D   []float32 `json:"d"`
	DO  float32   `json:"do"`
}

// errList is a display list, a canvas batch or a composition that breaks
// what this package checks.
var errList = errors.New("not a valid display list")

// errUnknown is a command that names what the Backend does not have.
var errUnknown = errors.New("a font, an image or a canvas the backend does not have")

func listError(format string, args ...any) error {
	return fmt.Errorf("%w: %s", errList, fmt.Sprintf(format, args...))
}

// refs says which fonts, images and canvases a list may name.
type refs interface {
	font(id int) bool
	image(id int) bool
	canvas(id int) bool
}

// decodeDisplayList reads and checks a display list.
func decodeDisplayList(data []byte, known refs) (DisplayList, error) {
	var wire []wireCommand
	if err := json.Unmarshal(data, &wire); err != nil {
		return nil, listError("%v", err)
	}
	if len(wire) > MaxCommands {
		return nil, listError("%d commands", len(wire))
	}
	list := make(DisplayList, 0, len(wire))
	var stack []Cmd
	for i := range wire {
		c, err := decodeCommand(&wire[i], known)
		if errors.Is(err, errUnknown) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("command %d: %w", i, err)
		}
		switch c.Kind {
		case ClipPush, GroupPush, FilterPush:
			if len(stack) >= MaxNesting {
				return nil, listError("pushes nested past %d", MaxNesting)
			}
			stack = append(stack, c.Kind)
		case ClipPop, GroupPop, FilterPop:
			if len(stack) == 0 || stack[len(stack)-1] != c.Kind-1 {
				return nil, listError("command %d pops what was not pushed", i)
			}
			stack = stack[:len(stack)-1]
		}
		list = append(list, c)
	}
	if len(stack) != 0 {
		return nil, listError("%d pushes left without their pops", len(stack))
	}
	return list, nil
}

func decodeCommand(w *wireCommand, known refs) (Command, error) {
	if w.K == nil || *w.K < 0 || *w.K >= int(numCmds) {
		return Command{}, listError("no such command")
	}
	c := Command{Kind: Cmd(*w.K), Opacity: 1, Matrix: [6]float32{1, 0, 0, 1, 0, 0}}
	var err error
	if c.Kind != ClipPop && c.Kind != GroupPop && c.Kind != FilterPop && c.Kind != Text && c.Kind != PathCmd {
		if c.Rect, err = rect(w.R); err != nil {
			return c, err
		}
	}
	if w.Q != nil {
		if len(w.Q) != 8 {
			return c, listError("radii of %d numbers", len(w.Q))
		}
		c.Radii = new(Radii)
		for i, v := range w.Q {
			if c.Radii[i], err = size(v); err != nil {
				return c, err
			}
		}
	}
	if w.L != nil {
		if c.Clip, err = rect(w.L); err != nil {
			return c, err
		}
		c.HasClip = true
	}
	if w.C != nil {
		c.Color = argb(*w.C)
	}
	switch c.Kind {
	case StrokeRect, StrokeEllipse:
		if c.Width, err = size(w.W); err != nil {
			return c, err
		}
	case Text:
		if len(w.T) > MaxText {
			return c, listError("a text of %d bytes", len(w.T))
		}
		c.Font, c.Text = w.F, w.T
		if c.X, err = coord(w.X); err != nil {
			return c, err
		}
		if c.Y, err = coord(w.Y); err != nil {
			return c, err
		}
		if !known.font(w.F) {
			return c, errUnknown
		}
	case Image:
		switch {
		case w.CV != 0 && known.canvas(w.CV):
			c.Canvas = w.CV
		case w.CV == 0 && known.image(w.I):
			c.Image = w.I
		default:
			return c, errUnknown
		}
	case Linear, Radial, Conic, Shadow:
		if len(w.A) != 4 {
			return c, listError("%d numbers for a gradient or a shadow", len(w.A))
		}
		for _, v := range w.A {
			if _, err = coord(v); err != nil {
				return c, err
			}
		}
		c.A, c.B = Point{w.A[0], w.A[1]}, Point{w.A[2], w.A[3]}
		if c.Kind == Shadow {
			c.Inset = w.N != 0
		} else if c.Stops, err = stops(w.S); err != nil {
			return c, err
		}
	case ClipPush:
		if w.P != nil {
			p := &Path{EvenOdd: w.P.E != 0}
			if p.Geometry, err = geometry(w.P.O, w.P.V); err != nil {
				return c, err
			}
			c.Path = p
		}
	case PathCmd:
		if w.P == nil {
			return c, listError("a path without its path")
		}
		if c.Path, err = path(w.P); err != nil {
			return c, err
		}
	case GroupPush:
		if len(w.M) != 6 {
			return c, listError("a matrix of %d numbers", len(w.M))
		}
		for i, v := range w.M {
			if c.Matrix[i], err = coord(v); err != nil {
				return c, err
			}
		}
		if w.O == nil || !(*w.O >= 0 && *w.O <= 1) {
			return c, listError("a group without its opacity")
		}
		c.Opacity, c.Hidden = *w.O, w.H != 0
	case FilterPush, Backdrop:
		if len(w.FL) > MaxFilters {
			return c, listError("%d filters", len(w.FL))
		}
		c.Filters = make([]Filter, len(w.FL))
		for i, f := range w.FL {
			if c.Filters[i], err = filter(f); err != nil {
				return c, err
			}
		}
	}
	return c, nil
}

// coord checks a coordinate, a matrix component or an offset.
func coord(v float32) (float32, error) {
	if !(v >= -MaxCoord && v <= MaxCoord) {
		return 0, listError("a coordinate of %v", v)
	}
	return v, nil
}

// size checks a size, a width or a radius; one below zero is none.
func size(v float32) (float32, error) {
	v, err := coord(v)
	return max(v, 0), err
}

func rect(v []float32) (Rect, error) {
	if len(v) != 4 {
		return Rect{}, listError("a rectangle of %d numbers", len(v))
	}
	x, err := coord(v[0])
	if err != nil {
		return Rect{}, err
	}
	y, err := coord(v[1])
	if err != nil {
		return Rect{}, err
	}
	w, err := size(v[2])
	if err != nil {
		return Rect{}, err
	}
	h, err := size(v[3])
	return Rect{x, y, w, h}, err
}

// stops reads a gradient's stops, an offset and an ARGB each.
func stops(v []float64) ([]Stop, error) {
	if len(v)%2 != 0 || len(v)/2 > MaxStops {
		return nil, listError("%d numbers of stops", len(v))
	}
	s := make([]Stop, len(v)/2)
	for i := range s {
		off, c := v[2*i], v[2*i+1]
		if !(off >= -MaxCoord && off <= MaxCoord) || !(c >= 0 && c <= math.MaxUint32) || c != math.Trunc(c) {
			return nil, listError("a stop of %v, %v", off, c)
		}
		s[i] = Stop{Offset: float32(off), Color: argb(uint32(c))}
	}
	return s, nil
}

func geometry(ops []int, points []float32) (Geometry, error) {
	if len(points) > MaxPathPoints || len(ops) > MaxPathPoints {
		return Geometry{}, listError("a path of %d steps, %d points", len(ops), len(points))
	}
	g := Geometry{Ops: make([]PathOp, len(ops)), Points: points}
	need := 0
	for i, op := range ops {
		if op < 0 || op >= int(numPathOps) {
			return Geometry{}, listError("a path step %d", op)
		}
		g.Ops[i] = PathOp(op)
		need += pointsOf[op]
	}
	if need != len(points) {
		return Geometry{}, listError("a path of %d coordinates for steps of %d", len(points), need)
	}
	for _, v := range points {
		if _, err := coord(v); err != nil {
			return Geometry{}, err
		}
	}
	return g, nil
}

func gradient(kind int, args []float32, s []float64) (*Gradient, error) {
	if kind != 1 && kind != 2 {
		return nil, listError("a gradient of kind %d", kind)
	}
	if len(args) != 7 {
		return nil, listError("a gradient of %d numbers", len(args))
	}
	for _, v := range args {
		if _, err := coord(v); err != nil {
			return nil, err
		}
	}
	list, err := stops(s)
	if err != nil {
		return nil, err
	}
	return &Gradient{Kind: kind, X1: args[0], Y1: args[1], X2: args[2], Y2: args[3], R: max(args[4], 0), FX: args[5], FY: args[6], Stops: list}, nil
}

func path(w *wirePath) (*Path, error) {
	p := &Path{EvenOdd: w.E != 0}
	var err error
	if p.Geometry, err = geometry(w.O, w.V); err != nil {
		return nil, err
	}
	switch {
	case w.G != 0:
		p.Fill = true
		if p.FillGradient, err = gradient(w.G, w.GA, w.S); err != nil {
			return nil, err
		}
	case w.F != nil:
		p.Fill, p.FillColor = true, argb(*w.F)
	}
	if w.SC == nil {
		return p, nil
	}
	p.Stroke, p.StrokeColor = true, argb(*w.SC)
	if w.SG != 0 {
		if p.StrokeGradient, err = gradient(w.SG, w.SGA, w.SS); err != nil {
			return nil, err
		}
	}
	if w.SW == nil || w.ML == nil {
		return nil, listError("a stroke without its width or its miter limit")
	}
	if p.StrokeWidth, err = size(*w.SW); err != nil {
		return nil, err
	}
	if p.MiterLimit, err = size(*w.ML); err != nil {
		return nil, err
	}
	if w.LC < 0 || w.LC > 2 || w.LJ < 0 || w.LJ > 2 {
		return nil, listError("a line cap %d, join %d", w.LC, w.LJ)
	}
	p.LineCap, p.LineJoin = w.LC, w.LJ
	if len(w.D) > MaxDashes {
		return nil, listError("%d dashes", len(w.D))
	}
	for _, v := range w.D {
		if _, err := size(v); err != nil {
			return nil, err
		}
	}
	p.Dashes = w.D
	if p.DashOffset, err = coord(w.DO); err != nil {
		return nil, err
	}
	return p, nil
}

// filter reads a filter function: its kind, amount, x, y and ARGB.
func filter(v []float64) (Filter, error) {
	if len(v) != 5 {
		return Filter{}, listError("a filter of %d numbers", len(v))
	}
	for _, x := range v[1:4] {
		if !(x >= -MaxCoord && x <= MaxCoord) {
			return Filter{}, listError("a filter's %v", x)
		}
	}
	if !(v[0] >= 0 && v[0] < float64(numFilters)) || v[0] != math.Trunc(v[0]) || !(v[4] >= 0 && v[4] <= math.MaxUint32) || v[4] != math.Trunc(v[4]) {
		return Filter{}, listError("a filter of kind %v, colour %v", v[0], v[4])
	}
	return Filter{Kind: FilterKind(v[0]), Amount: float32(v[1]), X: float32(v[2]), Y: float32(v[3]), Color: argb(uint32(v[4]))}, nil
}
