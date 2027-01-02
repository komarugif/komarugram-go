// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"image/color"

	"komarugram/internal/messenger/model"

	"gioui.org/op/paint"
)

type imageTexture struct {
	op   paint.ImageOp
	seen uint64
}

// ImageOp owns Gio's texture identity. Recreate it only when decoded pixels
// change, otherwise even an unchanged photo is converted/uploaded every frame.
type imageOps struct {
	generation uint64
	entries    map[image.Image]imageTexture
	colored    map[coloredKey]cachedImage
	blurred    map[image.Image]cachedImage
	// backdrops are the pictures under media narrower than their tiles.
	backdrops map[backdropKey]cachedImage
	sides     map[sidesKey]pictureSides
	// emoji are the media of the custom emoji drawn: see emojiMessage.
	emoji map[emojiSize]model.Message
}

// emojiSize is a custom emoji at a size in pixels.
type emojiSize struct {
	id int64
	px int
}

// maxEmojiMessages is how many media of custom emoji are kept.
const maxEmojiMessages = 512

// emojiMessage is customEmojiMessage made once: every emoji on screen is
// asked for in every frame.
func (c *imageOps) emojiMessage(id int64, px int) model.Message {
	key := emojiSize{id, px}
	msg, ok := c.emoji[key]
	if !ok {
		if c.emoji == nil || len(c.emoji) >= maxEmojiMessages {
			c.emoji = map[emojiSize]model.Message{}
		}
		msg = customEmojiMessage(id, px)
		c.emoji[key] = msg
	}
	return msg
}

// coloredKey is a picture in a color: see Colored.
type coloredKey struct {
	im image.Image
	c  color.NRGBA
}

type cachedImage struct {
	im   image.Image
	seen uint64
}

// Colored is im's shape in c, its alpha kept, as Telegram Desktop draws a
// custom emoji of the text's color. One is made once while it is drawn,
// and forgotten with its texture.
func (c *imageOps) Colored(im image.Image, col color.NRGBA) image.Image {
	if c.colored == nil {
		c.colored = make(map[coloredKey]cachedImage)
	}
	key := coloredKey{im, col}
	out, ok := c.colored[key]
	if !ok {
		out.im = colorImage(im, col)
	}
	out.seen = c.generation
	c.colored[key] = out
	return out.im
}

// Blurred keeps the spoiler's small picture while its source is on screen.
func (c *imageOps) Blurred(im image.Image) image.Image {
	if im.Bounds().Empty() {
		return nil
	}
	if c.blurred == nil {
		c.blurred = make(map[image.Image]cachedImage)
	}
	out, ok := c.blurred[im]
	if !ok {
		out.im = blurredPicture(im)
	}
	out.seen = c.generation
	c.blurred[im] = out
	return out.im
}

// colorImage is im with every pixel c, of im's alpha times c's.
func colorImage(im image.Image, c color.NRGBA) image.Image {
	b := im.Bounds()
	out := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	for y := 0; y < b.Dy(); y++ {
		for x := 0; x < b.Dx(); x++ {
			_, _, _, a := im.At(b.Min.X+x, b.Min.Y+y).RGBA()
			p := c
			p.A = uint8(uint32(c.A) * (a >> 8) / 255)
			out.SetNRGBA(x, y, p)
		}
	}
	return out
}

func (c *imageOps) BeginFrame() { c.generation++ }
func (c *imageOps) Op(im image.Image) paint.ImageOp {
	if c.entries == nil {
		c.entries = make(map[image.Image]imageTexture)
	}
	texture, ok := c.entries[im]
	if !ok {
		texture.op = paint.NewImageOp(im)
	}
	texture.seen = c.generation
	c.entries[im] = texture
	return texture.op
}

// Release forgets every image, so that a hidden window keeps no pixels
// alive through its texture handles.
func (c *imageOps) Release() {
	c.entries, c.colored, c.blurred, c.backdrops, c.sides, c.emoji = nil, nil, nil, nil, nil, nil
}
func (c *imageOps) EndFrame() {
	for im, texture := range c.entries {
		if texture.seen+1 < c.generation {
			delete(c.entries, im)
		}
	}
	for key, colored := range c.colored {
		if colored.seen+1 < c.generation {
			delete(c.colored, key)
		}
	}
	for im, blurred := range c.blurred {
		if blurred.seen+1 < c.generation {
			delete(c.blurred, im)
		}
	}
	for key, backdrop := range c.backdrops {
		if backdrop.seen+1 < c.generation {
			delete(c.backdrops, key)
		}
	}
	for key, sides := range c.sides {
		if sides.seen+1 < c.generation {
			delete(c.sides, key)
		}
	}
}
