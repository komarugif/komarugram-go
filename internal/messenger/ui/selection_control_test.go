// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"testing"

	"gio-mw/token"
	"gio-mw/wdk"
	"gioui.org/op"
)

func TestSelectionControlMotion(t *testing.T) {
	gtx := sharedContext(new(op.Ops), image.Pt(40, 40))
	var mark selectionControl
	for _, picked := range []bool{true, false} {
		if start := mark.progress(gtx, !picked); start != boolFloat(!picked) {
			t.Fatal("initial state", start)
		}
		if got := mark.progress(gtx, picked); got != boolFloat(!picked) {
			t.Fatal("jumped on click", got)
		}
		gtx.Now = gtx.Now.Add(token.DurationShort3 / 2)
		if got := mark.progress(gtx, picked); got <= 0 || got >= 1 {
			t.Fatal("missing transition", got)
		}
		gtx.Now = gtx.Now.Add(token.DurationShort3)
		if got := mark.progress(gtx, picked); got != boolFloat(picked) {
			t.Fatal("did not settle", got)
		}
	}
	wdk.SetDisabledAnimations(gtx, wdk.AnimationCheckboxSlider)
	if got := mark.progress(gtx, true); got != 1 {
		t.Fatal("disabled animation still running", got)
	}
}
