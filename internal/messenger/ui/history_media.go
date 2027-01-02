// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"errors"
	"image"
	"image/color"
	"math"
	"time"

	"gio-mw/token"
	"gio-mw/wdk"

	"gioui.org/f32"
	"gioui.org/io/pointer"
	"gioui.org/io/semantic"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"

	"komarugram/internal/messenger/chatmedia"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/sendfiles"
	"komarugram/internal/messenger/settingrules"
	"komarugram/internal/pagevideo"
	"komarugram/pkg/intent"
	"komarugram/pkg/mp4"
)

// fitMediaSize reserves exactly the same aspect ratio before and after loading.
func fitMediaSize(w, h, maxW, maxH int) image.Point {
	if w <= 0 || h <= 0 {
		w, h = 4, 3
	}
	maxW = max(1, maxW)
	maxH = max(1, maxH)
	width := maxW
	height := max(1, int(int64(width)*int64(h)/int64(w)))
	if height > maxH {
		height = maxH
		width = max(1, int(int64(height)*int64(w)/int64(h)))
	}
	return image.Pt(width, height)
}
func (p *chatPage) mediaLayout(gtx layout.Context, r *messageRow, m model.Message, l localization.Catalog, animate bool) (dims layout.Dimensions) {
	if p.updateAttachmentSelection(gtx, r, m) {
		defer func(gtx layout.Context) {
			attachmentSelectionArea(gtx, r, m, dims.Size)
		}(gtx)
		gtx = gtx.Disabled()
	}
	m = originalGroupMessage(m)
	if !boxedMedia(m.Kind) {
		round := m.Kind == model.MessageRound && m.Media != nil
		recording := func(gtx layout.Context) layout.Dimensions {
			if round {
				return p.roundLayout(gtx, r, m, l, animate)
			}
			return p.fileLayout(gtx, r, m, l)
		}
		if r.transcript != nil && m.Media != nil {
			return r.transcript.withButton(gtx, round, m.Outgoing, l, recording)
		}
		return recording(gtx)
	}
	size := mediaBox(gtx.Metric, m.Kind, m.Media.Width, m.Media.Height, gtx.Constraints.Max.X)
	return p.mediaTile(gtx, r, m, size, false, l, animate)
}

// mediaBox is how large a photo, a video, a GIF or a sticker w by h is
// drawn within maxX.
func mediaBox(m unit.Metric, kind model.MessageKind, w, h, maxX int) image.Point {
	// As high as Telegram Desktop's maxMediaSize lets a tall one be: at
	// 360 dp a video shot upright took half the width of the bubble.
	maxW, maxH := min(maxX, m.Dp(420)), m.Dp(mediaMaxHeight)
	if kind == model.MessageSticker {
		maxW, maxH = min(maxW, m.Dp(stickerMax)), m.Dp(stickerMax)
	}
	return fitMediaSize(w, h, maxW, maxH)
}

// tileAnimates allows stickers and GIFs to play on hover with autoplay off.
func tileAnimates(gtx layout.Context, m model.Message, animate, hovered bool) bool {
	autoplay := mediaAutoplays(gtx, m, animate)
	switch m.Kind {
	case model.MessageSticker, model.MessageGIF:
		return autoplay || hovered
	}
	return autoplay
}

func mediaErrorText(err error) string { return settingrules.ErrorText(err) }

// openErrorText is mediaErrorText of a task that may have opened a link or a
// file in another app.
func openErrorText(err error, l localization.Catalog) string {
	switch {
	case errors.Is(err, intent.ErrNoApp):
		return l.T("open.no_app")
	case errors.Is(err, model.ErrElsewhere):
		return l.T("lent.no_media")
	}
	if text := simErrorText(err, l); text != "" {
		return text
	}
	return mediaErrorText(err)
}

