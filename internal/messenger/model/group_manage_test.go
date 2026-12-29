// SPDX-License-Identifier: Unlicense OR MIT

package model

import "testing"

func TestGroupManageEditRights(t *testing.T) {
	for _, kind := range []ManagedKind{Broadcast, Supergroup} {
		for _, role := range []ChannelManage{{Creator: true}, {ChangeInfo: true}, {Rights: AdminInfo}, {Rights: AdminAdd}, {Rights: AdminBlock}, {}} {
			role.Kind = kind
			owner, info := role.Creator, role.Creator || role.Rights&AdminInfo != 0
			fields := info || role.Group() && role.ChangeInfo
			policy := map[ChannelEdit]bool{
				ChannelClean: false, ChannelDeactivate: owner, ChannelToggleName: owner, ChannelOrder: owner, ChannelUsername: owner, ChannelJoin: owner, ChannelProtect: owner,
				ChannelTitle: fields, ChannelAbout: fields, ChannelLink: info && !role.Group(), ChannelDirect: info && !role.Group(), ChannelSignatures: info && !role.Group(), ChannelTranslation: info && !role.Group(),
			}
			for k := ChannelClean; k <= ChannelSignatures; k++ {
				if want, ok := policy[k]; !ok || role.CanEdit(k) != want {
					t.Errorf("%v: edit %v with rights %v, want %v", kind, k, role.Rights, want)
				}
			}
			if role.CanEdit(999) {
				t.Fatal("unknown edit")
			}
		}
	}
}

func TestGroupManageHiddenRights(t *testing.T) {
	c := ChannelManage{Kind: Supergroup, Rights: AdminGrant | AdminPinPosts}
	p := ChannelPerson{Rights: AdminTopics | AdminLinked | AdminRanks}
	if got := c.AdminGrantFor(p, AdminPinPosts|AdminAnonymous); got != p.Rights|AdminPinPosts|AdminOther {
		t.Fatal(got)
	}
	c.Creator = true
	if c.AdminGrantFor(p, 0) != AdminTopics|AdminLinked|AdminOther {
		t.Fatal("a hidden topic right was cleared")
	}
	c.Forum = true
	if c.AdminGrantFor(p, 0) != AdminLinked|AdminOther {
		t.Fatal("a visible topic right was kept")
	}
}

func TestGroupManageQueue(t *testing.T) {
	a := ChannelManage{Kind: Supergroup}
	b := a
	b.Title, b.About, b.Username, b.NoForwards, b.JoinRequest = "title", "about", "public", true, true
	for _, k := range []ChannelEdit{ChannelUsername, ChannelTitle, ChannelAbout, ChannelProtect, ChannelJoin, ChannelClean} {
		if a.NextEdit(b) != k {
			t.Fatal(a.NextEdit(b), k)
		}
		a.Accept(k, b)
	}
}
