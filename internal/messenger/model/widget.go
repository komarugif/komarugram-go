// SPDX-License-Identifier: Unlicense OR MIT

package model

// Widget is an HTML widget a bot sent (messageMediaWidget, layer 233): a page
// of HTML and JavaScript that lives in its message's bubble, run in the
// sandbox of pkg/widget (docs/HTML_WIDGETS.md). The message's text is its
// caption.
type Widget struct {
	// HTML is the page, inflated from the payload Telegram sends (a zlib
	// stream); empty when it did not inflate, which shows the message as
	// unsupported media.
	HTML string `json:",omitempty"`
	// Width and Height are the bot's size anchors, in CSS px (dp here): 0
	// is auto, the bubble's width, the height the widget settles at.
	Width  int `json:",omitempty"`
	Height int `json:",omitempty"`
	// PublicData is the shared state of a widget shared as an object, with
	// its hash; ChatData the state of this chat. Only the bot writes them.
	PublicData     string `json:",omitempty"`
	PublicDataHash int64  `json:",omitempty"`
	ChatData       string `json:",omitempty"`
	// WidgetID is the shared object the widget is, 0 for one of its own.
	WidgetID int64 `json:",omitempty"`
	// IsCopy marks a forwarded copy; CanQuery lets the widget send requests
	// to the bot on a tap, BackgroundQuery without one while it is seen.
	IsCopy          bool `json:",omitempty"`
	CanQuery        bool `json:",omitempty"`
	BackgroundQuery bool `json:",omitempty"`
	// Preview marks a bot's inline result not sent yet
	// (botInlineMessageWidget): it runs with its state but takes no input,
	// asks nothing, knows nothing of the user and keeps no storage
	// (widget-sandbox's sdk-v1.md §2.16). Never a message's.
	Preview bool `json:",omitempty"`
	// Settled is the height in CSS px the widget settled at when it was last
	// drawn with an auto height, 0 before: the bubble opens at it, not at
	// the placeholder's, so that the history does not jump when it is drawn
	// again. The cache keeps it over the message Telegram sends anew
	// (historycache's SaveMessages, SetWidgetHeight).
	Settled int `json:",omitempty"`
	// LocalStorage is the widget's localStorage on this device, as it last
	// committed it (at most 4 KB, the SDK's quota): kept with the message,
	// over the message Telegram sends anew, and deleted with it. It is never
	// sent anywhere.
	LocalStorage map[string]string `json:",omitempty"`
}

// The bubble's bounds of a widget, Telegram's for every client
// (widget-sandbox's docs/integration.md, "Bubble sizing"), in CSS px.
const (
	WidgetMinWidth  = 200
	WidgetMaxWidth  = 600
	WidgetMinHeight = 50
	WidgetMaxHeight = 600
)

// WidgetStore is a store that keeps the height a widget settled at, for its
// bubble to open at it next time. SetWidgetHeight returns at once; what it
// writes is written later, off the caller's goroutine.
type WidgetStore interface {
	SetWidgetHeight(key MessageKey, height int)
}

// WidgetStorageStore is a store that keeps a widget's localStorage with its
// message (Widget.LocalStorage), deleted with it. SetWidgetStorage returns at
// once.
type WidgetStorageStore interface {
	SetWidgetStorage(key MessageKey, local map[string]string)
}
