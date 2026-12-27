// SPDX-License-Identifier: Unlicense OR MIT

package model

import "context"

// AdminRights also keeps the flags not offered by the channel editor.
type AdminRights uint32

const (
	AdminInfo AdminRights = 1 << iota
	AdminWelcome
	AdminPost
	AdminEditPosts
	AdminDeletePosts
	AdminPostStories
	AdminEditStories
	AdminDeleteStories
	AdminAdd
	AdminCalls
	AdminDirect
	AdminGrant
	AdminBlock
	AdminAnonymous
	AdminRanks
	AdminTopics
	AdminPinPosts
	AdminLinked
	AdminOther
	AdminVisible = AdminAnonymous - 1
)

// ChannelManage is a network snapshot. It never goes to the profile cache.
type ChannelManage struct {
	Limits                                                                  ChannelLimits
	Photo                                                                   string
	Creator, CanViewMembers                                                 bool
	Rights                                                                  AdminRights
	Title, About, Username                                                  string
	Names                                                                   []Username
	JoinRequest, NoForwards, Signatures, SignatureProfiles, AutoTranslation bool
	Level, Admins, Members, Kicked, Requests, Links                         int
}

func (c ChannelManage) Can(r AdminRights) bool { return c.Creator || c.Rights&r == r }

type ChannelManager interface {
	CanManage(int64) bool
	ChannelManage(context.Context, int64) (ChannelManage, error)
	ManageRevision(int64) uint64
	SaveChannel(context.Context, int64, ChannelEdit, ChannelManage) error
}

type ChannelLimits struct{ Translation, ReplyIcon, Pattern, Status, Wallpaper, CustomWallpaper int }

func DefaultChannelLimits() ChannelLimits {
	return ChannelLimits{Translation: 3, ReplyIcon: 4, Pattern: 7, Status: 8, Wallpaper: 9, CustomWallpaper: 10}
}

type ChannelEdit int

const (
	ChannelClean ChannelEdit = iota
	ChannelTitle
	ChannelAbout
	ChannelTranslation
	ChannelSignatures
	ChannelPhoto
)

// NextEdit orders the RPCs. The caller advances only after acknowledgement.
func (a ChannelManage) NextEdit(b ChannelManage) ChannelEdit {
	switch {
	case a.Title != b.Title:
		return ChannelTitle
	case a.About != b.About:
		return ChannelAbout
	case a.AutoTranslation != b.AutoTranslation:
		return ChannelTranslation
	case a.Signatures != b.Signatures || a.SignatureProfiles != b.SignatureProfiles:
		return ChannelSignatures
	case a.Photo != b.Photo:
		return ChannelPhoto
	}
	return ChannelClean
}
func (a *ChannelManage) Accept(k ChannelEdit, b ChannelManage) {
	switch k {
	case ChannelTitle:
		a.Title = b.Title
	case ChannelAbout:
		a.About = b.About
	case ChannelTranslation:
		a.AutoTranslation = b.AutoTranslation
	case ChannelSignatures:
		a.Signatures, a.SignatureProfiles = b.Signatures, b.SignatureProfiles
	case ChannelPhoto:
		a.Photo = b.Photo
	}
}

type ChannelLevelRequired int

func (ChannelLevelRequired) Error() string { return "channel level too low" }
