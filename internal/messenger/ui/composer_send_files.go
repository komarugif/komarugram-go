// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"errors"
	"image"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"

	"gio-mw/token"
	"gio-mw/wdk"
	"gio-mw/widget/checkbox"
	"gio-mw/widget/scroll"

	"gioui.org/f32"
	"gioui.org/io/event"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/unit"
	"gioui.org/widget"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/sendfiles"
	"komarugram/pkg/video"
)

// filesBox is the box for sending files, as Telegram Desktop's: what was
// chosen, shown as it will go, a caption, and how to send it: photos as
// photos or as documents, in albums or one by one.
type filesBox struct {
	modal modal
	files []*boxFile
	way   sendfiles.Way
	// caption is the text of the message the files go with.
	caption           widget.Editor
	paste             *byte
	list              scroll.List
	add, cancel, send surface
	sendMenu          sendMenu
	mode              tabRow
	group, quality    *checkbox.Checkboxes[string]
	// viewing is set while the viewer shows the files.
	viewing bool
	// viewer is that one; area is where the files are in the window, of
	// areaSize, for it to open from what is seen of them.
	viewer   *mediaViewer
	area     viewerSource
	areaSize image.Point
	// convert asks what to do with videos Telegram would not show as videos.
	convert boxConvert
	timer   *attachmentTimer
	// results bring what the reading of files found out; generation tells
	// which box opening they are for.
	results    chan boxResult
	generation int
	// drag moves a picture of the grid to another place, as Telegram
	// Desktop's AlbumPreview does: the order the files go in.
	drag boxDrag
	// tips shows what the buttons over the files do: see tooltip.go.
	tips tooltips
	// edit is the message there is the files are for, nil for one of their
	// own, and opening the one the box opens for: see composer_attach.go.
	edit, opening *boxEdit
	// gif is a GIF of the picker the box gives a caption, in place of files:
	// see composer_send_gif.go.
	gif *model.PickerItem
	// captionText and captionEntities are the caption with its formatting
	// and custom emoji, and captionTop where its field is in the box: emoji
	// has the picker beside it.
	captionText     string
	captionEntities []model.Entity
	captionTop      int
	emoji           boxEmoji
}

// boxDrag is a picture of the box's grid being dragged.
type boxDrag struct {
	// file is the one pressed, nil for none; active is set once it moved
	// far enough to be dragged, and target is the place it would take.
	file   *boxFile
	active bool
	target int
	// start and at are where it was pressed and where the pointer is, grab
	// where in the picture it was taken, in the grid's pixels.
	start, at, grab f32.Point
	// touch is set for a finger, which lifts the picture once held since
	// since: moving at once, it scrolls the files.
	touch bool
	id    pointer.ID
	since time.Time
}

// boxFile is a file in the box.
type boxFile struct {
	sendfiles.File
	// thumb is the picture the file shows, nil for a file without one or
	// until it is read; ready is set once the file has been looked at.
	thumb              *image.RGBA
	ready              bool
	restrictionTold    bool
	remove             surface
	clock              surface
	ttl                int
	spoiler            bool
	hide               surface
	blurred, blurredOf *image.RGBA
	// open opens it in the viewer. shown and long are a video's size and
	// length, as FFmpeg tells them.
	open  widget.Clickable
	shown image.Point
	long  time.Duration
	// source is where the viewer opens it from, tile how large it is there.
	source viewerSource
	tile   image.Point
}

// boxResult is what looking at a file found.
type boxResult struct {
	generation int
	file       *boxFile
	info       sendfiles.File
	thumb      *image.RGBA
	shown      image.Point
	long       time.Duration
	loading    bool
	err        error
}

// Sizes of the box, in dp.
const (
	filesBoxWidth   = 440
	filesBoxPreview = 300
	boxTileRadius   = unit.Dp(8)
	// boxThumbSide is how large the pictures of the previews are read.
	boxThumbSide = 640
	// boxMaxFiles bounds what one box takes, as a message list does.
	boxMaxFiles = 100
)

const (
	filesAttachmentTab = iota
	filesDocumentTab
)

func newFilesBox() filesBox {
	b := filesBox{results: make(chan boxResult, 32)}
	b.caption.Submit = true
	b.caption.QuietFocus = quietFocus
	b.group = checkbox.NewCheckboxes([]string{"group"}, nil, nil)
	b.quality = checkbox.NewCheckboxes([]string{"quality"}, nil, nil)
	return b
}

// Shown reports whether the box is on screen.
func (b *filesBox) Shown() bool { return b.modal.Shown() }

// start opens the box anew, with nothing in it but the composer's text as the
// caption.
func (b *filesBox) start(c *messageComposer, documents bool) {
	b.generation++
	// A clipboard reply belongs to this opening of the box.
	b.paste = new(byte)
	b.files, b.gif, b.timer = nil, nil, nil
	b.sendMenu = sendMenu{}
	b.way = sendfiles.Way{Group: true, Documents: documents}
	b.mode = tabRow{}
	b.drag = boxDrag{}
	b.list = scroll.List{List: layout.List{Axis: layout.Vertical}}
	b.group.SetValues([]string{"group"})
	b.quality.SetValues(nil)
	// What is typed goes on after it.
	b.setCaption(c.draft(c.chat).editor.Text(), slices.Clone(c.draft(c.chat).entities))
	b.emoji.shown = false
	// The caption takes the keyboard from the message field.
	b.modal.field = &b.caption
	b.modal.Open()
	b.edit = nil
}