// mediaTile draws media of natural size, in a tile as wide as r.fill where
// that is wider: its picture is then in the middle, over itself blurred.
func (p *chatPage) mediaTile(gtx layout.Context, r *messageRow, m model.Message, natural image.Point, crop bool, l localization.Catalog, animate bool) layout.Dimensions {
	m = originalGroupMessage(m)
	end := p.trace.Begin("history.media")
	defer end()
	size := image.Pt(max(natural.X, r.fill), natural.Y)
	// box is where in the tile its picture goes.
	box := tilePicture(m.Media, natural, size, crop)
	// Widened, it fills the box.
	crop = crop || box.Dx() > natural.X
	stickerSet := m.Kind == model.MessageSticker && m.Media.StickerSet != nil
	viewer := p.tileViewer
	viewerTravel := animate && wdk.AnimationAllowed(gtx, wdk.AnimationViewerAttachment)
	observe := viewer != nil && viewerTravel && gtx.Enabled() &&
		(m.Kind == model.MessagePhoto || m.Kind == model.MessageVideo || m.Kind == model.MessageGIF)
	if observe {
		r.viewerSource.update(gtx, viewer)
	}
	mediaClick := &r.media
	if stickerSet {
		mediaClick = &r.sticker.click
	}
	clicked := mediaClick.Clicked(gtx)
	// A video or a GIF on its way into the user's downloads draws the ring
	// of it, which takes its own clicks: the rest of the tile plays it
	// meanwhile, and stays hovered under the ring.
	// One on its way into the cache on its own does the same.
	down, downTotal, downloading := p.downloading(m)
	auto := false
	if !downloading && (m.Kind == model.MessageVideo || m.Kind == model.MessageGIF) {
		down, downTotal, auto = p.autoDownloading(gtx, m)
		downloading = auto
	}
	if downloading && r.cancel.Clicked(gtx) {
		if auto {
			p.cancelAuto(m)
		} else {
			p.files.cancelDownload(m.Key)
		}
		downloading = false
	}
	if !downloading && r.cancel.click.Hovered() {
		r.cancel = surface{}
	}
	hovered := r.media.Hovered() || r.cancel.click.Hovered()
	revealed := r.mediaRevealed
	if p.snapshotting {
		revealed = p.snapshotRevealSpoilers
	}
	timed := p.secret != nil && m.MediaSpoiler || m.TimedMedia()
	spoiler := m.MediaSpoiler && (!revealed || timed)
	reveal := &r.mediaReveal
	revealAnimated := animate && wdk.AnimationEnabled(gtx, wdk.AnimationMessageContent)
	if spoiler && clicked && !timed {
		r.mediaRevealed = true
		spoiler, clicked = false, false
		if revealAnimated {
			// The press is in the tile's coordinates, including an album's
			// offset. A keyboard activation starts at the tile's center.
			center := layout.FPt(size).Mul(.5)
			if history := mediaClick.History(); len(history) > 0 {
				if press := history[len(history)-1]; press.End == gtx.Now && !press.Cancelled {
					center = layout.FPt(press.Position)
				}
			}
			*reveal = spoilerReveal{started: gtx.Now, center: center, pxPerDp: gtx.Metric.PxPerDp}
		}
	}
	var revealRadius float32
	if !p.snapshotting && m.MediaSpoiler && !reveal.started.IsZero() {
		if revealAnimated && !reveal.done(gtx.Now, size) {
			spoiler, clicked = true, false
			revealRadius = reveal.radius(gtx.Now, size)
			gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(time.Second / 60)})
		} else if gtx.Enabled() {
			// Measurement draws off screen with input disabled.
			*reveal = spoilerReveal{}
		}
	}
	target := m
	// A GIF too large to be read whole plays as a video does, streamed in
	// the player.
	gif := m.Kind == model.MessageGIF && !m.Media.Whole()
	video := m.Kind == model.MessageVideo || gif
	// One that plays here pauses on a click, and opens in the viewer on
	// one of the middle button.
	inline := m.Kind == model.MessageGIF && !gif
	opened := !spoiler && inline && r.gif.update(gtx, p, m) && p.openGIF != nil
	if opened {
		p.openGIF(m)
	}
	if video {
		target.Kind = model.MessagePhoto
		target.Media = m.Media.Thumbnail
	} else if m.Kind == model.MessagePhoto {
		target = r.tileMedia(m, box.Size())
	}
	var status chatmedia.Status
	useLocal := false
	var local image.Image
	if thumb := m.Media.LocalPreview; thumb != nil {
		still := m.WithMedia(thumb)
		still.Kind = model.MessagePhoto
		preview := p.media.StatusFit(still, false, box.Size(), crop)
		local = preview.Frame
		useLocal = !inline && preview.Err == nil && !preview.Cancelled
		if useLocal {
			target, status = still, preview
		}
	}
	if timed {
		status = chatmedia.Status{Preview: p.media.PreviewOnly(m)}
	} else if !useLocal && target.Media != nil {
		// Nobody asked for a photo or a GIF that comes to the screen: the
		// settings say whether it downloads. The poster of a video and a
		// sticker are not theirs to say.
		// Nothing is asked of Telegram for what a timer has ended.
		p.media.SetAutomatic(!video && m.Kind != model.MessageSticker || m.ExpiredMedia())
		// An inline GIF may fetch frames for playback. Keep the local still
		// visible while those frames start arriving.
		if spoiler {
			status = p.media.StatusFit(target, false, box.Size(), crop)
		} else {
			autoplay := mediaAutoplays(gtx, m, animate)
			play := tileAnimates(gtx, m, animate, hovered || r.sticker.click.Hovered())
			hover := mediaHover(gtx, r, autoplay, play && !autoplay)
			// As Telegram Desktop plays stickers in messages: up to 60
			// pictures a second.
			hover.FullRate = m.Kind == model.MessageSticker
			if p.rowTile != nil {
				// The row plays it: the tile shows its still alone.
				hover = chatmedia.HoverPlayback{}
			}
			status = p.media.StatusHover(target, box.Size(), crop, hover)
		}
		p.media.SetAutomatic(false)
		if inline && local != nil {
			status.Preview = local
		}
	}
	if !spoiler && !video && m.Kind != model.MessageSticker {
		// The tile draws a mark to load it. A video's opens the video, a
		// spoiler covers it, and a sticker is worth no click.
		p.media.OfferLoad(target)
	}
	frame, preview, err := status.Frame, status.Preview, status.Err
	if picture := p.composer.fileEditPicture(m); picture != nil {
		frame = picture
	}
	loading, cancelled := status.Loading, status.Cancelled
	// A GIF tells how it comes over the still it shows, once it is one to
	// wait for.
	fetching := inline && status.Fetching && status.Total >= transferTold
	loading = loading || fetching
	// progress is below 0 while the size is not known.
	progress := float32(-1)
	if status.Total > 0 {
		progress = min(1, float32(status.Downloaded)/float32(status.Total))
	}
	// A file on its way draws the ring of a download, of how far it went up,
	// whatever reads its picture meanwhile; a click cancels it.
	// So does a timed one that is to open.
	upload, uploading := p.transferring(gtx, m)
	if uploading {
		err, loading, cancelled, progress = nil, true, false, transferShare(upload.Done, upload.Total)
		if clicked {
			p.cancelTransfer(m)
			clicked = false
		}
	}
	// A GIF the sandbox cannot play, not in H.264, is no failure to tell:
	// a click asks where else to play it (gifUnplayable).
	unplayable := inline && errors.Is(err, mp4.ErrUnsupported)
	// Nobody asked for a video's poster or a sticker the cache does not have.
	unasked := (video || m.Kind == model.MessageSticker) && errors.Is(err, model.ErrElsewhere)
	if err != nil && err != r.mediaTold && !cancelled && !unplayable && !unasked {
		p.toast.Show(openErrorText(err, l))
	}
	r.mediaTold = err
	if clicked {
		if stickerSet && p.secret != nil {
			// A missing file reference must not prevent opening the set
			// that can renew it.
			p.stickers.open(p, *m.Media.StickerSet)
			if err != nil || cancelled {
				p.media.Retry(target)
			}
		} else if cancelled && !video && !spoiler {
			// The mark on the tile loads it here, a photo too: opened in
			// the viewer, it would stay empty in the history.
			p.media.Retry(target)
		} else if m.StoryOf != nil && p.openStory != nil && err == nil && !cancelled {
			// The stories of the history go through the viewer apart.
			p.openStory(m)
			opened = true
		} else if timed && inline && p.openGIF != nil {
			p.openGIF(m)
			opened = true
		} else if video {
			opened = p.playVideo(gtx, m, -1, l)
		} else if m.Kind == model.MessagePhoto && r.alone && p.openAlone != nil {
			p.openAlone(m)
			opened = true
		} else if m.Kind == model.MessagePhoto && p.openPhoto != nil {
			p.openPhoto(m)
			opened = true
		} else if unplayable {
			p.gifUnplayable(m, l)
		} else if inline && err == nil && !cancelled && !loading {
			p.media.ToggleGIF(m)
			if row := p.rowTile; row != nil {
				// Paused where its row played it; it plays on alone.
				p.media.SeekGIF(m, row.position, false)
				p.ownGIF(m)
			}
			gtx.Execute(op.InvalidateCmd{})
		} else if err != nil || cancelled {
			p.media.Retry(target)
		} else if stickerSet {
			p.stickers.open(p, *m.Media.StickerSet)
		} else if loading {
			p.media.Cancel(target)
		}
	}
	im := frame
	if im == nil {
		im = preview
	}
	inset := gtx.Dp(8)
	t := &r.time
	// As the bubble told by the media's own size (bubbleBody): the height of
	// the row must not depend on how wide the rest of it is.
	t.drawn = timeFits(*t, natural, inset)
	corners := r.corners
	if t.size.X > 0 && !t.drawn {
		corners.se, corners.sw = 0, 0
	}
	shape := corners.rrect(gtx, size)
	fit := widget.Cover
	if im != nil {
		fit = tileFit(im.Bounds().Size(), box.Size(), crop || frame == nil)
	}
	// The feed's posts and a section's messages may be of other chats than the
	// page's, and a story is shown by a number of its own.
	if timed && opened && p.secret != nil && p.secret.opening != nil && p.secret.opening.message.Key == m.Key {
		tile := viewerOpenTile{picture: im, shape: shapeWithin(shape, box), fit: fit, position: layout.Center}
		at, known, bounds := r.viewerSource.at, r.viewerSource.known, p.viewerBounds
		p.secret.opening.travel = func(gtx layout.Context, v *mediaViewer) {
			v.travelFrom(gtx, &r.media, tile, at, known, bounds, animate)
		}
	} else if viewer != nil && opened && viewer.open && (viewer.chat == p.chat || viewer.chat == m.Key.ChatID) &&
		(viewer.current == m.Key.MessageID || m.StoryShown() && viewer.current == m.AsStory().Key.MessageID) {
		tile := viewerOpenTile{picture: im, shape: shapeWithin(shape, box), fit: fit, position: layout.Center}
		viewer.travelFrom(gtx, &r.media, tile, r.viewerSource.at, r.viewerSource.known, p.viewerBounds, animate)
	}
	draw := func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints = layout.Exact(size)
		// The time of the message, where its bubble asked for it on the
		// tile and the tile has room for it; the tile then ends the bubble,
		// and its bottom corners are round as the bubble's.
		defer shape.Push(gtx.Ops).Pop()
		// A sticker lies on the chat's background once it is drawn; the
		// plate only shows where it is going to be.
		if m.Kind != model.MessageSticker || (frame == nil && preview == nil) {
			paint.FillShape(gtx.Ops, scheme(gtx).SurfaceContainerHigh.AsNRGBA(), shape.Op(gtx.Ops))
		}
		cover := func(im image.Image, at image.Rectangle, fit widget.Fit) {
			defer op.Offset(at.Min).Push(gtx.Ops).Pop()
			gtx := gtx
			gtx.Constraints = layout.Exact(at.Size())
			widget.Image{Src: p.images.Op(im), Fit: fit, Position: layout.Center}.Layout(gtx)
		}
		picture := func() {
			if im == nil {
				return
			}
			if m.Kind != model.MessageSticker {
				moving := m.Kind == model.MessageGIF && im == frame
				blurred := p.images.drawBackdrop(gtx, im, size, fittedAt(im.Bounds().Size(), box, fit), moving && r.blurSides == m.Media.ID)
				if moving && blurred {
					r.blurSides = m.Media.ID
				}
			}
			cover(im, box, fit)
		}
		if !spoiler {
			picture()
			offset(gtx, box.Min, func(gtx layout.Context) layout.Dimensions {
				status.Hole.Draw(gtx, box.Size(), pagevideo.Style{Contain: fit == widget.Contain})
				return layout.Dimensions{}
			})
			if row := p.rowTile; row != nil && row.picture != nil {
				// The tile's part of its row's picture, over the still,
				// as the picker draws its GIFs (drawRowTile).
				offset(gtx, image.Pt(-row.x, 0), func(gtx layout.Context) layout.Dimensions {
					p.images.Op(row.picture).Add(gtx.Ops)
					paint.PaintOp{}.Add(gtx.Ops)
					return layout.Dimensions{}
				})
			}
		} else {
			func() {
				if revealRadius > 0 {
					inside := spoilerWaveClip(gtx, reveal.center, revealRadius).Push(gtx.Ops)
					picture()
					inside.Pop()
					defer spoilerCoverClip(gtx, size, reveal.center, revealRadius).Push(gtx.Ops).Pop()
				}
				if im != nil {
					// It tells nothing of where the picture ends.
					cover(p.images.Blurred(im), image.Rectangle{Max: size}, widget.Cover)
				}
				paintMediaSpoiler(gtx, size, int(m.Key.MessageID&3))
				// On its way the ring takes the place of the timer: one over
				// the other, neither could be read.
				if timed && !uploading && !downloading {
					d := min(gtx.Dp(44), size.X, size.Y)
					offset(gtx, size.Sub(image.Pt(d, d)).Div(2), func(gtx layout.Context) layout.Dimensions {
						if m.TimedMedia() {
							return cloudMediaBadge(gtx, p.source, m, d, animate)
						}
						if timer, ok := p.secret.data.timers[m.Key.MessageID]; ok {
							return timer.badge(gtx, d, animate, wdk.AnimationMessageContent)
						}
						fillRounded(gtx, token.NewMatColorFromHexRGBA(0x00000080), image.Pt(d, d), d/2)
						gtx.Constraints = layout.Exact(image.Pt(d, d))
						return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return exact(gtx, image.Pt(d/2, d/2), func(gtx layout.Context) layout.Dimensions {
								return iconHistory(gtx, token.NewMatColorFromHexRGB(0xffffff))
							})
						})
					})
				}
			}()
		}
		marked := uploading || !downloading && !spoiler && (video || fetching || loading && (!inline || local == nil) || cancelled || err != nil)
		if marked {
			diameter := min(gtx.Dp(48), min(size.X, size.Y))
			origin := image.Pt((size.X-diameter)/2, (size.Y-diameter)/2)
			offset(gtx, origin, func(gtx layout.Context) layout.Dimensions {
				paint.FillShape(gtx.Ops, color.NRGBA{A: 145}, clip.Ellipse{Max: image.Pt(diameter, diameter)}.Op(gtx.Ops))
				// White on the dark circle in either theme.
				white := token.NewMatColorFromHexRGB(0xffffff)
				if (video || unplayable) && !uploading {
					// An icon, not "▶": the text's fonts lack it, and the
					// emoji font drew it as the colored emoji.
					inset := diameter / 6
					offset(gtx, image.Pt(inset, inset), func(gtx layout.Context) layout.Dimensions {
						return exact(gtx, image.Pt(diameter-2*inset, diameter-2*inset), func(gtx layout.Context) layout.Dimensions {
							return iconPlayFile(gtx, white)
						})
					})
					return layout.Dimensions{Size: image.Pt(diameter, diameter)}
				}
				// A click cancels it, or loads it again; the toast told
				// why it failed.
				mark := iconClear
				switch {
				case cancelled:
					mark = iconDownload
				case err != nil:
					mark = iconRefresh
				}
				return r.ring.layout(gtx, diameter, loading, progress, mark, white, animate)
			})
		}
		// How far a file on its way went, under its ring, once its size is
		// known; bottom is where that plate ends.
		bottom := 0
		way := transferText(upload.Done, upload.Total)
		switch {
		case uploading:
		case downloading:
			way = transferText(down, downTotal)
		case !marked || video:
		case cancelled && target.Media != nil && target.Media.Size > 0:
			// What a click on the mark downloads.
			way = sendfiles.Size(target.Media.Size)
		case loading && status.Total >= transferTold:
			way = transferText(status.Downloaded, status.Total)
		}
		if way != "" {
			macro := op.Record(gtx.Ops)
			pgtx := gtx
			pgtx.Constraints = layout.Constraints{Max: size}
			dims := mediaPlate(pgtx, way)
			call := macro.Stop()
			at := transferPlateAt(size, dims.Size, min(gtx.Dp(48), min(size.X, size.Y)), gtx.Dp(4))
			offset(gtx, at, func(gtx layout.Context) layout.Dimensions {
				call.Add(gtx.Ops)
				return dims
			})
			bottom = at.Y + dims.Size.Y
		}
		reserve := 0
		if t.drawn {
			reserve = t.size.X
		}
		lift := 0
		if inline && !spoiler && !loading && !cancelled && err == nil {
			// The ring of its download is where its mark to play goes.
			paused := p.media.GIFPaused(m) && !downloading
			position := p.media.GIFPosition(m)
			if p.rowTile != nil {
				position = p.rowTile.position
			}
			lift = r.gif.layout(gtx, size, paused, hovered, position, m.Media.Duration, reserve)
		}
		if t.drawn {
			// It fades out while the pointer is over the tile, for the
			// picture to be seen whole, as a video's plate does; on a GIF
			// that plays here it fades in, as the GIF's time does.
			target := boolFloat(!hovered)
			if inline && !spoiler {
				target = boolFloat(hovered || r.gif.seeking)
			}
			r.timeFade.Duration = token.DurationShort2
			if shown := r.timeFade.AnimateFor(gtx, wdk.AnimationMessageContent, target); shown > 0 {
				func() {
					defer paint.PushOpacity(gtx.Ops, shown).Pop()
					offset(gtx, image.Pt(size.X-inset-t.size.X, size.Y-inset-lift-t.size.Y), func(gtx layout.Context) layout.Dimensions {
						t.call.Add(gtx.Ops)
						return layout.Dimensions{Size: t.size}
					})
				}()
			}
		}
		// The plate of a video fades out while the pointer is over it, for
		// the picture to be seen whole, and back in when it leaves.
		shown := float32(0)
		if video {
			shown = 1
			if hovered {
				shown = 0
			}
			r.plate.Duration = token.DurationShort2
			shown = r.plate.AnimateFor(gtx, wdk.AnimationMessageContent, shown)
		}
		if shown > 0 {
			defer paint.PushOpacity(gtx.Ops, shown).Pop()
			// In the corner, as far from the bottom as from the left, on
			// the plate of a GIF's time.
			macro := op.Record(gtx.Ops)
			pgtx := gtx
			pgtx.Constraints.Min = image.Point{}
			dims := mediaPlate(pgtx, videoPlateText(m, gif, p.videoTimeOnly, l))
			call := macro.Stop()
			top := max(0, size.Y-inset-dims.Size.Y)
			if reserve > 0 && 2*inset+dims.Size.X+gtx.Dp(mediaPlateGap)+reserve > size.X {
				// Beside the message's time it does not go: in the top
				// corner, as Telegram for Android puts a video's.
				top = inset
			} else if top < bottom {
				// In a tile too low for both, how far it went is what
				// matters.
				top = -1
			}
			if top >= 0 {
				offset(gtx, image.Pt(inset, top), func(gtx layout.Context) layout.Dimensions {
					call.Add(gtx.Ops)
					return dims
				})
			}
		}
		return layout.Dimensions{Size: size}
	}
	if stickerSet {
		sc := scheme(gtx)
		style := surfaceStyle{radius: gtx.Dp(8), background: sc.Surface.OnColor.SetOpacity(0), content: sc.Surface.OnColor, button: l.T("stickers.open")}
		return r.sticker.Layout(gtx, size, style, draw)
	}
	dims := clickTarget(gtx, &r.media, gtx.Dp(8), func(gtx layout.Context) layout.Dimensions {
		// A press opens or plays it, as a button named by what it is, or
		// by the spoiler over it.
		pointer.CursorPointer.Add(gtx.Ops)
		name := mediaKindName(m, l)
		if timed {
			name += ", " + l.T("secret_chat.timer")
		} else if spoiler {
			name = l.T("format.spoiler")
		}
		wdk.Semantic{Class: semantic.Button, Label: name}.Add(gtx.Ops)
		return draw(gtx)
	})
	if observe {
		r.viewerSource.track(gtx, viewer, dims.Size)
	}
	if downloading && !uploading {
		p.downloadMark(gtx, r, size, transferShare(down, downTotal), l, animate)
	}
	return dims
}

