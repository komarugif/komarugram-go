// SPDX-License-Identifier: Unlicense OR MIT

package cli

import (
	"context"
	"errors"
	"image"
	"image/color"
	"image/draw"
	_ "image/jpeg"
	_ "image/png"
	"slices"
	"strings"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/stills"
	"komarugram/internal/terminal"
	"komarugram/pkg/resample"
	_ "komarugram/pkg/webp"
)

// cellPixels is how many pixels of a picture tview draws a cell of, each way.
const cellPixels = 8

// pictureTimeout is how long a picture may take to come.
const pictureTimeout = 2 * time.Minute

// picture is one drawn in cells, or on its way to be.
type picture struct {
	// size is in cells, known before the picture is there.
	size image.Point
	rows []line
	err  error
	used uint64
	// moves is set for the still of a custom emoji that moves.
	moves bool
	// free has the terminal forget the picture, nil for one of block
	// elements, and graphic is it.
	free    func()
	graphic *terminal.Graphic
	// reel is set for a GIF that plays.
	reel *reel
	// private is set for one of a secret chat, or of media opened for a while.
	private bool
}

// canvas is a screen that may show pictures in pixels.
type canvas interface {
	// Graphics is by kitty's protocol, which keeps pictures and moves them;
	// Sixel by sixels alone, for a picture that stands still, with characters
	// under it for while it moves: MostPixels is how large it may be, zero
	// when that is not known.
	Graphics() bool
	Sixel() bool
	MostPixels() image.Point
	CellPixels() image.Point
	// TextColors are the terminal's of the text and of what is behind it, nil
	// for one it did not tell.
	TextColors() (text, ground color.Color)
	Upload(im image.Image, cells image.Point) (*terminal.Graphic, error)
	// UploadFrames sends one that moves, by kitty's protocol alone, Step has
	// all such show the frame of a step, and Moves tells whether there is any.
	UploadFrames(im image.Image, frames int, cells image.Point) (*terminal.Graphic, error)
	Step(step int64)
	Moves() bool
	// A reel is sent a frame at a time, by kitty's protocol alone: see
	// terminal.Screen.
	OpenReel(cells image.Point) (*terminal.Graphic, error)
	AddFrame(reel *terminal.Graphic, im image.Image) error
	EndReel(reel *terminal.Graphic)
	PassReel(reel *terminal.Graphic)
	HoldReel(reel *terminal.Graphic, held bool) (at int)
	SeekReel(reel *terminal.Graphic, at int)
	ReelRoom(ctx context.Context, reel *terminal.Graphic, wait time.Duration) (bool, error)
	Free(*terminal.Graphic)
}

// pictureKey is what a drawn picture hangs on.
type pictureKey struct {
	media  string
	size   image.Point
	colors int
	// step is of the frame of a sticker of a set that stands still, 0 for the
	// one it shows by at first.
	step int
	// cell is the size of a cell of a picture in pixels, zero for one of
	// block elements.
	cell image.Point
}

// maxPictures is how many drawn pictures are kept: those of the screen, and
// those a scroll goes back to. A screen of albums may have more.
const maxPictures = 48

// maxSmall is that for those of a few cells, emoji and avatars, which are many
// and hold little.
const (
	maxSmall   = 400
	smallCells = 8
)

// small reports whether the picture is of a few cells.
func (k pictureKey) small() bool { return k.size.X*k.size.Y <= smallCells }

// pictures draw what messages show, aside. They belong to Run's goroutine,
// but for the drawing.
type pictures struct {
	kept map[pictureKey]*picture
	use  uint64
	// frame is use as this frame began, and before as the last one did.
	frame, before uint64
	// turn has two drawn at once.
	turn chan struct{}
	// colors and aspect are the terminal's.
	colors int
	aspect float64
	// canvas is the screen when it shows pictures in pixels, nil otherwise,
	// and cell the size of its cells. still is set for one whose pictures are
	// to stand still for that, and most is how large they may be.
	canvas canvas
	cell   image.Point
	still  bool
	most   image.Point
	// text is the color of the text and ground that behind it, nil where the
	// terminal did not tell.
	text, ground color.Color
}

