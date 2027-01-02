// SPDX-License-Identifier: Unlicense OR MIT

package mockstore

import (
	"testing"
	"time"

	"komarugram/internal/messenger/model"
)

func TestGigagroupDemo(t *testing.T) {
	s := New(time.Now(), 0)
	s.AddGigagroups()
	ctx := t.Context()
	before, err := s.ChannelManage(ctx, DemoLargeGroup)
	if err != nil || !before.CanConvertToGigagroup() || !before.CanAddMembers() {
		t.Fatal("missing offer", err)
	}
	for range 2 {
		if err := s.ConvertToGigagroup(ctx, DemoLargeGroup); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []int64{DemoLargeGroup, DemoGigaAdmin, DemoGigaMember} {
		r, err := s.GroupRoster(ctx, id)
		if err != nil || !r.Group.Gigagroup || r.Group.CanAddMembers() || r.Group.CanEditPermissions() || r.Self.Owner != (id == DemoLargeGroup) || r.Self.Admin != (id != DemoGigaMember) {
			t.Fatal(id, err, r.Self)
		}
		if id != DemoLargeGroup && s.ConvertToGigagroup(ctx, id) == nil {
			t.Fatal("non-owner")
		}
		if _, err := s.People(ctx, id, model.Invite, "", 0); err == nil {
			t.Fatal("direct invitations")
		}
		if err := s.Send(ctx, id, model.OutgoingMessage{RandomID: id, Text: "news"}); (err == nil) != (id != DemoGigaMember) {
			t.Fatal(id, err)
		}
	}
}
