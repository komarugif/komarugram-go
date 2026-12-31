// SPDX-License-Identifier: Unlicense OR MIT

package radio

import (
	"image"
	"testing"

	"gio-mw/defaults"
	"gio-mw/defaults/schemes"
	"gio-mw/wdk"

	"gioui.org/f32"
	"gioui.org/io/input"
	"gioui.org/io/pointer"
	"gioui.org/io/semantic"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
)

// TestLabelClickSelects verifies that clicking a radio's label, not only its
// icon, selects the option.
func TestLabelClickSelects(t *testing.T) {
	for _, kind := range []Kind{LeadingKind, TrailingKind} {
		var r input.Router
		options := []string{"a", "b"}
		labels := map[string]string{"a": "Option A", "b": "Option B"}
		radios := NewRadios(options, "a", func(string) {})

		var rowHeight, rowWidth int
		frame := func() {
			gtx := layout.Context{
				Ops:         new(op.Ops),
				Source:      r.Source(),
				Constraints: layout.Exact(image.Pt(400, 400)),
				Metric:      unit1(),
				Values:      map[string]any{},
			}
			wdk.InitMaterialThemeInContext(gtx, defaults.NewTheme(gtx, schemes.SchemeBaselineLight()))
			radios.Update(gtx)
			dims := radios.Layout(gtx, kind, labels)
			rowHeight = dims.Size.Y / len(options)
			rowWidth = dims.Size.X
			r.Frame(gtx.Ops)
		}
		frame()

		// Click in the label area of the second row, away from the icon.
		labelX := float32(rowWidth / 2)
		pos := f32.Pt(labelX, float32(rowHeight)+float32(rowHeight)/2)
		r.Queue(
			pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: pos},
			pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: pos},
		)
		frame()

		if got := radios.GetValue(); got != "b" {
			t.Errorf("kind %d: clicking label: value = %q, want %q", kind, got, "b")
		}
	}
}

func unit1() unit.Metric { return unit.Metric{PxPerDp: 1, PxPerSp: 1} }

func TestDescriptionSelectsOption(t *testing.T) {
	for _, kind := range []Kind{LeadingKind, TrailingKind} {
		var router input.Router
		r := NewRadios([]bool{false, true}, false, nil)
		labels := map[bool]string{false: "First", true: "Second"}
		descriptions := map[bool]string{true: "A longer description that wraps under the second label."}
		gtx := layout.Context{
			Ops: new(op.Ops), Metric: unit1(), Values: map[string]any{},
			Constraints: layout.Constraints{Max: image.Pt(220, 400)},
		}
		wdk.InitMaterialThemeInContext(gtx, defaults.NewTheme(gtx, schemes.SchemeBaselineLight()))
		frame := func() input.SemanticDesc {
			t.Helper()
			gtx.Ops.Reset()
			gtx.Source = router.Source()
			r.Update(gtx)
			r.LayoutWithDescriptions(gtx, kind, labels, descriptions)
			router.Frame(gtx.Ops)
			for _, node := range router.AppendSemantics(nil) {
				d := node.Desc
				if d.Class == semantic.RadioButton && d.Label == labels[true] && d.Description == descriptions[true] {
					return d
				}
			}
			t.Fatal("missing radio button with a separate description")
			return input.SemanticDesc{}
		}
		clickDescription := func() {
			t.Helper()
			var b image.Rectangle
			for _, node := range router.AppendSemantics(nil) {
				if node.Desc.Label == descriptions[true] {
					b = node.Desc.Bounds
				}
			}
			if b.Empty() {
				t.Fatal("missing supporting text")
			}
			pos := layout.FPt(b.Min.Add(b.Max).Div(2))
			router.Queue(
				pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: pos},
				pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: pos},
			)
		}
		r.DisableOption(true)
		disabled := frame()
		clickDescription()
		if !disabled.Disabled || frame().Selected || r.GetValue() {
			t.Fatal("disabled description selected the option")
		}
		r.EnableOption(true)
		frame()
		clickDescription()
		if !frame().Selected || !r.GetValue() {
			t.Fatal("clicking the description did not select the option")
		}
	}
}
