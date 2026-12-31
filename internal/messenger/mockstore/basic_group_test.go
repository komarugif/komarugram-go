// SPDX-License-Identifier: Unlicense OR MIT

package mockstore

import (
	"slices"
	"testing"
	"time"

	"komarugram/internal/messenger/model"
)

func TestBasicGroupDemo(t *testing.T) {
	ctx, s := t.Context(), New(time.Now(), 0)
	const old = DemoBasicGroup
	b, err := s.ChannelManage(ctx, old)
	if err != nil || b.Kind != model.BasicGroup || !b.HiddenHistory || b.BoostsToLift != 0 {
		t.Fatal(b, err)
	}
	list, err := s.People(ctx, old, model.Subscribers, "", 0)
	if err != nil || list.More || len(list.People) != b.Members {
		t.Fatal(len(list.People), b.Members, err)
	}
	a := list.People[2]
	if err = s.ChangePerson(ctx, old, a, model.GrantAdmin, model.AdminAdd); err == nil {
		t.Fatal("partial grant in basic group")
	}
	if err = s.ChangePerson(ctx, old, a, model.GrantAdmin, model.BasicAdminRights); err != nil {
		t.Fatal(err)
	}
	if err = s.SaveChannel(ctx, old, model.ChannelHistory, b); err == nil {
		t.Fatal("changed history without migration")
	}
	for i, c := range s.chats {
		if c.ID == old {
			s.chats[i].Draft = &model.Draft{Text: "test", ReplyTo: 15}
			s.chats[i].Muted = true
		}
	}
	next, err := s.MigrateGroup(ctx, old)
	if err != nil || next != DemoUpgradedGroup || s.CanManage(old) || !s.CanManage(next) || s.MigratedGroup(old) != next {
		t.Fatal(next, err)
	}
	if len(s.PinnedMessages(next)) != 0 || s.demoMessages(next) != 0 || s.demoMessages(old) == 0 {
		t.Fatal("histories or pins leaked between groups")
	}
	rows := s.Chats()
	i := slices.IndexFunc(rows, func(c model.Chat) bool { return c.ID == next })
	if i < 0 || !rows[i].Muted || rows[i].Draft == nil || rows[i].Draft.ReplyTo != 0 || rows[i].Draft.Text != "test" || slices.ContainsFunc(rows, func(c model.Chat) bool { return c.ID == old }) {
		t.Fatal("wrong dialog")
	}
	after, err := s.ChannelManage(ctx, next)
	if err != nil || after.Kind != model.Supergroup || after.Admins != b.Admins+1 || !after.HiddenHistory {
		t.Fatal(after, err)
	}
	person, err := s.ChannelPerson(ctx, next, a.Chat)
	if err != nil || !person.Admin || person.Rights != model.BasicAdminRights {
		t.Fatal(person, err)
	}
	if again, err := s.MigrateGroup(ctx, old); err != nil || again != next {
		t.Fatal(again, err)
	}
}