// downloadMark draws, over a tile of size, the ring of its file's download,
// progress of it there, as a button that cancels it. It lies over the tile,
// not in it: the tile would take its clicks.
func (p *chatPage) downloadMark(gtx layout.Context, r *messageRow, size image.Point, progress float32, l localization.Catalog, animate bool) {
	diameter := min(gtx.Dp(48), min(size.X, size.Y))
	circle := image.Pt(diameter, diameter)
	// White on a dark circle in either theme, as the tile's other marks.
	white := token.NewMatColorFromHexRGB(0xffffff)
	style := surfaceStyle{radius: diameter / 2, background: token.NewMatColorFromHexRGB(0).SetOpacity(token.OpacityLevel(145. / 255)), content: white, button: l.T("menu.cancel_download")}
	offset(gtx, size.Sub(circle).Div(2), func(gtx layout.Context) layout.Dimensions {
		return r.cancel.Layout(gtx, circle, style, func(gtx layout.Context) layout.Dimensions {
			return r.ring.layout(gtx, diameter, true, progress, iconClear, white, animate)
		})
	})
}

// videoPlateText is what the plate of m, a video or a GIF played as one,
// tells: the time and the word, or the time alone where all are videos.
func videoPlateText(m model.Message, gif, timeOnly bool, l localization.Catalog) string {
	if gif {
		return l.T("history.gif")
	}
	text := playTime(m.Media.Duration)
	if !timeOnly {
		text += " · " + l.T("history.video")
	}
	return text
}

