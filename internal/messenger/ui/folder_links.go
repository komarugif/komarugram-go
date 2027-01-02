// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"errors"
	"image"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"

	"gio-mw/token"
	"gioui.org/io/clipboard"
	"gioui.org/layout"
	"gioui.org/op"
	"komarugram/internal/crash"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

type folderLinkPage int

const (
	linkList folderLinkPage = iota
	linkForm
	linkCard
	linkRevoke
)

type folderLinkRow struct {
	surface
	copy surface
}

type folderLinkDialog struct {
	editLink, shareLink, url                         surface
	recipients                                       forwardPicker
	shareIDs                                         map[int64]int64
	modal                                            modal
	page                                             folderLinkPage
	data                                             model.FolderLinks
	current                                          *model.FolderLink
	picker                                           chatPickerList
	name                                             *textField
	items                                            []folderLinkRow
	create, copy, save, revoke, confirm, back, retry surface
	pending                                          chan folderLinksResult
	loadErr                                          error
	invalidate                                       func()
}

type folderLinksResult struct {
	folder       model.Folder
	data         model.FolderLinks
	link         model.FolderLink
	removed      string
	err, loadErr error
}

func (d *folderLinkDialog) run(job func(context.Context) folderLinksResult) {
	out := make(chan folderLinksResult, 1)
	d.pending = out
	wake := d.invalidate
	go func() {
		defer crash.Recover("folder links", func(e *crash.Panic) { out <- folderLinksResult{err: e}; wake() })
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		out <- job(ctx)
		wake()
	}()
}

func (v *folderSettings) openLinks(p *settingsPage, f model.Folder) {
	d := &v.links
	*d = folderLinkDialog{name: newTextField(0, ""), invalidate: p.invalidate}
	d.name.editor.MaxLen = 32
	d.picker.reset()
	d.modal.Open()
	manager := v.store.(model.FolderLinkManager)
	store, base := v.store, v.base
	d.load(store, manager, base, f)
}

func (d *folderLinkDialog) load(store model.FolderManager, manager model.FolderLinkManager, base *model.Folder, f model.Folder) {
	d.run(func(ctx context.Context) (r folderLinksResult) {
		if base == nil || !base.SameRules(f) {
			if r.err = store.SaveFolder(ctx, base, f); r.err != nil {
				return
			}
		}
		return loadFolderLinks(ctx, store, manager, f.ID)
	})
}

func loadFolderLinks(ctx context.Context, store model.FolderManager, manager model.FolderLinkManager, id int64) (r folderLinksResult) {
	for _, f := range store.Folders() {
		if f.ID == id {
			r.folder = f
			r.data, r.loadErr = manager.FolderLinks(ctx, f)
			return
		}
	}
	r.loadErr = model.ErrFolderConflict
	return
}

func (d *folderLinkDialog) edit(link *model.FolderLink) {
	d.current = link
	d.page = linkForm
	d.picker.reset()
	d.picker.selection = make(map[int64]bool)
	d.name.Clear()
	if link != nil {
		fillField(&d.name.editor, link.Title)
		for _, id := range link.Peers {
			d.picker.selection[id] = true
		}
	} else {
		for _, p := range d.data.Peers {
			if p.CanInvite {
				d.picker.selection[p.Chat.ID] = true
			}
		}
	}
}

func (v *folderSettings) changeLink(remove bool) {
	d := &v.links
	store := v.store
	manager := store.(model.FolderLinkManager)
	f, prev := *v.base, d.current
	next := model.FolderLink{Title: strings.TrimSpace(d.name.Text())}
	// Preserve Telegram's original order on a rename.
	if prev != nil {
		for _, id := range prev.Peers {
			if d.picker.selection[id] {
				next.Peers = append(next.Peers, id)
			}
		}
	}
	for _, p := range d.data.Peers {
		if d.picker.selection[p.Chat.ID] && !slices.Contains(next.Peers, p.Chat.ID) {
			next.Peers = append(next.Peers, p.Chat.ID)
		}
	}
	if !remove && len(next.Peers) == 0 {
		return
	}
	d.run(func(ctx context.Context) (r folderLinksResult) {
		var err error
		var saved model.FolderLink
		if remove {
			err = manager.RevokeFolderLink(ctx, f, prev.URL)
		} else {
			saved, err = manager.SaveFolderLink(ctx, f, prev, next)
		}
		if err != nil && !errors.Is(err, model.ErrFolderCache) {
			r.err = err
			return
		}
		r = loadFolderLinks(ctx, store, manager, f.ID)
		r.link = saved

		if remove {
			r.removed = prev.URL
		}
		return
	})
}

