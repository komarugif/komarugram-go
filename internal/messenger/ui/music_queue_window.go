// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"image"
	"slices"
	"strconv"
	"strings"
	"time"

	"gio-mw/token"
	"gio-mw/wdk"
	"gio-mw/widget/button"
	"gio-mw/widget/scroll"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"

	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/model"
)

type queuePickerPage struct {
	page model.SharedPage
	err  error
}
type queueEntry struct {
	id, title, artist string
	song              model.Message
	chat              int64
}
type musicQueuePanel struct {
	open, adding      bool
	chat              int64
	search            widget.Editor
	list              scroll.List
	toggle, reverse   surface
	reversed          bool
	covers            map[string]*audioRow
	add, returnButton *button.Button
	// addTip and returnTip tell the tooltips of add and returnButton apart.
	addTip, returnTip                       widget.Clickable
	shuffleButton, repeatButton, moreButton surface
	session                                 *musicQueue
	shuffle                                 bool
	repeat                                  musicRepeat
	tracks                                  []model.Message
	chats                                   []model.Chat
	picker                                  []model.Message
	next                                    model.MessageID
	more                                    bool
	result                                  chan queuePickerPage
	cancel                                  context.CancelFunc
	err                                     error
	rows                                    map[string]*surface
	visible                                 []string
	entries                                 map[string]queueEntry
	reorder                                 reorderRows
	cachedTracks                            []model.Message
	dirty                                   bool
	lastQuery                               string
}

func (q *musicQueuePanel) init() {
	if q.add != nil {
		return
	}
	q.add, q.returnButton = button.Text(), button.Text()
	q.search.SingleLine = true
	q.list.Axis = layout.Vertical
	q.rows = map[string]*surface{}
}

func (q *musicQueuePanel) cancelLoad() {
	if q.cancel != nil {
		q.cancel()
		q.cancel = nil
	}
	q.result = nil
}

func (q *musicQueuePanel) resetList(gtx layout.Context) {
	q.dirty = true
	q.search.SetText("")
	if gtx.Focused(&q.search) {
		gtx.Execute(key.FocusCmd{})
	}
	q.list.Position = layout.Position{}
	q.rows = map[string]*surface{}
	q.reorder.positions = nil
	q.reorder.droppedID = ""
	q.visible = nil
	q.reorder.cancel()
}

func (q *musicQueuePanel) back(gtx layout.Context) {
	q.cancelLoad()
	switch {
	case q.chat != 0:
		q.chat = 0
		q.picker = nil
	case q.adding:
		q.adding = false
	default:
		q.open = false
	}
	q.resetList(gtx)
}

func (p *musicWindow) loadQueueChoices() {
	q := &p.queuePanel
	if q.result != nil {
		return
	}
	source, ok := p.source.(model.SharedMediaSource)
	if !ok {
		q.picker = p.source.History(q.chat).Messages
		return
	}
	ch := make(chan queuePickerPage, 1)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	q.result, q.cancel, q.err = ch, cancel, nil
	chat, next, w := q.chat, q.next, p.w
	go func() {
		defer cancel()
		deliver := func(r queuePickerPage) { ch <- r; w.Invalidate() }
		defer crash.Recover("queue music picker", func(e *crash.Panic) { deliver(queuePickerPage{err: e}) })
		page, err := source.SharedMedia(ctx, chat, model.SharedMusic, next, 60)
		deliver(queuePickerPage{page, err})
	}()
}

