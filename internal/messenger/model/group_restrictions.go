// SPDX-License-Identifier: Unlicense OR MIT

package model

// GroupRestrictions keeps the complete ChatBannedRights, including flags
// unknown to this layer. SendKind is only the subset the composer needs.
type GroupRestrictions struct {
	Flags Restriction
	Until int
}

// Restriction follows the bit positions of Telegram's ChatBannedRights.
type Restriction uint32

const (
	RestrictView        Restriction = 1 << 0
	RestrictMessages    Restriction = 1 << 1
	RestrictMedia       Restriction = 1 << 2
	RestrictStickers    Restriction = 1 << 3
	RestrictGIFs        Restriction = 1 << 4
	RestrictGames       Restriction = 1 << 5
	RestrictInline      Restriction = 1 << 6
	RestrictLinks       Restriction = 1 << 7
	RestrictPolls       Restriction = 1 << 8
	RestrictInfo        Restriction = 1 << 10
	RestrictInvite      Restriction = 1 << 15
	RestrictPin         Restriction = 1 << 17
	RestrictTopics      Restriction = 1 << 18
	RestrictPhotos      Restriction = 1 << 19
	RestrictVideos      Restriction = 1 << 20
	RestrictRoundVideos Restriction = 1 << 21
	RestrictMusic       Restriction = 1 << 22
	RestrictVoice       Restriction = 1 << 23
	RestrictFiles       Restriction = 1 << 24
	RestrictText        Restriction = 1 << 25
	RestrictRank        Restriction = 1 << 26
	RestrictReactions   Restriction = 1 << 27
	RestrictLinked      Restriction = 1 << 28
)
