// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"cmp"
	"errors"
	"image"
	"net/url"
	"strings"
	"unicode/utf8"

	"gio-mw/token"
	"gioui.org/io/semantic"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/widget"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/sendfiles"
	"komarugram/internal/pagevideo"
)

// Use the editor's shaped region, including the space, so the hint follows
// the typed spelling, font and scroll offset without changing the draft.
func (b *inlinePanel) placeholder(gtx layout.Context, d *messageDraft, size image.Point) {
	if b.bot.Placeholder == "" || b.query != "" || d.editor.Text() != "@"+b.name+" " {
		return
	}
	regions := d.editor.Regions(0, d.editor.Len(), nil)
	if len(regions) != 1 {
		return
	}
	x := regions[0].Bounds.Max.X + gtx.Dp(2)
	if x >= gtx.Constraints.Max.X {
		return
	}
	inRect(gtx, image.Rect(x, 0, gtx.Constraints.Max.X, size.Y), func(gtx layout.Context) layout.Dimensions {
		return label(gtx, b.bot.Placeholder, token.TypestyleBodyLarge, scheme(gtx).SurfaceVariant.OnColor, 1)
	})
}

func (c *messageComposer) layoutInline(gtx layout.Context, p *chatPage, pad, above int, l localization.Catalog) {
	b := &c.inline
	if (len(b.voices) != 0 || len(b.songs) != 0) && p.audio.syncInline(b) {
		c.nextInlinePage()
	}
	var status string
	loading := false
	switch {
	case b.restricted && b.bot.ID != 0:
		status = restrictionText(c.permissions(c.chat), model.SendInline, l)
	case len(b.rows) > 0 || b.switchTo != nil:
	case errors.Is(b.err, model.ErrNotConnected):
		status = l.T("page.err_offline")
	case b.err != nil:
		return
	case b.pending != nil || !b.due.IsZero():
		loading = true
	default:
		status = l.T("inline.no_results")
	}
	gap := gtx.Dp(4)
	bottom := above - 2*gap
	width := min(gtx.Dp(520), gtx.Constraints.Max.X-2*pad)
	if width <= 2*gap {
		return
	}
	b.arrange(gtx, width-2*gap, gap)
	if b.revealAudio {
		b.revealAudio = false
		b.list.ScrollTo(b.rows[b.selected].line)
	}
	header, spacing := 0, 0
	if b.switchTo != nil && !b.restricted {
		header = gtx.Dp(44)
		if len(b.rows) > 0 {
			spacing = gap
		}
	}
	height := min(gtx.Dp(640), max(gtx.Dp(278), bottom*2/3), b.grid.height+2*gap+header+spacing)
	if loading || status != "" {
		height = gtx.Dp(64)
	}
	limit := bottom - 2*gap
	height = min(limit, b.height.Value(gtx, min(height, limit), true))
	if height <= 2*gap {
		return
	}
	header = min(header, height-2*gap)
	rect := image.Rect(pad, bottom-height, pad+width, bottom)
	body := rect.Inset(gap)
	body.Min.Y += header + spacing
	radius := min(gtx.Dp(12), width/2, height/2)
	drawShadow(gtx, rect, radius, menuShadow)
	inRect(gtx, rect, func(gtx layout.Context) layout.Dimensions {
		size := gtx.Constraints.Max
		sc := scheme(gtx)
		defer clip.UniformRRect(image.Rectangle{Max: size}, radius).Push(gtx.Ops).Pop()
		semantic.LabelOp(l.T("inline.results")).Add(gtx.Ops)
		overlayFill(gtx, p.menuBackdrop(), size, rect.Min, sc.SurfaceContainerHigh, radius)
		if loading || status != "" {
			return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				if loading {
					return b.loader.Layout(gtx, l)
				}
				return layout.Inset{Left: 12, Right: 12}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return label(gtx, status, token.TypestyleBodyMedium, sc.SurfaceVariant.OnColor, 3)
				})
			})
		}
		defer b.tips.begin(gtx).Pop()
		if b.gallery {
			b.hover.Update(gtx, &b.list.List)
			b.hover.Op(gtx)
		}
		if header > 0 {
			inRect(gtx, image.Rect(gap, gap, size.X-gap, gap+header), func(gtx layout.Context) layout.Dimensions {
				sw := b.switchTo
				if b.switchButton.Clicked(gtx) {
					if sw.URL != "" && p.openWebApp != nil {
						p.openWebApp(gtx, p, model.WebViewRequest{Kind: model.WebViewSwitch, Chat: b.chat, Bot: b.bot.ID, BotUsername: b.bot.Username, URL: sw.URL}, sw.Text)
					} else if sw.URL == "" && p.startInline != nil {
						p.startInline(b.bot.ID, sw.StartParam)
					}
				}
				style := surfaceStyle{radius: gtx.Dp(8), background: sc.PrimaryContainer.Color, content: sc.PrimaryContainer.OnColor, button: sw.Text}
				return b.switchButton.Layout(gtx, gtx.Constraints.Max, style, func(gtx layout.Context) layout.Dimensions {
					return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return label(gtx, sw.Text, token.TypestyleLabelLarge, style.content, 1)
					})
				})
			})
		}
		if body.Empty() || len(b.rows) == 0 {
			return layout.Dimensions{Size: size}
		}
		inRect(gtx, body.Sub(rect.Min), func(gtx layout.Context) layout.Dimensions {
			if b.gallery {
				// A partial row meets the viewport in the middle of a tile.
				r := min(radius-gap, body.Dx()/2, body.Dy()/2)
				defer clip.UniformRRect(image.Rectangle{Max: body.Size()}, r).Push(gtx.Ops).Pop()
			}
			b.grid.viewport = gtx.Constraints.Max.Y
			b.areaSize = gtx.Constraints.Max
			b.area.update(gtx, p.tileViewer)
			defer b.area.track(gtx, p.tileViewer, b.areaSize)
			return b.list.Layout(gtx, len(b.grid.lines), func(gtx layout.Context, n int) layout.Dimensions {
				line := b.grid.lines[n]
				for i := line.first; i < line.end; i++ {
					r := b.rows[i]
					r.source.update(gtx, p.tileViewer)
					if r.audio != nil && r.audio.send.Clicked(gtx) {
						c.sendInline(i)
					} else if r.preview != nil && r.preview.Clicked(gtx) {
						c.actInline(p, i, true)
						c.travelInline(gtx, p, i)
					} else if !r.disabled() && r.button.Clicked(gtx) {
						c.chooseInline(p, i)
						c.travelInline(gtx, p, i)
					}
					inRect(gtx, r.box, func(gtx layout.Context) layout.Dimensions {
						return r.layout(gtx, p, b, i == b.selected, l)
					})
				}
				return layout.Dimensions{Size: image.Pt(gtx.Constraints.Max.X, line.height)}
			})
		})
		b.tips.layout(gtx)
		pos := b.list.Position
		if pos.First+pos.Count >= len(b.grid.lines)-1 {
			c.nextInlinePage()
		}
		return layout.Dimensions{Size: size}
	})
	if !loading && status == "" {
		c.layoutInlineMenu(gtx, p, body, l)
	}
}

