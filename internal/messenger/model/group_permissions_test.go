// SPDX-License-Identifier: Unlicense OR MIT

package model

import (
	"testing"
	"time"
)

func TestGroupPermissions(t *testing.T) {
	c := ChannelManage{Kind: Supergroup, Creator: true}
	for _, forum := range []bool{false, true} {
		c.Forum = forum
		n, total := c.PermissionCount()
		if n != total || total != map[bool]int{false: 15, true: 16}[forum] {
			t.Fatal(n, total)
		}
	}
	r := GroupRestrictions{Flags: RestrictLinked | 1<<31, Until: 777}
	start := r
	c.SetPermission(&r, RestrictText, false, false)
	if r.Flags != start.Flags|RestrictText|RestrictLinks {
		t.Fatal(r)
	}
	c.SetPermission(&r, RestrictLinks, true, false)
	if r != start {
		t.Fatal(r)
	}
	c.SetPermission(&r, RestrictStickers, false, false)
	if r.Flags&StickerPermissions != StickerPermissions {
		t.Fatal(r)
	}
	c.SetPermission(&r, StickerPermissions, true, false)
	if r != start {
		t.Fatal(r)
	}
	r.Flags = RestrictMessages
	c.SetPermission(&r, RestrictPhotos, true, false)
	if r.Flags != sendPermissions&^(RestrictPhotos|RestrictReactions) {
		t.Fatal(r)
	}
	r.Flags = RestrictMedia
	c.SetPermission(&r, RestrictMusic, true, false)
	if r.Flags != filePermissions&^RestrictMusic {
		t.Fatal(r)
	}
	c.Restrictions.Flags = RestrictLinks
	r.Flags = 0
	c.SetPermission(&r, RestrictText, false, true)
	if out, ok := c.MergePermissions(GroupRestrictions{}, r, true); !ok || out.Flags != RestrictText {
		t.Fatal("inherited link ban copied to member", out)
	}
	c.Restrictions.Flags = RestrictText | RestrictMusic
	r.Flags = RestrictPhotos
	c.SetPermission(&r, MediaPermissions, true, true)
	if r.Flags != 0 || c.EffectiveRestrictions(r, true) != RestrictText|RestrictLinks|RestrictMusic {
		t.Fatal(r)
	}
	c.SetPermission(&r, MediaPermissions, false, true)
	if r.Flags != MediaPermissions&^(RestrictLinks|RestrictMusic) {
		t.Fatal(r)
	}
}

func TestGroupPermissionLocks(t *testing.T) {
	c := ChannelManage{Kind: Supergroup, Forum: true, Rights: AdminBlock}
	for _, bit := range []Restriction{RestrictInfo, RestrictPin, RestrictInvite, RestrictTopics} {
		if c.PermissionLock(bit, false) != PermissionAdmin {
			t.Fatal(bit)
		}
		r := GroupRestrictions{}
		c.SetPermission(&r, bit, false, false)
		if r.Flags != 0 {
			t.Fatal("locked bit changed", bit)
		}
		if _, ok := c.MergePermissions(r, GroupRestrictions{Flags: bit}, false); ok {
			t.Fatal("forged edit", bit)
		}
	}
	c.Creator = true
	for _, bit := range []Restriction{RestrictInfo, RestrictPin} {
		c.Linked, c.Username = true, ""
		if c.PermissionLock(bit, false) != PermissionLinked {
			t.Fatal(bit)
		}
		c.Username = "public"
		if c.PermissionLock(bit, false) != PermissionPublic || c.EffectiveRestrictions(c.Restrictions, false)&bit == 0 {
			t.Fatal(bit)
		}
	}
	c.Forum = false
	old := GroupRestrictions{Flags: RestrictTopics | RestrictLinked | 1<<31, Until: 999}
	r, ok := c.MergePermissions(old, GroupRestrictions{Flags: RestrictVideos}, false)
	if !ok || r.Until != old.Until || r.Flags != old.Flags|RestrictVideos {
		t.Fatal(r)
	}
	c.Restrictions.Flags = RestrictVoice
	if c.PermissionLock(RestrictVoice, true) != PermissionEveryone {
		t.Fatal("member overrode defaults")
	}
	if c.HasSendRestrictions() == false {
		t.Fatal("no boost option")
	}
	c.Gigagroup = true
	if c.CanEditPermissions() {
		t.Fatal("gigagroup")
	}
}

func TestGroupPermissionQueue(t *testing.T) {
	a := ChannelManage{Kind: Supergroup, Creator: true, SlowMode: 47, BoostsToLift: 3, PaidMessagesAvailable: true}
	b := a
	b.Restrictions.Flags = RestrictVoice
	for _, k := range []ChannelEdit{ChannelPermissions, ChannelClean} {
		if a.NextEdit(b) != k {
			t.Fatal(a.NextEdit(b))
		}
		a.Accept(k, b)
	}
	if a.SlowMode != 47 {
		t.Fatal("unknown interval lost")
	}
	b.SlowMode, b.BoostsToLift, b.Restrictions.Flags = 0, 0, 0
	b.StarsPerMessage = 117
	for _, k := range []ChannelEdit{ChannelPermissions, ChannelSlowMode, ChannelBoosts, ChannelGroupPrice, ChannelClean} {
		if a.NextEdit(b) != k {
			t.Fatal(a.NextEdit(b), k)
		}
		a.Accept(k, b)
	}
	if a.HasSendRestrictions() {
		t.Fatal("boost exemption should be hidden")
	}
	now := time.Unix(1000000000, 0)
	for _, d := range []time.Duration{29 * time.Second, 30 * time.Second, 24 * time.Hour, 366 * 24 * time.Hour, 366*24*time.Hour + time.Second} {
		if ValidRestrictionDate(now, now.Add(d)) != (d >= 30*time.Second && d <= 366*24*time.Hour) {
			t.Fatal(d)
		}
	}
}