func newPictures() pictures {
	return pictures{kept: map[pictureKey]*picture{}, turn: make(chan struct{}, 2), colors: 256, aspect: 0.5}
}

// on has the pictures be for screen from now on; blocks has them drawn by
// characters whatever it can do.
func (p *pictures) on(screen tcell.Screen, blocks bool) {
	p.colors, p.canvas, p.still = screen.Colors(), nil, false
	p.before, p.frame = p.frame, p.use
	p.text, p.ground = nil, nil
	if s, ok := screen.(interface{ TextColors() (_, _ color.Color) }); ok {
		p.text, p.ground = s.TextColors()
	}
	if s, ok := screen.(interface{ CellAspect() float64 }); ok {
		p.aspect = s.CellAspect()
	}
	if c, ok := screen.(canvas); ok && !blocks && (c.Graphics() || c.Sixel()) {
		p.canvas, p.still, p.most = c, !c.Graphics(), c.MostPixels()
		if p.cell = c.CellPixels(); p.cell.X <= 0 || p.cell.Y <= 0 {
			// A cell of a usual size.
			p.cell = image.Pt(10, 20)
		}
	}
}

// textColor is the color of the text, or a gray to be seen on any ground.
func (p *pictures) textColor() color.Color {
	if p.text == nil {
		return color.RGBA{0x90, 0x90, 0x90, 0xff}
	}
	return p.text
}

// cellShape is the width of a cell to its height.
func (p *pictures) cellShape() float64 {
	if p.canvas != nil {
		return float64(p.cell.X) / float64(p.cell.Y)
	}
	return p.aspect
}

// drop lets go of one.
func (p *pictures) drop(key pictureKey) {
	if one := p.kept[key]; one != nil && one.free != nil {
		one.free()
	}
	delete(p.kept, key)
}

// keep is the picture kept under key, or a fresh one, which is to be drawn, in
// place of some not shown of late.
func (p *pictures) keep(key pictureKey) (one *picture, fresh bool) {
	p.use++
	if kept := p.kept[key]; kept != nil {
		kept.used = p.use
		return kept, false
	}
	most, like := maxPictures, 0
	if key.small() {
		most = maxSmall
	}
	for k := range p.kept {
		if k.small() == key.small() {
			like++
		}
	}
	for k, old := range p.kept {
		if like < most {
			break
		}
		if k.small() == key.small() && old.used <= p.before {
			p.drop(k)
			like--
		}
	}
	one = &picture{size: key.size, used: p.use}
	p.kept[key] = one
	return one, true
}

// show has one, kept under key, be graphic, which the canvas has. What it
// returns is for Run's goroutine.
func (p *pictures) show(canvas canvas, key pictureKey, one *picture, graphic *terminal.Graphic) func() {
	rows := graphicRows(graphic, key.size)
	return func() {
		if p.kept[key] != one {
			// Let go of meanwhile.
			canvas.Free(graphic)
			return
		}
		one.rows, one.graphic, one.free = rows, graphic, func() { canvas.Free(graphic) }
	}
}

// dropAll lets go of all.
func (p *pictures) dropAll() {
	for key := range p.kept {
		p.drop(key)
	}
}

// maxStill is the most pixels a side of a video's still is drawn with: it is
// smaller than the video, and stretched.
const maxStill = 1280

// still is the picture of what m carries at the size of w by h pixels, as a
// message whose media it is: a photo, a sticker, or the still of a video; false
// when it has none.
func still(m model.Message, w, h int) (model.Message, bool) {
	if m.Media == nil {
		return m, false
	}
	switch {
	case m.StoryOf != nil && !m.StoryShown():
		return m, false
	case m.Media.LocalPreview != nil && m.Kind == model.MessagePhoto:
		// One on its way to Telegram has nothing there yet.
		return m.WithMedia(m.Media.LocalPreview), true
	case m.Kind == model.MessageSticker:
		// Itself, by a frame of one that moves.
		return m, true
	case m.Kind == model.MessagePhoto, m.StoryOf != nil && !m.StoryOf.Video:
		return m.WithMedia(m.Media.Variant(w, h)), true
	case m.Kind == model.MessageVideo, m.Kind == model.MessageGIF, m.Kind == model.MessageRound, m.StoryOf != nil:
		if m.Media.Thumbnail != nil {
			m = m.WithMedia(m.Media.Thumbnail)
			m.Kind = model.MessagePhoto
			return m, true
		}
	}
	return m, false
}