// travelInline has the viewer, if row i was just opened in it, come from the
// row's picture.
func (c *messageComposer) travelInline(gtx layout.Context, p *chatPage, i int) {
	b, v := &c.inline, p.tileViewer
	if v == nil || !v.open || v.inline == nil || i >= len(b.rows) || v.current != model.MessageID(i+1) {
		return
	}
	r := b.rows[i]
	view := image.Rectangle{}
	if b.area.known {
		view = image.Rectangle{Min: b.area.at, Max: b.area.at.Add(b.areaSize)}
	}
	fit := widget.Cover
	if r.result.Kind == model.InlineSticker {
		fit = widget.Contain
	}
	tile := viewerOpenTile{
		picture: r.shown, shape: clip.UniformRRect(image.Rectangle{Max: r.shownSize}, gtx.Dp(8)), fit: fit, position: layout.Center,
		round: v.rounds != nil,
	}
	v.travelFrom(gtx, &r.source, tile, r.source.at, r.source.known, view, p.animate)
}

// picture draws the row's picture with draw, the size of gtx, which returns
// it, nil while there is none. One on its way into the viewer is not there.
func (r *inlineRow) picture(gtx layout.Context, p *chatPage, draw func(layout.Context) image.Image) {
	r.shownSize = gtx.Constraints.Max
	opacity := float32(1)
	if p.tileViewer != nil {
		opacity = p.tileViewer.opening.sourceOpacity(gtx, &r.source, p.animate)
	}
	macro := op.Record(gtx.Ops)
	r.shown = draw(gtx)
	call := macro.Stop()
	if opacity > 0 {
		fade := paint.PushOpacity(gtx.Ops, opacity)
		call.Add(gtx.Ops)
		fade.Pop()
	}
}

