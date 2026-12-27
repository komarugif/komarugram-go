// SPDX-License-Identifier: Unlicense OR MIT

package model

import (
	"context"
	"slices"
	"time"
)

// BoostStore reads and gives the boosts of channels and supergroups.
type BoostStore interface {
	// BoostOffered tells whether the account may boost chat, BoostsAvailable
	// whether it may see who did.
	BoostOffered(chat int64) bool
	BoostsAvailable(chat int64) bool
	BoostStatus(ctx context.Context, chat int64) (BoostStatus, error)
	BoostFeatures(ctx context.Context, chat int64) (BoostFeatures, error)
	// MyBoosts sorts the account's boosts by what they are to chat.
	MyBoosts(ctx context.Context, chat int64) (MyBoosts, error)
	// ApplyBoosts gives chat the boosts of slots, wherever they were.
	ApplyBoosts(ctx context.Context, chat int64, slots []int) error
	// Boosters is a page of who boosts chat, of the gifted boosts alone with
	// gifts; offset is the Next of the page before, "" for the first.
	Boosters(ctx context.Context, chat int64, gifts bool, offset string) (BoostPage, error)
	// BoostTarget is the chat whose boosts chat has: a topic's and a post's
	// comments are their group's. It is zero for one not known.
	BoostTarget(chat int64) Chat
	BoostRules(ctx context.Context, chat int64) (BoostRules, error)
	// SetBoostsToLift changes BoostRules.ToLift.
	SetBoostsToLift(ctx context.Context, chat int64, boosts int) error
}

// MaxBoostsToLift is the most boosts a group may ask for to let a member write.
const MaxBoostsToLift = 5

// BoostRules are what boosts do for the members of a group.
type BoostRules struct {
	// Can: the account may change them. Limited: the members may not send
	// something, or not at once, so that there is something to lift.
	Can, Limited bool
	// ToLift is how many boosts free a member of the group's restrictions, 0
	// when none do.
	ToLift int
}

// BoostCounters are the boosts of a chat and its level.
type BoostCounters struct {
	Level, Boosts int
	// This is how many boosts the level took, and Next how many the next one
	// takes, 0 when there is none.
	This, Next int
	// Mine are the account's own among Boosts.
	Mine int
}

// Top tells whether the chat has the highest level there is.
func (c BoostCounters) Top() bool { return c.Next == 0 }

// Left is how many boosts the next level lacks.
func (c BoostCounters) Left() int { return max(0, c.Next-c.Boosts) }

// Shown are the counters as the level's gauge has them, Telegram Desktop's
// AdjustByReached: a level the account's own boost has just reached is a gauge
// filled up to it, not an empty one of the next.
func (c BoostCounters) Shown() BoostCounters {
	if c.Top() || c.Boosts == c.This && c.Mine > 0 {
		c.Level = max(0, c.Level-1)
		c.Boosts = max(c.Boosts, c.This, 1)
		c.This, c.Next = 0, c.Boosts
		return c
	}
	c.Boosts = max(c.This, c.Boosts)
	c.Next = max(c.Next, c.Boosts+1)
	return c
}

// BoostStatus is what Telegram tells of a chat's boosts.
type BoostStatus struct {
	BoostCounters
	// Premium of Members have Telegram Premium; Members is 0 when that is not
	// told, as to who is no admin.
	Premium, Members int
	// Link is where the chat is boosted from.
	Link    string
	Prepaid []PrepaidGiveaway
	// PerGift is how many boosts gifting Premium earns: 0 where a chat takes
	// just one boost of an account.
	PerGift int
}

// PrepaidGiveaway is one paid for and not begun yet, of Stars, or of Premium
// for Months.
type PrepaidGiveaway struct {
	ID              int64
	Stars           int64
	Months, Winners int
	Boosts          int
	Date            time.Time
}

// MyBoosts are the account's boosts, by what they are to a chat: the slots
// free to give, those the chat has already, and those of other chats.
type MyBoosts struct {
	Free, Here []int
	Other      []BoostSlot
	// Premium: the account is subscribed, so it has none for another reason.
	Premium bool
}

// BoostSlot is a boost another chat has, or had: a slot with no Chat waits for
// its Cooldown.
type BoostSlot struct {
	ID       int
	Chat     Chat
	Expires  time.Time
	Cooldown time.Time
}

// Wait is how long the slot cannot be given yet.
func (s BoostSlot) Wait(now time.Time) time.Duration { return max(0, s.Cooldown.Sub(now)) }

