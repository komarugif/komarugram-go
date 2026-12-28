// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"errors"
	"gioui.org/text"
	"image"
	"slices"
	"strconv"
	"time"

	"gio-mw/token"
	"gioui.org/layout"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

type folderInviteDialog struct {
	chatPickerList
	modal                           modal
	source                          model.FolderInviteSource
	slug                            string
	preview                         model.FolderInvite
	eligible                        int
	ready, joining                  bool
	apply, subscribe, toggle, close surface
	loader                          loadingIndicator
	result                          chan folderInviteResult
	cancel                          context.CancelFunc
}

type folderInviteResult struct {
	subscribed map[int64]bool // True for membership, false for a pending join request.
	requests   int
	failedChat string
	preview    model.FolderInvite
	opened     int64
	err        error
}

func (d *folderInviteDialog) open(source model.FolderInviteSource, slug string, invalidate func()) {
	if d.joining {
		return
	}
	d.stop()
	d.source, d.slug = source, slug
	d.reset()
	d.modal.Open()
	d.request(nil, false, invalidate)
}

func (d *folderInviteDialog) stop() {
	if d.cancel != nil {
		d.cancel()
	}
	*d = folderInviteDialog{}
}

// Each request owns its channel. A dismissed dialog can never consume the
// result of its previous invocation, even when it opens the same slug again.
func (d *folderInviteDialog) request(selected []int64, only bool, invalidate func()) {
	source, slug, folder := d.source, d.slug, d.preview.Folder.ID
	preview := d.preview
	out := make(chan folderInviteResult, 1)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	d.result, d.joining = out, len(selected) > 0
	if !d.joining || only {
		d.cancel = cancel
	}
	go func() {
		defer cancel()
		defer crash.Recover("folder invite", func(e *crash.Panic) { out <- folderInviteResult{err: e}; invalidate() })
		var r folderInviteResult
		if len(selected) == 0 {
			r.preview, r.err = source.CheckFolderInvite(ctx, slug)
			if !hasMissingInvitePeers(r.preview) {
				r.opened = r.preview.Folder.ID
			}
		} else if only {
			r.subscribed = make(map[int64]bool, len(selected))
			for _, id := range selected {
				err := source.JoinChat(ctx, id)
				if err == nil || errors.Is(err, model.ErrJoinRequested) {
					r.subscribed[id] = err == nil
					if err != nil {
						r.requests++
					}
					continue
				}
				for _, p := range preview.Peers {
					if p.Chat.ID == id {
						r.failedChat = p.Chat.Title
						break
					}
				}
				r.err = err
				if !errors.Is(err, model.ErrChatInaccessible) {
					break
				}
			}
		} else {
			r.opened, r.err = source.JoinFolderInvite(ctx, slug, folder, selected)
		}
		out <- r
		invalidate()
	}()
}

func (d *folderInviteDialog) setPreview(inv model.FolderInvite) {
	d.preview, d.ready = inv, true
	d.selection = make(map[int64]bool)
	d.eligible = 0
	for _, p := range inv.Peers {
		if p.Selectable() {
			d.selection[p.Chat.ID] = true
			d.eligible++
		}
	}
}

func (d *folderInviteDialog) confirm(only bool, invalidate func()) {
	if !d.ready || d.result != nil || d.modal.closing {
		return
	}
	var ids []int64
	for _, p := range d.preview.Peers {
		if p.Selectable() && d.selection[p.Chat.ID] && (!only || subscriptionPeer(p)) {
			ids = append(ids, p.Chat.ID)
		}
	}
	if len(ids) == 0 {
		d.modal.Close()
		return
	}
	d.request(ids, only, invalidate)
}

func folderInviteErrorText(err error, l localization.Catalog) string {
	switch {
	case errors.Is(err, model.ErrFolderImportSync):
		return l.T("folder_invite.sync_failed")
	case errors.Is(err, model.ErrLinkNotFound):
		return l.T("links.invite_bad")
	case errors.Is(err, model.ErrFolderLimit):
		return l.T("folders.limit")
	case errors.Is(err, model.ErrSharedFolderLimit):
		return l.T("folder_invite.shared_limit")
	case errors.Is(err, model.ErrJoinedChannelLimit):
		return l.T("folder_invite.channel_limit")
	case errors.Is(err, model.ErrFolderPeerLimit):
		return l.T("folders.peer_limit")
	case errors.Is(err, model.ErrJoinFull), errors.Is(err, model.ErrJoinVerification):
		return membershipError(err, false, l)
	case errors.Is(err, model.ErrChatInaccessible):
		return l.T("folder_invite.inaccessible")
	default:
		return mediaErrorText(err)
	}
}

