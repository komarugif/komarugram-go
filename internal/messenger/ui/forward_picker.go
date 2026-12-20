// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"errors"
	"image"
	"slices"
	"time"

	"gio-mw/token"
	"gio-mw/widget/checkbox"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/paint"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

// forwardPicker is the dialog that picks the chat to forward to: what the
// history forwards, what the media viewer shows, and the song the music
// player plays. Who opens it sends, with prepare and forwardTo.
type forwardPicker struct {
	shareURL string
	// Inline queries use the same search and folders, with a single
	// selection. Prepared messages also ask before sending.
	inline, prepared bool
	folders          func() []model.Folder
	goToMessage      bool
	goTo             *checkbox.Checkboxes[string]
	navigate         func(model.Chat)
	confirming       bool
	hasMedia         bool
	allowOptions     bool
	options          model.ForwardOptions
	// Non-nil for a partial album selection. The IDs identify the subsets
	// that need captions removed by the server.
	omitAlbumCaptions        map[model.MessageID]bool
	dropAuthor, dropCaptions *checkbox.Checkboxes[string]
	back, confirm            surface
	chatPickerList
	modal   modal
	cancel  surface
	busy    bool
	results chan error
	target  model.Chat
	loader  loadingIndicator
	// from, ids and selection are what the history forwards: messages of
	// chat from, the selected ones when selection is set, which are
	// unselected once they are.
	from      int64
	ids       []model.MessageID
	selection bool
	// songs, in place of ids, are songs of a profile's playlist: no
	// messages, they are sent anew, as Telegram Desktop sends a saved
	// music item (SendExistingDocument).
	songs []model.Message
}

// open opens the picker, its search empty; the search takes the keyboard.
func (f *forwardPicker) open(gtx layout.Context) {
	f.goToMessage = false
	f.goTo = checkbox.NewCheckboxes([]string{"go"}, nil, func(values []string) {
		f.goToMessage = len(values) > 0
	})
	f.confirming = false
	f.options = model.ForwardOptions{DropAuthor: f.mustDropAuthor()}
	var author []string
	if f.options.DropAuthor {
		author = []string{"author"}
	}
	f.dropAuthor = checkbox.NewCheckboxes([]string{"author"}, author, func(values []string) {
		f.options.DropAuthor = len(values) > 0
		if !f.options.DropAuthor && f.omitAlbumCaptions == nil {
			f.options.DropCaptions = false
			f.dropCaptions.SetValues(nil)
		}
	})
	if f.options.DropAuthor {
		f.dropAuthor.Disable()
	}
	var captions []string
	if f.omitAlbumCaptions != nil {
		captions = []string{"captions"}
	}
	f.dropCaptions = checkbox.NewCheckboxes([]string{"captions"}, captions, func(values []string) {
		f.options.DropCaptions = f.omitAlbumCaptions == nil && f.options.DropAuthor && f.hasMedia && len(values) > 0
	})
	f.modal.back = func() bool {
		if f.confirming {
			f.confirming = false
			f.modal.field = &f.search
			f.modal.focus = true
			return true
		}
		return false
	}
	f.reset()
	f.modal.field = &f.search
	f.modal.Open()
	gtx.Execute(op.InvalidateCmd{})
}

// prepare sets parts, messages of chat from, as what the picker forwards
// through source, the account's store: the songs of a profile's playlist
// among them are sent anew, the others forwarded. It reports whether
// there is anything to forward; open opens the picker then. It takes no
// selection: the history sets selection and omitAlbumCaptions after it.
func (f *forwardPicker) prepare(source any, from int64, parts []model.Message) bool {
	f.from, f.ids, f.songs = from, f.ids[:0], nil
	f.selection, f.omitAlbumCaptions, f.hasMedia = false, nil, false
	for _, m := range parts {
		f.hasMedia = f.hasMedia || m.Media != nil
		if m.Playlist {
			f.songs = append(f.songs, m)
		} else {
			f.ids = append(f.ids, m.Key.MessageID)
		}
	}
	_, f.allowOptions = source.(model.MessageForwarderWithOptions)
	f.allowOptions = f.allowOptions && len(f.songs) == 0
	return len(f.ids) > 0 || len(f.songs) > 0
}

