// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"

	"gioui.org/layout"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/sendfiles"
)

var privateSections = []model.SharedKind{model.SharedPhotos, model.SharedVideos, model.SharedFiles, model.SharedMusic, model.SharedVoice}

type privateIndex struct {
	id       int64
	revision uint64
	section  model.SharedKind
	keys     []model.MessageID
	indices  []int
	rows     map[model.MessageID]*settingsItem
}

func privateKind(m model.Message) model.SharedKind {
	if m.Media == nil || m.MediaSpoiler || m.Deleted || m.Sending {
		return ""
	}
	switch m.Kind {
	case model.MessagePhoto:
		return model.SharedPhotos
	case model.MessageVideo, model.MessageGIF:
		return model.SharedVideos
	case model.MessageMusic:
		return model.SharedMusic
	case model.MessageVoice, model.MessageRound:
		return model.SharedVoice
	case model.MessageFile:
		return model.SharedFiles
	}
	return ""
}

// Only retain local keys. The profile's ordinary renderer also has a
// cloud gallery, file cache and forwarding menus, none of which may see
// these messages. The private page owns its thumbnails and viewer.
func (p *chatInfo) indexPrivate() {
	x := &p.private
	s := p.secretView
	if x.id == 0 || !p.privatePeer() || s.chat.ID != x.id || s.data == nil {
		return
	}
	history := s.data.History(x.id)
	if x.rows != nil && x.revision == history.Revision && x.section == p.section {
		return
	}
	x.revision, x.section = history.Revision, p.section
	keys := x.keys[:0]
	x.indices = x.indices[:0]
	rows := make(map[model.MessageID]*settingsItem)
	p.counts = make(map[model.SharedKind]int)
	for j := len(history.Messages) - 1; j >= 0; j-- {
		m := history.Messages[j]
		k := privateKind(m)
		if m.Key.ChatID != x.id || k == "" {
			continue
		}
		p.counts[k]++
		if k == p.section {
			id := m.Key.MessageID
			keys = append(keys, id)
			x.indices = append(x.indices, j)
			rows[id] = x.rows[id]
			if rows[id] == nil {
				rows[id] = new(settingsItem)
			}
		}
	}
	x.keys, x.rows = keys, rows
}

func (p *chatInfo) layoutPrivateMedia(gtx layout.Context, l localization.Catalog) layout.Dimensions {
	x := &p.private
	if len(x.keys) == 0 || p.secretView.page == nil || p.secretView.data == nil {
		return layout.Dimensions{}
	}
	page := p.secretView.page
	return p.list.Layout(gtx, len(x.keys), func(gtx layout.Context, j int) layout.Dimensions {
		id := x.keys[j]
		history := p.secretView.data.history
		if history.Revision != x.revision || x.indices[j] >= len(history.Messages) {
			return layout.Dimensions{}
		}
		m := history.Messages[x.indices[j]]
		if m.Key.MessageID != id || m.Key.ChatID != x.id || privateKind(m) != p.section {
			return layout.Dimensions{}
		}
		row := x.rows[id]
		if row.Clicked(gtx) {
			p.modal.Hide()
			switch m.Kind {
			case model.MessagePhoto:
				page.openPhoto(m)
			case model.MessageVideo:
				page.openVideo(m, -1)
			case model.MessageGIF:
				page.openGIF(m)
			default:
				page.jumpTo(id)
			}
		}
		title := m.Media.FileName
		if m.Media.Title != "" {
			title = m.Media.Title
		}
		if m.Text != "" {
			title = m.Text
		}
		if title == "" {
			title = l.T("shared." + string(p.section))
		}
		sub := m.Date.Local().Format("02.01.2006 15:04") + " · " + sendfiles.Size(m.Media.Size)
		if thumb := page.media.PreviewOnly(m); thumb != nil {
			px := gtx.Dp(44)
			return row.layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return drawImage(gtx, page.images, thumb, image.Pt(px, px))
			}, px, title, sub)
		}
		return row.Layout(gtx, sharedIcons[p.section], title, sub)
	})
}