func (p *musicWindow) updateQueue(gtx layout.Context) {
	q := &p.queuePanel
	q.init()
	if q.toggle.Clicked(gtx) {
		q.open = !q.open
		if q.open {
			p.lyrics.dismiss()
		}
		q.adding = false
		q.chat = 0
		q.cancelLoad()
		q.resetList(gtx)
	}
	if q.shuffleButton.Clicked(gtx) {
		p.player.changeQueue(q.session, func(queue *musicQueue, k model.MessageKey) {
			queue.shuffle = !queue.shuffle
			queue.back, queue.forward, queue.remaining = nil, nil, nil
			if queue.shuffle {
				queue.fillBag(k, false)
			}
		})
		p.ownerChanged()
	}
	if q.repeatButton.Clicked(gtx) {
		p.player.changeQueue(q.session, func(queue *musicQueue, _ model.MessageKey) { queue.repeat = (queue.repeat + 1) % 3 })
		p.ownerChanged()
	}
	if !q.open {
		return
	}
	if q.reverse.Clicked(gtx) && !q.adding {
		p.player.changeQueue(q.session, func(queue *musicQueue, _ model.MessageKey) { queue.reversed = !queue.reversed; q.dirty = true })
		p.ownerChanged()
	}
	if q.add.Clicked(gtx) && p.store != nil {
		q.adding = true
		q.chats = p.store.Chats()
		q.resetList(gtx)
	}
	if q.returnButton.Clicked(gtx) {
		q.back(gtx)
		return
	}
	select {
	case r := <-q.result:
		q.result = nil
		q.cancel = nil
		q.err = r.err
		if r.err == nil {
			q.dirty = true
			q.picker = append(q.picker, r.page.Messages...)
			q.more = r.page.More && r.page.Next != q.next
			q.next = r.page.Next
		}
	default:
	}
	if q.moreButton.Clicked(gtx) && q.chat != 0 {
		p.loadQueueChoices()
	}
	for id, row := range q.rows {
		if _, ok := q.entries[id]; !ok {
			continue
		}
		if row == nil || !row.Clicked(gtx) {
			continue
		}
		e := q.entries[id]
		switch {
		case !q.adding:
			p.player.playQueued(q.session, e.song.Key)
			q.open = false
		case e.chat != 0:
			q.chat = e.chat
			q.picker = nil
			q.next = 0
			q.more = false
			p.loadQueueChoices()
		default:
			p.player.addQueued(q.session, e.song)
			q.chat = 0
			q.adding = false
			q.cancelLoad()
		}
		q.resetList(gtx)
		p.ownerChanged()
		return
	}
	if !q.adding && q.lastQuery == "" {
		if order, ok := q.reorder.update(gtx, q.visible, max(1, gtx.Dp(queueRowHeight))); ok {
			taken := q.reorder.droppedID
			to := slices.Index(order, taken)
			if to >= 0 && to < len(q.visible) {
				src, dst := q.entries[taken].song.Key, q.entries[q.visible[to]].song.Key
				p.player.moveQueued(q.session, src, dst)
				p.ownerChanged()
			}
		}
	}
}

func (p *musicWindow) modeButton(gtx layout.Context, shuffle bool) layout.Dimensions {
	q := &p.queuePanel
	icon, b, keyName := iconRepeat, &q.repeatButton, []string{"audio.repeat_off", "audio.repeat_all", "audio.repeat_one"}[q.repeat]
	active := q.repeat != repeatOff
	if q.repeat == repeatOne {
		icon = iconRepeatOne
	}
	if shuffle {
		icon, b, keyName, active = iconShuffle, &q.shuffleButton, "audio.shuffle_off", q.shuffle
		if active {
			keyName = "audio.shuffle_on"
		}
	}
	sc := scheme(gtx)
	ink, bg := sc.Surface.OnColor, token.MatColor{}
	if active {
		ink = sc.Primary.Color
	}
	i := 2
	if shuffle {
		i = 3
	}
	selected := p.visual.modes[i].value(gtx, active, true)
	if selected > 0 {
		x, y := gtx.Dp(20), gtx.Dp(36)
		r := max(1, gtx.Dp(unit.Dp(2*selected)))
		paint.FillShape(gtx.Ops, ink.AsNRGBA(), clip.Ellipse(image.Rect(x-r, y-r, x+r, y+r)).Op(gtx.Ops))
	}
	return p.musicIcon(gtx, b, p.l.T(keyName), icon, 40, 40, 20, 22, bg, ink)
}

const (
	queueRowHeight = 56
	// queueRowInset keeps a track's cover and drag handle off the edges
	// of its row's highlight; queueHandleWidth is the handle's column.
	queueRowInset    = 8
	queueHandleWidth = 36
)

func (p *musicWindow) layoutQueue(gtx layout.Context) layout.Dimensions {
	q := &p.queuePanel
	hint := "audio.search_queue"
	if q.adding {
		hint = "audio.choose_chat"
		if q.chat != 0 {
			hint = "audio.search_music"
		}
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					if q.adding {
						return p.iconButton(gtx, q.returnButton, &q.returnTip, p.l.T("audio.queue"), iconBack)
					}
					return layout.Dimensions{}
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					if q.adding {
						return layout.Spacer{Width: 8}.Layout(gtx)
					}
					return layout.Dimensions{}
				}),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints.Max.Y = gtx.Dp(40)
					return layoutSearchFieldHint(gtx, &q.search, p.l.T(hint))
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					if !q.adding {
						return layout.Spacer{Width: 8}.Layout(gtx)
					}
					return layout.Dimensions{}
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					if !q.adding {
						label := "audio.add_queue"
						if q.session != nil && q.session.origin.own {
							label = "menu.save_music"
						}
						return p.iconButton(gtx, q.add, &q.addTip, p.l.T(label), iconAddNews)
					}
					return layout.Dimensions{}
				}), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					if !q.adding && len(q.tracks) > 1 {
						sc := scheme(gtx)
						bg := token.MatColor{}
						if q.reversed {
							bg = sc.PrimaryContainer.Color
						}
						return p.musicIcon(gtx, &q.reverse, p.l.T("player.reverse"), iconReverseQueue, 40, 40, 20, 22, bg, sc.Surface.OnColor)
					}
					return layout.Dimensions{}
				}))
		}),
		layout.Rigid(layout.Spacer{Height: 8}.Layout),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions { return p.queueRows(gtx) }),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if !q.adding || q.chat == 0 {
				return layout.Dimensions{}
			}
			switch {
			case q.result != nil:
				return label(gtx, p.l.T("history.loading"), token.TypestyleLabelMedium, scheme(gtx).SurfaceVariant.OnColor, 1)
			case q.err != nil:
				return textButton(gtx, &q.moreButton, p.l.T("history.retry"))
			case q.more:
				return textButton(gtx, &q.moreButton, p.l.T("audio.more"))
			}
			return layout.Dimensions{}
		}))
}