// addPaths puts the files at paths in the box, opening it if it is not
// open. It starts with the composer's text as the caption; documents starts
// it with the files to go as documents, as the "File" of the attachment menu
// does.
func (b *filesBox) addPaths(c *messageComposer, paths []string, documents bool) {
	opening := b.opening
	b.opening = nil
	if b.sendMenu.open || b.sendMenu.dialog.modal.Shown() || b.convert.modal.Shown() {
		return
	}
	if b.gif != nil && b.modal.Shown() && !b.modal.closing {
		// A GIF of the picker goes alone.
		return
	}
	room := boxMaxFiles
	if _, ok := c.source.(*welcomeHistory); ok {
		room = 1
	}
	if e := b.edit; e != nil && b.modal.Shown() && !b.modal.closing {
		if e.add != nil {
			room = e.room
		} else {
			// Another file takes the place of the one chosen.
			b.files, room = nil, 1
		}
	}
	if !b.modal.Shown() || b.modal.closing {
		b.start(c, documents)
		if opening == nil {
			// Pasted or dropped while a message is edited, a file is for it.
			opening = c.editingFile(c.draft(c.chat))
			if opening != nil {
				b.way.Documents = documents && opening.album() != model.AlbumVisual || opening.album() == model.AlbumFiles
			}
		}
		if opening != nil {
			b.begin(opening)
			if opening.add == nil {
				room = 1
			}
		}
	}
	var added []*boxFile
	var inspected chan struct{}
	for _, path := range paths {
		if len(b.files)+len(added) >= room {
			break
		}
		added = append(added, &boxFile{File: sendfiles.File{Path: path, Name: baseName(path)}})
		if _, temporary := c.pasted[path]; temporary {
			if inspected == nil {
				inspected = make(chan struct{})
			}
			c.pasted[path] = inspected
		}
	}
	b.files = append(b.files, added...)
	ctx, generation, ffmpeg := c.ctx, b.generation, video.ResolveFFmpeg(c.ffmpegPath())
	results, invalidate := b.results, c.invalidate
	go func() {
		if inspected != nil {
			defer close(inspected)
		}
		publish := func(res boxResult) bool {
			select {
			case results <- res:
				invalidate()
				return true
			case <-ctx.Done():
				return false
			}
		}
		for _, f := range added {
			res := boxResult{generation: generation, file: f}
			func() {
				// A file is anything the user picked: one that panics is
				// told as one that failed, and the others go on.
				defer crash.Recover("inspect file", func(e *crash.Panic) { res.err = e })
				res.info, res.err = sendfiles.Inspect(f.Path)
				if res.err != nil {
					return
				}
				// Show the selected tab as soon as the file type is known.
				if sendfiles.HasDocumentsOption([]sendfiles.File{res.info}) {
					loading := res
					loading.loading = true
					if !publish(loading) {
						return
					}
				}
				res.thumb, res.shown, res.long = readBoxPreview(ctx, ffmpeg, res.info)
			}()
			if ctx.Err() != nil || !publish(res) {
				return
			}
		}
	}()
}

// readBoxFile looks at the file at path, as the box shows it. A GIF has a length
// too, for its bar in the viewer.
func readBoxFile(ctx context.Context, ffmpeg, path string) (info sendfiles.File, picture *image.RGBA, shown image.Point, long time.Duration, err error) {
	info, err = sendfiles.Inspect(path)
	if err != nil {
		return info, nil, image.Point{}, 0, err
	}
	picture, shown, long = readBoxPreview(ctx, ffmpeg, info)
	return info, picture, shown, long, nil
}

func readBoxPreview(ctx context.Context, ffmpeg string, info sendfiles.File) (picture *image.RGBA, shown image.Point, long time.Duration) {
	picture = boxThumbnail(ctx, ffmpeg, info)
	if info.Kind == sendfiles.KindVideo || info.Kind == sendfiles.KindAnimation {
		if c, err := video.ReadContainer(info.Path); err == nil {
			shown, long = image.Pt(c.Width, c.Height), c.Duration
		} else if m, err := video.ProbeChosenFile(ctx, info.Path, ffmpeg); err == nil {
			shown, long = image.Pt(m.Width, m.Height), m.Duration
		}
	}
	return picture, shown, long
}

