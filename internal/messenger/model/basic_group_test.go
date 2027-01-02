// SPDX-License-Identifier: Unlicense OR MIT

package model

import "testing"

func TestBasicGroupQueue(t *testing.T) {
	a := ChannelManage{Kind: BasicGroup, Creator: true, HiddenHistory: true}
	p := ChannelPerson{Chat: Chat{Kind: KindUser}, Member: true}
	if a.InitialAdminRights(p) != BasicAdminRights || a.AdminGrantFor(p, a.InitialAdminRights(p)) != BasicAdminRights {
		t.Fatal("default promotion would convert")
	}
	for _, change := range []func(*ChannelManage){
		func(b *ChannelManage) { b.Username = "public" },
		func(b *ChannelManage) { b.Forum = true },
		func(b *ChannelManage) { b.HiddenHistory = false },
		func(b *ChannelManage) { b.SlowMode = 10 },
		func(b *ChannelManage) { b.BoostsToLift = 1 },
		func(b *ChannelManage) { b.JoinRequest = true },
	} {
		b := a
		b.Title = "other"
		change(&b)
		if step := a.NextEdit(b); step != ChannelMigrate {
			t.Fatalf("first step %d", step)
		}
	}
	b := a
	b.Title, b.About, b.NoForwards = "name", "about", true
	b.Restrictions.Flags = RestrictPolls
	for _, want := range []ChannelEdit{ChannelTitle, ChannelAbout, ChannelPermissions, ChannelProtect, ChannelClean} {
		if k := a.NextEdit(b); k != want {
			t.Fatalf("step %d, want %d", k, want)
		}
		a.Accept(want, b)
	}
	for k := ChannelClean; k <= ChannelMigrate; k++ {
		want := k == ChannelMigrate || k == ChannelTitle || k == ChannelAbout || k == ChannelProtect || k == ChannelPermissions
		if a.CanEdit(k) != want {
			t.Fatal(k)
		}
	}
	a.Creator = false
	a.Rights = AdminBlock
	if !a.CanEditPermissions() || a.CanRestrict(p) || a.CanEdit(ChannelMigrate) || !a.Allows(p, BanSubscriber) || a.Allows(p, GrantAdmin) {
		t.Fatal("ordinary admin")
	}
}
