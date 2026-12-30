// SPDX-License-Identifier: Unlicense OR MIT

// Package animation names the animations a user may turn off one by one. It
// needs nothing of Gio, for settings kept by a program without windows.
package animation

// Kind identifies an independently configurable animation.
// A mask of disabled kinds leaves animations enabled by default.
type Kind uint32

// These bit positions are persisted by the messenger. Append new kinds.
const (
	GIF Kind = 1 << iota
	Sticker
	Avatar
	Emoji
	Badge
	Gift
	MessageSend
	ChatAction
	AttachmentLoading
	Loading
	Height
	ViewerAttachment
	Viewer
	Menu
	Dialog
	Ripple
	Progress
	Scrollbar
	ListScroll
	CheckboxSlider
	HeaderButtons
	Section
	Counter
	MessageContent
	MessageDelete
	Selection
)