// forwardTo sends what prepare set to target through source, in the
// background, as send does: the songs of a playlist, which are in no chat,
// as files of their own, as Telegram Desktop sends a saved music item
// (SendExistingDocument), and the messages forwarded with the options
// picked. It does nothing when source can do neither.
func (f *forwardPicker) forwardTo(ctx context.Context, source any, target model.Chat, invalidate func()) {
	if songs := slices.Clone(f.songs); len(songs) > 0 {
		composer, ok := source.(model.ComposerStore)
		if !ok {
			return
		}
		f.send(ctx, target, func(ctx context.Context, to int64) error {
			for _, song := range songs {
				item := &model.PickerItem{ID: song.Media.ID, Media: song}
				if err := composer.Send(ctx, to, model.OutgoingMessage{RandomID: randomMessageID(), Item: item}); err != nil {
					return err
				}
			}
			return nil
		}, invalidate)
		return
	}
	forwarder, ok := source.(model.MessageForwarder)
	if !ok {
		return
	}
	from, ids := f.from, slices.Clone(f.ids)
	options := f.options
	options.DropAlbumCaptions = f.omitAlbumCaptions
	f.send(ctx, target, func(ctx context.Context, to int64) error {
		return forwardWithOptions(ctx, forwarder, from, ids, to, options)
	}, invalidate)
}

// Telegram removes attribution when it strips captions. If this applies
// to every item, the confirmation can only send copies.
func (f *forwardPicker) mustDropAuthor() bool {
	return len(f.ids) > 0 && len(f.omitAlbumCaptions) == len(f.ids)
}

// send sends to target with send, in the background, the picker busy until
// result takes what it brought.
func (f *forwardPicker) send(ctx context.Context, target model.Chat, send func(ctx context.Context, to int64) error, invalidate func()) {
	if f.busy {
		return
	}
	f.busy, f.target = true, target
	f.results = make(chan error, 1)
	results := f.results
	go func() {
		defer crash.Recover("forward", func(e *crash.Panic) { results <- e; invalidate() })
		ctx, cancel := context.WithTimeout(ctx, time.Minute)
		defer cancel()
		results <- send(ctx, target.ID)
		invalidate()
	}()
}

// result is what send brought, done once it has; on an error the picker
// stays open, telling it, and closes otherwise.
func (f *forwardPicker) result(l localization.Catalog) (err error, done bool) {
	if f.results == nil {
		return nil, false
	}
	select {
	case err = <-f.results:
		f.busy, f.results = false, nil
		if err != nil {
			f.modal.Toast(l.T("history.forward_failed") + ": " + mediaErrorText(err))
		} else {
			f.modal.Close()
			if f.goToMessage && f.navigate != nil {
				f.navigate(f.target)
			}
		}
		return err, true
	default:
		return nil, false
	}
}

func (f *forwardPicker) recipients(gtx layout.Context, chats []model.Chat, rights model.RightsSource, l localization.Catalog) []model.Chat {
	f.filters = f.filters[:0]
	if f.folders != nil {
		folders := f.folders()
		for i := range folders {
			folder := folders[i]
			title := folder.Title
			if folder.ID == 0 {
				title = l.T("nav.all")
			}
			f.filters = append(f.filters, pickerFilter{folder: &folders[i], id: folder.ID, title: title, match: folder.Contains})
		}
	}
	return f.targets(gtx, chats, rights, l)
}

// layout draws the picker when it is open, of targets, and reports the
// chat clicked.
func (f *forwardPicker) layout(gtx layout.Context, l localization.Catalog, targets []model.Chat, avatar avatarLayout) (model.Chat, bool) {
	if !f.modal.Shown() {
		return model.Chat{}, false
	}
	if f.confirming {
		return f.layoutConfirmation(gtx, l)
	}
	if !f.busy {
		if f.cancel.Clicked(gtx) {
			f.modal.Close()
		}
		if c, ok := f.clicked(gtx, targets); ok {
			if f.inline && !f.prepared {
				return c, true
			}
			f.target, f.confirming = c, true
			f.modal.field, f.modal.focus = nil, true
		}
	}
	if f.confirming {
		return f.layoutConfirmation(gtx, l)
	}
	sc := scheme(gtx)
	f.modal.Layout(gtx, f.busy, func(gtx layout.Context) layout.Dimensions {
		width := min(gtx.Constraints.Max.X, gtx.Dp(420))
		height := min(gtx.Constraints.Max.Y-gtx.Dp(48), gtx.Dp(560))
		gtx.Constraints = layout.Exact(image.Pt(width, max(height, 0)))
		return f.modal.Card(gtx, func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min = gtx.Constraints.Max
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					heading := l.T("history.forward_to")
					if f.inline {
						heading = l.T("inline.switch_choose")
					}
					if f.shareURL != "" {
						heading = l.T("folder_links.share_to")
					}
					return label(gtx, heading, token.TypestyleTitleMedium, sc.Surface.OnColor, 1)
				}),
				vspace(12),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return f.searchField(gtx, l)
				}),
				vspace(8),
				layout.Rigid(f.layoutFilters),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					if f.busy {
						return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return f.loader.sized(gtx, l, 32)
						})
					}
					return f.layoutRows(gtx, l, targets, avatar)
				}),
				vspace(8),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.E.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						if f.busy {
							gtx = gtx.Disabled()
						}
						return textButton(gtx, &f.cancel, l.T("history.cancel"))
					})
				}),
			)
		}, defaultCardPadding)
	})
	return model.Chat{}, false
}

