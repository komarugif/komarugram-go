package model

import "context"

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
	ID, Title, Slug                                 string
	Number                                          int
	Unique, SenderHidden                            bool
	SenderID                                        int64
	SenderName                                      string
	Stars                                           int64
	Issued, Total                                   int
	Model, Symbol, Backdrop                         string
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
}

// Limited tells a gift of which only Total are sold, as its badge says.
func (g Gift) Limited() bool {
	return !g.Unique && g.Total > 0
}