func (p *chatPage) layoutFolderInvite(gtx layout.Context, l localization.Catalog) {
	d := &p.folderInvite
	if !d.modal.Shown() {
		return
	}
	d.modal.Update(gtx, d.joining)
	if d.close.Clicked(gtx) && !d.joining {
		d.modal.Close()
	}
	if !d.modal.closing {
		select {
		case r := <-d.result:
			d.result, d.cancel, d.joining = nil, nil, false
			switch {
			case r.subscribed != nil:
				d.preview.Peers = slices.Clone(d.preview.Peers)
				for i := range d.preview.Peers {
					peer := &d.preview.Peers[i]
					if member, ok := r.subscribed[peer.Chat.ID]; ok {
						peer.Member = member
						delete(d.selection, peer.Chat.ID)
					}
				}
				if r.err == nil {
					d.modal.Close()
					if r.requests > 0 {
						p.toast.Show(l.Format("folder_invite.requests", map[string]string{"count": strconv.Itoa(r.requests)}))
					}
				} else {
					d.modal.Toast(l.Format("folder_invite.subscribe_failed", map[string]string{"chat": r.failedChat, "error": folderInviteErrorText(r.err, l), "count": strconv.Itoa(len(r.subscribed))}))
				}
			case r.err != nil:
				message := folderInviteErrorText(r.err, l)
				if !d.ready || errors.Is(r.err, model.ErrFolderImportSync) || errors.Is(r.err, model.ErrLinkNotFound) {
					d.modal.Close()
					p.toast.Show(message)
				} else {
					d.modal.Toast(message)
				}
			case r.opened != 0:
				d.modal.Close()
				if p.openFolder != nil {
					p.openFolder(r.opened)
				}
			default:
				d.setPreview(r.preview)
			}
		default:
		}
	}
	if d.ready && !d.joining && !d.modal.closing {
		for _, peer := range d.preview.Peers {
			id := peer.Chat.ID
			if row := d.rows[id]; peer.Selectable() && row != nil && row.Clicked(gtx) {
				if d.selection[id] {
					delete(d.selection, id)
				} else {
					d.selection[id] = true
				}
			}
		}
		if d.toggle.Clicked(gtx) {
			if len(d.selection) == d.eligible {
				clear(d.selection)
			} else {
				for _, peer := range d.preview.Peers {
					if peer.Selectable() {
						d.selection[peer.Chat.ID] = true
					}
				}
			}
		}
		for d.subscribe.Clicked(gtx) {
			if d.canSubscribe() {
				d.confirm(true, p.invalidate)
			}
		}
		for d.apply.Clicked(gtx) {
			d.confirm(false, p.invalidate)
		}
	}
	d.modal.confirms(&d.apply.click, &d.subscribe.click)
	if !d.modal.Layout(gtx, d.joining, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(400))
		if !d.ready {
			return d.modal.Card(gtx, func(gtx layout.Context) layout.Dimensions { return d.loader.centered(gtx, l, 32) }, 24)
		}
		gtx.Constraints.Max.Y = max(0, gtx.Constraints.Max.Y-gtx.Dp(24))
		return d.modal.Card(gtx, func(gtx layout.Context) layout.Dimensions {
			if d.joining {
				gtx = gtx.Disabled()
			}
			return d.content(gtx, l, p)
		}, 12)
	}) {
		d.stop()
	}
}

func subscriptionPeer(p model.FolderInvitePeer) bool {
	return !p.Member && (p.Chat.Kind == model.KindGroup || p.Chat.Kind == model.KindChannel)
}

func (d *folderInviteDialog) canSubscribe() bool {
	for _, p := range d.preview.Peers {
		if p.Selectable() && subscriptionPeer(p) && d.selection[p.Chat.ID] {
			return true
		}
	}
	return false
}

func hasMissingInvitePeers(inv model.FolderInvite) bool {
	for _, p := range inv.Peers {
		if !p.Already {
			return true
		}
	}
	return false
}

