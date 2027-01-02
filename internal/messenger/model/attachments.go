package model

import (
	"context"
	"strconv"
	"strings"
	"time"
)

// WebPreview is supplied by Telegram. Clients never fetch its URL to build it.
type WebPreview struct {
	URL, DisplayURL, Site, Title, Description string
	Photo                                     *MessageMedia
	// InstantView is set for a page Telegram has an Instant View of
	// (webPage.cached_page), which InstantViewStore loads.
	InstantView bool `json:",omitempty"`
	// Video is the page's video, as Telegram keeps it (webPage.document),
	// as of a page of YouTube: a document of the message, which plays as a
	// video message's does; VideoKind is MessageVideo or MessageGIF.
	Video     *MessageMedia `json:",omitempty"`
	VideoKind MessageKind   `json:",omitempty"`
	// Type is the kind of the page as Telegram tells it ("video",
	// "article", "photo"…), and Duration the length of its video in
	// seconds, as of a page of YouTube (embed_duration); pages cached
	// before they were kept have neither.
	Type     string `json:",omitempty"`
	Duration int    `json:",omitempty"`
}

// InstantViewStore loads the Instant View of the page at a URL, as an
// article (webPage.cached_page, through messages.getWebPage), and keeps it
// for when it is offline.
type InstantViewStore interface {
	InstantView(ctx context.Context, url string) (RichPage, error)
}

// Gift is a gift: of a profile's (savedStarGift), or of a service message of
// the history that tells it was sent (messageActionStarGift, …Unique).
type Gift struct {
	ID, Title, Slug         string
	Number                  int
	Unique, SenderHidden    bool
	SenderID                int64
	SenderName              string
	Stars                   int64
	Issued, Total           int
	Model, Symbol, Backdrop string
	// A rarity is in permille, or one of Rarity… below.
	ModelRarity, SymbolRarity, BackdropRarity       int
	CenterColor, EdgeColor, PatternColor, TextColor uint32
	HasBackdrop                                     bool
	Pattern                                         *MessageMedia
	// Sticker is the picture of a gift of the history, whose service
	// message has no Media of its own: a profile's gift is its Media.
	Sticker *MessageMedia `json:",omitempty"`
	// What a gift of the history tells besides: the words the sender sent
	// with it; the Stars it converts to (ConvertStars), or did (Converted);
	// Saved on the receiver's profile; Refunded, its payment returned;
	// UpgradePaid, its upgrade to a unique one paid by the sender. A unique
	// gift sent as such, Upgrade when it is one made of a gift received.
	Message      *RichText `json:",omitempty"`
	ConvertStars int64     `json:",omitempty"`
	Saved        bool      `json:",omitempty"`
	Converted    bool      `json:",omitempty"`
	Refunded     bool      `json:",omitempty"`
	UpgradePaid  bool      `json:",omitempty"`
	Upgrade      bool      `json:",omitempty"`
	// A unique gift's owner, as Telegram Desktop names it: a peer
	// (OwnerID, OwnerPeer its name), else a name or a TON address of an
	// owner outside Telegram (owner_name, owner_address). HostID is the
	// Telegram account that hosts a gift kept on the blockchain
	// (host_id, HostName its name); GiftAddress is the gift's own address
	// there.
	OwnerID      int64  `json:",omitempty"`
	OwnerPeer    string `json:",omitempty"`
	OwnerName    string `json:",omitempty"`
	OwnerAddress string `json:",omitempty"`
	HostID       int64  `json:",omitempty"`
	HostName     string `json:",omitempty"`
	GiftAddress  string `json:",omitempty"`
	// A profile's gift, as getSavedStarGifts tells it: MsgID (of a user's,
	// the message it came in) or SavedID (of a channel's) name it to
	// Telegram to show, hide or pin it; Unsaved, hidden from the profile,
	// where its owner still sees it; PinnedToTop, pinned to the top. A gift
	// of the history has MsgID where the account may convert it to Stars.
	MsgID       int   `json:",omitempty"`
	SavedID     int64 `json:",omitempty"`
	Unsaved     bool  `json:",omitempty"`
	PinnedToTop bool  `json:",omitempty"`
}

// The rarities Telegram gives a name in place of a number.
const (
	RarityUncommon  = -1
	RarityRare      = -2
	RarityEpic      = -3
	RarityLegendary = -4
)

