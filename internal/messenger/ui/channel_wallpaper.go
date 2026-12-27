// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"

	"gio-mw/wdk"
	"gioui.org/layout"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

func (m *managePage) wallpaper() {
	v := m.push("wallpaper")
	limit := m.draft.Limits
	v.body = func(gtx layout.Context, l localization.Catalog) layout.Dimensions {
		row := func(key, title string, icon wdk.IconWidget, level int, open func()) layout.Widget {
			why := ""
			if m.draft.Level < level {
				icon = iconPrivacy
				why = levelText(l, level)
			}
			return v.row(key, icon, l.T(title), why, func() {
				if !m.locked(l, level) {
					open()
				}
			})
		}
		return manageColumn(gtx,
			v.card(0,
				row("themes", "manage.themes", iconPalette, limit.Wallpaper, m.wallThemes),
				row("gallery", "chats.gallery", iconWallpaper, limit.CustomWallpaper, m.wallGallery),
				row("file", "chats.from_file", iconAttachPhoto, limit.CustomWallpaper, m.wallFile),
			),
			v.card(1, v.row("reset", iconDelete, l.T("manage.removePaper"), "", func() {
				m.confirmPaper(model.WallpaperChoice{}, l)
			})),
		)
	}
}

func (m *managePage) confirmPaper(choice model.WallpaperChoice, l localization.Catalog) {
	text := l.T("manage.choosePaper")
	if choice.Theme == "" && choice.File == nil && choice.Paper == nil {
		text = l.T("manage.removePaper") + "?"
	}
	m.ask(text, l.T("manage.apply"), func() {
		manageJob(m, func(ctx context.Context) (bool, error) {
			return true, m.store.(model.ChannelLook).SetChannelWallpaper(ctx, m.id, choice)
		}, func(_ bool, err error, l localization.Catalog) {
			if err != nil {
				m.toast(err, l)
				return
			}
			for m.top().key != "look" && len(m.stack) > 1 {
				m.back()
			}
			m.info.modal.Toast(l.T("manage.saved"))
		})
	})
}

func (m *managePage) wallFile() {
	manageJob(m, func(ctx context.Context) ([]byte, error) { f := readWallpaperFile(ctx); return f.data, f.err }, func(data []byte, err error, l localization.Catalog) {
		if err != nil {
			m.toast(err, l)
			return
		}
		if len(data) > 0 {
			m.confirmPaper(model.WallpaperChoice{File: data}, l)
		}
	})
}

func (m *managePage) wallThemes() {
	v := m.push("themes")
	var themes []model.ChatTheme
	v.reload = func() {
		manageJob(m, func(ctx context.Context) ([]model.ChatTheme, error) {
			return m.store.(model.ChannelLook).ChatThemes(ctx)
		}, func(data []model.ChatTheme, err error, l localization.Catalog) {
			if err != nil {
				m.failed(err, l)
				return
			}
			themes = data
		})
	}
	v.body = func(gtx layout.Context, l localization.Catalog) layout.Dimensions {
		var rows []layout.Widget
		for _, theme := range themes {
			if theme.ID != "" {
				rows = append(rows, v.row(theme.ID, iconWallpaper, theme.Title, "", func() { m.confirmPaper(model.WallpaperChoice{Theme: theme.ID}, l) }))
			}
		}
		if len(rows) == 0 {
			rows = append(rows, manageHint(l.T("manage.empty")))
		}
		return manageColumn(gtx, v.card(0, rows...))
	}
	v.reload()
}

func (m *managePage) wallGallery() {
	v := m.push("gallery")
	s := newChatsSettings(m.info.invalidate)
	s.media, s.images = m.info.renderer.source, m.info.renderer.images
	s.thumbs = newWallpaperThumbs(s.media, m.info.invalidate)
	g := &s.gallery
	v.dispose = s.thumbs.Close
	v.listBody = true
	v.reload = func() {
		manageJob(m, func(ctx context.Context) ([]model.ChatWallpaper, error) {
			return m.store.(model.ChannelLook).ChatWallpapers(ctx)
		}, func(data []model.ChatWallpaper, err error, l localization.Catalog) {
			if err != nil {
				m.failed(err, l)
				return
			}
			g.papers = data
			g.tiles = make([]surface, len(data))
		})
	}
	v.update = func(gtx layout.Context, l localization.Catalog) {
		for i := range g.tiles {
			if g.tiles[i].Clicked(gtx) {
				m.confirmPaper(model.WallpaperChoice{Paper: &g.papers[i]}, l)
				break
			}
		}
	}
	v.body = func(gtx layout.Context, l localization.Catalog) layout.Dimensions {
		if len(g.papers) == 0 {
			return manageHint(l.T("manage.empty"))(gtx)
		}
		return g.layoutTiles(gtx, l, 0)
	}
	v.reload()
}
