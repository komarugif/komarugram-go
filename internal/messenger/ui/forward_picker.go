// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"cmp"
	"context"
	"errors"
	"image"
	"slices"
	"strings"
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

// forwardPicker is the dialog that picks the chats to forward to: what the
// history forwards, what the media viewer shows, and the song the music
// player plays. It then shows what goes to them, and asks. Who opens it
// sends, with prepare and forwardTo.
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
	sendMenu                 *sendMenu
	chatPickerList
	modal   modal
	cancel  surface
	next    surface
	busy    bool
	results chan forwardResult
	// chosen are the chats picked, in the order they were.
	chosen  []model.Chat
	avatars avatarRow
	preview forwardPreview
	loader  loadingIndicator
	// source and parts are what prepare was given, for the preview, and
	// origin the chat they are of.
	source     any
	parts      []model.Message
	origin     model.ForwardSource
	invalidate func()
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
	// secret are the account's secret chats, which take copies of the
	// messages: secrets brings them, read as the picker opens, unless
	// noSecret is set. forced is set while the author is left out for them,
	// as they are all there is.
	secret   []model.Chat
	secrets  chan []model.Chat
	noSecret bool
	forced   bool
}

// forwardResult is what a forward brought: the chats it did not go to, and
// what the first of them failed with.
type forwardResult struct {
	failed []model.Chat
	err    error
}

// several tells whether more than one chat may be picked: a forward may go
// to several, a link or a bot's message goes to one.
func (f *forwardPicker) several() bool { return !f.inline && f.shareURL == "" }