// fitCells is the size in cells of a picture of w by h in a box of cells, the
// width of a cell being aspect of its height.
func fitCells(w, h int, box image.Point, aspect float64) image.Point {
	if w <= 0 || h <= 0 {
		return box
	}
	rows := func(columns int) int { return int(float64(columns)*aspect*float64(h)/float64(w) + 0.5) }
	size := image.Pt(box.X, rows(box.X))
	if size.Y > box.Y {
		size = image.Pt(int(float64(box.Y)*float64(w)/float64(h)/aspect+0.5), box.Y)
	}
	return image.Pt(min(max(size.X, 1), box.X), min(max(size.Y, 1), box.Y))
}

// pixelCells is fitCells for a picture in pixels: no more cells than a picture
// of w by h fills as it is. Stretched, a small one is only blurred.
func pixelCells(w, h int, box, cell image.Point) image.Point {
	whole := image.Pt((w+cell.X-1)/cell.X, (h+cell.Y-1)/cell.Y)
	if w <= 0 || h <= 0 || whole.X > box.X || whole.Y > box.Y {
		return fitCells(w, h, box, float64(cell.X)/float64(cell.Y))
	}
	return whole
}

// filling is the size of a picture of size of, made as large as fits in size.
func filling(of, size image.Point) image.Point {
	scale := min(float64(size.X)/float64(of.X), float64(size.Y)/float64(of.Y))
	return image.Pt(min(max(int(float64(of.X)*scale+0.5), 1), size.X), min(max(int(float64(of.Y)*scale+0.5), 1), size.Y))
}

// inCells is the picture in data as large as its cells are, to the pixel: a
// terminal scales what is not, and Konsole does by repeating rows and columns,
// which breaks letters. A picture fills them but for its shape, and is not
// made larger than it is unless stretch is set. What is left at its sides is
// transparent, or with solid set of the color of its edge: something else is
// under it.
func inCells(ctx context.Context, data []byte, size image.Point, stretch, solid bool) (image.Image, error) {
	im, err := stills.Decode(ctx, data, func(w, h int) image.Point {
		if w <= size.X && h <= size.Y && !stretch {
			return image.Pt(w, h)
		}
		return filling(image.Pt(w, h), size)
	})
	if err != nil || im.Rect.Size() == size {
		return im, err
	}
	whole := image.NewRGBA(image.Rectangle{Max: size})
	in := im.Rect.Sub(im.Rect.Min).Add(size.Sub(im.Rect.Size()).Div(2))
	draw.Draw(whole, in, im, im.Rect.Min, draw.Src)
	if solid && !in.Empty() {
		for y := range size.Y {
			for x := range size.X {
				if at := image.Pt(x, y); !at.In(in) {
					whole.SetRGBA(x, y, whole.RGBAAt(min(max(x, in.Min.X), in.Max.X-1), min(max(y, in.Min.Y), in.Max.Y-1)))
				}
			}
		}
	}
	return whole, nil
}

