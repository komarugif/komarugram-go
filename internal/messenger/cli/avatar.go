// SPDX-License-Identifier: Unlicense OR MIT

package cli

import (
	"context"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"sync"

	"github.com/gdamore/tcell/v2"
	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/gobold"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"

	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/preferences"
	"komarugram/internal/messenger/stills"
	"komarugram/internal/terminal"
)

// Avatars show, once the settings ask for them, where the terminal has pixels: photos, or letters on a color as
// in the client with windows, which are there until a photo has come too. Drawn
// by characters a face of a few cells is none.

var (
	// listAvatar are the cells of an avatar in the list, whose chats are of two
	// rows, and lineAvatar those of one beside a name.
	listAvatar, lineAvatar = image.Pt(4, listRow), image.Pt(2, 1)
	// avatarTurn has a few photos load at once.
	avatarTurn = make(chan struct{}, 4)
)

// avatarSource knows the photos of chats and people.
type avatarSource interface {
	Avatar(id int64) (model.Message, bool)
}

// face is whose avatar it is.
type face struct {
	id    int64
	saved bool
	title string
}

func faceOf(c model.Chat, title string) face {
	if c.Kind == model.KindSecret {
		// Whom it is with.
		return face{id: c.SecretPeer, title: title}
	}
	return face{id: c.ID, saved: c.Kind == model.KindSaved, title: title}
}

// drawsAvatars reports whether avatars show. By sixels what is behind the text
// is drawn under their corners: the terminal must have told it.
func (a *App) drawsAvatars() bool {
	p := &a.pictures
	if p.canvas == nil || !a.Preferences.Global().Terminal.Avatars {
		return false
	}
	_, ground := p.canvas.TextColors()
	return !p.still || ground != nil
}

// avatar is the rows of the avatar of f, in cells: its photo, its letters while
// that is not there, and a plate of characters while these are not.
func (a *App) avatar(f face, size image.Point) []line {
	letters := model.Initials(f.title)
	shade := model.AvatarColors[model.AvatarColorIndex(f.id)]
	if f.saved {
		letters, shade = "", model.AvatarColors[model.SavedAvatarColor]
	}
	plate := avatarPlate(letters, shade, size)
	show := func(one *picture) []line {
		one.graphic.Over(func(column, row int) (string, tcell.Style) {
			cell := plate[row][column]
			return cell.text, cell.style
		})
		return one.rows
	}
	corners := min(max(a.Preferences.Global().Look.AvatarCorners, 0), preferences.AvatarRound)
	if source, ok := storeAs[avatarSource](a); ok && !f.saved {
		if m, ok := source.Avatar(f.id); ok && m.Media != nil {
			store := a.session.Store
			photo := a.rounded(fmt.Sprintf("%s@%d", m.Media.ID, corners), size, corners, func(ctx context.Context, side int) (image.Image, error) {
				avatarTurn <- struct{}{}
				defer func() { <-avatarTurn }()
				data, err := store.Media(ctx, m)
				if err != nil {
					return nil, err
				}
				return stills.Decode(ctx, data, func(w, h int) image.Point {
					// All of the circle is filled, whatever the photo's shape is.
					least := max(min(w, h), 1)
					return image.Pt((w*side+least-1)/least, (h*side+least-1)/least)
				})
			})
			if photo.rows != nil {
				return show(photo)
			}
		}
	}
	drawn := a.rounded(fmt.Sprintf("letters/%06x/%s/%v@%d", shade, letters, f.saved, corners), size, corners, func(_ context.Context, side int) (image.Image, error) {
		if f.saved {
			return bookmarkOn(rgb(shade), side), nil
		}
		return lettersOn(letters, rgb(shade), side)
	})
	if drawn.rows != nil {
		return show(drawn)
	}
	return plate
}

func rgb(c uint32) color.RGBA {
	return color.RGBA{uint8(c >> 16), uint8(c >> 8), uint8(c), 0xff}
}

// avatarPlate is an avatar of characters.
func avatarPlate(letters string, shade uint32, size image.Point) []line {
	style := tcell.StyleDefault.Background(tcell.NewHexColor(int32(shade))).Foreground(tcell.ColorWhite).Bold(true)
	rows := make([]line, size.Y)
	for y := range rows {
		rows[y] = make(line, size.X)
		for x := range rows[y] {
			rows[y][x] = span{" ", style}
		}
	}
	at := (size.X - 1) / 2
	for _, r := range letters {
		if at < size.X && terminal.Width(string(r)) == 1 {
			rows[0][at].text = string(r)
		}
		if at++; size.X <= 2 {
			break
		}
	}
	return rows
}