func inlineLabels(r model.InlineResult, l localization.Catalog) (title, desc, domain string) {
	title, desc = r.Title, r.Description
	if u, err := url.Parse(r.URL); err == nil {
		domain = u.Hostname()
	}
	if contact := r.Message.Contact; contact != nil {
		title = cmp.Or(title, contact.Name())
		desc = cmp.Or(desc, contactPhone(contact.Phone))
	}
	if place := r.Message.Place; place != nil {
		title = cmp.Or(title, place.Title, l.T("history.location"))
		desc = cmp.Or(desc, place.Address, place.Coordinates())
	}
	if m := r.Content; m != nil {
		title = cmp.Or(title, m.Title, m.FileName)
		desc = cmp.Or(desc, m.Performer)
		if m.Duration > 0 {
			desc = strings.TrimSpace(desc + "  " + playTime(m.Duration))
		} else if desc == "" && m.Size > 0 && r.Kind == model.InlineFile {
			desc = sendfiles.Size(m.Size)
		}
	}
	if title == "" {
		title = cmp.Or(domain, r.Message.Text)
		if title == "" {
			if key := r.Message.PreviewMediaKey(); key != "" {
				title = l.T(key)
			}
		}
		title = cmp.Or(title, l.T("inline.result"))
	}
	if title == domain {
		domain = ""
	}
	return
}

func (r *inlineRow) layout(gtx layout.Context, p *chatPage, b *inlinePanel, selected bool, l localization.Catalog) layout.Dimensions {
	sc := scheme(gtx)
	size := gtx.Constraints.Max
	title, desc, domain := inlineLabels(r.result, l)
	fg, sub, accent := sc.Surface.OnColor, sc.SurfaceVariant.OnColor, sc.Primary.Color
	bg := accent.SetOpacity(0)
	if selected {
		bg = accent.SetOpacity(0.13)
	}
	name := strings.TrimSpace(title + " " + desc)
	if r.disabled() {
		tip := l.T("inline.unsupported")
		defer clip.Rect{Max: size}.Push(gtx.Ops).Pop()
		b.tips.target(gtx, &r.button.click, tip)

		name += ". " + tip
		fg, sub, accent = fg.SetOpacity(0.45), sub.SetOpacity(0.45), accent.SetOpacity(0.45)
		gtx = gtx.Disabled()
	}
	style := surfaceStyle{radius: gtx.Dp(8), background: bg, content: fg, button: name, checkable: true, selected: selected}
	if r.audio != nil {
		return r.audio.layout(gtx, p, b, &r.button, style, title, l)
	}
	if b.gallery {
		defer clip.UniformRRect(image.Rectangle{Max: size}, style.radius).Push(gtx.Ops).Pop()
		r.picture(gtx, p, func(gtx layout.Context) image.Image { return r.tile(gtx, p, b, l) })
		if !r.disabled() {
			style.tips = &b.tips
		}
		var plate string
		switch r.result.Kind {
		case model.InlineGIF:
			plate = l.T("history.gif")
		case model.InlineVideo:
			plate = l.T("history.video")
			if m := r.result.Content; m != nil && m.Duration > 0 {
				plate = playTime(m.Duration)
			}
		case model.InlineAudio, model.InlineFile:
			plate = title
		}
		if plate != "" && size.X > gtx.Dp(40) && size.Y > gtx.Dp(32) {
			layout.Inset{Top: 6, Left: 6, Right: 6}.Layout(gtx, func(gtx layout.Context) layout.Dimensions { return mediaPlate(gtx, plate) })
		}
		if selected && min(size.X, size.Y) > gtx.Dp(4) {
			stroke(gtx, image.Rectangle{Max: size}.Inset(gtx.Dp(2)), gtx.Dp(6), gtx.Dp(3), accent.AsNRGBA())
		}
		// Draw the state layer on top of opaque media.
		// The pointer is followed over the button, which takes it.
		defer r.source.track(gtx, p.tileViewer, size)
		return r.button.Layout(gtx, size, style, nil)
	}
	side := min(gtx.Dp(64), size.X)
	x := min(gtx.Dp(10), size.X-side)
	y := (size.Y - side) / 2
	thumb := image.Rect(x, y, x+side, y+side)
	dims := r.button.Layout(gtx, size, style, func(gtx layout.Context) layout.Dimensions {
		inRect(gtx, thumb, func(gtx layout.Context) layout.Dimensions {
			r.picture(gtx, p, func(gtx layout.Context) image.Image { return inlinePicture(gtx, p, r.result, title) })
			return layout.Dimensions{Size: thumb.Size()}
		})
		left := x + side + gtx.Dp(12)
		if left+gtx.Dp(10) < size.X {
			inRect(gtx, image.Rect(left, 0, size.X-gtx.Dp(10), size.Y), func(gtx layout.Context) layout.Dimensions {
				return layout.W.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints.Min.Y = 0
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return label(gtx, title, token.TypestyleBodyLargeEmphasized, fg, 2)
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							if desc == "" {
								return layout.Dimensions{}
							}
							return label(gtx, desc, token.TypestyleBodyMedium, sub, 1)
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							if domain == "" {
								return layout.Dimensions{}
							}
							return label(gtx, domain, token.TypestyleBodySmall, accent, 1)
						}))
				})
			})
		}
		return layout.Dimensions{Size: size}
	})
	// Register after the row so the thumbnail owns clicks within its bounds.
	defer inRect(gtx, thumb, func(gtx layout.Context) layout.Dimensions {
		r.source.track(gtx, p.tileViewer, thumb.Size())
		return layout.Dimensions{}
	})
	if r.preview != nil {
		inRect(gtx, thumb, func(gtx layout.Context) layout.Dimensions {
			return r.preview.Layout(gtx, thumb.Size(), surfaceStyle{
				radius: style.radius, content: fg, button: l.T("inline.open") + " " + title,
			}, nil)
		})
	}
	return dims
}

