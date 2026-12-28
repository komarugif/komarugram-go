// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"bytes"
	"context"
	"image"
	"image/jpeg"

	"gio-mw/token"
	"gioui.org/io/event"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/widget"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/sendfiles"
)

// photoChange changes the photo of the profile shown, where the account may: a
// right click on the avatar, or a finger held on it, opens a menu that asks for
// a file, and a dialog shows what will become of it before it is set.
type photoChange struct {
	hold    menuPress
	menu    manageMenu
	results chan photoChanged
	cancel  context.CancelFunc

	modal   modal
	yes, no surface
	loader  loadingIndicator
	// path is the picture chosen, preview the photo it makes.
	path    string
	paths   []string
	preview image.Image
	sending bool
}

// photoChanged is a picture chosen, none if its path is empty, or, when set, what
// setting it came to.
type photoChanged struct {
	path    string
	paths   []string
	preview image.Image
	set     bool
	err     error
}

func (p *chatInfo) photoSetter() (model.ProfilePhotoSetter, bool) {
	setter, ok := p.source.(model.ProfilePhotoSetter)
	return setter, ok && p.chat.ID != 0 && setter.CanSetProfilePhoto(p.chat.ID)
}

func (c *photoChange) stop() {
	if c.cancel != nil {
		c.cancel()
	}
	removeCopies(c.paths)
	*c = photoChange{}
}

func (p *chatInfo) photoLabel(l localization.Catalog) string {
	switch p.chat.Kind {
	case model.KindGroup:
		return l.T("profile.set_photo_group")
	case model.KindChannel:
		return l.T("profile.set_photo_channel")
	}
	return l.T("profile.set_photo")
}

// runPhoto does work off the frame, whose answer update takes.
func (p *chatInfo) runPhoto(work func(context.Context) photoChanged) {
	c := &p.photo
	ctx, cancel := context.WithCancel(context.Background())
	results := make(chan photoChanged, 1)
	c.results, c.cancel = results, cancel
	invalidate := p.invalidate
	go func() {
		defer crash.Recover("profile photo", func(e *crash.Panic) { results <- photoChanged{err: e}; invalidate() })
		defer cancel()
		results <- work(ctx)
		invalidate()
	}()
}

func (p *chatInfo) choosePhoto() {
	p.runPhoto(func(ctx context.Context) photoChanged {
		f := chooseFile(ctx, &imageFiles)
		if f.err != nil || f.path == "" || ctx.Err() != nil {
			return photoChanged{err: f.err}
		}
		return photoOf(f.path)
	})
}

// photoOf shows what photo the picture at path makes.
func photoOf(path string) photoChanged {
	out := photoChanged{path: path, paths: []string{path}}
	photo, err := sendfiles.PrepareProfilePhoto(path)
	if err != nil {
		out.err = model.ErrMediaInvalid
		return out
	}
	out.preview, out.err = jpeg.Decode(bytes.NewReader(photo.JPEG))
	return out
}

// updatePhoto takes what was asked of the photo; it reports whether the menu or
// the dialog of it is over the info.
func (p *chatInfo) updatePhoto(gtx layout.Context, l localization.Catalog) bool {
	c := &p.photo
	select {
	case r := <-c.results:
		c.results, c.cancel = nil, nil
		switch {
		case r.set && r.err == nil:
			c.modal.Close()
			c.sending = false
			p.modal.Toast(l.T("profile.photo_set"))
			p.loadProfile()
		case r.set:
			c.sending = false
			c.modal.Toast(editFailureText(r.err, l))
		case r.err != nil:
			removeCopies(r.paths)
			p.modal.Toast(editFailureText(r.err, l))
		case r.path != "":
			c.path, c.paths, c.preview = r.path, r.paths, r.preview
			c.modal.Open()
		}
	default:
	}
	if _, ok := c.hold.Update(gtx, &c.hold); ok && c.results == nil && !p.inSection() {
		if _, can := p.photoSetter(); can {
			c.menu.show(manageAction{iconAttachPhoto, p.photoLabel(l), p.choosePhoto})
		}
	}
	if c.menu.update(gtx) {
		return true
	}
	if !c.modal.Shown() {
		return false
	}
	c.modal.Update(gtx, c.sending)
	if c.no.Clicked(gtx) && !c.sending {
		c.modal.Close()
	}
	if c.yes.Clicked(gtx) && !c.sending && !c.modal.closing {
		if setter, ok := p.photoSetter(); ok {
			c.sending = true
			chat, path := p.chat.ID, c.path
			p.runPhoto(func(ctx context.Context) photoChanged {
				return photoChanged{set: true, err: setter.SetProfilePhoto(ctx, chat, path, nil)}
			})
		}
	}
	return true
}

// layoutPhoto draws the menu and the dialog over the info.
func (p *chatInfo) layoutPhoto(gtx layout.Context, l localization.Catalog) {
	c := &p.photo
	c.menu.layout(gtx)
	if !c.modal.Shown() {
		return
	}
	c.modal.confirms(&c.yes.click)
	shown := c.modal.Layout(gtx, c.sending, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(360))
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		return c.modal.Card(gtx, func(gtx layout.Context) layout.Dimensions {
			return manageColumn(gtx, func(gtx layout.Context) layout.Dimensions {
				return label(gtx, p.photoLabel(l), token.TypestyleTitleLarge, scheme(gtx).Surface.OnColor, 2)
			}, func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: 20, Bottom: 20}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						px := min(gtx.Constraints.Max.X, gtx.Dp(200))
						size := image.Pt(px, px)
						defer avatarShape(gtx, size).Push(gtx.Ops).Pop()
						gtx.Constraints = layout.Exact(size)
						return widget.Image{Src: p.renderer.images.Op(c.preview), Fit: widget.Cover}.Layout(gtx)
					})
				})
			}, func(gtx layout.Context) layout.Dimensions {
				if c.sending {
					return c.loader.centered(gtx, l, 36)
				}
				return folderDialogActions(gtx, &c.no, l.T("page.cancel"), &c.yes, l.T("profile.set_photo_do"))
			})
		}, defaultCardPadding)
	})
	if !shown {
		c.stop()
	}
}

// layoutPhotoHold takes the presses that ask for the menu of the avatar drawn, of
// size.
func (p *chatInfo) layoutPhotoHold(gtx layout.Context, size image.Point) {
	if _, ok := p.photoSetter(); !ok {
		return
	}
	defer pointer.PassOp{}.Push(gtx.Ops).Pop()
	defer clip.Rect{Max: size}.Push(gtx.Ops).Pop()
	event.Op(gtx.Ops, &p.photo.hold)
}