// CanManage tells a profile's gift Telegram knows by an id of its saved
// gifts, which may be shown, hidden or pinned by whom it is (Telegram
// Desktop's SavedStarGiftId), and which nothing took away: refunded.
func (g Gift) CanManage() bool {
	return (g.MsgID != 0 || g.SavedID != 0) && !g.Refunded
}

// CanPin tells a gift that may be pinned to the top of its profile: a
// unique one shown there, as Telegram Desktop and Android offer it.
func (g Gift) CanPin() bool {
	return g.CanManage() && g.Unique && !g.Unsaved
}

// CanConvert tells a gift Telegram gives ConvertStars Stars for, taking it
// away for good, while GiftManager's ConvertPeriod since it came lasts.
func (g Gift) CanConvert() bool {
	return g.CanManage() && !g.Unique && !g.Converted && g.ConvertStars > 0
}

// SameSaved tells whether g and o are the same saved gift.
func (g Gift) SameSaved(o Gift) bool {
	return g.MsgID == o.MsgID && g.SavedID == o.SavedID && (g.MsgID != 0 || g.SavedID != 0)
}

// GiftManager shows, hides, pins and converts the gifts of the account's profile and
// of the channels it manages. Its calls change the profile on Telegram.
type GiftManager interface {
	// ShowGift shows gift on chat's profile, or hides it there.
	ShowGift(ctx context.Context, chat int64, gift Gift, show bool) error
	// PinGift pins gift to the top of chat's profile, or unpins it, as
	// Telegram Desktop's togglePinned: the gifts pinned before stay, up to
	// Telegram's limit, the one pinned last. It returns the gifts pinned
	// after, in their order.
	PinGift(ctx context.Context, chat int64, gift Gift, pin bool) ([]Gift, error)
	// ReorderPinnedGifts puts the gifts pinned to the top of chat's
	// profile in the order of pinned, all of them, as Telegram Desktop's
	// reorderPinned.
	ReorderPinnedGifts(ctx context.Context, chat int64, pinned []Gift) error
	// ConvertGift gives gift, of chat's profile or of a message in chat,
	// back to Telegram for its Stars. It cannot be undone.
	ConvertGift(ctx context.Context, chat int64, gift Gift) error
	// ConvertPeriod is how long after it came a gift may be converted.
	ConvertPeriod() time.Duration
}

// Limited tells a gift of which only Total are sold, as its badge says.
func (g Gift) Limited() bool {
	return !g.Unique && g.Total > 0
}

// OnBlockchain tells a unique gift kept on the TON blockchain, which an
// explorer shows at BlockchainAddress.
func (g Gift) OnBlockchain() bool {
	return g.Unique && g.BlockchainAddress() != ""
}

// BlockchainAddress is the address an explorer shows the gift at: its
// own, else its owner's, as Telegram Desktop's addGiftLinkTON.
func (g Gift) BlockchainAddress() string {
	if g.GiftAddress != "" {
		return g.GiftAddress
	}
	return g.OwnerAddress
}

// Place is a location, still or live, or a venue, that a message shows.
type Place struct {
	Lat, Long float64
	// Live is how long a live location is shared from the message's date,
	// 0 for a still one.
	Live time.Duration `json:",omitempty"`
	// Title and Address are a venue's, empty for a location.
	Title   string `json:",omitempty"`
	Address string `json:",omitempty"`
}

// MapURL opens the place on a map in the browser, as Telegram Desktop's
// LocationClickHandler opens it.
func (p Place) MapURL() string {
	at := strconv.FormatFloat(p.Lat, 'f', 6, 64) + "," + strconv.FormatFloat(p.Long, 'f', 6, 64)
	return "https://maps.google.com/maps?q=" + at + "&ll=" + at + "&z=16"
}

// Coordinates are the place's latitude and longitude as text.
func (p Place) Coordinates() string {
	return strconv.FormatFloat(p.Lat, 'f', 5, 64) + ", " + strconv.FormatFloat(p.Long, 'f', 5, 64)
}

// Contact is a contact a message shares: a phone number with a name.
type Contact struct {
	FirstName string `json:",omitempty"`
	LastName  string `json:",omitempty"`
	Phone     string
	// UserID is the Telegram user of the phone, 0 when Telegram knows none.
	UserID int64 `json:",omitempty"`
}

// ContactSource tells whether a user is among the account's contacts, as
// a shared contact's buttons ask. It is asked in frames.
type ContactSource interface {
	IsContact(user int64) bool
}

// Name is the contact's whole name.
func (c Contact) Name() string {
	return strings.TrimSpace(c.FirstName + " " + c.LastName)
}
