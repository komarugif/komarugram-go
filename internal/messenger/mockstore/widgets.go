// SPDX-License-Identifier: Unlicense OR MIT

package mockstore

import (
	_ "embed"

	"komarugram/internal/messenger/model"
)

// The demo's HTML widgets: tabs.html is of widget-sandbox's compat corpus
// (corpus/compat, v0.6.5), as it is; card.html is ours, drawn in the
// bubble's theme with the time over its corner; stopped.html is stopped by
// the strict policy's paint limit (17 translucent boxes, of 16), its last
// frame shown with the badge.
var (
	//go:embed widgets/tabs.html
	demoWidgetTabs string
	//go:embed widgets/card.html
	demoWidgetCard string
	//go:embed widgets/stopped.html
	demoWidgetStopped string
)

// DemoWidgets are the widget messages of the demo's history: the corpus's
// widget, ours with a caption under it in an outgoing bubble, the one that
// stops, and one whose payload did not inflate, shown as unsupported media.
// The render tests draw them.
func DemoWidgets() []model.Message {
	return []model.Message{
		{Kind: model.MessageWidget, Widget: &model.Widget{HTML: demoWidgetTabs}},
		{Kind: model.MessageWidget, Widget: &model.Widget{HTML: demoWidgetCard, Width: 320}, Outgoing: true, Text: "Виджет с подписью: время в её строке"},
		{Kind: model.MessageWidget, Widget: &model.Widget{HTML: demoWidgetStopped}},
		{Kind: model.MessageWidget, Widget: &model.Widget{}, Text: "Виджет, который не удалось распаковать: показан как неподдерживаемое сообщение"},
	}
}