// keyOf is what the picture of m in a box of cells hangs on, its size with it,
// and the message whose media it is; false when it has none.
func (p *pictures) keyOf(m model.Message, box image.Point) (of model.Message, key pictureKey, ok bool) {
	if box.X <= 0 || box.Y <= 0 {
		return m, key, false
	}
	box = image.Pt(min(box.X, terminal.MaxGraphicCells), min(box.Y, terminal.MaxGraphicCells))
	cell := image.Pt(cellPixels, 2*cellPixels)
	if p.canvas != nil {
		cell = p.cell
		if p.still && p.most.X > 0 && p.most.Y > 0 {
			box = image.Pt(min(box.X, max(p.most.X/cell.X, 1)), min(box.Y, max(p.most.Y/cell.Y, 1)))
		}
	}
	if of, ok = still(m, box.X*cell.X, box.Y*cell.Y); !ok {
		return m, key, false
	}
	// The whole media tells the shape: a still may lack its size.
	w, h := of.Media.Width, of.Media.Height
	if w <= 0 || h <= 0 {
		w, h = m.Media.Width, m.Media.Height
	}
	key = pictureKey{media: of.Media.ID, colors: p.colors}
	if p.canvas == nil {
		key.size = fitCells(w, h, box, p.aspect)
	} else {
		// As large as the whole media is, not the rendition taken.
		if m.Media.Width > 0 && m.Media.Height > 0 && m.Media.LocalPreview == nil {
			w, h = m.Media.Width, m.Media.Height
		}
		if fit := resample.Fit(w, h, image.Pt(maxStill, maxStill), false); m.Kind != model.MessagePhoto {
			w, h = fit.X, fit.Y
		}
		key.cell, key.size = cell, pixelCells(w, h, box, cell)
	}
	return of, key, true
}

// drawn is the picture of m in a box of cells, nil when it has none; one not
// drawn yet is put on its way. automatic is one nobody asked for, among the
// messages: the settings say whether it downloads.
func (a *App) drawn(m model.Message, box image.Point, automatic bool) *picture {
	of, key, ok := a.pictures.keyOf(m, box)
	if !ok {
		return nil
	}
	return a.draw(m, of, key, automatic)
}

// draw is drawn for what keyOf told. A key without a size of a cell is of a
// picture drawn with characters, on any terminal.
func (a *App) draw(m, of model.Message, key pictureKey, automatic bool) *picture {
	p, store := &a.pictures, a.shownStore()
	photo, cell := m.Kind == model.MessagePhoto, key.cell
	if kept := p.kept[key]; kept != nil && !automatic && errors.Is(kept.err, model.ErrNotAutomatic) {
		// Now it is asked for.
		p.drop(key)
	}
	one, fresh := p.keep(key)
	if !fresh {
		return one
	}
	one.private = isTimed(m) || model.IsSecretDialog(m.Key.ChatID)
	ctx, turn, canvas, solid := a.ctx, p.turn, p.canvas, p.still
	sticker, text, ground := m.Kind == model.MessageSticker, p.textColor(), p.ground
	if automatic && photo {
		// Stills are small, and under no rule.
		ctx = model.AutomaticDownload(ctx)
	}
	failed := func(err error) { one.err = err }
	a.do("draw a picture", failed, func() func() {
		turn <- struct{}{}
		defer func() { <-turn }()
		ctx, cancel := context.WithTimeout(ctx, pictureTimeout)
		defer cancel()
		var data []byte
		var err error
		if strings.HasPrefix(of.Media.ID, attachedMedia) {
			data = of.Media.Preview
		} else if data, err = store.Media(ctx, of); err != nil {
			return func() { failed(err) }
		}
		if sticker {
			return a.drawSticker(ctx, m.Media, data, key, one, canvas, text, ground)
		}
		if cell == (image.Point{}) {
			im, err := stills.Decode(ctx, data, func(int, int) image.Point {
				return image.Pt(key.size.X*cellPixels, key.size.Y*cellPixels)
			})
			if err != nil {
				return func() { failed(err) }
			}
			rows := blockRows(im, key.size, key.colors)
			return func() { one.rows = rows }
		}
		im, err := inCells(ctx, data, image.Pt(key.size.X*cell.X, key.size.Y*cell.Y), !photo, solid)
		if err != nil {
			return func() { failed(err) }
		}
		graphic, err := canvas.Upload(im, key.size)
		if err != nil {
			return func() { failed(err) }
		}
		return p.show(canvas, key, one, graphic)
	})
	return one
}