func (d *folderInviteDialog) content(gtx layout.Context, l localization.Catalog, page *chatPage) layout.Dimensions {
	sc := scheme(gtx)
	f := d.preview.Folder
	title, about, button := "folder_invite.title", "folder_invite.about", "folder_invite.add"
	if f.ID != 0 {
		title, about, button = "folder_invite.more", "folder_invite.more_about", "folder_invite.join"
	}
	args := map[string]string{"folder": f.Title}

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Stack{Alignment: layout.Center}.Layout(gtx,
				layout.Stacked(func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints.Min.X = gtx.Constraints.Max.X
					return layout.E.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return navigationButton(gtx, &d.close, iconClear, l.T("viewer.close"))
					})
				}),
				layout.Stacked(func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints.Max.X = max(0, gtx.Constraints.Max.X-gtx.Dp(96))
					if f.Emoticon != "" {
						return folderCaption(gtx, page, f, f.Emoticon+"  {folder}", token.TypestyleLabelLarge, sc.Primary.Color, 1, text.Start)
					}
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							side := gtx.Dp(20)
							return exact(gtx, image.Pt(side, side), func(gtx layout.Context) layout.Dimensions { return folderIcon(f)(gtx, sc.Primary.Color) })
						}), layout.Rigid(layout.Spacer{Width: 6}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return folderCaption(gtx, page, f, "{folder}", token.TypestyleLabelLarge, sc.Primary.Color, 1, text.Start)
						}),
					)
				}),
			)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return centeredLabel(gtx, l.T(title), token.TypestyleTitleLarge, sc.Surface.OnColor, 1)
		}), vspace(4),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return folderCaption(gtx, page, f, l.T(about), token.TypestyleBodyMedium, sc.SurfaceVariant.OnColor, 2, text.Middle)
		}), vspace(12),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			size := image.Pt(gtx.Constraints.Max.X, gtx.Dp(1))
			fillRect(gtx, sc.OutlineVariant, size)
			return layout.Dimensions{Size: size}
		}), vspace(4),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return label(gtx, l.Count("folder_invite.chats", d.eligible, nil), token.TypestyleLabelLarge, sc.Primary.Color, 1)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					if d.eligible == 0 {
						return layout.Dimensions{}
					}
					key := "folder_invite.select"
					if len(d.selection) == d.eligible {
						key = "folder_invite.deselect"
					}
					return textButton(gtx, &d.toggle, l.T(key))
				}),
			)
		}),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			height := min(gtx.Constraints.Max.Y, min(len(d.preview.Peers), 7)*gtx.Dp(pickerRowHeight))
			gtx.Constraints.Min.Y, gtx.Constraints.Max.Y = height, height
			return d.list.Layout(gtx, len(d.preview.Peers), func(gtx layout.Context, i int) layout.Dimensions {
				peer := d.preview.Peers[i]
				title := l.ChatTitle(peer.Chat)
				if peer.Chat.Title == "" && peer.Unavailable {
					title = l.Format("folders.unknown", map[string]string{"id": strconv.FormatInt(peer.Chat.ID, 10)})
				}
				return d.row(gtx, peer.Chat, title, invitePeerDetail(peer, l), page.avatar, peer.Already || d.selection[peer.Chat.ID], !peer.Selectable())
			})
		}), vspace(8),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if d.joining {
				return d.loader.centered(gtx, l, 32)
			}
			n := len(d.selection)
			action := l.Format(button, args)
			if n == 0 {
				action = l.T("folder_invite.skip_add")
				if f.ID != 0 {
					action = l.T("folder_invite.skip_join")
				}
			}
			return filledCaptionButton(gtx, &d.apply, action, n, func(gtx layout.Context) layout.Dimensions {
				template := action
				if n > 0 {
					template = l.T(button)
				}
				return folderCaption(gtx, page, f, template, token.TypestyleLabelLarge, sc.Primary.OnColor, 1, text.Start)
			})
		}), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if d.joining {
				return layout.Dimensions{}
			}
			colors := sc.SecondaryContainer
			if !d.canSubscribe() {
				gtx = gtx.Disabled()
				colors.OnColor = sc.SurfaceVariant.OnColor.SetOpacity(.5)
			}
			return layout.Inset{Top: 8}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				txt := l.T("folder_invite.subscribe")
				return captionButton(gtx, &d.subscribe, txt, 0, colors, func(gtx layout.Context) layout.Dimensions {
					return label(gtx, txt, token.TypestyleLabelLarge, colors.OnColor, 1)
				})
			})
		}),
	)
}

func invitePeerDetail(p model.FolderInvitePeer, l localization.Catalog) string {
	switch {
	case p.Unavailable:
		return l.T("folder_invite.inaccessible")
	case p.Already && p.Chat.Kind == model.KindChannel:
		return l.T("folder_invite.subscribed")
	case p.Already:
		return l.T("folder_invite.already")
	case p.Member && p.Chat.Kind == model.KindChannel:
		return l.T("folder_invite.channel_member")
	case p.Member && p.Chat.Kind == model.KindGroup:
		return l.T("folder_invite.group_member")
	case p.Chat.Members == 0 && p.Chat.Kind == model.KindChannel:
		return l.T("status.channel")
	case p.Chat.Members == 0 && p.Chat.Kind == model.KindGroup:
		return l.T("folder_invite.group")
	default:
		return chatStatus(p.Chat, l)
	}
}