// rounded is the picture of a square im makes, of so many pixels at a side, cut
// round and in the middle of its cells; on its way at first.
func (a *App) rounded(name string, size image.Point, corners int, im func(ctx context.Context, side int) (image.Image, error)) *picture {
	p := &a.pictures
	key := pictureKey{media: "avatar@" + name, size: size, cell: p.cell}
	one, fresh := p.keep(key)
	if !fresh {
		return one
	}
	ctx, canvas := a.ctx, p.canvas
	_, ground := canvas.TextColors()
	if !p.still {
		ground = nil
	}
	failed := func(err error) { one.err = err }
	a.do("draw an avatar", failed, func() func() {
		ctx, cancel := context.WithTimeout(ctx, pictureTimeout)
		defer cancel()
		room := image.Pt(size.X*key.cell.X, size.Y*key.cell.Y)
		side := min(room.X, room.Y)
		whole, err := im(ctx, side)
		if err != nil {
			return func() { failed(err) }
		}
		graphic, err := canvas.Upload(onGround(cutRound(whole, side, corners), room, ground), size)
		if err != nil {
			return func() { failed(err) }
		}
		return p.show(canvas, key, one, graphic)
	})
	return one
}

// cutRound is the middle of im, side by side pixels, its corners rounded: by
// preferences.AvatarRound to a circle.
func cutRound(im image.Image, side, corners int) *image.RGBA {
	out := image.NewRGBA(image.Rect(0, 0, side, side))
	b := im.Bounds()
	draw.Draw(out, out.Rect, im, b.Min.Add(b.Size().Sub(out.Rect.Size()).Div(2)), draw.Src)
	const parts = 4
	radius := float64(side) / 2 * float64(corners) / preferences.AvatarRound
	for y := range side {
		for x := range side {
			// How much of the pixel is within, by so many points of it.
			in := 0
			for i := range parts * parts {
				px, py := float64(x)+(float64(i%parts)+.5)/parts, float64(y)+(float64(i/parts)+.5)/parts
				dx := max(radius-px, px-(float64(side)-radius), 0)
				dy := max(radius-py, py-(float64(side)-radius), 0)
				if dx*dx+dy*dy <= radius*radius {
					in++
				}
			}
			if in == parts*parts {
				continue
			}
			pix := out.Pix[out.PixOffset(x, y):][:4]
			for i := range pix {
				pix[i] = uint8(int(pix[i]) * in / (parts * parts))
			}
		}
	}
	return out
}

// letterFont is what the letters are drawn in: it has Latin, Greek and Cyrillic.
var letterFont = sync.OnceValues(func() (*opentype.Font, error) { return opentype.Parse(gobold.TTF) })

// lettersOn draws letters in white on a square of a color: the first alone where
// two would not be read. Those the font lacks are left out.
func lettersOn(letters string, shade color.Color, side int) (image.Image, error) {
	out := image.NewRGBA(image.Rect(0, 0, side, side))
	draw.Draw(out, out.Rect, image.NewUniform(shade), image.Point{}, draw.Src)
	f, err := letterFont()
	if err != nil {
		return nil, err
	}
	const readable = 24
	size, runes := float64(side)*.45, []rune(letters)
	if side < readable {
		size, runes = float64(side)*.7, runes[:min(len(runes), 1)]
	}
	face, err := opentype.NewFace(f, &opentype.FaceOptions{Size: size, DPI: 72, Hinting: font.HintingNone})
	if err != nil {
		return nil, err
	}
	defer face.Close()
	words := ""
	for _, r := range runes {
		if _, ok := face.GlyphAdvance(r); ok {
			words += string(r)
		}
	}
	bounds, _ := font.BoundString(face, words)
	middle := fixed.I(side) / 2
	d := font.Drawer{Dst: out, Src: image.White, Face: face, Dot: fixed.Point26_6{
		X: middle - (bounds.Min.X+bounds.Max.X)/2,
		Y: middle - (bounds.Min.Y+bounds.Max.Y)/2,
	}}
	d.DrawString(words)
	return out, nil
}

// bookmarkOn draws the bookmark of Saved Messages on a square of a color.
func bookmarkOn(shade color.Color, side int) image.Image {
	out := image.NewRGBA(image.Rect(0, 0, side, side))
	draw.Draw(out, out.Rect, image.NewUniform(shade), image.Point{}, draw.Src)
	w, h := max(side*3/8, 3), max(side/2, 4)
	left, top := (side-w)/2, (side-h)/2
	for y := range h {
		for x := range w {
			// A notch from below, as high as half the width.
			if deep := min(x, w-1-x); y < h-deep-1 || w < 5 && y < h-1 {
				out.Set(left+x, top+y, color.White)
			}
		}
	}
	return out
}