// Each queue edit publishes a new immutable slice.
func slicesDiffer(a, b []model.Message) bool { return len(a) != len(b) || len(a) > 0 && &a[0] != &b[0] }

func (p *musicWindow) queueRows(gtx layout.Context) layout.Dimensions {
	q := &p.queuePanel
	query := strings.ToLower(strings.TrimSpace(q.search.Text()))
	if q.dirty || query != q.lastQuery || slicesDiffer(q.cachedTracks, q.tracks) {
		q.reorder.cancel()
		q.dirty = false
		q.cachedTracks = q.tracks
		if query != q.lastQuery {
			q.list.Position = layout.Position{}
			q.reorder.positions = nil
			q.reorder.cancel()
			q.lastQuery = query
		}
		q.visible = q.visible[:0]
		q.entries = make(map[string]queueEntry)
		add := func(e queueEntry) {
			if !strings.Contains(strings.ToLower(e.title+" "+e.artist), query) {
				return
			}
			if _, ok := q.entries[e.id]; ok {
				return
			}
			q.visible = append(q.visible, e.id)
			q.entries[e.id] = e
		}
		if q.adding && q.chat == 0 {
			for _, c := range q.chats {
				add(queueEntry{id: strconv.FormatInt(c.ID, 10), title: p.l.ChatTitle(c), chat: c.ID})
			}
		} else {
			songs := q.tracks
			if q.adding {
				songs = q.picker
			}
			inQueue := make(map[model.MessageKey]bool)
			saved := make(map[profileSongID]bool)
			if q.adding {
				for _, m := range q.tracks {
					inQueue[m.Key] = true
					if q.session != nil && q.session.origin.own && m.Media != nil {
						saved[profileIdentity(m.Media)] = true
					}
				}
			}
			for _, m := range songs {
				if !playableSong(m) || inQueue[m.Key] || q.adding && saved[profileIdentity(m.Media)] {
					continue
				}
				title, artist := audioTitle(m, gtx.Now, p.l)
				id := strconv.FormatInt(m.Key.ChatID, 10) + "/" + strconv.Itoa(int(m.Key.MessageID))
				add(queueEntry{id: id, title: title, artist: artist, song: m})
			}
			if !q.adding && q.reversed {
				slices.Reverse(q.visible)
			}
		}
	}
	if len(q.visible) == 0 {
		if q.result != nil {
			return layout.Dimensions{}
		}
		k := "audio.no_tracks"
		if q.adding && q.chat == 0 {
			k = "audio.no_chats"
		}
		return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return label(gtx, p.l.T(k), token.TypestyleBodyMedium, scheme(gtx).SurfaceVariant.OnColor, 2)
		})
	}
	previous := q.covers
	q.covers = make(map[string]*audioRow)
	ids := q.reorder.shown(q.visible)
	height := gtx.Dp(queueRowHeight)
	// Keep Gio's list responsible for scrolling and virtualization. Paint the
	// lifted row last so that other rows slide underneath it.
	var lifted op.CallOp
	var liftedY int
	dims := q.list.Layout(gtx, len(ids), func(gtx layout.Context, i int) layout.Dimensions {
		id := ids[i]
		e := q.entries[id]
		q.covers[id] = previous[id]
		if q.adding || query != "" {
			return p.queueRow(gtx, e, height)
		}
		y := q.reorder.rowY(gtx, id, i, height)
		if id == q.reorder.dragging || q.reorder.dragging == "" && id == q.reorder.droppedID && y != i*height {
			record := op.Record(gtx.Ops)
			dims := p.queueRow(gtx, e, height)
			lifted, liftedY = record.Stop(), y
			return dims
		}
		off := op.Offset(image.Pt(0, y-i*height)).Push(gtx.Ops)
		dims := p.queueRow(gtx, e, height)
		off.Pop()
		return dims
	})
	if !q.adding && query == "" {
		q.reorder.top = -q.list.Position.First*height - q.list.Position.Offset
		defer clip.Rect(image.Rectangle{Max: dims.Size}).Push(gtx.Ops).Pop()
		if lifted != (op.CallOp{}) {
			off := op.Offset(image.Pt(0, q.reorder.top+liftedY)).Push(gtx.Ops)
			lifted.Add(gtx.Ops)
			off.Pop()
		}
		q.reorder.handle(gtx, image.Rect(dims.Size.X-gtx.Dp(queueHandleWidth+queueRowInset), 0, dims.Size.X, min(dims.Size.Y, q.reorder.top+len(ids)*height)))
	}
	return dims
}