func (v *folderSettings) layoutLinks(gtx layout.Context, l localization.Catalog) {
	d := &v.links
	select {
	case r := <-d.pending:
		d.pending = nil
		if r.err != nil {
			if d.page == linkList {
				d.loadErr = r.err
			}
			d.modal.Toast(folderLinkErrorText(r.err, l))
		} else {
			if r.folder.ID != 0 {
				v.setDraft(&r.folder, r.folder)
			}
			d.loadErr = r.loadErr
			if r.loadErr == nil {
				d.data = r.data
			} else {
				if r.data.Links != nil {
					d.data = r.data
				}
				// A committed mutation is never repeated to retry a refresh.
				if r.link.URL != "" || r.removed != "" {
					d.data.Links = slices.DeleteFunc(d.data.Links, func(x model.FolderLink) bool { return x.URL == r.link.URL || x.URL == r.removed })
					if r.link.URL != "" {
						d.data.Links = append(d.data.Links, r.link)
					}
				}
			}
			d.items = make([]folderLinkRow, len(d.data.Links))
			d.page = linkList
			d.picker.list.Position = layout.Position{}
			if r.link.URL != "" {
				d.current = &r.link
				d.page = linkCard
			}
		}
	default:
	}
	if d.recipients.modal.Shown() {
		v.shareFolderLink(gtx, l)
		return
	}
	if !d.modal.closing && d.pending == nil {
		if d.back.Clicked(gtx) {
			switch d.page {
			case linkRevoke:
				d.page = linkForm
			case linkForm:
				if d.current != nil {
					d.page = linkCard
				} else {
					d.page = linkList
				}
			case linkCard:
				d.page = linkList
			default:
				d.modal.Close()
			}
			d.picker.list.Position = layout.Position{}
		} else {
			switch d.page {
			case linkList:
				if d.retry.Clicked(gtx) {
					d.load(v.store, v.store.(model.FolderLinkManager), v.base, v.definition())
					break
				}
				if d.create.Clicked(gtx) && d.loadErr == nil {
					if source, ok := v.store.(model.PremiumSource); ok {
						if limit := source.Premium().Limit("chatlist_invites_limit"); limit > 0 && len(d.data.Links) >= limit {
							d.modal.Toast(l.T("folder_links.limit"))
							break
						}
					}
					d.edit(nil)
					break
				}
				for i := range d.items {
					if d.items[i].copy.Clicked(gtx) {
						d.copyURL(gtx, l, d.data.Links[i].URL)
						break
					}
					if d.items[i].Clicked(gtx) {
						d.current = &d.data.Links[i]
						d.page = linkCard
						break
					}
				}
			case linkCard:
				if d.copy.Clicked(gtx) || d.url.Clicked(gtx) {
					d.copyURL(gtx, l, d.current.URL)
				}
				if d.editLink.Clicked(gtx) {
					d.edit(d.current)
				}
				if d.shareLink.Clicked(gtx) {
					d.recipients = forwardPicker{folders: v.store.Folders, shareURL: d.current.URL}
					d.recipients.usernames, _ = v.store.(model.UsernameSource)
					d.recipients.presence, _ = v.store.(model.PresenceSource)
					d.shareIDs = make(map[int64]int64)
					d.recipients.open(gtx)
				}
			case linkForm:
				if d.name.Submitted(gtx) {
					d.modal.enter()
				}
				for _, p := range d.data.Peers {
					id := p.Chat.ID
					if b := d.picker.rows[id]; b != nil && b.Clicked(gtx) && (p.CanInvite || d.picker.selection[id]) {
						if d.picker.selection[id] {
							delete(d.picker.selection, id)
						} else {
							d.picker.selection[id] = true
						}
					}
				}

				if d.current != nil && d.revoke.Clicked(gtx) {
					d.page = linkRevoke
					break
				}
				if d.save.Clicked(gtx) {
					v.changeLink(false)
				}
			case linkRevoke:
				if d.confirm.Clicked(gtx) {
					v.changeLink(true)
				}
			}
		}
	}
	d.modal.confirms(&d.confirm.click, &d.save.click)
	shown := d.modal.Layout(gtx, d.pending != nil, func(gtx layout.Context) layout.Dimensions {
		w := min(gtx.Constraints.Max.X, gtx.Dp(440))
		gtx.Constraints.Max.X = w
		if d.pending != nil {
			return d.modal.Card(gtx, func(gtx layout.Context) layout.Dimensions {
				return centeredLabel(gtx, l.T("composer.loading"), token.TypestyleBodyLarge, scheme(gtx).Surface.OnColor, 1)
			}, 24)
		}
		if d.page == linkCard {
			return d.modal.Card(gtx, func(gtx layout.Context) layout.Dimensions { return d.shareCard(gtx, l, v.working) }, 0)
		}
		return d.modal.Card(gtx, func(gtx layout.Context) layout.Dimensions { return d.content(gtx, l, v.avatar) }, defaultCardPadding)
	})
	if !shown {
		*d = folderLinkDialog{}
	}
}

