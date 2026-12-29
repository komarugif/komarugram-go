// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"math"

	"gio-mw/wdk"

	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/widget"

	"komarugram/internal/messenger/model"
)

// avatarViewerTarget tracks the avatar as it was laid out, including the
// scale that the profile cover uses as the avatar moves into its header.
type avatarViewerTarget struct {
	widget.Clickable
	viewer  *mediaViewer
	release byte
	shape   clip.RRect
	scale   float32
	origin  image.Point
	located bool
}

func (t *avatarViewerTarget) Clicked(gtx layout.Context) bool {
	if t.viewer != nil {
		// Register the release filter before the gesture completes.
		t.origin, t.located = t.viewer.openPointer.origin(gtx, &t.release, t.scale)
	}
	return t.Clickable.Clicked(gtx)
}

func (t *avatarViewerTarget) layout(gtx layout.Context, scale float32, draw layout.Widget) layout.Dimensions {
	dims := t.Clickable.Layout(gtx, draw)
	focusMark(gtx, &t.Clickable, dims.Size, avatarShape(gtx, dims.Size).NW)
	if t.viewer != nil && gtx.Enabled() {
		t.shape, t.scale = avatarShape(gtx, dims.Size), scale
		trackViewerRelease(gtx, &t.release, dims.Size)
	}
	return dims
}

// viewerAvatar draws the avatar at an opening target.
func (a *App) viewerAvatar(target *avatarViewerTarget) avatarLayout {
	target.viewer = a.viewer
	return a.layoutAvatar
}

// animateAvatarOpening seeds the viewer with the uncropped avatar photo.
// It can reuse that picture at once even without a pointer or animation.
func (a *App) animateAvatarOpening(gtx layout.Context, t *avatarViewerTarget, chat model.Chat, animate bool) {
	o := &a.viewer.opening
	im := a.photoOf(chat.ID, chat.Kind)
	o.tile.picture = im
	if !animate {
		return
	}
	travel := wdk.AnimationAllowed(gtx, wdk.AnimationViewerAttachment)
	if travel || wdk.AnimationAllowed(gtx, wdk.AnimationViewer) {
		o.start = gtx.Now
	}
	if !travel || !t.located || im == nil || im.Bounds().Empty() {
		return
	}
	side := int(math.Round(float64(float32(t.shape.Rect.Dx()) * t.scale)))
	if side <= 0 {
		return
	}
	radius := min(side/2, int(math.Round(float64(float32(t.shape.NW)*t.scale))))
	bounds := image.Rectangle{Min: t.origin, Max: t.origin.Add(image.Pt(side, side))}
	o.source = &t.Clickable
	o.tile = viewerOpenTile{
		picture: im, shape: clip.UniformRRect(bounds, radius), visible: bounds,
		fit: widget.Cover, position: layout.NW, scaleCorners: true,
	}
}
