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
}
