// SPDX-License-Identifier: Unlicense OR MIT

package model

import (
	"bytes"
	"encoding/json"
	"testing"
	"time"
)

func TestScheduleInOutgoingRequests(t *testing.T) {
	at := time.Unix(1_900_000_000, 0).UTC()
	for _, schedule := range []Schedule{{}, {At: at}, {At: at, Repeat: 24 * time.Hour}, {WhenOnline: true}} {
		m := OutgoingMessage{RandomID: 1, Text: "later", Schedule: schedule}
		if err := m.Validate(); err != nil {
			t.Fatal(err)
		}
		type pair struct {
			Send    OutgoingMessage
			Forward ForwardOptions
		}
		b, err := json.Marshal(pair{m, ForwardOptions{Schedule: schedule}})
		if err != nil {
			t.Fatal(err)
		}
		if schedule.IsZero() && bytes.Contains(b, []byte("Schedule")) {
			t.Fatalf("ordinary requests changed: %s", b)
		}
		var got pair
		if err := json.Unmarshal(b, &got); err != nil || got.Send.Schedule != schedule || got.Forward.Schedule != schedule {
			t.Fatalf("schedule lost: %s, %v", b, err)
		}
	}
}

func TestScheduleRejectsConflictingChoices(t *testing.T) {
	at := time.Unix(1_900_000_000, 0)
	for _, s := range []Schedule{
		{At: at, WhenOnline: true}, {WhenOnline: true, Repeat: time.Hour},
		{Repeat: 24 * time.Hour}, {At: at, Repeat: -time.Second},
		{At: at, Repeat: time.Millisecond}, {At: time.Unix(0x7ffffffe, 0)},
	} {
		if s.Validate(1) == nil {
			t.Fatalf("accepted %+v", s)
		}
	}
	repeat := Schedule{At: at, Repeat: 24 * time.Hour}
	for _, m := range []OutgoingMessage{
		{RandomID: 1, Schedule: repeat, Files: &OutgoingFiles{Paths: []string{"a", "b"}, Group: true}},
		{RandomID: 1, Schedule: repeat, Inline: &InlineChoice{ResultID: "one"}},
	} {
		if m.Validate() == nil {
			t.Fatalf("accepted repeat for %+v", m)
		}
	}
}