func (d *folderLinkDialog) copyURL(gtx layout.Context, l localization.Catalog, url string) {
	gtx.Execute(clipboard.WriteCmd{Type: clipboard.TypeText, Data: io.NopCloser(strings.NewReader(url))})
	d.modal.Toast(l.T("info.link_copied"))
}

func folderLinkErrorText(err error, l localization.Catalog) string {
	switch {
	case errors.Is(err, model.ErrFolderLinkLimit):
		return l.T("folder_links.limit")
	case errors.Is(err, model.ErrFolderConflict):
		return l.T("folders.edit_conflict")
	default:
		return folderInviteErrorText(err, l)
	}
}

func (d *folderLinkDialog) content(gtx layout.Context, l localization.Catalog, avatar avatarLayout) layout.Dimensions {
	sc := scheme(gtx)
	title := "folder_links.title"
	if d.page == linkForm {
		title = "folder_links.create"
		if d.current != nil {
			title = "folder_links.edit"
		}
	}
	if d.page == linkRevoke {
		title = "folder_links.revoke"
	}
	children := []layout.FlexChild{layout.Rigid(func(gtx layout.Context) layout.Dimensions {
		return label(gtx, l.T(title), token.TypestyleTitleMedium, sc.Surface.OnColor, 1)
	}), vspace(8)}
	row := func(w layout.Widget) { children = append(children, layout.Rigid(w)) }
	switch d.page {
	case linkList:
		if d.loadErr != nil {
			row(func(gtx layout.Context) layout.Dimensions {
				return label(gtx, folderLinkErrorText(d.loadErr, l), token.TypestyleBodyMedium, sc.Error.Color, 3)
			})
			row(func(gtx layout.Context) layout.Dimensions { return textButton(gtx, &d.retry, l.T("composer.retry")) })
		}
		children = append(children, layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			height := min(gtx.Constraints.Max.Y, gtx.Dp(64)*len(d.items))
			gtx.Constraints.Min.Y, gtx.Constraints.Max.Y = height, height
			return d.picker.list.Layout(gtx, len(d.items), func(gtx layout.Context, i int) layout.Dimensions {
				return d.items[i].layout(gtx, l, d.data.Links[i])
			})
		}))
	case linkForm:
		row(func(gtx layout.Context) layout.Dimensions { return d.name.Layout(gtx, l.T("folder_links.name"), false) })
		children = append(children, vspace(8), layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			h := min(gtx.Constraints.Max.Y, min(len(d.data.Peers), 7)*gtx.Dp(pickerRowHeight))
			gtx.Constraints.Min.Y, gtx.Constraints.Max.Y = h, h
			return d.picker.list.Layout(gtx, len(d.data.Peers), func(gtx layout.Context, i int) layout.Dimensions {
				p := d.data.Peers[i]
				checked := d.picker.selection[p.Chat.ID]
				detail := ""
				if d.current == nil && p.CanInvite && p.Chat.Kind == model.KindGroup && p.Chat.ID < 0 && !model.IsChannelID(p.Chat.ID) {
					detail = l.T("folder_links.migrate")
				}
				if !p.CanInvite {
					detail = l.T("folder_links.no_right")
					if p.Chat.Kind == model.KindUser || p.Chat.Kind == model.KindBot || p.Chat.Kind == model.KindSaved {
						detail = l.T("folder_links.private")
					}
				}
				name := l.ChatTitle(p.Chat)
				if p.Chat.Title == "" && p.Chat.Kind != model.KindSaved {
					name = l.Format("folders.unknown", map[string]string{"id": strconv.FormatInt(p.Chat.ID, 10)})
				}
				return d.picker.row(gtx, p.Chat, name, detail, avatar, checked, !p.CanInvite && !checked)
			})
		}))
	case linkRevoke:
		row(func(gtx layout.Context) layout.Dimensions {
			return label(gtx, l.Format("folder_links.confirm", map[string]string{"url": d.current.URL}), token.TypestyleBodyMedium, sc.Surface.OnColor, 4)
		})
	}
	children = append(children, vspace(8))
	row(func(gtx layout.Context) layout.Dimensions {
		switch d.page {
		case linkForm:
			return layout.Flex{Spacing: layout.SpaceBetween, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					if d.current == nil {
						return layout.Dimensions{}
					}
					return textButtonColor(gtx, &d.revoke, l.T("folder_links.revoke"), sc.Error.Color)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					if len(d.picker.selection) == 0 {
						return textButton(gtx, &d.back, l.T("account.cancel"))
					}
					return folderDialogActions(gtx, &d.back, l.T("account.cancel"), &d.save, l.T("composer.save")+" ("+strconv.Itoa(len(d.picker.selection))+")")
				}),
			)
		case linkRevoke:
			return folderDialogActions(gtx, &d.back, l.T("account.cancel"), &d.confirm, l.T("folder_links.revoke"))
		default:
			return layout.Flex{Spacing: layout.SpaceBetween, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions { return textButton(gtx, &d.back, l.T("viewer.close")) }),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					if d.loadErr != nil {
						return layout.Dimensions{}
					}
					return tonalButton(gtx, &d.create, l.T("folder_links.create"), 0)
				}),
			)
		}
	})
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
}