// baseName is the last element of a path of any system.
func baseName(path string) string {
	if i := strings.LastIndexAny(path, `/\`); i >= 0 {
		return path[i+1:]
	}
	return path
}

// boxThumbnail reads the picture a file shows in the box: a photo or a GIF
// as it is, a video as its first frame when there is something to decode it,
// music as its cover.
func boxThumbnail(ctx context.Context, ffmpeg string, f sendfiles.File) *image.RGBA {
	switch f.Kind {
	case sendfiles.KindMusic:
		if thumb, err := sendfiles.CoverThumbnail(f.Cover, boxThumbSide); err == nil {
			return thumb
		}
	case sendfiles.KindPhoto, sendfiles.KindAnimation:
		if thumb, err := sendfiles.Thumbnail(f.Path, boxThumbSide); err == nil {
			return thumb
		}
	case sendfiles.KindVideo:
		ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		if thumb, err := sendfiles.VideoThumbnail(ctx, ffmpeg, f.Path, boxThumbSide); err == nil {
			return thumb
		}
	}
	return nil
}

// close takes the box away at once and forgets its files.
func (b *filesBox) close() {
	b.generation++
	b.files = nil
	b.timer = nil
	b.setCaption("", nil)
	b.sendMenu = sendMenu{}
	b.modal.Hide()
	if b.convert.job != nil {
		b.convert.job.stop()
	}
	b.convert.modal = modal{}
	b.edit, b.gif, b.emoji.shown = nil, nil, false
}

// take reads what looking at files found.
func (b *filesBox) take(l localization.Catalog) {
	for {
		select {
		case r := <-b.results:
			if r.generation != b.generation || !slices.Contains(b.files, r.file) {
				continue
			}
			if r.err != nil {
				b.files = slices.DeleteFunc(b.files, func(f *boxFile) bool { return f == r.file })
				b.modal.Toast(problemOf(r.err, r.file.Name, l))
				if len(b.files) == 0 {
					b.modal.Close()
				}
				continue
			}
			r.file.File, r.file.thumb, r.file.shown, r.file.long, r.file.ready = r.info, r.thumb, r.shown, r.long, !r.loading
		default:
			return
		}
	}
}

// problemOf tells why a file cannot be sent.
func problemOf(err error, name string, l localization.Catalog) string {
	if errors.Is(err, sendfiles.ErrEmpty) {
		return l.Format("files.empty", map[string]string{"name": name})
	}
	return l.T("files.invalid")
}

// ready reports whether every file has been looked at.
func (b *filesBox) ready() bool {
	if b.gif != nil {
		return true
	}
	for _, f := range b.files {
		if !f.ready {
			return false
		}
	}
	return len(b.files) > 0
}

// captionLimit is how long a caption may be: more with Premium.
func (c *messageComposer) captionLimit() int {
	if source, ok := c.source.(model.PremiumSource); ok {
		if limit := source.Premium().Limit("caption_length_limit"); limit > 0 {
			return limit
		}
	}
	return 1024
}

// captionLength is a text's length as Telegram counts it.
func captionLength(text string) int { return len(utf16.Encode([]rune(text))) }

// sendFiles sends what the box holds, once it can.
func (c *messageComposer) sendFiles(l localization.Catalog) {
	if c.queue != nil && c.files.edit == nil {
		c.files.sendMenu.want = true
		c.invalidate()
		return
	}
	c.sendFilesWith(l, delivery{})
}

func (c *messageComposer) sendFilesWith(l localization.Catalog, choice delivery) {
	b := &c.files
	if !b.ready() || b.modal.closing || b.timer != nil {
		return
	}
	if b.edit == nil && choice.when.IsZero() && c.slow.active {
		b.modal.Toast(c.slow.text)
		return
	}
	caption := strings.TrimSpace(b.caption.Text())
	if over := captionLength(caption) - c.captionLimit(); over > 0 {
		b.modal.Toast(l.Count("files.caption_limit", over, nil))
		return
	}
	if b.gif != nil {
		c.submitGIF(l, choice)
		return
	}
	way := b.way
	for _, f := range b.files {
		if err := c.permissions(c.chat).Check(sendfiles.Permission(f.File, way.Documents)); err != nil {
			b.modal.Toast(composerErrorText(err, l))
			return
		}
	}
	if len(c.toConvert()) > 0 {
		b.convert.askConvert()
		b.convert.delivery = choice
		return
	}
	c.submitFiles(l, choice)
}

// submitFiles sends what the box holds, as it is.
func (c *messageComposer) submitFiles(l localization.Catalog, choice delivery) {
	b := &c.files
	if b.edit != nil {
		c.startEditFiles(l)
		return
	}
	if choice.when.IsZero() && c.slow.active {
		b.modal.Toast(c.slow.text)
		return
	}
	b.syncCaption()
	caption := (model.RichText{Text: b.captionText, Entities: b.captionEntities}).Trimmed()
	way := b.way
	files := &model.OutgoingFiles{
		Paths: make([]string, len(b.files)), Documents: way.Documents, Group: way.Group, HighQuality: way.HighQuality,
		Animated: boxAnimated(b.files), Spoilers: boxSpoilers(b.files, way),
		SilentAsVideo: c.silentAsVideo != nil && c.silentAsVideo(),
	}
	for i, f := range b.files {
		files.Paths[i] = f.Path
		if f.ttl != 0 {
			if files.TTLs == nil {
				files.TTLs = make([]int, len(b.files))
				if !model.IsSecretDialog(c.chat) {
					files.Group = false
				}
			}
			files.TTLs[i] = f.ttl
		}
	}
	c.submit(c.chat, model.OutgoingMessage{Schedule: choice.when, Silent: choice.silent, Text: caption.Text, Entities: caption.Entities, Files: files})
	for _, path := range files.Paths {
		if _, temporary := c.pasted[path]; temporary {
			c.uploading[path] = true
		}
	}
	b.modal.Close()
}

// boxAnimated are the places of the videos that go as GIFs: what the editor made
// of one. A .gif file is one by its type.
func boxAnimated(files []*boxFile) []int {
	var places []int
	for i, f := range files {
		if f.Kind == sendfiles.KindAnimation && strings.HasPrefix(f.MIME, "video/") {
			places = append(places, i)
		}
	}
	return places
}

// boxSpoilers are the places of the photos and videos that go under a spoiler:
// only media sent as media shows a picture to hide.
func boxSpoilers(files []*boxFile, way sendfiles.Way) []int {
	if way.Documents {
		return nil
	}
	var places []int
	for i, f := range files {
		switch f.Kind {
		case sendfiles.KindPhoto, sendfiles.KindVideo, sendfiles.KindAnimation:
			if f.spoiler {
				places = append(places, i)
			}
		}
	}
	return places
}

// replaceBoxPath keeps a result of the editor, temporary as a picture pasted is,
// in place of what the file was: removed with the box or once sent. What it was
// is removed only if it was temporary too, never what the user chose.
func (c *messageComposer) replaceBoxPath(old, path string) {
	c.pasted[path] = nil
	if _, temporary := c.pasted[old]; temporary {
		c.forgetPasted([]string{old})
	}
}

// layoutFilesBox draws the box over the page, and does what its buttons ask.
func (c *messageComposer) layoutFilesBox(gtx layout.Context, p *chatPage, l localization.Catalog) {
	b := &c.files
	top := gtx
	if b.viewing || b.convert.modal.Shown() || b.timer != nil {
		// Under the viewer, it takes no input: an event goes to who asks for
		// it first, and this comes first, Escape closing the box. So under the
		// conversion and timer dialogs.
		gtx = gtx.Disabled()
	}
	b.take(l)
	c.takeConverted(l)
	c.takeFileEdits(p, l)
	c.takeEditFiles(p, l)
	if !b.modal.Shown() {
		if len(c.pasted) > len(c.uploading) {
			c.forgetPasted(nil)
		}
		b.tips = tooltips{}
		return
	}
	if b.edit == nil && !b.modal.closing && !b.viewing && !b.convert.modal.Shown() && b.timer == nil {
		target := c.targetFor(p, b.ready() && !c.draft(c.chat).sending, len(b.files) == 1 || b.gif != nil)
		// What disappears once opened cannot wait for its date.
		target.undated = target.undated || b.hasTimer()
		if b.sendMenu.update(gtx, target, l, &b.send, func(choice delivery) { c.sendFilesWith(l, choice) }) {
			gtx = gtx.Disabled()
			if !b.sendMenu.open && !b.sendMenu.dialog.modal.Shown() {
				b.modal.focus = true
			}
		}
	}
	if !b.modal.closing {
		if updateCopy(gtx, &b.caption, b.captionEntities) {
			b.syncCaption()
		}
		if err := c.updatePaste(gtx, &b.caption, b.paste, &b.captionEntities, b.syncCaption); err != nil {
			b.modal.Toast(composerErrorText(err, l))
		}
	}
	b.syncCaption()
	c.updateBoxEmoji(gtx, l)
	files := b.fileInfo()
	tabs := b.edit == nil || b.edit.album() == model.AlbumNone
	tabbed := tabs && sendfiles.HasDocumentsOption(files)
	active := filesAttachmentTab
	if b.way.Documents {
		active = filesDocumentTab
	}
	if tabbed && !b.modal.closing {
		if next, ok := b.mode.Clicked(gtx, active, 2); ok {
			if next == filesDocumentTab && p.secret == nil && b.hasTimer() {
				b.modal.Toast(l.T("files.timer_documents"))
			} else {
				active, b.way.Documents = next, next == filesDocumentTab
				b.drag = boxDrag{}
				b.list = scroll.List{List: layout.List{Axis: layout.Vertical}}
			}
		}
	}
	for _, f := range b.files {
		if f.ready {
			if err := c.permissions(c.chat).Check(sendfiles.Permission(f.File, b.way.Documents)); err != nil {
				if !f.restrictionTold {
					b.modal.Toast(composerErrorText(err, l))
					f.restrictionTold = true
				}
			} else {
				f.restrictionTold = false
			}
		}
	}
	// What the buttons over the files do shows over all of the box.
	tipArea := b.tips.begin(top)
	defer func() {
		if b.modal.Shown() && b.timer == nil {
			b.tips.layout(top)
		}
		tipArea.Pop()
	}()
	// The checkboxes follow the way; a click on one changes it.
	b.group.Update(gtx)
	b.quality.Update(gtx)
	b.way.Group = len(b.group.GetValues()) == 1
	b.way.HighQuality = len(b.quality.GetValues()) == 1
	if !b.modal.closing {
		for {
			ev, ok := b.caption.Update(gtx)
			if !ok {
				break
			}
			b.syncCaption()
			if _, ok := ev.(widget.SubmitEvent); ok {
				c.sendFiles(l)
			}
		}
		if b.cancel.Clicked(gtx) {
			b.modal.Close()
		}
		if b.send.Clicked(gtx) {
			c.sendFiles(l)
		}
		if b.add.Clicked(gtx) {
			c.chooseMore()
		}
		// A picture dragged and let go where it was is not a click on it.
		dragged := b.drag.active
		for _, f := range b.files {
			if f.hide.Clicked(gtx) && !dragged && p.secret == nil {
				f.spoiler = !f.spoiler
			}
			if f.clock.Clicked(gtx) && !dragged && (p.canTimeAttachment(f) || f.ttl != 0) {
				if g, ok := p.source.(model.GhostStore); p.secret == nil && ok && g.Ghost().SendLater && f.ttl == 0 {
					b.modal.Toast(l.T("files.timer_scheduled"))
				} else {
					b.timer = newAttachmentTimer(f, p.secret != nil)
				}
			}
		}
		for i, f := range b.files {
			if f.remove.Clicked(gtx) && !dragged {
				b.files = slices.Delete(b.files, i, i+1)
				files = slices.Delete(files, i, i+1)
				tabbed = tabs && sendfiles.HasDocumentsOption(files)
				if len(b.files) == 0 {
					b.modal.Close()
				} else {
					c.fileRemoved(p, f, i, l)
				}
				break
			}
		}
		b.area.update(gtx, p.tileViewer)
		for _, f := range b.files {
			f.source.update(gtx, p.tileViewer)
			if f.open.Clicked(gtx) && !dragged && boxViewable(f) && p.openBoxFiles != nil {
				media, items, current := boxGallery(p.source, c.chat, b.files, f)
				media.ffmpeg, media.replaced = c.ffmpegPath, c.replaceBoxPath
				b.viewing = true
				// The caption goes on being typed once the viewer has gone.
				b.viewer = p.openBoxFiles(media, c.chat, current, items, func() { b.viewing, b.modal.focus, b.viewer = false, true, nil })
				if thumb := f.shownThumb(); b.viewer != nil && thumb != nil {
					view := image.Rectangle{}
					if b.area.known {
						view = image.Rectangle{Min: b.area.at, Max: b.area.at.Add(b.areaSize)}
					}
					tile := viewerOpenTile{picture: thumb, shape: clip.UniformRRect(image.Rectangle{Max: f.tile}, gtx.Dp(boxTileRadius)), fit: widget.Cover, position: layout.Center}
					b.viewer.travelFrom(gtx, &f.open, tile, f.source.at, f.source.known, view, p.animate)
				}
			}
		}
	}
	b.modal.confirms(&b.send.click)
	b.modal.shift = b.boxAside(gtx, top.Constraints.Max)
	// The picker takes the Escape and the click beside the box.
	shown := b.modal.Layout(gtx, b.emoji.shown, func(gtx layout.Context) layout.Dimensions {
		width := min(gtx.Constraints.Max.X-2*gtx.Dp(16), gtx.Dp(filesBoxWidth))
		gtx.Constraints.Min.X, gtx.Constraints.Max.X = width, width
		content := func(gtx layout.Context) layout.Dimensions {
			return c.layoutFilesContent(gtx, p, l, files, !tabbed)
		}
		if !tabbed {
			return b.modal.Card(gtx, content, defaultCardPadding)
		}
		return b.modal.Card(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints = layout.Exact(image.Pt(gtx.Constraints.Max.X, gtx.Dp(44)))
					return b.mode.Layout(gtx, []string{l.T("preview.attachment"), l.T("preview.file")}, active)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Left: defaultCardPadding, Right: defaultCardPadding, Bottom: defaultCardPadding}.Layout(gtx, content)
				}),
			)
		}, 0)
	})
	if !shown {
		b.close()
		return
	}
	if !b.modal.closing || b.emoji.drawn {
		c.layoutBoxEmoji(top, p, l)
	}
	if b.timer != nil {
		b.layoutTimer(top, p.secret, l)
	} else if !b.viewing {
		b.sendMenu.over(top, l, &b.modal)
		c.layoutConvert(top, l)
	}
}

// chooseAttachments asks for the files of the attachment menu's item form,
// 1 for photos and videos and 2 for files.
func (c *messageComposer) chooseAttachments(form int) {
	if c.choosing {
		return
	}
	c.choosing = true
	ctx, chat, choose := c.ctx, c.chat, c.chooser
	go func() {
		defer crash.Recover("choose files", func(e *crash.Panic) {
			select {
			case c.fileResults <- fileChoice{chat: chat, form: form, menu: true, err: e}:
				c.invalidate()
			case <-ctx.Done():
			}
		})
		var filter *fileFilter
		if form == 1 {
			filter = &mediaFilter
		}
		_, welcome := c.source.(*welcomeHistory)
		f := choose(ctx, filter, !welcome)
		f.chat, f.form, f.menu = chat, form, true
		select {
		case c.fileResults <- f:
			c.invalidate()
		case <-ctx.Done():
		}
	}()
}

// chooseMore asks for more files to send.
func (c *messageComposer) chooseMore() {
	if c.choosing {
		return
	}
	c.choosing = true
	ctx, chat, choose := c.ctx, c.chat, c.chooser
	go func() {
		defer crash.Recover("choose files", func(e *crash.Panic) {
			select {
			case c.fileResults <- fileChoice{chat: chat, menu: true, err: e}:
				c.invalidate()
			case <-ctx.Done():
			}
		})
		f := choose(ctx, nil, true)
		f.chat, f.menu = chat, true
		select {
		case c.fileResults <- f:
			c.invalidate()
		case <-ctx.Done():
		}
	}()
}

func (b *filesBox) fileInfo() []sendfiles.File {
	files := make([]sendfiles.File, len(b.files))
	for i, f := range b.files {
		files[i] = f.File
	}
	return files
}

// title says what is being sent.
func (b *filesBox) title(l localization.Catalog) string {
	files := b.fileInfo()
	switch sendfiles.TitleOf(files, b.way) {
	case sendfiles.TitleImage:
		return l.T("files.image")
	case sendfiles.TitleVideo:
		return l.T("files.video")
	case sendfiles.TitleImages:
		return l.Count("files.images_selected", len(files), nil)
	case sendfiles.TitleFiles:
		return l.Count("files.files_selected", len(files), nil)
	}
	return l.T("files.file")
}

func (c *messageComposer) layoutFilesContent(gtx layout.Context, p *chatPage, l localization.Catalog, all []sendfiles.File, titled bool) layout.Dimensions {
	b := &c.files
	sc := scheme(gtx)
	limit := c.captionLimit()
	length := captionLength(strings.TrimSpace(b.caption.Text()))
	options := []layout.FlexChild{}
	option := func(box *checkbox.Checkboxes[string], key, text string) {
		options = append(options, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return box.Layout(gtx, map[string]string{key: text})
		}))
	}
	if b.edit == nil && sendfiles.HasGroupOption(all) {
		if p.secret == nil && b.hasTimer() {
			options = append(options, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return label(gtx, l.T("files.timer_separate"), token.TypestyleBodyMedium, sc.SurfaceVariant.OnColor, 0)
			}))
		} else {
			option(b.group, "group", l.T("files.group"))
		}
	}
	if sendfiles.HasHighQualityOption(all, b.way) {
		option(b.quality, "quality", l.T("files.quality"))
	}
	preview := min(gtx.Dp(filesBoxPreview), gtx.Constraints.Max.Y/2)
	// What is over the caption: the title or the tabs, and the files.
	above := gtx.Dp(44)
	if titled {
		above = gtx.Dp(defaultCardPadding)
	}
	measured := func(w layout.Widget) layout.Widget {
		return func(gtx layout.Context) layout.Dimensions {
			dims := w(gtx)
			above += dims.Size.Y + gtx.Dp(12)
			return dims
		}
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(measured(func(gtx layout.Context) layout.Dimensions {
			if !titled {
				return layout.Dimensions{}
			}
			title := b.title(l)
			switch {
			case b.gif != nil:
				title = l.T("composer.gif_caption")
			case b.edit != nil:
				title = b.edit.title(l)
			}
			return label(gtx, title, token.TypestyleTitleMedium, sc.Surface.OnColor, 1)
		})),
		vspace(12),
		layout.Rigid(measured(func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Max.Y = preview
			gtx.Constraints.Min = image.Point{X: gtx.Constraints.Max.X}
			if b.gif != nil {
				return p.gifPreview(gtx, *b.gif)
			}
			return c.layoutFilesPreview(gtx, p, l)
		})),
		vspace(12),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if b.edit != nil && b.edit.add != nil {
				return layout.Dimensions{}
			}
			return layout.Stack{}.Layout(gtx,
				layout.Expanded(func(gtx layout.Context) layout.Dimensions {
					fillRounded(gtx, sc.SurfaceContainerHigh, gtx.Constraints.Min, gtx.Dp(12))
					return layout.Dimensions{Size: gtx.Constraints.Min}
				}),
				layout.Stacked(func(gtx layout.Context) layout.Dimensions {
					b.captionTop = above
					gtx.Constraints.Min.X = gtx.Constraints.Max.X
					return c.layoutCaption(gtx, p, l)
				}),
			)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			// The count of what is left of the caption shows as it runs out.
			if length < limit*4/5 {
				return layout.Dimensions{}
			}
			color := sc.SurfaceVariant.OnColor
			if length > limit {
				color = sc.Error.Color
			}
			return layout.Inset{Top: 4, Right: 4}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.E.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return label(gtx, strconv.Itoa(limit-length), token.TypestyleLabelMedium, color, 1)
				})
			})
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if len(options) == 0 {
				return layout.Dimensions{}
			}
			return layout.Inset{Top: 8}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx, options...)
			})
		}),
		vspace(8),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			sendGtx := gtx
			if !b.ready() {
				sendGtx = gtx.Disabled()
			}
			gtx.Constraints.Min.X = gtx.Constraints.Max.X
			return layout.Flex{Alignment: layout.Middle, Spacing: layout.SpaceBetween}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					if e := b.edit; p.templates != nil || b.gif != nil || e != nil && (e.add == nil || len(b.files) >= e.room) {
						return layout.Dimensions{}
					}
					return textButton(gtx, &b.add, l.T("files.add"))
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions { return textButton(gtx, &b.cancel, l.T("history.cancel")) }),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							sendGtx.Constraints = gtx.Constraints
							if b.edit != nil {
								return textButton(sendGtx, &b.send, l.T("composer.save"))
							}
							return b.sendMenu.button(sendGtx, &b.send, l.T("composer.send"))
						}),
					)
				}),
			)
		}),
	)
}

// isMediaTile reports whether f is shown as a picture in the grid of the
// box: media sent as media.
func (b *filesBox) isMediaTile(f *boxFile) bool {
	if b.way.Documents {
		return false
	}
	switch f.Kind {
	case sendfiles.KindPhoto, sendfiles.KindVideo, sendfiles.KindAnimation:
		return true
	}
	return false
}

// layoutFilesPreview draws the files: media as a grid of pictures, the rest
// as rows, in a list that scrolls when it is taller than the box allows.
func (c *messageComposer) layoutFilesPreview(gtx layout.Context, p *chatPage, l localization.Catalog) layout.Dimensions {
	b := &c.files
	var tiles, rows []*boxFile
	for _, f := range b.files {
		if b.isMediaTile(f) {
			tiles = append(tiles, f)
		} else {
			rows = append(rows, f)
		}
	}
	dims := b.list.Layout(gtx, 1, func(gtx layout.Context, _ int) layout.Dimensions {
		var children []layout.FlexChild
		if len(tiles) > 0 {
			children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return c.layoutTiles(gtx, p, tiles, l)
			}))
		}
		for i, f := range rows {
			if i > 0 || len(tiles) > 0 {
				children = append(children, vspace(4))
			}
			children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return c.layoutFileRow(gtx, p, f, l)
			}))
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
	})
	b.areaSize = dims.Size
	b.area.track(gtx, p.tileViewer, dims.Size)
	return dims
}

// tileColumns is how many pictures a row of the grid holds.
func tileColumns(n int) int {
	switch {
	case n <= 3:
		return max(n, 1)
	case n == 4:
		return 2
	}
	return 3
}

// layoutTiles draws pictures side by side, in squares, as the messages'
// albums do; one picture alone keeps its shape.
func (c *messageComposer) layoutTiles(gtx layout.Context, p *chatPage, tiles []*boxFile, l localization.Catalog) layout.Dimensions {
	width := gtx.Constraints.Max.X
	gap := gtx.Dp(4)
	if len(tiles) == 1 {
		f := tiles[0]
		w, h := f.Width, f.Height
		if f.thumb != nil {
			w, h = f.thumb.Bounds().Dx(), f.thumb.Bounds().Dy()
		}
		if w <= 0 || h <= 0 {
			w, h = 4, 3
		}
		size := image.Pt(width, width*h/w)
		if limit := gtx.Dp(filesBoxPreview); size.Y > limit {
			size = image.Pt(limit*w/h, limit)
		}
		x := (width - size.X) / 2
		offset(gtx, image.Pt(x, 0), func(gtx layout.Context) layout.Dimensions { return c.layoutTile(gtx, p, f, size, l) })
		return layout.Dimensions{Size: image.Pt(width, size.Y)}
	}
	columns := tileColumns(len(tiles))
	cell := (width - gap*(columns-1)) / columns
	rows := (len(tiles) + columns - 1) / columns
	size := image.Pt(width, rows*cell+(rows-1)*gap)
	slot := func(i int) image.Point { return image.Pt(i%columns*(cell+gap), i/columns*(cell+gap)) }
	b := &c.files
	order := b.dragTiles(gtx, tiles, columns, cell+gap, slot)
	d := &b.drag
	for i, f := range order {
		if d.active && f == d.file {
			continue
		}
		offset(gtx, slot(i), func(gtx layout.Context) layout.Dimensions { return c.layoutTile(gtx, p, f, image.Pt(cell, cell), l) })
	}
	if d.active {
		// Over the others, where the pointer holds it, inside the grid.
		at := d.at.Sub(d.grab).Round()
		at = image.Pt(min(max(at.X, 0), size.X-cell), min(max(at.Y, 0), size.Y-cell))
		// Lifted off the grid, as a menu is over the page.
		drawShadow(gtx, image.Rectangle{Min: at, Max: at.Add(image.Pt(cell, cell))}, gtx.Dp(8), menuShadow)
		offset(gtx, at, func(gtx layout.Context) layout.Dimensions {
			return c.layoutTile(gtx, p, d.file, image.Pt(cell, cell), l)
		})
	}
	// Over the pictures, letting their clicks through to them.
	pass := pointer.PassOp{}.Push(gtx.Ops)
	area := clip.Rect(image.Rectangle{Max: size}).Push(gtx.Ops)
	event.Op(gtx.Ops, d)
	if d.active {
		pointer.CursorGrabbing.Add(gtx.Ops)
	}
	area.Pop()
	pass.Pop()
	return layout.Dimensions{Size: size}
}

// dragTiles follows the pointer over the grid of tiles, columns a row, step
// pixels apart, and moves the picture let go to where it was dragged. It is
// the order the pictures show in meanwhile: the one dragged at its target.
func (b *filesBox) dragTiles(gtx layout.Context, tiles []*boxFile, columns, step int, slot func(int) image.Point) []*boxFile {
	d := &b.drag
	placeAt := func(pos f32.Point) int {
		col := min(max(int(pos.X)/step, 0), columns-1)
		row := max(int(pos.Y)/step, 0)
		return min(row*columns+col, len(tiles)-1)
	}
	slop := float32(gtx.Dp(6))
	// The order the picture let go in this frame made, which the frame shows:
	// tiles are still the order before it.
	var dropped []*boxFile
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: d, Kinds: pointer.Press | pointer.Drag | pointer.Release | pointer.Cancel})
		if !ok {
			break
		}
		e, ok := ev.(pointer.Event)
		if !ok {
			continue
		}
		switch e.Kind {
		case pointer.Press:
			if !primaryPress(e) || d.file != nil {
				break
			}
			i := placeAt(e.Position)
			*d = boxDrag{file: tiles[i], target: i, start: e.Position, at: e.Position, grab: e.Position.Sub(layout.FPt(slot(i))), touch: e.Source == pointer.Touch, id: e.PointerID, since: gtx.Now}
		case pointer.Drag:
			if d.file == nil || e.PointerID != d.id {
				break
			}
			d.at = e.Position
			if d.touch && !d.active {
				if movedOff(gtx, d.start, d.at) {
					*d = boxDrag{}
				}
				break
			}
			if moved := d.at.Sub(d.start); !d.active && moved.X*moved.X+moved.Y*moved.Y > slop*slop {
				d.active = true
			}
			if d.active {
				d.target = placeAt(e.Position)
			}
		case pointer.Release:
			if e.PointerID != d.id {
				break
			}
			if d.active {
				if from := slices.Index(tiles, d.file); from >= 0 {
					b.files = reorderTiles(b.files, tiles, from, d.target)
					dropped = moveTile(tiles, from, d.target)
				}
			}
			*d = boxDrag{}
		case pointer.Cancel:
			*d = boxDrag{}
		}
	}
	if dropped != nil {
		return dropped
	}
	if d.touch && !d.active {
		if at := d.since.Add(touchHold); gtx.Now.Before(at) {
			gtx.Execute(op.InvalidateCmd{At: at})
		} else {
			d.active = true
			gtx.Execute(pointer.GrabCmd{Tag: d, ID: d.id})
		}
	}
	from := slices.Index(tiles, d.file)
	if from < 0 {
		// Taken out meanwhile, or never pressed.
		*d = boxDrag{}
	}
	if !d.active {
		return tiles
	}
	return moveTile(tiles, from, min(d.target, len(tiles)-1))
}

// moveTile is tiles with the one at from moved to place to, the others
// making room.
func moveTile(tiles []*boxFile, from, to int) []*boxFile {
	order := slices.Clone(tiles)
	f := order[from]
	order = slices.Delete(order, from, from+1)
	return slices.Insert(order, to, f)
}

// reorderTiles is files with the tile at from of tiles moved to place to of
// them; the files shown as rows keep their places between them.
func reorderTiles(files, tiles []*boxFile, from, to int) []*boxFile {
	order := moveTile(tiles, from, to)
	out := slices.Clone(files)
	k := 0
	for i, f := range out {
		if slices.Contains(tiles, f) {
			out[i] = order[k]
			k++
		}
	}
	return out
}

// boxOverlay is the color under the marks drawn over a picture.
var boxOverlay = token.NewMatColorFromHexRGBA(0x000000a6)

// layoutTile draws one picture of the grid with what marks its kind and the
// button that takes it out.
func (c *messageComposer) layoutTile(gtx layout.Context, p *chatPage, f *boxFile, size image.Point, l localization.Catalog) layout.Dimensions {
	sc := scheme(gtx)
	f.tile = size
	defer f.source.track(gtx, p.tileViewer, size)
	defer clip.UniformRRect(image.Rectangle{Max: size}, gtx.Dp(boxTileRadius)).Push(gtx.Ops).Pop()
	fillRect(gtx, sc.SurfaceContainerHighest, size)
	// Under the button that takes it out, drawn after it.
	tile := gtx
	tile.Constraints = layout.Exact(size)
	f.open.Layout(tile, func(gtx layout.Context) layout.Dimensions {
		pointer.CursorPointer.Add(gtx.Ops)
		if thumb := f.shownThumb(); thumb != nil && p.images != nil {
			widget.Image{Src: p.images.Op(thumb), Fit: widget.Cover, Position: layout.Center}.Layout(gtx)
		}
		if f.spoiler {
			paintMediaSpoiler(gtx, size, slices.Index(c.files.files, f))
		}
		return layout.Dimensions{Size: size}
	})
	white := token.NewMatColorFromHexRGB(0xffffff)
	switch f.Kind {
	case sendfiles.KindVideo:
		d := gtx.Dp(44)
		offset(gtx, image.Pt((size.X-d)/2, (size.Y-d)/2), func(gtx layout.Context) layout.Dimensions {
			fillRounded(gtx, boxOverlay, image.Pt(d, d), d/2)
			return offset(gtx, image.Pt(d/8, d/8), func(gtx layout.Context) layout.Dimensions {
				return exact(gtx, image.Pt(d*3/4, d*3/4), func(gtx layout.Context) layout.Dimensions { return iconPlayFile(gtx, white) })
			})
		})
	case sendfiles.KindAnimation:
		offset(gtx, image.Pt(gtx.Dp(6), size.Y-gtx.Dp(30)), func(gtx layout.Context) layout.Dimensions {
			return layoutTag(gtx, "GIF")
		})
	}
	d := gtx.Dp(28)
	offset(gtx, image.Pt(size.X-d-gtx.Dp(6), gtx.Dp(6)), func(gtx layout.Context) layout.Dimensions {
		return removeButton(gtx, &c.files.tips, &f.remove, d, l.T("files.remove"))
	})
	if p.secret == nil && (p.canTimeAttachment(f) || f.ttl != 0) {
		// Leave room for both the spoiler and remove buttons on narrow tiles.
		at := image.Pt(gtx.Dp(6), gtx.Dp(6))
		if size.X < 3*d+gtx.Dp(20) {
			at.Y = size.Y - d - gtx.Dp(6)
		}
		offset(gtx, at, func(gtx layout.Context) layout.Dimensions {
			return f.timerButton(gtx, &c.files.tips, d, l)
		})
	}
	// Beside remove, the secret chat timer or the spoiler toggle.
	offset(gtx, image.Pt(size.X-2*d-gtx.Dp(10), gtx.Dp(6)), func(gtx layout.Context) layout.Dimensions {
		if p.secret != nil {
			if !f.ready {
				return layout.Dimensions{}
			}
			return f.timerButton(gtx, &c.files.tips, d, l)
		}
		hide, name := iconBlurOn, l.T("files.spoiler")
		if f.spoiler {
			hide, name = iconBlurOff, l.T("files.spoiler_off")
		}
		return boxIconButton(gtx, &c.files.tips, &f.hide, d, name, hide)
	})
	return layout.Dimensions{Size: size}
}

// shownThumb is the picture the tile of f shows: blurred under a spoiler.
func (f *boxFile) shownThumb() *image.RGBA {
	if !f.spoiler || f.thumb == nil {
		return f.thumb
	}
	if f.blurredOf != f.thumb {
		f.blurred, f.blurredOf = blurredPicture(f.thumb), f.thumb
	}
	return f.blurred
}

// layoutTag draws a short word on a dark plate, as a mark over a picture.
func layoutTag(gtx layout.Context, text string) layout.Dimensions {
	white := token.NewMatColorFromHexRGB(0xffffff)
	macro := op.Record(gtx.Ops)
	dims := layout.Inset{Top: 2, Bottom: 2, Left: 6, Right: 6}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Min = image.Point{}
		return label(gtx, text, token.TypestyleLabelSmall, white, 1)
	})
	call := macro.Stop()
	fillRounded(gtx, boxOverlay, dims.Size, dims.Size.Y/2)
	call.Add(gtx.Ops)
	return dims
}

// removeButton is the round button that takes a file out of the box.
func removeButton(gtx layout.Context, tips *tooltips, s *surface, d int, name string) layout.Dimensions {
	return boxIconButton(gtx, tips, s, d, name, iconClear)
}

// boxIconButton is a round button with icon over a picture, on a dark plate,
// whose tooltip, where tips is set, tells name.
func boxIconButton(gtx layout.Context, tips *tooltips, s *surface, d int, name string, icon wdk.IconWidget) layout.Dimensions {
	white := token.NewMatColorFromHexRGB(0xffffff)
	size := image.Pt(d, d)
	style := surfaceStyle{radius: d / 2, content: white, background: boxOverlay, button: name, tips: tips}
	return s.Layout(gtx, size, style, func(gtx layout.Context) layout.Dimensions {
		inner := d * 5 / 9
		return offset(gtx, image.Pt((d-inner)/2, (d-inner)/2), func(gtx layout.Context) layout.Dimensions {
			return exact(gtx, image.Pt(inner, inner), func(gtx layout.Context) layout.Dimensions { return icon(gtx, white) })
		})
	})
}

// layoutFileRow draws a file as a row: its picture or icon, its name and
// size, and the button that takes it out.
func (c *messageComposer) layoutFileRow(gtx layout.Context, p *chatPage, f *boxFile, l localization.Catalog) layout.Dimensions {
	sc := scheme(gtx)
	side := gtx.Dp(44)
	height := gtx.Dp(56)
	gtx.Constraints.Min = image.Pt(gtx.Constraints.Max.X, height)
	gtx.Constraints.Max.Y = height
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			size := image.Pt(side, side)
			defer clip.UniformRRect(image.Rectangle{Max: size}, gtx.Dp(8)).Push(gtx.Ops).Pop()
			if f.thumb != nil && p.images != nil {
				gtx.Constraints = layout.Exact(size)
				if !boxViewable(f) {
					return widget.Image{Src: p.images.Op(f.thumb), Fit: widget.Cover, Position: layout.Center}.Layout(gtx)
				}
				return clickTarget(gtx, &f.open, gtx.Dp(4), func(gtx layout.Context) layout.Dimensions {
					pointer.CursorPointer.Add(gtx.Ops)
					return widget.Image{Src: p.images.Op(f.thumb), Fit: widget.Cover, Position: layout.Center}.Layout(gtx)
				})
			}
			fillRect(gtx, sc.Primary.Color, size)
			icon := iconFileRow
			switch f.Kind {
			case sendfiles.KindVideo:
				icon = iconPlayFile
			case sendfiles.KindMusic:
				icon = iconAudiotrack
			}
			inner := side * 5 / 9
			offset(gtx, image.Pt((side-inner)/2, (side-inner)/2), func(gtx layout.Context) layout.Dimensions {
				return exact(gtx, image.Pt(inner, inner), func(gtx layout.Context) layout.Dimensions { return icon(gtx, sc.Primary.OnColor) })
			})
			return layout.Dimensions{Size: size}
		}),
		layout.Rigid(layout.Spacer{Width: 12}.Layout),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min.Y = 0
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return label(gtx, songName(f.File), token.TypestyleBodyLarge, sc.Surface.OnColor, 1)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					details := l.T("files.loading")
					if f.ready {
						details = sendfiles.Size(f.Size)
					}
					return label(gtx, details, token.TypestyleBodySmall, sc.SurfaceVariant.OnColor, 1)
				}),
			)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if (p.secret == nil && f.ttl == 0) || !f.ready {
				return layout.Dimensions{}
			}
			return f.timerButton(gtx, &c.files.tips, gtx.Dp(32), l)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			d := gtx.Dp(32)
			return layout.Inset{Left: 8}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return quietRemove(gtx, &c.files.tips, &f.remove, d, sc.SurfaceVariant.OnColor, l.T("files.remove"))
			})
		}),
	)
}

// songName is how a row names a file, music as Telegram Desktop names it:
// "Performer – Title", its title alone, or its file's name when its tags
// say neither.
func songName(f sendfiles.File) string {
	switch {
	case f.Kind != sendfiles.KindMusic || f.Title == "" && f.Performer == "":
		return f.Name
	case f.Performer == "":
		return f.Title
	case f.Title == "":
		return f.Performer + " – Unknown Track"
	}
	return f.Performer + " – " + f.Title
}

// quietRemove is the button of a row that takes its file out: a cross
// without a plate.
func quietRemove(gtx layout.Context, tips *tooltips, s *surface, d int, color token.MatColor, name string) layout.Dimensions {
	size := image.Pt(d, d)
	style := surfaceStyle{radius: d / 2, content: color, background: color.SetOpacity(0), button: name, tips: tips}
	return s.Layout(gtx, size, style, func(gtx layout.Context) layout.Dimensions {
		inner := d * 5 / 9
		return offset(gtx, image.Pt((d-inner)/2, (d-inner)/2), func(gtx layout.Context) layout.Dimensions {
			return exact(gtx, image.Pt(inner, inner), func(gtx layout.Context) layout.Dimensions { return iconClear(gtx, color) })
		})
	})
}