// transferTold is the least a photo or a GIF on its way into the cache tells
// the size of: the plate of a smaller one would be gone as soon as seen.
const transferTold = 1 << 20

// mediaPlateGap is the least space between two plates side by side at the
// bottom of a tile.
const mediaPlateGap unit.Dp = 6

// mediaPlate draws text on the plate of a tile's corner, small and
// translucent over the picture, as a GIF's time and a video message's are:
// a video's time and a GIF's mark too.
func mediaPlate(gtx layout.Context, text string) layout.Dimensions {
	sc := scheme(gtx)
	gtx.Constraints.Min = image.Point{}
	macro := op.Record(gtx.Ops)
	plate := layout.Inset{Top: 2, Bottom: 2, Left: 7, Right: 7}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return label(gtx, text, token.TypestyleLabelMedium, sc.InverseSurface.OnColor, 1)
	})
	call := macro.Stop()
	fillRounded(gtx, sc.InverseSurface.Color.SetOpacity(0.55), plate.Size, plate.Size.Y/2)
	call.Add(gtx.Ops)
	return plate
}

// tileMedia returns the message showing the smallest variant of a photo
// that covers a tile of size pixels. It is kept per row, so drawing a tile
// does not allocate; the blurred preview is the original's.
func (r *messageRow) tileMedia(m model.Message, size image.Point) model.Message {
	if r.tile.Media == nil || r.tileSize != size || r.tile.Key != m.Key || r.tile.Deleted != m.Deleted {
		variant := *m.Media.Variant(size.X, size.Y)
		if m.ExpiredMedia() {
			// Kept after its time was out: the one opened is what there is.
			variant = *m.Media
		}
		if variant.Preview == nil {
			variant.Preview = m.Media.Preview
		}
		r.tile, r.tileSize = m.WithMedia(&variant), size
	}
	return r.tile
}

