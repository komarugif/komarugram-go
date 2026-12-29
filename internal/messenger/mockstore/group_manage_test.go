// SPDX-License-Identifier: Unlicense OR MIT

package mockstore

import (
	"testing"
	"time"

	"komarugram/internal/messenger/model"
)

func TestGroupManageIsolation(t *testing.T) {
	s := New(time.Unix(100000, 0), 0)
	ctx := t.Context()
	get := func(id int64) model.ChannelManage {
		m, err := s.ChannelManage(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	channel, group, forum := get(8), get(3), get(DemoForum)
	if !forum.Forum || group.Forum || !group.Group() || channel.Group() || s.CanManage(10) {
		t.Fatal("wrong demo kinds")
	}
	if _, err := s.EditInvite(ctx, 3, model.CreateInvite, model.ChannelInvite{Title: "team"}); err != nil {
		t.Fatal(err)
	}
	if err := s.JoinRequest(ctx, 3, 580, true); err != nil {
		t.Fatal(err)
	}
	if err := s.SetAllowedReactions(ctx, 3, model.AllowedReactions{}); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveChannel(ctx, 3, model.ChannelTitle, model.ChannelManage{Title: "New title"}); err != nil {
		t.Fatal(err)
	}
	if got := get(3); got.Title != "New title" || got.Reactions.Enabled || got.Members != group.Members+1 || got.Links != group.Links+1 || got.Requests != 1 {
		t.Fatal(got)
	}
	for id, before := range map[int64]model.ChannelManage{8: channel, DemoForum: forum} {
		after := get(id)
		if after.Title != before.Title || !after.Reactions.Enabled || after.Links != before.Links || after.Members != before.Members || after.Requests != before.Requests {
			t.Fatal(id, "another chat changed")
		}
		requests, err := s.Importers(ctx, id, "", true, "", model.ChannelPerson{})
		if err != nil || len(requests.People) != 2 {
			t.Fatal(id, err)
		}
		links, err := s.Invites(ctx, id, 0, false, model.ChannelInvite{})
		if err != nil || len(links.Links) != before.Links {
			t.Fatal(id, err)
		}
	}
}