// blockRows draws im with tview's Image, by block elements, as rows of text:
// the history shows a part of a picture as it does of a text.
func blockRows(im image.Image, size image.Point, colors int) []line {
	to := &cells{size: size, rows: make([]line, size.Y)}
	for y := range to.rows {
		to.rows[y] = make(line, size.X)
	}
	widget := tview.NewImage().SetImage(im).SetSize(size.Y, size.X).SetColors(max(colors, 2)).SetAspectRatio(1)
	widget.SetRect(0, 0, size.X, size.Y)
	widget.Draw(to)
	return to.rows
}

// graphicRows are the rows of cells the terminal shows g in.
func graphicRows(g *terminal.Graphic, size image.Point) []line {
	rows := make([]line, size.Y)
	for y := range rows {
		rows[y] = make(line, size.X)
		for x := range rows[y] {
			rows[y][x].text, rows[y][x].style = g.Cell(x, y)
		}
	}
	return rows
}

// cells is a screen that keeps what is drawn on it: as much of one as the
// image needs.
type cells struct {
	tcell.Screen
	size image.Point
	rows []line
}

func (c *cells) Size() (int, int) { return c.size.X, c.size.Y }

func (c *cells) SetContent(x, y int, r rune, _ []rune, style tcell.Style) {
	if x >= 0 && y >= 0 && x < c.size.X && y < c.size.Y {
		c.rows[y][x] = span{string(r), style}
	}
}

// The most cells a picture among the messages takes.
const (
	inlineWidth, inlineHeight = 48, 14
)

// inlinePicture is the rows of m's picture among the messages, in a box of cells;
// none unless the settings ask for it. The room of one under a spoiler is
// filled, and the picture is not asked for.
func (a *App) inlinePicture(v *chatView, m model.Message, box image.Point) []line {
	if !a.Preferences.Global().Terminal.PicturesInHistory {
		return nil
	}
	if m.Kind == model.MessageSticker {
		box = image.Pt(min(box.X, stickerBox.X), min(box.Y, stickerBox.Y))
	}
	if a.hidden(v, m) {
		_, key, ok := a.pictures.keyOf(m, box)
		if !ok {
			return nil
		}
		return covering(key.size)
	}
	if rows, ok := a.waved(v, m, box); ok {
		return rows
	}
	var p *picture
	if a.pictures.still {
		p = a.settling(m, box)
	} else {
		p = a.playing(m, box, true)
	}
	switch {
	case p == nil || p.err != nil:
		return nil
	case p.rows == nil:
		// Its room is kept, for the history not to jump as it comes.
		rows := make([]line, p.size.Y)
		for i := range rows {
			rows[i] = styled(repeat("·", p.size.X), dim)
		}
		return rows
	}
	return p.rows
}

// settling is the picture of m for a terminal that shows it in pixels only while
// it stands still: over one of characters, which is there at once and as the
// history scrolls.
func (a *App) settling(m model.Message, box image.Point) *picture {
	of, key, ok := a.pictures.keyOf(m, box)
	if !ok {
		return nil
	}
	rough := key
	rough.cell = image.Point{}
	under := a.draw(m, of, rough, true)
	if under.rows == nil {
		return under
	}
	// Asked for after the rough one, for which it was downloaded.
	sharp := a.draw(m, of, key, true)
	if sharp.rows == nil {
		return under
	}
	rows := under.rows
	sharp.graphic.Over(func(column, row int) (string, tcell.Style) {
		cell := rows[row][column]
		return cell.text, cell.style
	})
	return sharp
}

// shownPicture is the picture open over the chat.
type shownPicture struct {
	chat int64
	// items are the photos and videos it goes through, the oldest first, as
	// far as they are known; ended tells the ends there is nothing after.
	items   []model.Message
	at      int
	ended   [2]bool
	loading bool
	// timed is set for one opened for a while, which is alone: seen once a frame
	// had it, and until when it stays, zero for as long as it is open.
	timed, seen bool
	until       time.Time
}

