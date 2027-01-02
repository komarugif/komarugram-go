// SPDX-License-Identifier: Unlicense OR MIT

package model

import "testing"

func TestGroupManageEditRights(t *testing.T) {
	for _, kind := range []ManagedKind{Broadcast, Supergroup} {
		for _, role := range []ChannelManage{{Creator: true}, {ChangeInfo: true}, {Rights: AdminInfo}, {Rights: AdminAdd}, {Rights: AdminBlock}, {}} {
			role.Kind = kind
			role.PaidMessagesAvailable = true
			owner, info := role.Creator, role.Creator || role.Rights&AdminInfo != 0
			fields := info || role.Group() && role.ChangeInfo
			permissions := role.Group() && (owner || role.Rights&AdminBlock != 0)
			policy := map[ChannelEdit]bool{
				ChannelHistory: permissions, ChannelForum: role.Group() && owner, ChannelJoinToSend: false,
				ChannelPermissions: permissions, ChannelSlowMode: permissions, ChannelBoosts: permissions, ChannelGroupPrice: permissions,
				ChannelMigrate: false, ChannelClean: false, ChannelDeactivate: owner, ChannelToggleName: owner, ChannelOrder: owner, ChannelUsername: owner, ChannelJoin: owner, ChannelProtect: owner,
				ChannelTitle: fields, ChannelAbout: fields, ChannelLink: info && !role.Group(), ChannelDirect: info && !role.Group(), ChannelSignatures: info && !role.Group(), ChannelTranslation: info && !role.Group(),
			}
			for k := ChannelClean; k <= ChannelMigrate; k++ {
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
	c := ChannelManage{Kind: Supergroup, Rights: AdminGrant | AdminPinPosts, Restrictions: GroupRestrictions{Flags: RestrictInfo | RestrictPin}}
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

func TestGroupManagePeopleAccess(t *testing.T) {
	b := ChannelManage{Kind: Supergroup, Admin: true, CanViewMembers: true,
		Limits: DefaultChannelLimits(), Members: 100,
		Restrictions: GroupRestrictions{Flags: RestrictInvite},
	}
	for right := AdminInfo; right <= AdminOther; right <<= 1 {
		b.Rights = right
		if b.CanList(Invite) != (right == AdminAdd) || b.CanList(Promote) != (right == AdminGrant) ||
			!b.CanList(Administrators) || !b.CanList(Subscribers) ||
			!b.ShowsGroupOption(AggressiveAntiSpam) || b.CanSetGroupOption(AggressiveAntiSpam, true) != (right == AdminDeletePosts) ||
			b.ShowsGroupOption(HideMembers) != (right == AdminBlock) {
			t.Fatalf("wrong access with admin right %v", right)
		}
	}
	b.Creator, b.Members = true, 99
	if b.ShowsGroupOption(HideMembers) || b.CanSetGroupOption(AggressiveAntiSpam, true) {
		t.Fatal("enabled below the minimum")
	}
	b.AntiSpam = true
	if !b.CanSetGroupOption(AggressiveAntiSpam, false) {
		t.Fatal("cannot turn off an existing filter")
	}
	b.Members = 100
	b.MembersHidden = true
	if !b.CanList(Subscribers) || !b.CanSetGroupOption(HideMembers, false) {
		t.Fatal("owner cannot see the hidden list")
	}
	b.Admin, b.Creator, b.Rights, b.ChangeInfo = false, false, 0, true
	if b.CanList(Subscribers) || !b.CanList(Administrators) || b.ShowsGroupOption(AggressiveAntiSpam) || b.ShowsGroupOption(HideMembers) {
		t.Fatal("member sees hidden members or admin options")
	}
	b.MembersHidden, b.Restrictions.Flags = false, 0
	if !b.CanList(Subscribers) || !b.CanAddMembers() || b.Can(AdminAdd) {
		t.Fatal("direct invitations and links are distinct")
	}
	b.InviteBlocked = true
	if b.CanAddMembers() || b.Allows(ChannelPerson{Chat: Chat{Kind: KindUser}}, InviteSubscriber) {
		t.Fatal("ignored personal restriction")
	}
	b.Kind, b.Creator = Broadcast, true
	if b.ShowsGroupOption(HideMembers) || b.CanSetGroupOption(AggressiveAntiSpam, true) {
		t.Fatal("group settings in a channel")
	}
}

func TestGroupManageAdminDefaults(t *testing.T) {
	b := ChannelManage{Kind: Supergroup, Creator: true}
	user := ChannelPerson{Chat: Chat{Kind: KindUser}, Member: true}
	defaults := AdminInfo | AdminWelcome | AdminDeletePosts | AdminBlock | AdminAdd | AdminPinPosts |
		AdminPostStories | AdminEditStories | AdminDeleteStories | AdminCalls | AdminRanks
	if b.InitialAdminRights(user) != defaults || b.SharedAdminRights() != AdminPinPosts|AdminInfo {
		t.Fatal("wrong defaults in a private group")
	}
	b.Forum = true
	if b.InitialAdminRights(user) != defaults|AdminTopics || b.AdminGrantFor(user, 0) != AdminInfo|AdminPinPosts|AdminOther {
		t.Fatal("missing topic permission or unlocked shared rights")
	}
	b.Restrictions.Flags = RestrictPin | RestrictInfo
	if b.SharedAdminRights() != 0 || b.AdminGrantFor(user, 0) != AdminOther {
		t.Fatal("group permissions locked an editable right")
	}
	b.Creator, b.Rights = false, AdminGrant|AdminPinPosts
	if b.InitialAdminRights(user) != AdminPinPosts {
		t.Fatal("offered rights the caller does not have")
	}
	b.Restrictions.Flags |= RestrictInvite
	user.Member = false
	if b.Allows(user, GrantAdmin) {
		t.Fatal("promoting a non-member without invitation rights")
	}
}

func TestGroupDiscussionAccess(t *testing.T) {
	g := ChannelManage{Kind: Supergroup, Admin: true, Linked: true, Limits: DefaultChannelLimits(), Members: 250}
	for r := AdminInfo; r <= AdminOther; r <<= 1 {
		g.Rights = r
		if g.CanEdit(ChannelLink) != (r == AdminPinPosts) || g.CanEdit(ChannelHistory) || g.ShowsForum() || g.CanEdit(ChannelJoinToSend) {
			t.Fatal("linked group", r)
		}
	}
	g.HiddenHistory = true
	g.Rights = AdminPinPosts
	if g.CanEdit(ChannelLink) {
		t.Fatal("pinning alone cannot unlink with hidden history")
	}
	g.Rights |= AdminBlock
	if !g.CanEdit(ChannelLink) {
		t.Fatal("pinning and ban rights cannot unlink")
	}
	g.Username = "public"
	if g.CanEdit(ChannelLink) {
		t.Fatal("a public group's history needs the right to change its username")
	}
	g.Creator, g.CanSetUsername = true, true
	if !g.CanEdit(ChannelLink) || !g.CanEdit(ChannelJoinToSend) || g.CanEdit(ChannelJoin) || g.CanEdit(ChannelForum) || !g.ShowsForum() {
		t.Fatal("owner of linked group")
	}
	g.JoinToSend = true
	if !g.CanEdit(ChannelJoin) || !g.CanApprove(false) || !g.CanApprove(true) {
		t.Fatal("approval with membership required")
	}
	g.Linked = false
	if g.CanEdit(ChannelHistory) || g.CanEdit(ChannelLink) || g.CanEdit(ChannelJoinToSend) {
		t.Fatal("public group without a discussion")
	}
	g.Username, g.HasGeo = "", true
	if g.CanEdit(ChannelHistory) {
		t.Fatal("location group has visible history")
	}
	g.HasGeo = false
	g.Members = g.Limits.ForumMin - 1
	if g.CanEdit(ChannelForum) || !g.CanEdit(ChannelHistory) {
		t.Fatal("small group")
	}
	g.Members++
	if !g.CanEdit(ChannelForum) {
		t.Fatal("minimum is inclusive")
	}
	g.Members, g.Forum = 1, true
	if !g.CanEdit(ChannelForum) || g.CanEdit(ChannelHistory) {
		t.Fatal("can turn off topics after losing members")
	}
	g.Gigagroup = true
	if g.ShowsForum() || g.CanEdit(ChannelForum) {
		t.Fatal("gigagroup")
	}
}

func TestGroupDiscussionQueue(t *testing.T) {
	check := func(a, b ChannelManage, steps ...ChannelEdit) {
		t.Helper()
		for _, want := range append(steps, ChannelClean) {
			if got := a.NextEdit(b); got != want {
				t.Fatalf("got %d, want %d", got, want)
			}
			a.Accept(want, b)
		}
	}
	a := ChannelManage{Kind: Supergroup, Creator: true, HiddenHistory: true}
	b := a
	b.About, b.Forum, b.NoForwards = "new", true, true
	check(a, b, ChannelAbout, ChannelHistory, ChannelForum, ChannelProtect)
	b.Forum = false
	check(a, b, ChannelAbout, ChannelProtect)
	// Disabling topics must succeed before Telegram can hide history.
	a.HiddenHistory, a.Forum = false, true
	check(a, b, ChannelAbout, ChannelForum, ChannelHistory, ChannelProtect)
	a.Forum, a.Linked, a.Discussion.Chat.ID = false, true, 55
	b = a
	b.JoinToSend, b.JoinRequest, b.NoForwards = true, true, true
	check(a, b, ChannelProtect, ChannelJoinToSend, ChannelJoin)
	b.Linked, b.Discussion, b.Forum = false, DiscussionGroup{}, true
	check(a, b, ChannelLink, ChannelForum, ChannelProtect, ChannelJoin)
}
