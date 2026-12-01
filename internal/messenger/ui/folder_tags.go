// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"errors"
	"image"
	"slices"
	"time"

	"gio-mw/token"
	"gio-mw/widget/toggle"
	"gioui.org/layout"
	"gioui.org/op"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/preferences"
)

// Telegram uses the seven base peer colors, starting with red at index zero.
var tagPalette = [...]uint32{0xe25749, 0xe58e27, 0x8959cd, 0x398b4b, 0x269eaa, 0x378bd1, 0xcf528a}
var tagNames = [...]string{"red", "orange", "violet", "green", "cyan", "blue", "pink"}

type folderTagSettings struct {
	store   model.FolderTagStore
	prefs   *preferences.Store
	account func() string
	premium func() bool
	wake    func()
	toggle  *toggle.Toggle[string]
	buttons [8]surface
	pending chan error
}

func (t *folderTagSettings) local() bool {
	return !t.premium() && t.prefs.LocalPremiumOf(t.account()).FolderTags
}
func (t *folderTagSettings) enabled() bool {
	on, _ := t.store.FolderTagSnapshot()
	return t.local() || on
}

func (t *folderTagSettings) run(work func(context.Context) error) {
	if t.pending != nil {
		return
	}
	done := make(chan error, 1)
	t.pending = done
	wake := t.wake
	go func() {
		defer crash.Recover("folder tags", func(e *crash.Panic) { done <- e; wake() })
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		done <- work(ctx)
		wake()
	}()
}

func (t *folderTagSettings) layoutSwitch(gtx layout.Context, l localization.Catalog) layout.Dimensions {
	if !t.premium() {
		return layout.Dimensions{}
	}
	if t.toggle == nil {
		t.toggle = toggle.NewToggle([]string{"tags"}, nil, func(values []string) {
			on := len(values) > 0
			t.run(func(ctx context.Context) error { return t.store.SetFolderTags(ctx, on) })
		})
	}
	on, folders := t.store.FolderTagSnapshot()
	if t.pending == nil && on != (len(t.toggle.GetValues()) > 0) {
		if on {
			t.toggle.SetValues([]string{"tags"})
		} else {
			t.toggle.SetValues(nil)
		}
	}
	if folders == nil || t.pending != nil {
		gtx = gtx.Disabled()
	}
	return t.toggle.Layout(gtx, map[string]string{"tags": l.T("folder_tags.show")})
}

func (t *folderTagSettings) color(f model.Folder) int {
	if t.local() {
		if color, ok := t.prefs.FolderColors(t.account())[f.ID]; ok {
			return color
		}
	}
	return f.TagColor()
}

func (t *folderTagSettings) update(gtx layout.Context, v *folderSettings, p *settingsPage, l localization.Catalog) {
	select {
	case err := <-t.pending:
		t.pending = nil
		if err != nil {
			msg := l.T("folder_tags.failed")
			if errors.Is(err, model.ErrFolderCache) {
				msg = l.T("folders.cache_failed")
			}
			p.toast.Show(msg)
		}
	default:
	}
	if t.pending != nil || !v.draft || v.base == nil || v.saveDialog.Shown() || v.links.modal.Shown() || v.peers.modal.Shown() || v.iconDialog.Shown() || !t.enabled() {
		return
	}
	for i := range t.buttons {
		if !t.buttons[i].Clicked(gtx) {
			continue
		}
		color := i - 1
		f, ok := currentTagFolder(v)
		if !ok {
			return
		}
		if t.local() {
			if err := t.prefs.SetFolderColor(t.account(), f.ID, color); err != nil {
				p.toast.Show(l.T("folder_tags.failed"))
			}
		} else if t.premium() {
			t.run(func(ctx context.Context) error { return t.store.SetFolderColor(ctx, f, color) })
		}
		return
	}
}
func currentTagFolder(v *folderSettings) (model.Folder, bool) {
	for _, f := range v.store.Folders() {
		if f.ID == v.base.ID {
			return f, true
		}
	}
	return model.Folder{}, false
}

