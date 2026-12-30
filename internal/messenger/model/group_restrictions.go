// SPDX-License-Identifier: Unlicense OR MIT

package model

import (
	"slices"
	"time"
)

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

// Each item counts as one switch, even when it controls several flags.
const (
	StickerPermissions = RestrictStickers | RestrictGIFs | RestrictGames | RestrictInline
	filePermissions    = RestrictPhotos | RestrictVideos | RestrictRoundVideos | RestrictMusic | RestrictVoice | RestrictFiles
	MediaPermissions   = filePermissions | StickerPermissions | RestrictLinks | RestrictPolls | RestrictReactions
	sendPermissions    = RestrictText | MediaPermissions
)

func MediaPermissionRows() []Restriction {
	return []Restriction{RestrictPhotos, RestrictVideos, RestrictRoundVideos, RestrictMusic, RestrictVoice, RestrictFiles,
		StickerPermissions, RestrictLinks, RestrictPolls, RestrictReactions}
}

func (c ChannelManage) OtherPermissionRows() []Restriction {
	rows := []Restriction{RestrictInvite}
	if c.Forum {
		rows = append(rows, RestrictTopics)
	}
	return append(rows, RestrictPin, RestrictRank, RestrictInfo)
}

// Expanded expresses legacy aggregate bans as individual permissions. A
// plain message ban does not affect reactions, which have their own flag.
func (f Restriction) Expanded() Restriction {
	if f&(RestrictMessages|RestrictView) != 0 {
		f |= sendPermissions &^ RestrictReactions
	}
	if f&RestrictMedia != 0 {
		f |= filePermissions
	}
	f &^= RestrictMessages | RestrictMedia
	if f&RestrictText != 0 {
		f |= RestrictLinks
	}
	if f&StickerPermissions != 0 {
		f |= StickerPermissions
	}
	return f
}

type PermissionLock int

const (
	PermissionOpen PermissionLock = iota
	PermissionPublic
	PermissionLinked
	PermissionAdmin
	PermissionEveryone
)

func (c ChannelManage) PermissionLock(bit Restriction, personal bool) PermissionLock {
	// A media section can still change any children that are not inherited.
	if personal && c.Restrictions.Flags.Expanded()&bit == bit {
		return PermissionEveryone
	}
	if bit == RestrictPin || bit == RestrictInfo {
		if c.PublicName() != "" {
			return PermissionPublic
		}
		if c.Linked {
			return PermissionLinked
		}
	}
	var right AdminRights
	switch bit {
	case RestrictInvite:
		right = AdminAdd
	case RestrictPin:
		right = AdminPinPosts
	case RestrictTopics:
		right = AdminTopics
	case RestrictInfo:
		right = AdminInfo
	}
	if right != 0 && !c.Can(right) {
		return PermissionAdmin
	}
	return PermissionOpen
}

func (c ChannelManage) editablePermissions(personal bool) Restriction {
	flags := sendPermissions
	if personal {
		flags &^= c.Restrictions.Flags.Expanded()
	}
	for _, bit := range c.OtherPermissionRows() {
		if c.PermissionLock(bit, personal) == PermissionOpen {
			flags |= bit
		}
	}
	return flags
}

// EffectiveRestrictions are used for display only. Inherited restrictions
// must not turn into permanent individual exceptions when another switch moves.
func (c ChannelManage) EffectiveRestrictions(r GroupRestrictions, personal bool) Restriction {
	f := r.Flags.Expanded()
	if personal {
		f |= c.Restrictions.Flags.Expanded()
	}
	if c.PublicName() != "" {
		f |= RestrictPin | RestrictInfo
	}
	return f
}

// Do not introduce a personal link ban as a side effect of a text ban
// when previews are already disabled for the whole group.
func (c ChannelManage) editFlags(f Restriction, personal bool) Restriction {
	expanded := f.Expanded()
	if personal && c.Restrictions.Flags.Expanded()&RestrictLinks != 0 && f&RestrictLinks == 0 {
		expanded &^= RestrictLinks
	}
	return expanded
}

// SetPermission changes a row or the whole media section, including only
// editable children. Allowing previews enables the text they need.
func (c ChannelManage) SetPermission(r *GroupRestrictions, bit Restriction, allow, personal bool) {
	mask := c.editablePermissions(personal)
	bit &= mask
	if bit == 0 {
		return
	}
	before := c.editFlags(r.Flags, personal)
	f := before
	if allow {
		f &^= bit
		if bit&RestrictLinks != 0 {
			f &^= RestrictText
		}
	} else {
		f |= bit
	}
	r.Flags = before&^mask | f.Expanded()&mask
}

// MergePermissions keeps unknown and hidden flags, including topic rights
// outside forums. The store calls it with the current permissions.
func (c ChannelManage) MergePermissions(old, next GroupRestrictions, personal bool) (GroupRestrictions, bool) {
	mask := c.editablePermissions(personal)
	before, after := c.editFlags(old.Flags, personal), c.editFlags(next.Flags, personal)
	visible := sendPermissions | RestrictPin | RestrictInvite | RestrictInfo | RestrictRank
	if c.Forum {
		visible |= RestrictTopics
	}
	if (before^after)&visible&^mask != 0 {
		return old, false
	}
	if (before^after)&mask != 0 {
		old.Flags = before&^mask | after&mask
	}
	if personal {
		old.Until = next.Until
		if old.Flags == 0 {
			old.Until = 0
		}
	}
	return old, true
}

func AllowedPermissions(flags Restriction, rows []Restriction) int {
	n := 0
	for _, bit := range rows {
		if flags&bit == 0 {
			n++
		}
	}
	return n
}

func (c ChannelManage) PermissionCount() (allowed, total int) {
	rows := append([]Restriction{RestrictText}, MediaPermissionRows()...)
	rows = append(rows, c.OtherPermissionRows()...)
	return AllowedPermissions(c.EffectiveRestrictions(c.Restrictions, false), rows), len(rows)
}

func (c ChannelManage) CanEditPermissions() bool {
	return c.Kind == Supergroup && !c.Gigagroup && c.Can(AdminBlock)
}

func (c ChannelManage) HasSendRestrictions() bool {
	return c.SlowMode > 0 || c.Restrictions.Flags.Expanded()&sendPermissions != 0
}

func SlowModeValues() []int          { return []int{0, 5, 10, 30, 60, 300, 900, 3600} }
func ValidSlowMode(seconds int) bool { return slices.Contains(SlowModeValues(), seconds) }

const MaxRestrictionTerm = 366 * 24 * time.Hour

func ValidRestrictionDate(now, until time.Time) bool {
	d := until.Sub(now)
	return d >= 30*time.Second && d <= MaxRestrictionTerm
}