// open opens the picker, its search empty; the search takes the keyboard.
func (f *forwardPicker) open(gtx layout.Context) {
	f.sendMenu = nil
	if _, ok := f.source.(model.ScheduledMessagesStore); ok && (f.allowOptions || len(f.songs) > 0) && !f.inline && !f.prepared && f.shareURL == "" {
		f.sendMenu = new(sendMenu)
	}
	f.goToMessage = false
	f.goTo = checkbox.NewCheckboxes([]string{"go"}, nil, func(values []string) {
		f.goToMessage = len(values) > 0
	})
	f.confirming = false
	f.chosen = nil
	f.preview.close()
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
	f.askSecret()
	if f.several() {
		f.chatPickerList.selection = map[int64]bool{}
	}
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
	f.source, f.parts, f.origin = source, parts, model.ForwardSource{Chat: from}
	f.selection, f.omitAlbumCaptions, f.hasMedia, f.noSecret = false, nil, false, false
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

// forwardTo sends what prepare set to the chats picked through source, in
// the background, as send does: the songs of a playlist, which are in no chat,
// as files of their own, as Telegram Desktop sends a saved music item
// (SendExistingDocument), and the messages forwarded with the options
// picked. It does nothing when source can do neither.
func (f *forwardPicker) forwardTo(ctx context.Context, source any, invalidate func()) {
	if songs := slices.Clone(f.songs); len(songs) > 0 {
		composer, ok := source.(model.ComposerStore)
		if !ok {
			return
		}
		send := composer.Send
		paced := len(f.chosen) > 1
		options := f.options
		if queue, ok := source.(model.OutboxStore); ok && paced {
			send = queue.QueueMessage
		}
		f.send(ctx, func(ctx context.Context, to int64) error {
			if model.IsSecretDialog(to) {
				return forwardToSecret(ctx, source, songs, to, options)
			}
			for _, song := range songs {
				item := &model.PickerItem{ID: song.Media.ID, Media: song}
				if err := send(ctx, to, model.OutgoingMessage{RandomID: randomMessageID(), Item: item, Paced: paced, Schedule: options.Schedule, Silent: options.Silent}); err != nil {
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
	from, ids, parts := f.from, slices.Clone(f.ids), slices.Clone(f.parts)
	options := f.options
	options.DropAlbumCaptions = f.omitAlbumCaptions
	options.Paced = len(f.chosen) > 1
	f.send(ctx, func(ctx context.Context, to int64) error {
		if model.IsSecretDialog(to) {
			return forwardToSecret(ctx, source, parts, to, options)
		}
		return forwardWithOptions(ctx, forwarder, from, ids, to, options)
	}, invalidate)
}

// Telegram removes attribution when it strips captions. If this applies
// to every item, the confirmation can only send copies.
func (f *forwardPicker) mustDropAuthor() bool {
	return len(f.ids) > 0 && len(f.omitAlbumCaptions) == len(f.ids)
}

// send sends to the chats picked with send, in the background, the picker
// busy until result takes what it brought.
func (f *forwardPicker) send(ctx context.Context, send func(ctx context.Context, to int64) error, invalidate func()) {
	if f.busy {
		return
	}
	f.busy = true
	f.results = make(chan forwardResult, 1)
	results, targets := f.results, slices.Clone(f.chosen)
	go func() {
		defer crash.Recover("forward", func(e *crash.Panic) { results <- forwardResult{failed: targets, err: e}; invalidate() })
		ctx, cancel := context.WithTimeout(ctx, time.Minute)
		defer cancel()
		var r forwardResult
		for _, target := range targets {
			if err := send(ctx, target.ID); err != nil {
				r.failed = append(r.failed, target)
				r.err = cmp.Or(r.err, err)
			}
		}
		results <- r
		invalidate()
	}()
}

// result is what to tell of what send brought, done once it has: nothing
// when it went to no chat, which the picker tells itself and stays open for.
func (f *forwardPicker) result(l localization.Catalog) (told string, done bool) {
	if f.results == nil {
		return "", false
	}
	var r forwardResult
	select {
	case r = <-f.results:
	default:
		return "", false
	}
	f.busy, f.results = false, nil
	if len(r.failed) == len(f.chosen) {
		f.modal.Toast(l.T("history.forward_failed") + ": " + forwardErrorText(r.err, l))
		return "", true
	}
	f.modal.Close()
	if len(r.failed) > 0 {
		var names []string
		for _, c := range r.failed {
			names = append(names, recipientTitle(l, c))
		}
		return l.Format("history.forward_failed_to", map[string]string{"chats": strings.Join(names, ", "), "error": forwardErrorText(r.err, l)}), true
	}
	if !f.options.Schedule.IsZero() {
		return scheduledNotice(f.options.Schedule, l), true
	}
	if slices.ContainsFunc(f.chosen, isSecret) && slices.ContainsFunc(f.parts, model.SecretFile) {
		if f.goToMessage && f.navigate != nil && len(f.chosen) == 1 {
			f.navigate(f.chosen[0])
		}
		return l.T("history.forward_secret_files"), true
	}
	if len(f.chosen) > 1 {
		return l.Count("history.forwarding", len(f.chosen), nil), true
	}
	if f.goToMessage && f.navigate != nil {
		f.navigate(f.chosen[0])
	}
	return l.Format("history.forwarded", map[string]string{"chat": l.ChatTitle(f.chosen[0])}), true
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
	select {
	case f.secret = <-f.secrets:
		f.secrets = nil
	default:
	}
	return f.targets(gtx, model.ByLastTime(chats, f.secret), rights, l)
}

// pick adds c to the chats picked, or takes it out of them.
func (f *forwardPicker) pick(c model.Chat, l localization.Catalog) {
	switch {
	case f.chatPickerList.selection[c.ID]:
		delete(f.chatPickerList.selection, c.ID)
		f.chosen = slices.DeleteFunc(f.chosen, func(t model.Chat) bool { return t.ID == c.ID })
	case len(f.chosen) >= model.ForwardChatsMost:
		f.modal.Toast(l.Count("history.forward_most", model.ForwardChatsMost, nil))
	case isSecret(c) && !f.secretTakes():
		f.modal.Toast(l.T("history.forward_secret_refused"))
	default:
		f.chatPickerList.selection[c.ID] = true
		f.chosen = append(f.chosen, c)
	}
}

func (f *forwardPicker) confirmTargets() {
	f.confirming = true
	f.forceCopies(!slices.ContainsFunc(f.chosen, func(c model.Chat) bool { return !isSecret(c) }))
	f.modal.field, f.modal.focus = nil, true
}

// layout draws the picker when it is open, of targets, and reports that the
// chats it has in f.chosen were picked and confirmed.
func (f *forwardPicker) layout(gtx layout.Context, l localization.Catalog, targets []model.Chat, avatar avatarLayout) bool {
	if !f.modal.Shown() {
		return false
	}
	if f.confirming {
		return f.layoutConfirmation(gtx, l, avatar)
	}
	if !f.busy {
		if f.cancel.Clicked(gtx) {
			f.modal.Close()
		}
		if c, ok := f.clicked(gtx, targets); ok {
			if f.several() {
				f.pick(c, l)
			} else {
				f.chosen = []model.Chat{c}
				if f.inline && !f.prepared {
					return true
				}
				f.confirmTargets()
			}
		}
		if f.next.Clicked(gtx) && len(f.chosen) > 0 {
			f.confirmTargets()
		}
	}
	if f.confirming {
		return f.layoutConfirmation(gtx, l, avatar)
	}
	sc := scheme(gtx)
	if f.confirmed() {
		f.modal.enter()
	}
	f.modal.confirms(&f.next.click)
	shown := f.modal.Layout(gtx, f.busy, func(gtx layout.Context) layout.Dimensions {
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
					if f.busy {
						gtx = gtx.Disabled()
					}
					if !f.several() {
						return layout.E.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return textButton(gtx, &f.cancel, l.T("history.cancel"))
						})
					}
					return layout.Flex{Spacing: layout.SpaceStart, Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return textButton(gtx, &f.cancel, l.T("history.cancel"))
						}),
						layout.Rigid(layout.Spacer{Width: 8}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							if len(f.chosen) == 0 {
								defer paint.PushOpacity(gtx.Ops, .38).Pop()
								gtx = gtx.Disabled()
							}
							return tonalButton(gtx, &f.next, l.T("history.forward_next"), len(f.chosen))
						}))
				}),
			)
		}, defaultCardPadding)
	})
	if !shown {
		f.preview.close()
	}
	return false
}