// ringInset is how far the line of ring lies from the edge.
const ringInset = unit.Dp(3)

func ring(gtx layout.Context, diameter int, progress float32, animate bool, kind wdk.AnimationKind) {
	start := -math.Pi / 2
	if progress <= 0 {
		progress = .28
		if animate && wdk.AnimationEnabled(gtx, kind) {
			start += float64(gtx.Now.UnixMilli()%1400) * 2 * math.Pi / 1400
			gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(time.Second / 30)})
		}
	}
	center := float32(diameter) / 2
	radius := center - float32(gtx.Dp(ringInset))
	var path clip.Path
	path.Begin(gtx.Ops)
	steps := max(2, int(progress*64))
	for i := 0; i <= steps; i++ {
		angle := start + float64(progress)*2*math.Pi*float64(i)/float64(steps)
		point := f32.Pt(center+radius*float32(math.Cos(angle)), center+radius*float32(math.Sin(angle)))
		if i == 0 {
			path.MoveTo(point)
		} else {
			path.LineTo(point)
		}
	}
	paint.FillShape(gtx.Ops, color.NRGBA{R: 255, G: 255, B: 255, A: 240}, clip.Stroke{Path: path.End(), Width: float32(gtx.Dp(2))}.Op())
}

// mediaMaxHeight is the highest a photo or a video in the history is.
const mediaMaxHeight unit.Dp = 430

