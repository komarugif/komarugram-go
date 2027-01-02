// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"errors"
	"image"
	"strconv"
	"time"

	"gio-mw/token"
	"gioui.org/layout"
	"gioui.org/op"
	"komarugram/internal/crash"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

type sharedFoldersView struct {
	source   model.SharedFolderActions
	watching model.Folder
	next     time.Time
	changed  <-chan struct{}
	poll     chan folderPollResult
	stopPoll context.CancelFunc
	offer    []model.FolderInvitePeer
	banner   surface
	dialog   sharedFolderDialog
}

type folderPollResult struct {
	folder  model.Folder
	updates model.FolderUpdates
	err     error
}

func (v *sharedFoldersView) watch(gtx layout.Context, a *App, folders []model.Folder) {
	if v.source == nil {
		return
	}
	var f model.Folder
	if a.section.kind == sectionFolder || a.section.kind == sectionArchive {
		for _, cur := range folders {
			if cur.Shared && cur.ID == a.section.folder {
				f = cur
				break
			}
		}
	}
	invalidated := false
	select {
	case <-v.changed:
		invalidated = true
	default:
	}
	if invalidated || !v.watching.SameRules(f) {
		d := &v.dialog
		if d.modal.Shown() && !d.leave && !d.mutating {
			d.modal.Close()
		}
		v.changed = nil
		v.offer = nil
		v.next = time.Time{}
		v.watching = f
	}
	select {
	case result := <-v.poll:
		v.poll = nil
		v.stopPoll = nil
		delay := result.updates.CheckAfter
		if delay <= 0 {
			delay = time.Minute
		}
		if f.SameRules(result.folder) {
			v.next = gtx.Now.Add(delay)
			v.changed = result.updates.Changed
			// A link check may have replaced this snapshot before the UI
			// received it. Consume that invalidation on the next frame.
			select {
			case <-v.changed:
				gtx.Execute(op.InvalidateCmd{})
				return
			default:
			}
			if result.err == nil {
				v.offer = result.updates.Peers
			} else {
				v.offer = nil
			}
		}
	default:
	}
	if f.ID == 0 || v.dialog.modal.Shown() {
		return
	}
	if len(v.offer) > 0 && v.banner.Clicked(gtx) {
		v.dialog.open(f, false, v.offer, nil)
		return
	}
	if v.poll != nil {
		return
	}
	if gtx.Now.Before(v.next) {
		gtx.Execute(op.InvalidateCmd{At: v.next})
		return
	}
	out := make(chan folderPollResult, 1)
	v.poll = out
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	v.stopPoll = cancel
	source, wake := v.source, a.window.Invalidate
	go func() {
		defer cancel()
		defer crash.Recover("shared folder updates", func(e *crash.Panic) { out <- folderPollResult{folder: f, err: e}; wake() })
		updates, err := source.CheckFolderUpdates(ctx, f)
		out <- folderPollResult{folder: f, updates: updates, err: err}
		wake()
	}()
}

func (v *sharedFoldersView) bannerLayout(gtx layout.Context, narrow bool, l localization.Catalog) layout.Dimensions {
	sc := scheme(gtx)
	size := gtx.Constraints.Max
	title := l.Count("shared_folder.offer", len(v.offer), nil)
	return v.banner.Layout(gtx, size, surfaceStyle{background: sc.SecondaryContainer.Color, content: sc.SecondaryContainer.OnColor, button: title}, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints = layout.Exact(size)
		return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			if narrow {
				return exact(gtx, image.Pt(gtx.Dp(24), gtx.Dp(24)), func(gtx layout.Context) layout.Dimensions { return iconFolder(gtx, sc.SecondaryContainer.OnColor) })
			}
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return exact(gtx, image.Pt(gtx.Dp(20), gtx.Dp(20)), func(gtx layout.Context) layout.Dimensions { return iconFolder(gtx, sc.SecondaryContainer.OnColor) })
				}),
				layout.Rigid(layout.Spacer{Width: 8}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return label(gtx, title, token.TypestyleLabelLarge, sc.SecondaryContainer.OnColor, 1)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return exact(gtx, image.Pt(gtx.Dp(20), gtx.Dp(20)), func(gtx layout.Context) layout.Dimensions { return iconChevron(gtx, sc.SecondaryContainer.OnColor) })
				}),
			)
		})
	})
}

type sharedFolderDialog struct {
	modal                               modal
	picker                              chatPickerList
	folder                              model.Folder
	leave                               bool
	peers                               []model.FolderInvitePeer
	accept, keep, cancel, toggle, retry surface
	pending                             chan sharedFolderResult
	stop                                context.CancelFunc
	mutating                            bool
	loadErr                             error
}
type sharedFolderResult struct {
	choices model.FolderLeaveChoices
	err     error
}

