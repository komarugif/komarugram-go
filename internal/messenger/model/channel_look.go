// SPDX-License-Identifier: Unlicense OR MIT

package model

import "context"

// Group appearance is an administrative action, even in a group where
// members may change the title and photo.
func (m ChannelManage) CanEditLook() bool {
	return m.Kind != BasicGroup && m.Can(AdminInfo)
}

func (l *ChannelLimits) SetGroupAppearance(b BoostLevels) {
	l.Pattern, l.Status, l.EmojiPack = b.ProfileIcon, b.EmojiStatus, b.EmojiPack
	l.Wallpaper, l.CustomWallpaper = b.Wallpaper, b.CustomWallpaper
}

type ChannelColor struct {
	Index   int
	Pattern int64
}

type ChannelStyle struct {
	Reply, Profile ChannelColor
	Status         int64
	Gift           string
}

type ColorOption struct {
	Color PeerColor
	Level int
}

type ChannelPalette struct {
	Reply, Profile                    []ColorOption
	Backgrounds, Statuses, Restricted []int64
	Fallback                          map[int64]string // Unicode alternatives for unavailable custom emoji.
}

type StylePart int

const (
	ReplyStyle StylePart = iota
	ProfileStyle
	StatusStyle
)

type WallpaperChoice struct {
	Theme string
	Paper *ChatWallpaper
	File  []byte
}

type ChannelLook interface {
	ChannelPalette(context.Context, int64) (ChannelPalette, error)
	SetChannelStyle(context.Context, int64, StylePart, ChannelStyle, int) error
	SetChannelWallpaper(context.Context, int64, WallpaperChoice) error
	ChatThemes(context.Context) ([]ChatTheme, error)
	ChatWallpapers(context.Context) ([]ChatWallpaper, error)
}