// heading asks whether to send to the chats picked.
func (f *forwardPicker) heading(l localization.Catalog) string {
	if len(f.chosen) == 0 {
		return ""
	}
	chat := map[string]string{"chat": recipientTitle(l, f.chosen[0]), "url": f.shareURL}
	switch {
	case f.shareURL != "":
		return l.Format("folder_links.share_confirm", chat)
	case f.prepared:
		return l.Format("inline.send_to", chat)
	case len(f.chosen) > 1:
		return l.Count("history.forward_confirm_several", len(f.chosen), nil)
	}
	if isSecret(f.chosen[0]) {
		return l.Format("history.forward_confirm_secret", chat)
	}
	return l.Format("history.forward_confirm", chat)
}

// layoutConfirmation asks before sending, keeping the picker and its search,
// with the chats picked, when they are several, and what goes to them.
func (f *forwardPicker) layoutConfirmation(gtx layout.Context, l localization.Catalog, avatar avatarLayout) bool {
	top := gtx
	if m := f.sendMenu; m != nil && !f.busy && !f.modal.closing {
		target := sendTarget{source: f.source, allowed: len(f.chosen) > 0, repeat: len(f.ids)+len(f.songs) == 1, undated: slices.ContainsFunc(f.chosen, isSecret) || len(f.parts) > 0 && f.parts[0].Ephemeral != nil}
		if len(f.chosen) == 1 {
			target.kind, target.chat = f.chosen[0].Kind, f.chosen[0].ID
		}
		confirmed := false
		if m.update(gtx, target, l, &f.confirm, func(choice delivery) {
			f.options.Schedule, f.options.Silent = choice.when, choice.silent
			confirmed = true
		}) {
			if confirmed {
				return true
			}
			gtx = gtx.Disabled()
		}
	}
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
			f.options.Schedule, f.options.Silent = model.Schedule{}, false
			return true
		}
	}
	sc := scheme(gtx)
	f.modal.confirms(&f.confirm.click)
	shown := f.modal.Layout(gtx, f.busy, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(420))
		gtx.Constraints.Max.Y = max(0, gtx.Constraints.Max.Y-gtx.Dp(48))
		return f.modal.Card(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return label(gtx, f.heading(l), token.TypestyleTitleMedium, sc.Surface.OnColor, 0)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					if len(f.chosen) < 2 {
						return layout.Dimensions{}
					}
					return layout.Inset{Top: 10}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return f.avatars.layout(gtx, l, f.chosen, avatar)
					})
				}),
				vspace(12),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints.Min.Y = 0
					return f.preview.layout(gtx, f, l, avatar)
				}),
				vspace(4),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					if !f.allowOptions {
						return layout.Dimensions{}
					}
					if f.busy {
						gtx = gtx.Disabled()
					}
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							if f.mustDropAuthor() || f.forced {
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
					if !slices.ContainsFunc(f.chosen, isSecret) {
						return layout.Dimensions{}
					}
					return layout.Inset{Top: 4, Bottom: 8}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return label(gtx, l.T("history.forward_secret_hint"), token.TypestyleBodyMedium, sc.SurfaceVariant.OnColor, 0)
					})
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					if f.navigate == nil || len(f.chosen) > 1 {
						// Of several chats there is none to go to.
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
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							if f.sendMenu != nil {
								return f.sendMenu.button(gtx, &f.confirm, text)
							}
							return textButton(gtx, &f.confirm, text)
						}),
					)
				}),
			)
		}, defaultCardPadding)
	})
	if !shown {
		f.preview.close()
	} else if f.sendMenu != nil {
		f.sendMenu.over(top, l, &f.modal)
	}
	return false
}

func forwardWithOptions(ctx context.Context, source model.MessageForwarder, from int64, ids []model.MessageID, to int64, options model.ForwardOptions) error {
	if s, ok := source.(model.MessageForwarderWithOptions); ok {
		return s.ForwardMessagesWithOptions(ctx, from, ids, to, options)
	}
	if !options.Schedule.IsZero() || options.Silent || options.DropAuthor || options.DropCaptions || len(options.DropAlbumCaptions) > 0 {
		return errors.New("forwarding options are not supported")
	}
	return source.ForwardMessages(ctx, from, ids, to)
}
