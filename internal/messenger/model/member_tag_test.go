// SPDX-License-Identifier: Unlicense OR MIT

package model

import "testing"

func TestMemberTag(t *testing.T) {
	for in, want := range map[string]string{
		"👩‍💻Проект 2🇬🇧": "Проект 2", "1️⃣A❤️B": "AB", "12345678901234567": "1234567890123456", "": "", "A\nB": "AB",
	} {
		if got := FilterMemberTag(in); got != want {
			t.Errorf("%q => %q, want %q", in, got, want)
		}
	}
	for _, kind := range []ManagedKind{BasicGroup, Supergroup} {
		c := ChannelManage{Kind: kind, Admin: true, Rights: AdminRanks}
		a := ChannelPerson{Chat: Chat{ID: 2, Kind: KindUser}, Member: true}
		if !c.CanEditTag(a) {
			t.Fatal("ordinary member")
		}
		a.Admin = true
		if c.CanEditTag(a) {
			t.Fatal("protected admin")
		}
		a.CanEdit = true
		if !c.CanEditTag(a) {
			t.Fatal("editable admin")
		}
		a.Owner = true
		if c.CanEditTag(a) {
			t.Fatal("other owner")
		}
		a.Self = true
		if !c.CanEditTag(a) {
			t.Fatal("self")
		}
		a.Admin, a.Owner, a.Self = false, false, false
		c.Admin, c.Rights = false, 0
		if c.CanEditTag(a) {
			t.Fatal("missing rights")
		}
		a.Self = true
		if !c.CanEditTag(a) {
			t.Fatal("own tag")
		}
		c.Restrictions.Flags = RestrictRank
		if c.CanEditTag(a) {
			t.Fatal("blocked by default")
		}
		c.Unrestricted = true
		if !c.CanEditTag(a) {
			t.Fatal("lifted restriction")
		}
		c.TagBlocked = true
		if c.CanEditTag(a) {
			t.Fatal("personal restriction")
		}
		c.Creator = true
		a.Member = false
		if c.CanEditTag(a) {
			t.Fatal("former member")
		}
		a.Member = true
		c.Kind = Broadcast
		if c.CanEditTag(a) {
			t.Fatal("channel")
		}
	}
}
