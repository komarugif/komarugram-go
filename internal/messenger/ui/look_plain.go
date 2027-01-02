// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"time"

	"gioui.org/layout"
	"gioui.org/op"

	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/preferences"
)

// layoutKept is the layout of messages the window's store keeps the heights
// of rows and the places in chats of.
type layoutKept struct {
	// known is set once the store took plain, and drawn once a frame was
	// drawn with it.
	known, drawn bool
	plain        bool
}

// keptLook is the look the window draws in: the settings', plain or not as
// the store keeps histories. Turning that over drops what it kept of them,
// which the settings warn of, before the histories are drawn anew; until the
// store can, as while its cache is compacted, they are drawn as they were.
func (a *App) keptLook(gtx layout.Context) preferences.Look {
	look := a.preferences.Global().Look
	k := &a.layouts
	if !k.known || k.plain != look.Plain {
		changed, ok := false, true
		if keeper, has := a.store.(model.LayoutKeeper); has {
			changed, ok = keeper.KeepLayouts(look.Plain)
		}
		switch {
		case ok:
			k.known, k.plain = true, look.Plain
			if changed {
				for _, p := range a.chatPages() {
					p.plainReset()
				}
			}
		case !k.drawn:
			// Nothing was drawn the other way yet.
			k.plain = look.Plain
			fallthrough
		default:
			gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(200 * time.Millisecond)})
		}
	}
	k.drawn = true
	look.Plain = k.plain
	return look
}