func (r *inlineRow) tile(gtx layout.Context, p *chatPage, b *inlinePanel, l localization.Catalog) image.Image {
	v := r.result
	loading := false
	if (v.Kind == model.InlineGIF || v.Kind == model.InlineSticker) && v.Content != nil && p.media != nil && p.images != nil {
		m := model.Message{Kind: v.ContentKind, Media: v.Content}
		cover := v.Kind == model.InlineGIF
		size := gtx.Constraints.Max
		hovered := r.button.click.Hovered()
		auto := mediaAutoplays(gtx, m, p.animate)
		cheap := hovered && !auto && p.media.CheapToPlay(m, size, cover)
		hover := mediaHover(gtx, &r.button, auto, !auto && b.hover.Play(gtx, r, hovered, cheap))
		status := p.media.StatusHover(m, size, cover, hover)
		loading = status.Loading
		if im := cmp.Or(status.Frame, status.Preview); im != nil {
			fit := widget.Contain
			if cover {
				fit = widget.Cover
			}
			widget.Image{Src: p.images.Op(im), Fit: fit}.Layout(gtx)
			status.Hole.Draw(gtx, size, pagevideo.Style{Contain: !cover})
			return im
		}
	}
	drawn, pending := inlineThumbnail(gtx, p, v)
	if drawn != nil {
		return drawn
	}
	layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		if loading || pending {
			return b.loader.sized(gtx, l, 32)
		}
		icon := iconAttachPhoto
		switch v.Kind {
		case model.InlineAudio:
			icon = iconMusic
		case model.InlineFile:
			icon = iconFileRow
		case model.InlineVideo, model.InlineGIF:
			icon = iconPlayFile
		}
		d := min(gtx.Dp(28), gtx.Constraints.Max.X, gtx.Constraints.Max.Y)
		gtx.Constraints = layout.Exact(image.Pt(d, d))
		return icon(gtx, scheme(gtx).Primary.Color)
	})
	return nil
}

// inlineThumbnail draws the thumbnail of r, and returns it, nil while there is
// none.
func inlineThumbnail(gtx layout.Context, p *chatPage, r model.InlineResult) (drawn image.Image, loading bool) {
	size := gtx.Constraints.Max
	media, kind := r.Thumb, model.MessagePhoto
	if media == nil && (r.Kind == model.InlinePhoto || r.Kind == model.InlineSticker) {
		media, kind = r.Content, r.ContentKind
	}
	if media != nil && kind == model.MessagePhoto {
		media = media.Variant(size.X, size.Y)
	}
	if media != nil && p.media != nil && p.images != nil {
		status := p.media.StatusFit(model.Message{Media: media, Kind: kind}, false, size, true)
		if im := cmp.Or(status.Frame, status.Preview); im != nil {
			defer clip.UniformRRect(image.Rectangle{Max: size}, gtx.Dp(8)).Push(gtx.Ops).Pop()
			fit := widget.Cover
			if r.Kind == model.InlineSticker {
				fit = widget.Contain
			}
			widget.Image{Src: p.images.Op(im), Fit: fit}.Layout(gtx)
			return im, false
		}
		return nil, status.Loading
	}
	return nil, false
}

func inlinePicture(gtx layout.Context, p *chatPage, r model.InlineResult, title string) image.Image {
	size := gtx.Constraints.Max
	if drawn, _ := inlineThumbnail(gtx, p, r); drawn != nil {
		return drawn
	}
	sc := scheme(gtx)
	fillRounded(gtx, sc.Primary.Color.SetOpacity(0.12), size, size.X/2)
	layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		icon := iconFileRow
		switch r.Kind {
		case model.InlineAudio:
			icon = iconMusic
		case model.InlineGeo, model.InlineVenue:
			icon = iconPlace
		case model.InlineFile:
		case model.InlineVideo, model.InlineGIF:
			icon = iconPlayFile
		default:
			first, _ := utf8.DecodeRuneInString(title)
			text := strings.ToUpper(string(first))
			if r.Kind == model.InlineContact {
				text = initials(title)
			}
			return label(gtx, text, token.TypestyleHeadlineSmall, sc.Primary.Color, 1)
		}
		d := min(gtx.Dp(28), size.X)
		gtx.Constraints = layout.Exact(image.Pt(d, d))
		return icon(gtx, sc.Primary.Color)
	})
	return nil
}