// albumGap is the space between the tiles of an album.
const albumGap unit.Dp = 3

// tileRadius is how round a tile of media is.
const tileRadius unit.Dp = 8

// tileCorners are the radii of the corners of a tile at the top or the
// bottom of its bubble, round as the bubble's corners there, less the space
// between: zero for one of its own, tileRadius.
type tileCorners struct{ nw, ne, se, sw int }

// rrect is the shape of a tile of size with the corners.
func (c tileCorners) rrect(gtx layout.Context, size image.Point) clip.RRect {
	radius := gtx.Dp(tileRadius)
	pick := func(r int) int {
		if r > 0 {
			return r
		}
		return radius
	}
	return clip.RRect{Rect: image.Rectangle{Max: size}, NW: pick(c.nw), NE: pick(c.ne), SE: pick(c.se), SW: pick(c.sw)}
}

// timeFits tells whether the plate t goes in the corner of a tile of size,
// inset from its edges.
func timeFits(t timePlate, size image.Point, inset int) bool {
	return t.size.X > 0 && t.size.X+2*inset <= size.X && t.size.Y+2*inset <= size.Y
}

func albumRow(gtx layout.Context, r *messageRow, m model.Message, l localization.Catalog) *messageRow {
	if r.album == nil {
		r.album = map[model.MessageID]*messageRow{}
	}
	child := r.album[m.Key.MessageID]
	if child == nil || child.revision != m.ContentRevision {
		child = newMessageRow(m, l, gtx.Now)
		r.album[m.Key.MessageID] = child
	}
	child.refreshDates(gtx, m, l)
	return child
}

