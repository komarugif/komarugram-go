// SPDX-License-Identifier: Unlicense OR MIT

package model

import (
	"slices"
	"testing"
	"time"
)

func TestCallOrder(t *testing.T) {
	now := time.Unix(100000, 0)
	at := func(ago time.Duration) time.Time { return now.Add(-ago) }
	member := func(id int64, joined time.Duration, change func(*CallMember)) CallMember {
		m := CallMember{Chat: Chat{ID: id}, Joined: at(joined), CanUnmute: true}
		if change != nil {
			change(&m)
		}
		return m
	}
	c := GroupCall{Members: []CallMember{
		member(1, time.Hour, nil),
		member(2, time.Minute, nil),
		member(3, 2*time.Hour, func(m *CallMember) { m.Active = at(2 * time.Second) }),
		member(4, 2*time.Hour, func(m *CallMember) { m.Active = at(10 * time.Minute) }),
		member(5, 3*time.Hour, func(m *CallMember) { m.Muted, m.CanUnmute, m.Hand = true, false, 5 }),
		member(6, 3*time.Hour, func(m *CallMember) { m.Muted, m.CanUnmute, m.Hand = true, false, 9 }),
	}}
	order := func() (ids []int64) {
		for _, m := range c.CallOrder(now) {
			ids = append(ids, m.Chat.ID)
		}
		return ids
	}
	if got := order(); !slices.Equal(got, []int64{3, 4, 2, 1, 5, 6}) {
		t.Error("a member sees", got)
	}
	c.CanManage, c.OldestFirst = true, true
	if got := order(); !slices.Equal(got, []int64{6, 5, 3, 4, 1, 2}) {
		t.Error("an admin sees", got)
	}
}

func TestCallMemberState(t *testing.T) {
	now := time.Unix(100000, 0)
	for name, c := range map[string]struct {
		m    CallMember
		want CallMemberState
	}{
		"listens":              {CallMember{Muted: true, CanUnmute: true}, CallListening},
		"speaks":               {CallMember{CanUnmute: true, Active: now.Add(-5 * time.Second)}, CallSpeaking},
		"spoke":                {CallMember{CanUnmute: true, Active: now.Add(-6 * time.Second)}, CallListening},
		"silenced as it spoke": {CallMember{Muted: true, Active: now}, CallSilenced},
		"asks":                 {CallMember{Muted: true, Hand: 1}, CallHand},
		"not heard here":       {CallMember{CanUnmute: true, MutedHere: true, Active: now}, CallMutedHere},
	} {
		if got := c.m.State(now); got != c.want {
			t.Errorf("%s: %d, want %d", name, got, c.want)
		}
	}
}
