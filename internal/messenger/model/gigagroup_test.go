// SPDX-License-Identifier: Unlicense OR MIT

package model

import "testing"

func TestGigagroupOffer(t *testing.T) {
	g := ChannelManage{Kind: Supergroup, Creator: true, Members: 198999, Limits: DefaultChannelLimits()}
	if g.CanConvertToGigagroup() {
		t.Fatal("too early")
	}
	g.Members++
	if !g.CanConvertToGigagroup() {
		t.Fatal("owner at threshold")
	}
	g.Limits.MegagroupMax = 300000
	if g.CanConvertToGigagroup() {
		t.Fatal("ignored server configuration")
	}
	g.SuggestGigagroup = true
	if !g.CanConvertToGigagroup() {
		t.Fatal("ignored server suggestion")
	}
	for _, kind := range []ManagedKind{BasicGroup, Broadcast} {
		g.Kind = kind
		if g.CanConvertToGigagroup() {
			t.Fatal(kind)
		}
	}
	g.Kind = Supergroup
	g.Creator, g.Admin, g.Rights = false, true, AdminVisible
	if g.CanConvertToGigagroup() {
		t.Fatal("non-owner")
	}
	g.Creator, g.Gigagroup = true, true
	if g.CanConvertToGigagroup() || g.CanAddMembers() || g.CanList(Invite) || g.CanEditPermissions() || g.ShowsForum() || g.CanList(Exceptions) {
		t.Fatal("unavailable actions in broadcast group")
	}
	g.CanViewMembers = true
	if !g.CanList(Blacklist) || !g.CanList(Subscribers) || !g.Can(AdminAdd) {
		t.Fatal("lost moderation or links")
	}
}
