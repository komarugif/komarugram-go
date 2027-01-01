// SPDX-License-Identifier: Unlicense OR MIT

package model

import (
	"context"
	"errors"
	"time"
)

// PeerProfile is what a chat's info shows over what Chat has, as Telegram
// Desktop's profile: its cover, its usernames and a user's channel.
type PeerProfile struct {
	// Usernames are the chat's usernames, the active ones in Telegram's
	// order first, the inactive ones after them; the inactive are seen only
	// by whoever may change them, as the order of links to put right.
	Usernames []Username
	// ManageUsernames is set for the account itself, and the channels,
	// groups and bots it owns.
	ManageUsernames bool
	// Cover is the background behind the avatar and the name.
	Cover ProfileCover
	// Gifts are the unique gifts pinned to the top of the profile, at most
	// MaxCoverGifts, without the one the emoji status shows: messages with
	// Gift set, as SharedCollection's.
	Gifts []Message
	// Channel is the channel a user put in the profile, nil for none.
	Channel *PersonalChannel
	// About is what a user tells of themselves, or a channel's or a
	// supergroup's description: plain text, whose links and mentions
	// PlainEntities finds.
	About string
	// WalletCard is the wallet card Telegram publishes on a user's
	// profile, as wallet.card tells: the balance the pill under the
	// status shows, the address the card does. Nil without one.
	WalletCard *WalletCard
	// Phone is a user's phone number, its digits, where they let the
	// account see it; empty otherwise.
	Phone string
	// Badges are the marks beside the name as Telegram says now, when
	// BadgesKnown: a chat's own may be older, as the emoji status of someone
	// with no dialog, which no update reaches.
	Badges      Badges
	BadgesKnown bool
	// Music is the song a user put on the profile, the first of their
	// playlist (SharedSavedMusic): a message of kind MessageMusic, as
	// SharedCollection's; nil for none.
	Music *Message
}

// MaxCoverGifts is how many pinned gifts the cover shows around the avatar.
const MaxCoverGifts = 6

// WalletCard is a user's wallet card, as Telegram publishes it on their
// profile: its amounts are in nanograms.
type WalletCard struct {
	Address string
	Balance uint64
	// Staked is what is in Gram staking beside the balance, and
	// MonthlyProfit what a month adds to it; 0 when there is none.
	Staked, MonthlyProfit uint64
}

// Username is one of a chat's usernames, without "@".
type Username struct {
	Name string
	// Collectible is set for a username bought on Fragment, which the
	// owner cannot edit: CollectibleUsername tells about it.
	Collectible bool
	// Active is set for a username the chat is shown by now: one that is
	// not is a collectible the owner has not activated yet.
	Active bool
}

// ProfileCover is the background of a profile: the backdrop of the unique
// gift its emoji status is, or else the profile's color; zero for none.
type ProfileCover struct {
	// Gift is set for a unique gift's backdrop: a radial gradient from
	// CenterColor to EdgeColor, the pattern in PatternColor, and text in
	// TextColor; colors are 0xRRGGBB.
	Gift                                            bool
	CenterColor, EdgeColor, PatternColor, TextColor uint32
	// Pattern is the custom emoji drawn around the avatar: the gift's, or
	// the background emoji of the profile's color; 0 for none.
	Pattern int64
	// Colors are the background of the profile's color, for a light theme
	// and a dark one: one color is solid, more a gradient from the second
	// at the center to the first at the edge.
	Colors, DarkColors []uint32
}

// PersonalChannel is the channel of a user's profile and its last post.
type PersonalChannel struct {
	Chat Chat
	// Post is its last post as the chat list shows it, zero without one,
	// but with its text whole, whose Entities, custom emoji among them, it
	// keeps; Date is when it was posted.
	Post     Preview
	Entities []Entity
	Date     time.Time
}

// CollectibleBackdrop holds the four RGB colors of a collectible username.
type CollectibleBackdrop struct {
	CenterColor, EdgeColor, PatternColor, TextColor uint32
}