func (p *musicWindow) queueRow(gtx layout.Context, e queueEntry, height int) layout.Dimensions {
	q := &p.queuePanel
	b := q.rows[e.id]
	if b == nil {
		b = new(surface)
		q.rows[e.id] = b
	}
	size := image.Pt(gtx.Constraints.Max.X, height)
	sc := scheme(gtx)
	bg, ink := token.MatColor{}, sc.Surface.OnColor
	if q.reorder.dragging == e.id {
		bg = sc.SurfaceContainerHigh
	}
	if e.song.Key == p.shown {
		ink = sc.Primary.Color
	}
	return b.Layout(gtx, size, surfaceStyle{radius: gtx.Dp(16), background: bg, content: ink, button: e.title}, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints = layout.Exact(size)
		return layout.Inset{Left: queueRowInset, Right: queueRowInset}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if e.song.Media == nil {
					return layout.Dimensions{}
				}
				row := q.covers[e.id]
				if row == nil {
					row = new(audioRow)
					q.covers[e.id] = row
				}
				side := gtx.Dp(42)
				size := image.Pt(side, side)
				radius := side / 2
				if e.song.Key == p.shown {
					radius = gtx.Dp(12)
				}
				defer clip.UniformRRect(image.Rectangle{Max: size}, radius).Push(gtx.Ops).Pop()
				fillRect(gtx, sc.PrimaryContainer.Color, size)
				if im := row.songCover(p.media, e.song, size); im != nil {
					gtx.Constraints = layout.Exact(size)
					widget.Image{Src: p.images.Op(im), Fit: widget.Cover, Position: layout.Center}.Layout(gtx)
				}
				fillRect(gtx, token.MatColor{A: 88}, size)
				icon := iconPlayFile
				if e.song.Key == p.shown && p.playing {
					icon = iconPauseFile
				}
				gtx.Constraints = layout.Exact(size)
				return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					d := gtx.Dp(23)
					return exact(gtx, image.Pt(d, d), func(gtx layout.Context) layout.Dimensions { return icon(gtx, token.NewMatColorFromHexRGB(0xffffff)) })
				})
			}), layout.Rigid(layout.Spacer{Width: 12}.Layout), layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Min.Y = 0
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return label(gtx, e.title, token.TypestyleLabelLargeEmphasized, ink, 1)
				}), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					if e.artist == "" {
						return layout.Dimensions{}
					}
					return label(gtx, e.artist, token.TypestyleBodySmall, sc.SurfaceVariant.OnColor, 1)
				}))
			}), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if q.adding || q.lastQuery != "" {
					return layout.Dimensions{}
				}
				return exact(gtx, image.Pt(gtx.Dp(queueHandleWidth), height), func(gtx layout.Context) layout.Dimensions {
					return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						d := gtx.Dp(18)
						return exact(gtx, image.Pt(d, d), func(gtx layout.Context) layout.Dimensions { return iconMenuDrag(gtx, ink) })
					})
				})
			}))
		})
	})
}

// iconButton lays out b, one of gio-mw's buttons, with only its icon, and
// label as its tooltip, which tag tells apart from the others: the
// tooltip's area holds the button, which keeps its own pointer in it.
func (p *musicWindow) iconButton(gtx layout.Context, b *button.Button, tag *widget.Clickable, label string, icon wdk.IconWidget) layout.Dimensions {
	macro := op.Record(gtx.Ops)
	dims := b.LayoutIconOnly(gtx, label, icon)
	call := macro.Stop()
	defer clip.Rect{Max: dims.Size}.Push(gtx.Ops).Pop()
	p.tips.target(gtx, tag, label)
	call.Add(gtx.Ops)
	return dims
}
