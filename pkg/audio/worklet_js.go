// SPDX-License-Identifier: Unlicense OR MIT

package audio

import (
	"syscall/js"

	"github.com/ebitengine/oto/v3"
)

// Worklet shares the browser output and its idle timer with the Go mixer.
type Worklet struct {
	Node js.Value
	ctx  *oto.Context
}

// NewWorklet returns nil on browsers with only ScriptProcessor support.
func NewWorklet(name string) (*Worklet, error) {
	ctx, err := open()
	if err != nil {
		return nil, err
	}
	node := ctx.NewWorklet(name)
	if !node.Truthy() {
		return nil, nil
	}
	return &Worklet{Node: node, ctx: ctx}, nil
}

// Hold keeps the device running. Balance each true with a false.
func (w *Worklet) Hold(active bool) {
	if active {
		hold(1)
	} else {
		hold(-1)
	}
}

// Prepare returns to the regular mixer on the already open device.
func (w *Worklet) Prepare(src Source) *Playback { return prepare(w.ctx, src) }
