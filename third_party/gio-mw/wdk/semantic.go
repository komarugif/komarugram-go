package wdk

import (
	"image"

	"gioui.org/io/semantic"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
)

// Semantic describes a control to accessibility: what a screen reader
// tells of it, and what a test finds it by (input.Router.AppendSemantics).
// It is added in the clip area of the control's input, a
// widget.Clickable's, inside the content the clickable lays out: the
// clickable has pushed its area by then.
type Semantic struct {
	// Class is what the control is: a button, a check box, a switch, a
	// radio button, an editor.
	Class semantic.ClassOp
	// Label names the control, its text or what its icon stands for.
	Label string
	// Description tells more of it: a slider's value.
	Description string
	// Checkable tells Selected to accessibility: a check box, a switch or
	// a radio button is on or off; a tab or a navigation item is the one
	// shown or not.
	Checkable bool
	Selected  bool
}

// Add describes the current clip area as s.
func (s Semantic) Add(ops *op.Ops) {
	s.Class.Add(ops)
	if s.Label != "" {
		semantic.LabelOp(s.Label).Add(ops)
	}
	if s.Description != "" {
		semantic.DescriptionOp(s.Description).Add(ops)
	}
	if s.Checkable {
		semantic.SelectedOp(s.Selected).Add(ops)
	}
}

// Layout lays content out and describes it as s, in an area of its own
// the size of content: for a control drawn without its clickable, a
// disabled one, which takes no input but is still there to
// accessibility, disabled. What content draws is not clipped to it.
func (s Semantic) Layout(gtx layout.Context, enabled bool, content layout.Widget) layout.Dimensions {
	dims := content(gtx)
	area := clip.Rect(image.Rectangle{Max: dims.Size}).Push(gtx.Ops)
	s.Add(gtx.Ops)
	semantic.EnabledOp(enabled).Add(gtx.Ops)
	area.Pop()
	return dims
}
