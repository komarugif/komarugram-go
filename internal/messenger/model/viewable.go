// SPDX-License-Identifier: Unlicense OR MIT

package model

// Viewable reports whether m carries a picture or a video to look at, in the media
// viewer where there is one.
func (m Message) Viewable() bool {
	if m.StoryOf != nil {
		return m.StoryShown()
	}
	switch m.Kind {
	case MessagePhoto, MessageVideo, MessageGIF, MessageRound:
		return m.Media != nil
	}
	return false
}