// Boost is one that a chat has, or several of one kind.
type Boost struct {
	ID string
	// User is who boosts, zero when that is not known (yet).
	User          Chat
	Date, Expires time.Time
	// Multiplier is how many boosts it counts for.
	Multiplier int
	// Stars are those of a giveaway.
	Stars                     int64
	Gift, Giveaway, Unclaimed bool
}

// BoostPage is a page of boosts; Total counts all of them.
type BoostPage struct {
	Boosts []Boost
	Total  int
	Next   string
}

// BoostPerkKind is something a level lets a chat do.
type BoostPerkKind uint8

const (
	BoostNoAds BoostPerkKind = iota
	BoostCustomWallpaper
	BoostWallpapers
	BoostEmojiStatus
	BoostProfileIcon
	BoostProfileColors
	BoostLinkIcon
	BoostLinkStyles
	BoostNameColors
	BoostReactions
	BoostStories
	BoostTranslation
	BoostTranscription
	BoostEmojiPack
)

// BoostPerk is one of a level's; Count is how many of it, 0 for one that is
// not counted.
type BoostPerk struct {
	Kind  BoostPerkKind
	Count int
}

// BoostLevels are the levels that let a chat do what is not counted by level,
// 0 for what a chat of its kind never does.
type BoostLevels struct {
	NoAds, CustomWallpaper, Wallpaper, EmojiStatus, ProfileIcon int
	LinkIcon, Translation, Transcription, EmojiPack             int
}

// DefaultBoostLevels are Telegram Desktop's, until Telegram tells its own.
func DefaultBoostLevels(group bool) BoostLevels {
	if group {
		return BoostLevels{NoAds: 20, CustomWallpaper: 10, Wallpaper: 9, EmojiStatus: 8, ProfileIcon: 5, Transcription: 6, EmojiPack: 4}
	}
	return BoostLevels{NoAds: 20, CustomWallpaper: 10, Wallpaper: 9, EmojiStatus: 8, ProfileIcon: 7, LinkIcon: 4, Translation: 3}
}

// BoostFeatures are what the levels of a chat let it do.
type BoostFeatures struct {
	Group bool
	BoostLevels
	// NameColors, LinkStyles and ProfileColors are how many each level adds.
	NameColors, LinkStyles, ProfileColors map[int]int
	Wallpapers                            int
}

// Levels are the levels from from on that differ in more than the counts that
// grow with each: those up to the last that adds something, and the one that
// turns the ads off, far above them.
func (f BoostFeatures) Levels(from int) []int {
	last := max(f.CustomWallpaper, f.Wallpaper, f.EmojiStatus, f.ProfileIcon, f.LinkIcon, f.Translation, f.Transcription, f.EmojiPack)
	for _, by := range []map[int]int{f.NameColors, f.LinkStyles, f.ProfileColors} {
		for level := range by {
			last = max(last, level)
		}
	}
	var out []int
	for level := max(from, 1); level <= last; level++ {
		out = append(out, level)
	}
	if f.NoAds > last && f.NoAds >= from {
		out = append(out, f.NoAds)
	}
	return out
}

// At is what level lets the chat do, in the order Telegram Desktop lists it.
func (f BoostFeatures) At(level int) []BoostPerk {
	var out []BoostPerk
	has := func(kind BoostPerkKind, from, count int) {
		if from > 0 && level >= from {
			out = append(out, BoostPerk{kind, count})
		}
	}
	counted := func(kind BoostPerkKind, by map[int]int) {
		n := 0
		for from, count := range by {
			if from <= level {
				n += count
			}
		}
		if n > 0 {
			out = append(out, BoostPerk{kind, n})
		}
	}
	has(BoostNoAds, f.NoAds, 0)
	has(BoostCustomWallpaper, f.CustomWallpaper, 0)
	has(BoostWallpapers, f.Wallpaper, f.Wallpapers)
	has(BoostEmojiStatus, f.EmojiStatus, 0)
	has(BoostProfileIcon, f.ProfileIcon, 0)
	counted(BoostProfileColors, f.ProfileColors)
	if !f.Group {
		has(BoostLinkIcon, f.LinkIcon, 0)
		counted(BoostLinkStyles, f.LinkStyles)
		counted(BoostNameColors, f.NameColors)
		has(BoostReactions, 1, level)
	}
	has(BoostStories, 1, level)
	has(BoostTranslation, f.Translation, 0)
	has(BoostTranscription, f.Transcription, 0)
	has(BoostEmojiPack, f.EmojiPack, 0)
	return out
}

// SortBoostSlots puts first the boosts that can be given now, then those that
// can be soonest.
func SortBoostSlots(slots []BoostSlot, now time.Time) {
	slices.SortStableFunc(slots, func(a, b BoostSlot) int {
		return int((a.Wait(now) - b.Wait(now)) / time.Second)
	})
}
