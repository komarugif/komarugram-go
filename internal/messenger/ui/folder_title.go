// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"strings"

	"gio-mw/token"
	"gio-mw/wdk"
	"gioui.org/layout"
	"gioui.org/text"
	"komarugram/internal/messenger/model"
)

// folderCaption inserts the title's runs at the translated placeholder. Telegram
// offsets apply to the original title, independently of the surrounding text.
func folderCaption(gtx layout.Context, page *chatPage, f model.Folder, template string, style token.Typestyle, col token.MatColor, lines int, align text.Alignment) layout.Dimensions {
	plain := strings.ReplaceAll(template, "{folder}", f.Title)
	if page == nil || len(f.TitleEntities) == 0 || !strings.Contains(template, "{folder}") {
		if align == text.Middle {
			return centeredLabel(gtx, plain, style, col, lines)
		}
		return label(gtx, plain, style, col, lines)
	}
	var runs []model.TextRun
	for i, part := range strings.Split(template, "{folder}") {
		if i > 0 {
			runs = append(runs, model.TextRuns(f.Title, f.TitleEntities)...)
		}
		if part != "" {
			runs = append(runs, model.TextRun{Text: part})
		}
	}
	return richLabel{runs: runs, style: style, color: col, align: align, maxLines: lines, media: page.media, images: page.images, animate: !f.TitleNoAnimate && wdk.AnimationEnabled(gtx, wdk.AnimationEmoji)}.Layout(gtx)
}

// Folder titles share the window's media frame, including outside a chat.
const folderMediaKey = "komarugram.ui.folderMedia"

func folderTitleLabel(gtx layout.Context, title string, folder *model.Folder, style token.Typestyle, col token.MatColor) layout.Dimensions {
	if folder == nil || len(folder.TitleEntities) == 0 {
		return label(gtx, title, style, col, 1)
	}
	page, _ := gtx.Values[folderMediaKey].(*chatPage)
	return folderCaption(gtx, page, *folder, "{folder}", style, col, 1, text.Start)
}
