// SPDX-License-Identifier: Unlicense OR MIT

package model

import (
	"slices"
	"testing"
	"time"
)

func TestBoostCountersShown(t *testing.T) {
	for name, c := range map[string]struct{ got, want BoostCounters }{
		"on the way":       {BoostCounters{Level: 2, Boosts: 7, This: 5, Next: 9}, BoostCounters{Level: 2, Boosts: 7, This: 5, Next: 9}},
		"level just given": {BoostCounters{Level: 2, Boosts: 5, This: 5, Next: 9, Mine: 1}, BoostCounters{Level: 1, Boosts: 5, Next: 5, Mine: 1}},
		"level of others":  {BoostCounters{Level: 2, Boosts: 5, This: 5, Next: 9}, BoostCounters{Level: 2, Boosts: 5, This: 5, Next: 9}},
		"top":              {BoostCounters{Level: 99, Boosts: 800, This: 700}, BoostCounters{Level: 98, Boosts: 800, Next: 800}},
		"nothing yet":      {BoostCounters{Next: 1}, BoostCounters{Next: 1}},
	} {
		if got := c.got.Shown(); got != c.want {
			t.Errorf("%s: %+v, want %+v", name, got, c.want)
		}
	}
}

func TestBoostFeatures(t *testing.T) {
	channel := BoostFeatures{BoostLevels: DefaultBoostLevels(false), LinkStyles: map[int]int{1: 7, 2: 3}, ProfileColors: map[int]int{5: 8}, Wallpapers: 8}
	if got := channel.Levels(8); !slices.Equal(got, []int{8, 9, 10, 20}) {
		t.Error("levels", got)
	}
	if got := channel.Levels(21); len(got) != 0 {
		t.Error("levels over the last", got)
	}
	// Opened at a level of the middle, it counts what the ones before gave.
	want := []BoostPerk{{BoostLinkStyles, 10}, {BoostReactions, 3}, {BoostStories, 3}, {BoostTranslation, 0}}
	if got := channel.At(3); !slices.Equal(got, want) {
		t.Error("channel", got)
	}
	group := BoostFeatures{Group: true, BoostLevels: DefaultBoostLevels(true), LinkStyles: map[int]int{1: 7}}
	if got := group.At(4); !slices.Equal(got, []BoostPerk{{BoostStories, 4}, {BoostEmojiPack, 0}}) {
		t.Error("group", got)
	}
}

func TestSortBoostSlots(t *testing.T) {
	now := time.Unix(1000, 0)
	slots := []BoostSlot{{ID: 1, Cooldown: now.Add(time.Hour)}, {ID: 2}, {ID: 3, Cooldown: now.Add(time.Minute)}, {ID: 4, Cooldown: now.Add(-time.Hour)}}
	SortBoostSlots(slots, now)
	var ids []int
	for _, s := range slots {
		ids = append(ids, s.ID)
	}
	if !slices.Equal(ids, []int{2, 4, 3, 1}) {
		t.Error(ids)
	}
}