func (d *sharedFolderDialog) open(f model.Folder, leave bool, peers []model.FolderInvitePeer, selected []int64) {
	*d = sharedFolderDialog{folder: f, leave: leave}
	d.picker.reset()
	d.setChoices(peers, selected)
	d.modal.Open()
}
func (d *sharedFolderDialog) setChoices(peers []model.FolderInvitePeer, selected []int64) {
	d.peers = peers
	d.picker.selection = map[int64]bool{}
	for _, id := range selected {
		d.picker.selection[id] = true
	}
	if !d.leave {
		for _, p := range peers {
			if p.Selectable() {
				d.picker.selection[p.Chat.ID] = true
			}
		}
	}
}
func (d *sharedFolderDialog) run(mutate bool, job func(context.Context) sharedFolderResult, wake func()) {
	out := make(chan sharedFolderResult, 1)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	d.pending, d.stop, d.mutating = out, cancel, mutate
	go func() {
		defer cancel()
		defer crash.Recover("shared folder action", func(e *crash.Panic) { out <- sharedFolderResult{err: e}; wake() })
		out <- job(ctx)
		wake()
	}()
}
func (v *sharedFoldersView) prepareLeave(a *App, f model.Folder) {
	v.dialog.open(f, true, nil, nil)
	v.loadLeave(a)
}
func (v *sharedFoldersView) loadLeave(a *App) {
	d := &v.dialog
	source, f := v.source, d.folder
	d.loadErr = nil
	d.run(false, func(ctx context.Context) sharedFolderResult {
		choices, err := source.FolderLeaveChoices(ctx, f)
		return sharedFolderResult{choices, err}
	}, a.window.Invalidate)
}
func (v *sharedFoldersView) apply(a *App, keep bool) {
	d := &v.dialog
	var ids []int64
	if !keep {
		for _, p := range d.peers {
			if p.Selectable() && d.picker.selection[p.Chat.ID] {
				ids = append(ids, p.Chat.ID)
			}
		}
	}
	source, f, leave := v.source, d.folder, d.leave
	if leave && a.removeFolder(f, ids, func(ctx context.Context) error { return source.LeaveSharedFolder(ctx, f, ids) }) {
		d.modal.Close()
		return
	}
	afterRemoval := a.afterFolderRemoval()
	d.run(true, func(ctx context.Context) sharedFolderResult {
		if leave {
			return sharedFolderResult{err: afterRemoval(f.ID, source.LeaveSharedFolder(ctx, f, ids))}
		}
		return sharedFolderResult{err: source.ApplyFolderUpdates(ctx, f, ids)}
	}, a.window.Invalidate)
}

func (v *sharedFoldersView) layout(gtx layout.Context, a *App, l localization.Catalog) {
	d := &v.dialog
	if !d.modal.Shown() {
		return
	}
	select {
	case r := <-d.pending:
		d.pending = nil
		d.stop = nil
		if d.mutating {
			if r.err == nil || errors.Is(r.err, model.ErrFolderCache) || errors.Is(r.err, model.ErrSharedFolderSync) || errors.Is(r.err, model.ErrFolderConflict) {
				if v.watching.ID == d.folder.ID {
					v.offer = nil
					v.next = time.Time{}
				}
				d.modal.Close()
				if r.err != nil {
					key := "folders.action_changed"
					if errors.Is(r.err, model.ErrFolderCache) {
						key = "folders.cache_failed"
					}
					if errors.Is(r.err, model.ErrSharedFolderSync) {
						key = "shared_folder.sync_failed"
					}
					a.toast.Show(l.T(key))
				}
			} else {
				d.modal.Toast(folderInviteErrorText(r.err, l))
			}
		} else {
			d.loadErr = r.err
			if r.err == nil {
				d.setChoices(r.choices.Peers, r.choices.Suggested)
			}
		}
		d.mutating = false
	default:
	}
	d.modal.Update(gtx, d.mutating)
	if !d.modal.closing && d.pending == nil {
		for _, p := range d.peers {
			id := p.Chat.ID
			if row := d.picker.rows[id]; p.Selectable() && row != nil && row.Clicked(gtx) {
				if d.picker.selection[id] {
					delete(d.picker.selection, id)
				} else {
					d.picker.selection[id] = true
				}
			}
		}
		if d.toggle.Clicked(gtx) {
			if len(d.picker.selection) > 0 {
				clear(d.picker.selection)
			} else {
				for _, p := range d.peers {
					if p.Selectable() {
						d.picker.selection[p.Chat.ID] = true
					}
				}
			}
		}
		switch {
		case d.cancel.Clicked(gtx):
			d.modal.Close()
		case d.retry.Clicked(gtx):
			v.loadLeave(a)
		case d.leave && d.keep.Clicked(gtx):
			v.apply(a, true)
		case d.accept.Clicked(gtx) && d.loadErr == nil && (!d.leave || len(d.picker.selection) > 0):
			v.apply(a, false)
		}
	}
	d.modal.confirms(&d.keep.click, &d.accept.click)
	if !d.modal.Layout(gtx, d.mutating, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(450))
		return d.modal.Card(gtx, func(gtx layout.Context) layout.Dimensions { return d.content(gtx, a, l) }, 16)
	}) {
		if d.stop != nil {
			d.stop()
		}
		*d = sharedFolderDialog{}
	}
}