func (s *shownPicture) message() model.Message { return s.items[s.at] }

// inGallery reports whether m is one of what the pictures of a chat go
// through: as in the viewer, its photos and videos.
func inGallery(m model.Message) bool {
	_, ok := still(m, 1, 1)
	return ok && m.StoryOf == nil && !isTimed(m) && (m.Kind == model.MessagePhoto || m.Kind == model.MessageVideo)
}

// showPicture opens m over the chat, and reports whether it has a picture.
func (a *App) showPicture(m model.Message) bool {
	if _, ok := still(m, 1, 1); !ok && !a.plays(m) {
		return false
	}
	s := &shownPicture{chat: a.chat.chat.ID}
	for _, known := range a.chat.each() {
		if known.Key.MessageID == m.Key.MessageID || inGallery(known) && !known.Local() {
			s.items = append(s.items, known)
		}
	}
	s.at = slices.IndexFunc(s.items, func(o model.Message) bool { return o.Key.MessageID == m.Key.MessageID })
	if s.at < 0 {
		s.items, s.at = []model.Message{m}, 0
	}
	a.shown = s
	return true
}

// closePicture goes back to the chat, at the picture shown last.
func (a *App) closePicture() {
	s := a.shown
	a.shown = nil
	a.forgetTimed(s)
	if a.chat != nil && a.chat.chat.ID == s.chat {
		a.chat.choose(s.message().Key.MessageID)
	}
}

// stepPicture shows the next picture, or with dir below zero the one before,
// asking the store for those of the chat not loaded.
func (a *App) stepPicture(dir int) {
	s := a.shown
	if s.timed {
		return
	}
	if next := s.at + dir; next >= 0 && next < len(s.items) {
		s.at = next
		return
	}
	side := 0
	if dir > 0 {
		side = 1
	}
	source, ok := a.shownStore().(model.PhotoGallery)
	if !ok || s.ended[side] {
		a.tell(a.catalog().T("cli.picture_last"))
		return
	}
	if s.loading {
		return
	}
	s.loading = true
	anchor, ctx := s.message().Key.MessageID, a.ctx
	failed := func(err error) {
		s.loading = false
		a.tell(a.catalog().Format("cli.picture_failed", map[string]string{"error": err.Error()}))
	}
	a.do("page the pictures", failed, func() func() {
		ctx, cancel := context.WithTimeout(ctx, pictureTimeout)
		defer cancel()
		page, err := source.ChatPhotos(ctx, s.chat, anchor, dir, 20)
		return func() {
			if err != nil {
				failed(err)
				return
			}
			s.loading, s.ended[side] = false, !page.More
			at := s.message().Key.MessageID
			for _, m := range page.Messages {
				if inGallery(m) && !slices.ContainsFunc(s.items, func(o model.Message) bool { return o.Key.MessageID == m.Key.MessageID }) {
					s.items = append(s.items, m)
				}
			}
			slices.SortFunc(s.items, func(x, y model.Message) int { return int(x.Key.MessageID - y.Key.MessageID) })
			s.at = slices.IndexFunc(s.items, func(o model.Message) bool { return o.Key.MessageID == at })
			if a.shown == s && at == anchor {
				if next := s.at + dir; next >= 0 && next < len(s.items) {
					s.at = next
				} else {
					a.tell(a.catalog().T("cli.picture_last"))
				}
			}
		}
	})
}

// pictureView draws the picture open over the chat, in a frame no larger than
// it needs, and takes its keys.
type pictureView struct {
	*tview.Box
	a     *App
	frame *tview.Box
}

func newPictureView(a *App) *pictureView {
	return &pictureView{Box: tview.NewBox(), a: a, frame: tview.NewBox().SetBorder(true)}
}