// layoutConfirmation asks before sending, keeping the picker and its search.
func (f *forwardPicker) layoutConfirmation(gtx layout.Context, l localization.Catalog) (model.Chat, bool) {
	input := gtx
	if f.busy {
		input = input.Disabled()
	}
	f.dropAuthor.Update(input)
	canDropCaptions := f.omitAlbumCaptions == nil && f.allowOptions && f.hasMedia && f.options.DropAuthor
	if canDropCaptions {
		f.dropCaptions.Enable()
		f.dropCaptions.Update(input)
	} else {
		f.dropCaptions.Disable()
		f.dropCaptions.Update(input.Disabled())
	}
	f.goTo.Update(input)
	if !f.busy {
		if f.back.Clicked(gtx) {
			f.modal.back()
		}
		if f.confirm.Clicked(gtx) && f.confirming {
			return f.target, true
		}
	}
	sc := scheme(gtx)
	f.modal.Layout(gtx, f.busy, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(420))
		return f.modal.Card(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					if f.shareURL != "" {
						return label(gtx, l.Format("folder_links.share_confirm", map[string]string{"chat": l.ChatTitle(f.target), "url": f.shareURL}), token.TypestyleTitleMedium, sc.Surface.OnColor, 0)
					}
					if f.prepared {
						return label(gtx, l.Format("inline.send_to", map[string]string{"chat": l.ChatTitle(f.target)}), token.TypestyleTitleMedium, sc.Surface.OnColor, 0)
					}
					return label(gtx, l.Format("history.forward_confirm", map[string]string{"chat": l.ChatTitle(f.target)}), token.TypestyleTitleMedium, sc.Surface.OnColor, 0)
				}),
				vspace(16),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					if !f.allowOptions {
						return layout.Dimensions{}
					}
					if f.busy {
						gtx = gtx.Disabled()
					}
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							if f.mustDropAuthor() {
								defer paint.PushOpacity(gtx.Ops, .38).Pop()
							}
							return f.dropAuthor.Layout(gtx, map[string]string{"author": l.T("history.forward_no_author")})
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							if !canDropCaptions {
								defer paint.PushOpacity(gtx.Ops, .38).Pop()
							}
							return f.dropCaptions.Layout(gtx, map[string]string{"captions": l.T("history.forward_no_caption")})
						}),
					)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					if f.navigate == nil {
						return layout.Dimensions{}
					}
					if f.busy {
						gtx = gtx.Disabled()
					}
					key := "history.forward_go_to"
					if f.options.DropAuthor {
						key = "history.forward_go_to_sent"
					}
					return f.goTo.Layout(gtx, map[string]string{"go": l.T(key)})
				}),
				vspace(16),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					if f.busy {
						return f.loader.centered(gtx, l, 24)
					}
					text := l.T("history.select_forward")
					if f.options.DropAuthor || f.shareURL != "" || f.prepared {
						text = l.T("composer.send")
					}
					gtx.Constraints.Min.X = gtx.Constraints.Max.X
					return layout.Flex{Spacing: layout.SpaceStart, Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return textButton(gtx, &f.back, l.T("history.forward_back"))
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions { return textButton(gtx, &f.confirm, text) }),
					)
				}),
			)
		}, defaultCardPadding)
	})
	return model.Chat{}, false
}

func forwardWithOptions(ctx context.Context, source model.MessageForwarder, from int64, ids []model.MessageID, to int64, options model.ForwardOptions) error {
	if s, ok := source.(model.MessageForwarderWithOptions); ok {
		return s.ForwardMessagesWithOptions(ctx, from, ids, to, options)
	}
	if options.DropAuthor || options.DropCaptions || len(options.DropAlbumCaptions) > 0 {
		return errors.New("forwarding options are not supported")
	}
	return source.ForwardMessages(ctx, from, ids, to)
}