// tiledAlbum tells whether the album of attachments is laid out as a grid
// of tiles: of photos and videos. One of files or music is a list of them,
// as Telegram Desktop's: a tile shows a file's own picture, read whole.
func tiledAlbum(attachments []model.Message) bool {
	for _, m := range attachments {
		switch m.Kind {
		case model.MessagePhoto, model.MessageVideo, model.MessageGIF:
		default:
			return false
		}
	}
	return true
}

func (p *chatPage) albumLayout(gtx layout.Context, r *messageRow, m model.Message, l localization.Catalog, animate bool) (dims layout.Dimensions) {
	selecting := p.updateAttachmentSelection(gtx, r, m)
	if selecting {
		defer func() { attachmentSelectionArea(gtx, r, m, dims.Size) }()
	}
	drawMember := func(gtx layout.Context, member model.Message, child *messageRow, draw layout.Widget) layout.Dimensions {
		p.partPresses(gtx, m, child, member)
		over := gtx
		if selecting {
			gtx = gtx.Disabled()
		}
		dims := draw(gtx)
		p.markAlbumPart(over, m, member.Key.MessageID, child, dims.Size)
		if !selecting {
			partPressArea(over, child, dims.Size)
		}
		return dims
	}
	if !tiledAlbum(m.Attachments) {
		r.tiles = r.tiles[:0]
		y := 0
		children := make([]layout.FlexChild, 0, 2*len(m.Attachments))
		for i, member := range m.Attachments {
			if i > 0 {
				children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					dims := (layout.Spacer{Height: 8}).Layout(gtx)
					y += dims.Size.Y
					return dims
				}))
			}
			children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				child := albumRow(gtx, r, member, l)
				dims := drawMember(gtx, member, child, func(gtx layout.Context) layout.Dimensions {
					return p.mediaLayout(gtx, child, member, l, animate)
				})
				r.tiles = append(r.tiles, image.Rect(0, y, dims.Size.X, y+dims.Size.Y))
				y += dims.Size.Y
				return dims
			}))
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
	}
	// The tiles are placed first: whether the last carries the message's
	// time tells the bottom row its corners.
	tiles, album := albumTiles(gtx.Metric, gtx.Constraints.Max.X, r.pictureSizes(&m), r.tiles[:0])
	r.tiles = tiles
	// In a wider bubble they are as high, and each has its share of the rest.
	width, height := max(album.X, r.fill), album.Y
	// The last tile, at the album's bottom right, carries the message's
	// time, as a single one would; the album then ends the bubble.
	last := len(tiles) - 1
	timed := last >= 0 && timeFits(r.time, tiles[last].Size(), gtx.Dp(8))
	r.time.drawn = timed
	for k, tile := range tiles {
		member := m.Attachments[k]
		natural := tile.Size()
		tile = widenTile(tile, album.X, width, gtx.Dp(albumGap))
		tiles[k] = tile
		// The tiles at the album's corners round them as the album is
		// rounded.
		var corners tileCorners
		if tile.Min.Y == 0 && tile.Min.X == 0 {
			corners.nw = r.corners.nw
		}
		if tile.Min.Y == 0 && tile.Max.X == width {
			corners.ne = r.corners.ne
		}
		if (timed || r.time.size.X == 0) && tile.Max.Y == height && tile.Min.X == 0 {
			corners.sw = r.corners.sw
		}
		if (timed || r.time.size.X == 0) && tile.Max.Y == height && tile.Max.X == width {
			corners.se = r.corners.se
		}
		tileGtx := gtx
		tileGtx.Constraints = layout.Exact(tile.Size())
		offset(tileGtx, tile.Min, func(gtx layout.Context) layout.Dimensions {
			child := albumRow(gtx, r, member, l)
			child.corners, child.fill = corners, tile.Dx()
			child.time = timePlate{}
			if k == last {
				child.time = r.time
			}
			return drawMember(gtx, member, child, func(gtx layout.Context) layout.Dimensions {
				return p.mediaTile(gtx, child, member, natural, true, l, animate)
			})
		})
	}
	return layout.Dimensions{Size: image.Pt(width, height)}
}