func (d *sharedFolderDialog) content(gtx layout.Context, a *App, l localization.Catalog) layout.Dimensions {
	sc := scheme(gtx)
	if d.pending != nil {
		return centeredLabel(gtx, l.T("composer.loading"), token.TypestyleBodyMedium, sc.Surface.OnColor, 1)
	}
	title, about := "folder_invite.more", "folder_invite.more_about"
	if d.leave {
		title, about = "shared_folder.remove", "shared_folder.choose_leave"
		if d.folder.HasMyInvites {
			about = "shared_folder.choose_leave_links"
		}
	}
	children := []layout.FlexChild{layout.Rigid(func(gtx layout.Context) layout.Dimensions {
		return label(gtx, l.T(title), token.TypestyleTitleMedium, sc.Surface.OnColor, 1)
	}), vspace(8), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
		return folderCaption(gtx, a.history, d.folder, l.T(about), token.TypestyleBodyMedium, sc.SurfaceVariant.OnColor, 3, 0)
	}), vspace(8)}
	row := func(w layout.Widget) { children = append(children, layout.Rigid(w)) }
	if d.loadErr != nil {
		row(func(gtx layout.Context) layout.Dimensions {
			return label(gtx, folderInviteErrorText(d.loadErr, l), token.TypestyleBodyMedium, sc.Error.Color, 2)
		})
		row(func(gtx layout.Context) layout.Dimensions { return textButton(gtx, &d.retry, l.T("composer.retry")) })
	} else if len(d.peers) > 0 {
		row(func(gtx layout.Context) layout.Dimensions {
			key := "folder_invite.select"
			if len(d.picker.selection) > 0 {
				key = "folder_invite.deselect"
			}
			return layout.E.Layout(gtx, func(gtx layout.Context) layout.Dimensions { return textButton(gtx, &d.toggle, l.T(key)) })
		})
		children = append(children, layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			h := min(gtx.Constraints.Max.Y, min(len(d.peers), 7)*gtx.Dp(pickerRowHeight))
			gtx.Constraints.Min.Y, gtx.Constraints.Max.Y = h, h
			return d.picker.list.Layout(gtx, len(d.peers), func(gtx layout.Context, i int) layout.Dimensions {
				p := d.peers[i]
				title := l.ChatTitle(p.Chat)
				if p.Chat.Title == "" {
					title = l.Format("folders.unknown", map[string]string{"id": strconv.FormatInt(p.Chat.ID, 10)})
				}
				detail := invitePeerDetail(p, l)
				if d.leave {
					detail = ""
					if p.Chat.Members > 0 {
						detail = chatStatus(p.Chat, l)
					}
				}
				return d.picker.row(gtx, p.Chat, title, detail, a.layoutAvatar, d.picker.selection[p.Chat.ID], !p.Selectable())
			})
		}))
	}
	children = append(children, vspace(8))
	if d.leave {
		row(func(gtx layout.Context) layout.Dimensions {
			return filledButton(gtx, &d.keep, l.T("shared_folder.keep_all"))
		})
		children = append(children, vspace(8))
	}
	row(func(gtx layout.Context) layout.Dimensions {
		n := len(d.picker.selection)
		if d.leave && n == 0 {
			return layout.W.Layout(gtx, func(gtx layout.Context) layout.Dimensions { return textButton(gtx, &d.cancel, l.T("account.cancel")) })
		}
		action := l.T("shared_folder.add")
		if n == 0 {
			action = l.T("shared_folder.dismiss")
		} else if d.leave {
			action = l.Count("shared_folder.leave", n, nil)
		}
		if n > 0 && !d.leave {
			action += " (" + strconv.Itoa(n) + ")"
		}
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions { return textButton(gtx, &d.cancel, l.T("account.cancel")) }),
			layout.Rigid(layout.Spacer{Width: 8}.Layout),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				return layout.E.Layout(gtx, func(gtx layout.Context) layout.Dimensions { return tonalButton(gtx, &d.accept, action, 0) })
			}),
		)
	})
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
}