// CollectibleUsername is what fragment.getCollectibleInfo tells about a name.
type CollectibleUsername struct {
	Username string
	// The wallet that owns the name can differ from the profile using it.
	// Both the address and the cover colors are optional.
	OwnerAddress string
	Backdrop     *CollectibleBackdrop
	Bought       time.Time
	// Amount is the price in Currency's smallest units (cents of "USD"),
	// CryptoAmount in CryptoCurrency's ("TON": a billionth of one).
	Currency       string
	Amount         int64
	CryptoCurrency string
	CryptoAmount   int64
	// URL is the username's page on Fragment.
	URL string
	// Mine is set when the wallet that owns the name is the account's own
	// in Telegram: it may link the name then.
	Mine bool
	// LinkedTo is the chat the name leads to, nil for none or for one that
	// Telegram does not tell; LinkedToWallet is set when it leads to the
	// account's wallet too, through TON DNS.
	LinkedTo       *Chat
	LinkedToWallet bool
	// BotsAllowed is set once the one-time fee for the name to lead to the
	// account's bots was paid.
	BotsAllowed bool
}

// Reasons Telegram has not to link a collectible username.
var (
	// ErrUsernameNotOwned: the name left the account's wallet.
	ErrUsernameNotOwned = errors.New("profile: the username is not in the account's wallet")
	// ErrUsernameNoWallet: the account has no wallet in Telegram.
	ErrUsernameNoWallet = errors.New("profile: the account has no wallet")
	// ErrUsernameFee: Telegram asks for a payment first. Nothing was paid.
	ErrUsernameFee = errors.New("profile: linking the username takes a payment")
)

// UsernameTarget is a chat of the account's that a collectible username can
// lead to, with the username it has by now.
type UsernameTarget struct {
	Chat     Chat
	Username string
}

// UsernameLinker links the collectible usernames in the account's wallet, as
// Telegram Desktop's "Link to" does.
type UsernameLinker interface {
	// UsernameTargets are the public channels and groups the account owns,
	// and its bots.
	UsernameTargets(ctx context.Context) ([]UsernameTarget, error)
	// LinkUsername makes username lead to chat, the account itself or one
	// of UsernameTargets, in place of what it led to. It never pays.
	LinkUsername(ctx context.Context, username string, chat int64) error
}

// ErrUsernamesTooMany is Telegram's refusal to activate another username:
// MaxActiveUsernames is the most a chat may have active.
var ErrUsernamesTooMany = errors.New("profile: too many usernames are active")

// MaxActiveUsernames is how many usernames a chat may have active at once.
const MaxActiveUsernames = 10

// ChatUsernameManager changes the usernames of the account itself, or of a
// chat whose info it may edit, as Telegram Desktop's Links order does: Fragment's
// collectible usernames are the chat's links once they are activated.
type ChatUsernameManager interface {
	// ToggleChatUsername makes username of chat active or not, as
	// channels.toggleUsername does.
	ToggleChatUsername(ctx context.Context, chat int64, username string, active bool) error
	// ReorderChatUsernames puts chat's active usernames in the order
	// given, as channels.reorderUsernames does.
	ReorderChatUsernames(ctx context.Context, chat int64, order []string) error
}

// PeerProfileSource tells the profiles of chats.
type PeerProfileSource interface {
	// PeerProfile is the profile of chat; offline, the one known last.
	PeerProfile(ctx context.Context, chat int64) (PeerProfile, error)
	// CachedPeerProfile is the profile of chat known last, without asking
	// Telegram: quick enough to show it at once.
	CachedPeerProfile(chat int64) (PeerProfile, bool)
	// CachedCollectibleBackdrop reads only the colors of the last successful
	// lookup. A nil backdrop with ok set means Telegram used the default.
	CachedCollectibleBackdrop(ctx context.Context, username string) (backdrop *CollectibleBackdrop, ok bool)
	// CollectibleUsername tells how the collectible username was bought.
	CollectibleUsername(ctx context.Context, username string) (CollectibleUsername, error)
}

// SavedMusicStore puts songs on the account's profile, its playlist
// (SharedSavedMusic), as Telegram Desktop's Save to... Profile does.
type SavedMusicStore interface {
	// SavedMusic reports whether the song m shows is on the profile, as
	// the store last knew it: false while it does not know yet.
	SavedMusic(m Message) bool
	// SaveMusic puts the song m shows first on the profile's playlist,
	// the profile's song then.
	SaveMusic(ctx context.Context, m Message) error
	// RemoveMusic takes the song m shows off the profile.
	RemoveMusic(ctx context.Context, m Message) error
	// MoveMusic puts the song m, of the profile's playlist, after the song
	// after, of it too; first for nil.
	MoveMusic(ctx context.Context, m Message, after *Message) error
}