func (t *folderTagSettings) layoutColors(gtx layout.Context, v *folderSettings, l localization.Catalog) layout.Dimensions {
	f, ok := currentTagFolder(v)
	if !ok {
		return layout.Dimensions{}
	}
	value := t.color(f)
	name := "folder_tags.none"
	if value >= 0 && value < len(tagNames) {
		name = "folder_tags." + tagNames[value]
	}
	if t.pending != nil {
		gtx = gtx.Disabled()
	}
	sc := scheme(gtx)
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return label(gtx, l.T("folder_tags.color")+" · "+l.T(name), token.TypestyleTitleSmall, sc.Surface.OnColor, 1)
		}), vspace(6),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			var choices []layout.FlexChild
			side := min(gtx.Dp(36), gtx.Constraints.Max.X/len(t.buttons))
			for i := range t.buttons {
				choices = append(choices, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					key := "folder_tags.none"
					col := sc.SurfaceVariant.OnColor
					if i > 0 {
						key = "folder_tags." + tagNames[i-1]
						col = token.NewMatColorFromHexRGB(tagPalette[i-1])
					}
					return t.buttons[i].Layout(gtx, image.Pt(side, side), surfaceStyle{content: col, radius: side / 2, button: l.T(key)}, func(gtx layout.Context) layout.Dimensions {
						diam := max(0, side-gtx.Dp(6))
						pad := (side - diam) / 2
						return offset(gtx, image.Pt(pad, pad), func(gtx layout.Context) layout.Dimensions {
							fillRounded(gtx, col, image.Pt(diam, diam), diam/2)
							if value == i-1 || i == 0 {
								d := diam * 2 / 3
								off := (diam - d) / 2
								icon := iconDone
								if i == 0 && value != -1 {
									icon = iconClear
								}
								ink := token.NewMatColorFromHexRGB(0xffffff)
								if token.Brightness(col) > 160 {
									ink = token.NewMatColorFromHexRGB(0x202124)
								}
								offset(gtx, image.Pt(off, off), func(gtx layout.Context) layout.Dimensions {
									return exact(gtx, image.Pt(d, d), func(gtx layout.Context) layout.Dimensions { return icon(gtx, ink) })
								})
							}
							return layout.Dimensions{}
						})
					})
				}))
			}
			return layout.Flex{}.Layout(gtx, choices...)
		}),
	)
}

// A confirmed deletion retires the local color before the ID can be reused.
// Capture the account on the window goroutine before dispatching the request.
func (a *App) afterFolderRemoval() func(int64, error) error {
	account, prefs := a.accountID(), a.preferences
	return func(id int64, err error) error {
		if prefs == nil || err != nil && !errors.Is(err, model.ErrFolderCache) && !errors.Is(err, model.ErrSharedFolderSync) {
			return err
		}
		if _, ok := prefs.FolderColors(account)[id]; ok {
			if saveErr := prefs.ForgetFolderColors(account, []int64{id}); saveErr != nil {
				return errors.Join(err, model.ErrFolderCache, saveErr)
			}
		}
		return err
	}
}

// Remove local colors only once there is an account filter snapshot. The
// temporary All Chats row at startup says nothing about deleted folders.
func (t *folderTagSettings) prune() error {
	id := t.account()
	colors := t.prefs.FolderColors(id)
	if len(colors) == 0 {
		return nil
	}
	_, folders := t.store.FolderTagSnapshot()
	if folders == nil {
		return nil
	}
	var gone []int64
	for key := range colors {
		if !slices.ContainsFunc(folders, func(f model.Folder) bool { return key == f.ID }) {
			gone = append(gone, key)
		}
	}
	if len(gone) > 0 {
		return t.prefs.ForgetFolderColors(id, gone)
	}
	return nil
}

type chatFolderTag struct {
	folder model.Folder
	color  int
}

func (t *folderTagSettings) visible(dst []chatFolderTag, folders []model.Folder, current int64) []chatFolderTag {
	dst = dst[:0]
	if t == nil {
		return dst
	}
	server, _ := t.store.FolderTagSnapshot()
	local := t.local()
	if !server && !local {
		return dst
	}
	var overrides map[int64]int
	if local {
		overrides = t.prefs.FolderColors(t.account())
	}
	for _, f := range folders {
		if f.ID == 0 || f.ID == current {
			continue
		}
		n := f.TagColor()
		if override, ok := overrides[f.ID]; ok {
			n = override
		}
		if n >= 0 && n < len(tagPalette) {
			dst = append(dst, chatFolderTag{f, n})
		}
	}
	return dst
}

func layoutFolderTags(gtx layout.Context, tags []chatFolderTag, c model.Chat, width int) bool {
	sc := scheme(gtx)
	x := 0
	pad := gtx.Dp(5)
	for _, tag := range tags {
		if !tag.folder.Contains(c) {
			continue
		}
		remaining := width - x - 2*pad
		if remaining < gtx.Dp(10) {
			break
		}
		col := token.NewMatColorFromHexRGB(tagPalette[tag.color])
		bg := token.LerpColor(sc.Surface.Color, col, .22)
		fg := token.LerpColor(col, sc.Surface.OnColor, .55)
		inner := gtx
		inner.Constraints = layout.Constraints{Max: image.Pt(remaining, gtx.Dp(19))}
		macro := op.Record(gtx.Ops)
		dims := folderTitleLabel(inner, tag.folder.Title, &tag.folder, token.TypestyleLabelSmallEmphasized, fg)
		call := macro.Stop()
		w := min(dims.Size.X, remaining) + 2*pad
		h := gtx.Dp(18)
		offset(gtx, image.Pt(x, 0), func(gtx layout.Context) layout.Dimensions {
			fillRounded(gtx, bg, image.Pt(w, h), gtx.Dp(5))
			defer op.Offset(image.Pt(pad, (h-dims.Size.Y)/2)).Push(gtx.Ops).Pop()
			call.Add(gtx.Ops)
			return layout.Dimensions{}
		})
		x += w + gtx.Dp(4)
	}
	return x > 0
}
