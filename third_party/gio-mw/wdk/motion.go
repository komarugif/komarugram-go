// SPDX-License-Identifier: Unlicense OR MIT

package wdk

import (
	"gioui.org/layout"

	"gio-mw/exp/animation"
)

const AnimationsNamespace = "gio-mw.wdk.Animations"

// AnimationKind identifies an independently configurable animation: see
// exp/animation, which has the kinds.
type AnimationKind = animation.Kind

const (
	AnimationGIF               = animation.GIF
	AnimationSticker           = animation.Sticker
	AnimationAvatar            = animation.Avatar
	AnimationEmoji             = animation.Emoji
	AnimationBadge             = animation.Badge
	AnimationGift              = animation.Gift
	AnimationMessageSend       = animation.MessageSend
	AnimationChatAction        = animation.ChatAction
	AnimationAttachmentLoading = animation.AttachmentLoading
	AnimationLoading           = animation.Loading
	AnimationHeight            = animation.Height
	AnimationViewerAttachment  = animation.ViewerAttachment
	AnimationViewer            = animation.Viewer
	AnimationMenu              = animation.Menu
	AnimationDialog            = animation.Dialog
	AnimationRipple            = animation.Ripple
	AnimationProgress          = animation.Progress
	AnimationScrollbar         = animation.Scrollbar
	AnimationListScroll        = animation.ListScroll
	AnimationCheckboxSlider    = animation.CheckboxSlider
	AnimationHeaderButtons     = animation.HeaderButtons
	AnimationSection           = animation.Section
	AnimationCounter           = animation.Counter
	AnimationMessageContent    = animation.MessageContent
	AnimationMessageDelete     = animation.MessageDelete
	AnimationSelection         = animation.Selection
)

const disabledAnimationsNamespace = "gio-mw.wdk.DisabledAnimations"

func SetDisabledAnimations(gtx layout.Context, disabled AnimationKind) {
	gtx.Values[disabledAnimationsNamespace] = disabled
}

// AnimationAllowed reports whether the kind is allowed independently of
// the global setting, for interactions that can play with autoplay off.
func AnimationAllowed(gtx layout.Context, kind AnimationKind) bool {
	disabled, _ := gtx.Values[disabledAnimationsNamespace].(AnimationKind)
	return disabled&kind == 0
}

func AnimationEnabled(gtx layout.Context, kind AnimationKind) bool {
	return AnimationsEnabled(gtx) && AnimationAllowed(gtx, kind)
}

// SetAnimationsEnabled turns widget animations on or off for the frame.
// When they are off, animated values jump straight to their targets.
// Animations are enabled unless this is called with false.
func SetAnimationsEnabled(gtx layout.Context, enabled bool) {
	gtx.Values[AnimationsNamespace] = enabled
}

// AnimationsEnabled reports whether widgets should animate in this frame.
func AnimationsEnabled(gtx layout.Context) bool {
	if enabled, ok := gtx.Values[AnimationsNamespace].(bool); ok {
		return enabled
	}
	return true
}