func (p *pictureView) InputHandler() func(*tcell.EventKey, func(tview.Primitive)) {
	return p.WrapInputHandler(func(k *tcell.EventKey, _ func(tview.Primitive)) {
		a := p.a
		switch k.Key() {
		case tcell.KeyEscape, tcell.KeyEnter:
			a.closePicture()
		case tcell.KeyLeft, tcell.KeyUp, tcell.KeyPgUp:
			a.stepPicture(-1)
		case tcell.KeyRight, tcell.KeyDown, tcell.KeyPgDn:
			a.stepPicture(1)
		case tcell.KeyCtrlO:
			if m := a.shown.message(); a.shown.timed {
				return
			} else if a.playsOutside(m) {
				a.playOutside(m)
			} else if a.View != nil {
				a.openWindow(m, a.shown.items)
			}
		case tcell.KeyRune:
			if latin(k.Rune()) == 'q' {
				a.closePicture()
			}
		}
	})
}

// captionRows is how many rows of its words a picture shows.
const captionRows = 2

func (p *pictureView) Draw(screen tcell.Screen) {
	a := p.a
	x, y, w, h := p.GetRect()
	if a.shown == nil || a.session == nil || a.chat == nil || w < 8 || h < 5 {
		return
	}
	l, m := a.catalog(), a.shown.message()
	var under []line
	if m.Kind != model.MessagePhoto {
		under = append(under, styled(a.mediaLine(m, l), link))
	}
	said, in := a.chat.words(m)
	// On one line, without the places of the emoji lost.
	said = strings.Map(func(r rune) rune {
		if r == '\n' {
			return ' '
		}
		return r
	}, said)
	if strings.TrimSpace(said) != "" {
		rows := terminal.WrapAt(said, w-6)
		in.links = nil
		for i, row := range rows[:min(len(rows), captionRows)] {
			words := a.dressed(said[row[0]:row[1]], row[0], in, plain)
			if i == captionRows-1 && len(rows) > captionRows {
				words = append(words, span{" …", plain})
			}
			under = append(under, words)
		}
	}
	if len(under) > h-5 {
		under = nil
	}
	one := a.playing(m, image.Pt(w-2, h-2-len(under)), false)
	if a.shown.timed && one != nil && one.rows != nil {
		a.seeTimed(a.shown)
	}
	note := l.T("history.loading")
	switch {
	case one == nil:
		note = l.T("cli.picture_none")
	case one.err != nil:
		note = l.Format("cli.picture_failed", map[string]string{"error": terminal.CleanLine(one.err.Error())}) + " · Ctrl+R"
	}
	title := " " + a.pictureTitle(m, l) + a.timerTitle(a.shown, l) + " "
	// The frame is as wide as the picture, and as what is said of it.
	inner := image.Pt(min(terminal.Width(title)+2, w-2), 1)
	if one != nil && one.err == nil {
		inner.X, inner.Y = max(inner.X, one.size.X), one.size.Y
	} else {
		inner.X = max(inner.X, min(terminal.Width(note)+2, w-2))
	}
	for _, row := range under {
		inner.X = max(inner.X, min(row.width()+2, w-2))
	}
	inner.Y += len(under)
	left, top := x+(w-inner.X-2)/2, y+(h-inner.Y-2)/2
	p.frame.SetRect(left, top, inner.X+2, inner.Y+2)
	p.frame.SetTitle(tview.Escape(title))
	p.frame.Draw(screen)
	left, top = left+1, top+1
	pictureRows := inner.Y - len(under)
	if one == nil || one.rows == nil {
		put(screen, left, top+pictureRows/2, inner.X, styled(" "+note, dim), plain)
	} else {
		for i, row := range one.rows {
			put(screen, left+(inner.X-one.size.X)/2, top+i, one.size.X, row, plain)
		}
	}
	for i, row := range under {
		put(screen, left, top+pictureRows+i, inner.X, append(styled(" ", plain), row...), plain)
	}
}

// pictureTitle is who sent the picture, and when.
func (a *App) pictureTitle(m model.Message, l localization.Catalog) string {
	title := a.chat.senderName(m, l)
	if !m.Date.IsZero() {
		title += " · " + l.DayOfMonth(m.Date.Local(), a.Now(), true) + " " + m.Date.Local().Format("15:04")
	}
	return title
}