func (r *folderLinkRow) layout(gtx layout.Context, l localization.Catalog, link model.FolderLink) layout.Dimensions {
	sc := scheme(gtx)
	title, detail := link.Title, l.Count("folder_links.count", len(link.Peers), nil)
	if title == "" {
		title = link.URL
	} else {
		detail += " · " + strings.TrimPrefix(link.URL, "https://")
	}
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			size := image.Pt(gtx.Constraints.Max.X, gtx.Dp(64))
			return r.surface.Layout(gtx, size, surfaceStyle{content: sc.Surface.OnColor, button: title, radius: gtx.Dp(8)}, func(gtx layout.Context) layout.Dimensions {
				left, side := gtx.Dp(12), gtx.Dp(36)
				offset(gtx, image.Pt(left, (size.Y-side)/2), func(gtx layout.Context) layout.Dimensions {
					fillRounded(gtx, sc.SecondaryContainer.Color, image.Pt(side, side), side/2)
					gtx.Constraints = layout.Exact(image.Pt(side, side))
					return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						d := gtx.Dp(20)
						gtx.Constraints = layout.Exact(image.Pt(d, d))
						return iconLink(gtx, sc.SecondaryContainer.OnColor)
					})
				})
				x := left + side + gtx.Dp(12)
				gtx.Constraints = layout.Constraints{Max: image.Pt(max(0, size.X-x), size.Y)}
				line := op.Record(gtx.Ops)
				dims := layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return label(gtx, title, token.TypestyleTitleSmall, sc.Surface.OnColor, 1)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return label(gtx, detail, token.TypestyleBodySmall, sc.SurfaceVariant.OnColor, 1)
					}))
				call := line.Stop()
				defer op.Offset(image.Pt(x, (size.Y-dims.Size.Y)/2)).Push(gtx.Ops).Pop()
				call.Add(gtx.Ops)
				return layout.Dimensions{Size: size}
			})
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return navigationButtonColor(gtx, &r.copy, iconCopy, l.T("info.collectible_copy"), sc.Primary.Color)
		}),
	)
}