// albumTiles places the tiles of a tiled album of pictures of sizes (0 by
// 0 where one is not known) within maxX, into tiles: in rows of two, the
// first alone where they are odd, each row as high as the aspects of its
// pictures make it across, 90 to 300 dp. size is the album's.
func albumTiles(m unit.Metric, maxX int, sizes []image.Point, tiles []image.Rectangle) (_ []image.Rectangle, size image.Point) {
	return albumTilesAtWidth(m, min(maxX, m.Dp(500)), sizes, tiles)
}

func albumTilesAtWidth(m unit.Metric, width int, sizes []image.Point, tiles []image.Rectangle) ([]image.Rectangle, image.Point) {
	gap := m.Dp(albumGap)
	y := 0
	for i := 0; i < len(sizes); {
		count := 2
		if len(sizes)%2 == 1 && i == 0 {
			count = 1
		}
		count = min(count, len(sizes)-i)
		var aspects [2]float64
		sum := float64(0)
		for j := 0; j < count; j++ {
			a := 1.
			if s := sizes[i+j]; s.X > 0 && s.Y > 0 {
				a = float64(s.X) / float64(s.Y)
			}
			a = max(.6, min(a, 1.8))
			aspects[j] = a
			sum += a
		}
		height := min(m.Dp(300), max(m.Dp(90), int(float64(width-gap*(count-1))/sum)))
		x := 0
		for j := 0; j < count; j++ {
			w := int(float64(width-gap*(count-1)) * aspects[j] / sum)
			if j == count-1 {
				w = width - x
			}
			tiles = append(tiles, image.Rect(x, y, x+w, y+height))
			x += w + gap
		}
		y += height + gap
		i += count
	}
	return tiles, image.Pt(width, max(0, y-gap))
}

// tileProportion is how far, as a share, a picture's proportions may be
// from its tile's for it to fill the tile: a thumbnail of the media's are
// rounded to its few pixels, and laid in the middle, it left strips of the
// plate at the sides.
const tileProportion = 0.08

// fittedAt is where a picture of size pic drawn in box with fit is.
func fittedAt(pic image.Point, box image.Rectangle, fit widget.Fit) image.Rectangle {
	if fit != widget.Contain || pic.X <= 0 || pic.Y <= 0 {
		return box
	}
	size := fitMediaSize(pic.X, pic.Y, box.Dx(), box.Dy())
	at := box.Min.Add(box.Size().Sub(size).Div(2))
	return image.Rectangle{Min: at, Max: at.Add(size)}
}

// tileFit is how a picture of size pic is drawn in a tile size large: to
// fill it, where crop asks, or the picture is a blurred preview, or of
// about the tile's proportions; in its middle, whole, where they are other.
func tileFit(pic, size image.Point, crop bool) widget.Fit {
	if crop || pic.X <= 0 || pic.Y <= 0 || size.X <= 0 || size.Y <= 0 {
		return widget.Cover
	}
	a := float64(pic.X) / float64(pic.Y)
	b := float64(size.X) / float64(size.Y)
	if a/b-1 <= tileProportion && b/a-1 <= tileProportion {
		return widget.Cover
	}
	return widget.Contain
}
