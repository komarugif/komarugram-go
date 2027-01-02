// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"encoding/json"
	"fmt"
	"hash/fnv"
	"komarugram/internal/messenger/model"
	"sort"
	"strings"
	"time"

	"github.com/gotd/td/telegram/thumbnail"
	"github.com/gotd/td/tg"
)

// fileLocation stays in the account cache, never in presentation state.
type fileLocation struct {
	WebURL                     string
	WebHash                    int64
	WebNoProxy                 bool
	GiftChat                   int64
	Gift                       bool
	GiftOffset                 string
	WallpaperID, WallpaperHash int64
	ID, Hash                   int64
	Reference                  []byte
	DC                         int
	Photo                      bool
	Thumb                      string
	Peer                       *peerRecord
	// FileSize is the size of the document, for a picture made of its start.
	FileSize int64 `json:",omitempty"`
	// Big asks for the large picture of a peer's photo, not the small one.
	Big bool `json:",omitempty"`
	// ProfileMessage is the service message that tells a group's profile
	// photo, by which its file reference is renewed.
	ProfileMessage int `json:",omitempty"`
	// StickerSet and StickerSetHash are the set of a picker's sticker or
	// emoji, and SavedGIF tells a saved GIF: by them its file reference is
	// renewed, as the picker has no message of it.
	StickerSet     int64 `json:",omitempty"`
	StickerSetHash int64 `json:",omitempty"`
	SavedGIF       bool  `json:",omitempty"`
	// Story is the story of peer StoryPeer the media is of, by which its
	// file reference is renewed whatever message shows it: the viewer
	// keys the stories of a row apart.
	StoryPeer int64 `json:",omitempty"`
	Story     int   `json:",omitempty"`
	// SavedMusicUser is the user whose profile's playlist has the song,
	// whose users.getSavedMusicByID renews its file reference: the song
	// is of no message.
	SavedMusicUser int64 `json:",omitempty"`
}

func (l fileLocation) input() tg.InputFileLocationClass {
	if l.Peer != nil {
		return &tg.InputPeerPhotoFileLocation{Peer: l.Peer.input(), PhotoID: l.ID, Big: l.Big}
	}
	if l.Photo {
		return &tg.InputPhotoFileLocation{ID: l.ID, AccessHash: l.Hash, FileReference: l.Reference, ThumbSize: l.Thumb}
	}
	return &tg.InputDocumentFileLocation{ID: l.ID, AccessHash: l.Hash, FileReference: l.Reference, ThumbSize: l.Thumb}
}
func convertMessage(account string, m tg.MessageClass, names map[int64]string) (model.Message, *fileLocation) {
	out := model.Message{Key: model.MessageKey{AccountID: account, MessageID: model.MessageID(m.GetID())}}
	var loc *fileLocation
	switch m := m.(type) {
	case *tg.Message:
		out.Key.ChatID = peerID(m.PeerID)
		out.Text = m.Message
		out.Date = time.Unix(int64(m.Date), 0)
		out.Outgoing = m.Out
		out.MediaUnread = m.MediaUnread
		out.GroupedID = m.GroupedID
		out.NoForwards = m.Noforwards
		out.Post = m.Post
		// edit_hide: Telegram stamps an edit date on a message whose
		// reactions or buttons changed, and asks not to show it as edited.
		if m.EditDate != 0 && !m.EditHide {
			out.EditedAt = time.Unix(int64(m.EditDate), 0)
		} else if m.EditDate != 0 {
			out.HiddenEditAt = time.Unix(int64(m.EditDate), 0)
		}
		if m.FromID != nil {
			out.SenderID = peerID(m.FromID)
			out.SenderName = names[out.SenderID]
		}
		out.SenderBoosts = m.FromBoostsApplied
		if viaID, ok := m.GetViaBotID(); ok && viaID != 0 {
			out.ViaBotID = peerID(&tg.PeerUser{UserID: viaID})
		}
		switch r := m.ReplyTo.(type) {
		case *tg.MessageReplyHeader:
			out.ReplyToMessageID = model.MessageID(r.ReplyToMsgID)
			out.ReplyQuote = r.QuoteText
			out.ReplyQuoted = r.Quote && r.QuoteText != ""
			out.ForumTopic = r.ForumTopic
			if top, ok := r.GetReplyToTopID(); ok {
				out.ReplyToTopID = model.MessageID(top)
			}
		case *tg.MessageReplyStoryHeader:
			story := peerID(r.Peer)
			out.ReplyToStory = &model.StoryRef{Peer: story, ID: r.StoryID, From: names[story]}
		}
		if f, ok := m.GetFwdFrom(); ok {
			if f.FromID != nil {
				out.ForwardFromID = peerID(f.FromID)
				out.ForwardName = names[out.ForwardFromID]
			}
			if f.FromName != "" {
				out.ForwardName = f.FromName
			}
			if post, ok := f.GetChannelPost(); ok && model.IsChannelID(out.ForwardFromID) {
				out.ForwardPostID = model.MessageID(post)
			}
			out.ForwardDate = time.Unix(int64(f.Date), 0)
		}
		out.Views, _ = m.GetViews()
		out.Forwards, _ = m.GetForwards()
		out.PostAuthor, _ = m.GetPostAuthor()
		if r, ok := m.GetReplies(); ok && r.Comments {
			out.Comments, out.CommentsOpen = r.Replies, true
			for _, p := range r.RecentRepliers {
				out.Commenters = append(out.Commenters, peerID(p))
			}
		}
		if reactions, ok := m.GetReactions(); ok {
			out.Reactions = convertReactions(reactions)
			out.ReactionsListed = reactions.CanSeeList && len(out.Reactions) > 0
		}
		out.Entities = convertEntities(m.Entities)
		if rich, ok := m.GetRichMessage(); ok {
			// Telegram sends a rich message's text empty: it shows the
			// article's summary, as Telegram Desktop does.
			out.Rich = convertRich(rich)
			summary := out.Rich.Summary()
			out.Text, out.Entities = summary.Text, summary.Entities
		}
		switch media := m.Media.(type) {
		case *tg.MessageMediaPhoto:
			out.MediaTTL = media.TTLSeconds
			if p, ok := media.Photo.(*tg.Photo); ok {
				meta, thumb := photoMedia(p)
				out.Kind = model.MessagePhoto
				out.Media = meta
				out.MediaSpoiler = media.Spoiler || media.TTLSeconds > 0
				loc = &fileLocation{ID: p.ID, Hash: p.AccessHash, Reference: p.FileReference, DC: p.DCID, Photo: true, Thumb: thumb}
			}
		case *tg.MessageMediaWebPage:
			if page, ok := media.Webpage.(*tg.WebPage); ok {
				out.WebPage = &model.WebPreview{URL: page.URL, DisplayURL: page.DisplayURL, Site: page.SiteName, Title: page.Title, Description: page.Description}
				_, out.WebPage.InstantView = page.GetCachedPage()
				out.WebPage.Type, _ = page.GetType()
				out.WebPage.Duration, _ = page.GetDuration()
				if photo, ok := page.Photo.(*tg.Photo); ok {
					meta, thumb := photoMedia(photo)
					out.WebPage.Photo = meta
					loc = &fileLocation{ID: photo.ID, Hash: photo.AccessHash, Reference: photo.FileReference, DC: photo.DCID, Photo: true, Thumb: thumb}
				}
				// A page's video, as Telegram keeps the video of a YouTube
				// page, plays as a video message: it is what downloads,
				// its own thumbnail standing for the photo.
				if doc, ok := page.Document.(*tg.Document); ok {
					if kind, meta, ref := documentMedia(doc); kind == model.MessageVideo || kind == model.MessageGIF {
						out.WebPage.Video, out.WebPage.VideoKind = meta, kind
						loc = ref
					}
				}
			}
		case *tg.MessageMediaToDo:
			out.Todo = convertTodo(media, names)
		case *tg.MessageMediaPoll:
			out.Kind = model.MessagePoll
			out.Poll = convertPoll(media.Poll, media.Results, names)
		case *tg.MessageMediaDocument:
			out.MediaTTL = media.TTLSeconds
			if d, ok := media.Document.(*tg.Document); ok {
				out.Kind, out.Media, loc = documentMedia(d)
				if savedTranscript(m) {
					attachTranscript(&out, media.Round, m.TranscriptionTimestamps)
				}
				out.MediaSpoiler = media.Spoiler || media.TTLSeconds > 0
			}
		case *tg.MessageMediaStory:
			loc = storyInMessage(&out, media, names)
		case *tg.MessageMediaGeo:
			out.Place = geoPlace(media.Geo)
		case *tg.MessageMediaGeoLive:
			if out.Place = geoPlace(media.Geo); out.Place != nil {
				out.Place.Live = time.Duration(media.Period) * time.Second
			}
		case *tg.MessageMediaVenue:
			if out.Place = geoPlace(media.Geo); out.Place != nil {
				out.Place.Title, out.Place.Address = media.Title, media.Address
			}
		case *tg.MessageMediaContact:
			if media.PhoneNumber != "" || media.FirstName != "" || media.LastName != "" {
				out.Contact = &model.Contact{FirstName: media.FirstName, LastName: media.LastName, Phone: media.PhoneNumber}
				if media.UserID != 0 {
					out.Contact.UserID = peerID(&tg.PeerUser{UserID: media.UserID})
				}
			}
		}
		switch markup := m.ReplyMarkup.(type) {
		case *tg.ReplyInlineMarkup:
			out.Buttons = convertInlineKeyboard(markup.Rows)
		case *tg.ReplyKeyboardMarkup:
			out.Keyboard = &model.ReplyKeyboard{
				Rows:      convertReplyKeyboard(markup.Rows),
				SingleUse: markup.SingleUse, Persistent: markup.Persistent, Placeholder: markup.Placeholder,
			}
		case *tg.ReplyKeyboardHide:
			out.KeyboardHide = true
		}
	case *tg.MessageService:
		out.Key.ChatID = peerID(m.PeerID)
		out.Date = time.Unix(int64(m.Date), 0)
		out.Kind = model.MessageService
		out.Outgoing = m.Out
		out.Post = m.Post
		if m.FromID != nil {
			out.SenderID = peerID(m.FromID)
			out.SenderName = names[out.SenderID]
		}
		if r, ok := m.ReplyTo.(*tg.MessageReplyHeader); ok {
			out.ReplyToMessageID = model.MessageID(r.ReplyToMsgID)
			out.ReplyQuote = r.QuoteText
			out.ReplyQuoted = r.Quote && r.QuoteText != ""
		}
		if reactions, ok := m.GetReactions(); ok {
			out.Reactions = convertReactions(reactions)
		}
		out.Service = serviceAction(m.Action, names)
		// A gift: what the history draws of it, its picture animated.
		if g, doc, pattern := actionGift(m.Action, names); g != nil {
			out.Gift = g.Gift
			// Named to Telegram by its message, where it is the account's to
			// convert: one it got, or gave itself.
			self := m.FromID != nil && peerID(m.FromID) == out.Key.ChatID
			if g.own && (!m.Out || self) {
				if g.MsgID == 0 {
					g.MsgID = m.ID
				}
			} else {
				g.MsgID = 0
			}
			if d, ok := doc.(*tg.Document); ok {
				_, g.Sticker, loc = documentMedia(d)
			}
			if d, ok := pattern.(*tg.Document); ok {
				_, g.Pattern, _ = documentMedia(d)
			}
		}
	}
	if out.TimedMedia() {
		out.NoForwards = true
	}
	b, _ := json.Marshal(out)
	h := fnv.New64a()
	h.Write(b)
	out.ContentRevision = h.Sum64() & ((1 << 63) - 1)
	return out, loc
}

// convertEntities are Telegram's entities as the model's.
func convertEntities(entities []tg.MessageEntityClass) []model.Entity {
	var out []model.Entity
	for _, e := range entities {
		entity := model.Entity{Offset: e.GetOffset(), Length: e.GetLength()}
		switch e := e.(type) {
		case *tg.MessageEntityBold:
			entity.Kind = "bold"
		case *tg.MessageEntityItalic:
			entity.Kind = "italic"
		case *tg.MessageEntityUnderline:
			entity.Kind = "underline"
		case *tg.MessageEntityStrike:
			entity.Kind = "strike"
		case *tg.MessageEntityCode:
			entity.Kind = "code"
		case *tg.MessageEntityPre:
			entity.Kind = "pre"
			entity.Language = e.Language
		case *tg.MessageEntityBlockquote:
			entity.Kind = "quote"
			entity.Collapsed = e.Collapsed
		case *tg.MessageEntitySpoiler:
			entity.Kind = "spoiler"
		case *tg.MessageEntityURL:
			entity.Kind = "url"
		case *tg.MessageEntityTextURL:
			entity.Kind = "url"
			entity.URL = e.URL
		case *tg.MessageEntityMention:
			entity.Kind = "mention"
		case *tg.MessageEntityMentionName:
			entity.Kind = "url"
			entity.URL = fmt.Sprintf("tg://user?id=%d", e.UserID)
		case *tg.MessageEntityCustomEmoji:
			entity.Kind = "emoji"
			entity.DocumentID = e.DocumentID
		case *tg.MessageEntityHashtag:
			entity.Kind = "hashtag"
		case *tg.MessageEntityCashtag:
			entity.Kind = "cashtag"
		case *tg.MessageEntityBotCommand:
			entity.Kind = "bot_command"
		case *tg.MessageEntityEmail:
			entity.Kind = "email"
		case *tg.MessageEntityPhone:
			entity.Kind = "phone"
		case *tg.MessageEntityBankCard:
			entity.Kind = "bank_card"
		case *tg.MessageEntityFormattedDate:
			entity.Kind = "date"
			entity.Date = int64(e.Date)
			entity.DateFormat = dateFlags(e.Relative, e.ShortTime, e.LongTime, e.ShortDate, e.LongDate, e.DayOfWeek)
		default:
			entity.Kind = "unsupported"
		}
		out = append(out, entity)
	}
	return out
}

// photoMedia describes the largest size of a photo and keeps the others as
// variants, so that a tile or a thumbnail downloads only what it shows.
// It returns the type of the largest size, which its file location names.
func photoMedia(p *tg.Photo) (*model.MessageMedia, string) {
	meta := &model.MessageMedia{MIMEType: "image/jpeg"}
	var sizes []model.MessageMedia
	var cached []byte
	for _, s := range p.Sizes {
		var w, h, size int
		switch s := s.(type) {
		case *tg.PhotoStrippedSize:
			meta.Preview, _ = thumbnail.Expand(s.Bytes)
			continue
		case *tg.PhotoCachedSize:
			// Its bytes arrive inline and are never downloaded.
			cached = s.Bytes
			continue
		case *tg.PhotoSize:
			w, h, size = s.W, s.H, s.Size
		case *tg.PhotoSizeProgressive:
			w, h = s.W, s.H
			for _, n := range s.Sizes {
				size = max(size, n)
			}
		default:
			continue
		}
		if w > 0 && h > 0 {
			sizes = append(sizes, model.MessageMedia{ID: fmt.Sprintf("photo/%d/%s", p.ID, s.GetType()), MIMEType: "image/jpeg", Width: w, Height: h, Size: int64(size)})
		}
	}
	if meta.Preview == nil {
		meta.Preview = cached
	}
	if len(sizes) == 0 {
		meta.ID = fmt.Sprintf("photo/%d/", p.ID)
		return meta, ""
	}
	sort.SliceStable(sizes, func(i, j int) bool { return sizes[i].Width*sizes[i].Height < sizes[j].Width*sizes[j].Height })
	largest := sizes[len(sizes)-1]
	meta.ID, meta.Width, meta.Height, meta.Size = largest.ID, largest.Width, largest.Height, largest.Size
	meta.Variants = sizes[:len(sizes)-1]
	return meta, largest.ID[strings.LastIndexByte(largest.ID, '/')+1:]
}

func documentMedia(d *tg.Document) (model.MessageKind, *model.MessageMedia, *fileLocation) {
	k := model.MessageFile
	m := &model.MessageMedia{ID: fmt.Sprintf("document/%d", d.ID), MIMEType: d.MimeType, Size: d.Size, PremiumKnown: true}
	for _, thumb := range d.VideoThumbs {
		if thumb, ok := thumb.(*tg.VideoSize); ok && thumb.Type == "f" {
			m.Premium = true
		}
	}
	m.Thumbnail = photoThumbnail(d.Thumbs, fmt.Sprintf("document/%d/thumb", d.ID))
	if m.Thumbnail != nil {
		m.Preview = m.Thumbnail.Preview
	}
	// The attributes make the kind in their order, as Telegram Desktop's
	// DocumentData::setattributes: a video or an audio names the kind of a
	// file only, so that a video message with an audio attribute after its
	// video's stays a video message; an animation is a file's or a video's,
	// a sticker a file's, a video's or an animation's.
	for _, a := range d.Attributes {
		switch a := a.(type) {
		case *tg.DocumentAttributeFilename:
			m.FileName = a.FileName
		case *tg.DocumentAttributeImageSize:
			m.Width, m.Height = a.W, a.H
		case *tg.DocumentAttributeVideo:
			if k == model.MessageFile {
				k = model.MessageVideo
				if a.RoundMessage {
					k = model.MessageRound
					m.RoundShapes = roundShapes(a.DisplayMetadata.Events)
				}
			}
			m.Width, m.Height = a.W, a.H
			m.Duration = time.Duration(a.Duration * float64(time.Second))
		case *tg.DocumentAttributeAudio:
			if k == model.MessageFile {
				k = model.MessageMusic
				if a.Voice {
					k = model.MessageVoice
				}
			}
			switch k {
			case model.MessageVoice, model.MessageRound:
				m.Waveform = a.Waveform
			case model.MessageMusic:
				m.Title, m.Performer = a.Title, a.Performer
			}
			if m.Duration == 0 {
				m.Duration = time.Duration(a.Duration) * time.Second
			}
		case *tg.DocumentAttributeAnimated:
			if k == model.MessageFile || k == model.MessageVideo {
				k = model.MessageGIF
			}
		case *tg.DocumentAttributeSticker:
			if k == model.MessageFile || k == model.MessageVideo || k == model.MessageGIF {
				k = model.MessageSticker
			}
			m.StickerSet, m.Emoji = stickerSetRef(a.Stickerset), a.Alt
		case *tg.DocumentAttributeCustomEmoji:
			if k == model.MessageFile || k == model.MessageVideo || k == model.MessageGIF {
				k = model.MessageSticker
			}
			m.StickerSet = stickerSetRef(a.Stickerset)
			m.TextColor = a.TextColor
			m.Premium, m.Emoji = !a.Free, a.Alt
		}
	}
	if k == model.MessageFile && d.MimeType == "image/gif" {
		k = model.MessageGIF
	}
	if d.MimeType == "video/webm" && (k == model.MessageFile || k == model.MessageVideo) {
		// A WebM sent as a video comes back a file, and Telegram for Android shows
		// it as one. One that is no sticker shows here as the video it is, with a
		// picture made here: see webm_first.go.
		k = model.MessageVideo
		giveWebMThumbnail(m, d.ID)
	}
	return k, m, &fileLocation{ID: d.ID, Hash: d.AccessHash, Reference: d.FileReference, DC: d.DCID, FileSize: d.Size}
}

func stickerSetRef(set tg.InputStickerSetClass) *model.StickerSetRef {
	switch set := set.(type) {
	case *tg.InputStickerSetID:
		return &model.StickerSetRef{Type: "id", ID: set.ID, AccessHash: set.AccessHash}
	case *tg.InputStickerSetShortName:
		return &model.StickerSetRef{Type: "short_name", ShortName: set.ShortName}
	case *tg.InputStickerSetDice:
		return &model.StickerSetRef{Type: "dice", Emoticon: set.Emoticon}
	case *tg.InputStickerSetPremiumGifts:
		return &model.StickerSetRef{Type: "premium_gifts"}
	case *tg.InputStickerSetEmojiDefaultStatuses:
		return &model.StickerSetRef{Type: "emoji_default_statuses"}
	case *tg.InputStickerSetEmojiDefaultTopicIcons:
		return &model.StickerSetRef{Type: "emoji_default_topic_icons"}
	case *tg.InputStickerSetEmojiChannelDefaultStatuses:
		return &model.StickerSetRef{Type: "emoji_channel_default_statuses"}
	default:
		return nil
	}
}

func photoThumbnail(sizes []tg.PhotoSizeClass, id string) *model.MessageMedia {
	var preview []byte
	var best *model.MessageMedia
	var kind string
	for _, s := range sizes {
		var w, h, n int
		switch s := s.(type) {
		case *tg.PhotoStrippedSize:
			preview, _ = thumbnail.Expand(s.Bytes)
		case *tg.PhotoCachedSize:
			preview = s.Bytes
			w, h, n = s.W, s.H, len(s.Bytes)
		case *tg.PhotoSize:
			w, h, n = s.W, s.H, s.Size
		case *tg.PhotoSizeProgressive:
			w, h = s.W, s.H
			for _, size := range s.Sizes {
				n = max(n, size)
			}
		}
		if w > 0 && h > 0 && (best == nil || w*h > best.Width*best.Height) {
			kind = s.GetType()
			best = &model.MessageMedia{ID: id + "/" + kind, MIMEType: "image/jpeg", Width: w, Height: h, Size: int64(n)}
		}
	}
	if best == nil && len(preview) > 0 {
		best = &model.MessageMedia{ID: id + "/inline", MIMEType: "image/jpeg"}
	}
	if best != nil {
		best.Preview = preview
	}
	return best
}

// convertPoll is the model's poll of poll with its results, names naming
// who voted.
func convertPoll(poll tg.Poll, results tg.PollResults, names map[int64]string) *model.Poll {
	p := &model.Poll{
		ID: poll.ID, Question: poll.Question.Text, Total: results.TotalVoters,
		Closed: poll.Closed, Quiz: poll.Quiz, Multiple: poll.MultipleChoice, Public: poll.PublicVoters,
		HideResults: poll.HideResultsUntilClose, Creator: poll.Creator, NoRevote: poll.RevotingDisabled,
		Solution: results.Solution,
	}
	if poll.CloseDate != 0 {
		p.CloseDate = time.Unix(int64(poll.CloseDate), 0)
	}
	for _, raw := range poll.Answers {
		a, ok := raw.(*tg.PollAnswer)
		if !ok {
			continue
		}
		answer := model.PollAnswer{Text: a.Text.Text, Option: a.Option}
		for _, r := range results.Results {
			if string(r.Option) == string(a.Option) {
				answer.Voters = r.Voters
				answer.Chosen = r.Chosen
				answer.Correct = r.Correct
			}
		}
		p.Answers = append(p.Answers, answer)
	}
	for _, peer := range results.RecentVoters {
		id := peerID(peer)
		p.Recent = append(p.Recent, model.PollVoter{ID: id, Name: names[id]})
	}
	return p
}

// convertTodo is the model's checklist of media, names naming who
// completed its tasks.
func convertTodo(media *tg.MessageMediaToDo, names map[int64]string) *model.Todo {
	t := &model.Todo{Title: media.Todo.Title.Text, OthersCanAppend: media.Todo.OthersCanAppend, OthersCanComplete: media.Todo.OthersCanComplete}
	for _, item := range media.Todo.List {
		one := model.TodoItem{ID: item.ID, Text: item.Title.Text}
		for _, c := range media.Completions {
			if c.ID == item.ID {
				one.CompletedBy = peerID(c.CompletedBy)
				one.CompletedByName = names[one.CompletedBy]
				one.Completed = time.Unix(int64(c.Date), 0)
			}
		}
		t.Items = append(t.Items, one)
	}
	return t
}

// convertInlineKeyboard turns the rows of the keyboard under a bot's message
// into the model's; what this client does not do stays a disabled "action".
func convertInlineKeyboard(rows []tg.KeyboardInlineButtonRow) [][]model.MessageButton {
	var out [][]model.MessageButton
	for _, r := range rows {
		var row []model.MessageButton
		for _, b := range r.Buttons {
			row = append(row, inlineButton(b.Text, b.Type))
		}
		out = append(out, row)
	}
	return out
}

// inlineButton is a button of a bot's message, or of a rich message, with
// text and type t; what this client does not do stays a disabled "action".
func inlineButton(text string, t tg.InlineButtonTypeClass) model.MessageButton {
	btn := model.MessageButton{Text: text, Kind: "action"}
	switch t := t.(type) {
	case *tg.InlineButtonTypeURL:
		btn.Kind, btn.URL = "url", t.URL
	case *tg.InlineButtonTypeCallback:
		// One that wants the password is left disabled.
		if !t.RequiresPassword {
			btn.Kind, btn.Data = "callback", t.Data
		}
	case *tg.InlineButtonTypeCopy:
		btn.Kind, btn.Copy = "copy", t.CopyText
	case *tg.InlineButtonTypeSwitchInline:
		btn.Kind = "switch_inline"
		btn.Switch = &model.InlineQueryButton{SamePeer: t.SamePeer, Query: t.Query, Peers: inlinePeers(t.PeerTypes)}
	case *tg.InlineButtonTypeWebView:
		btn.Kind, btn.URL = "webview", t.URL
	}
	return btn
}

// convertReplyKeyboard turns the rows of a bot's reply keyboard into the
// model's. A plain button sends its own text; what this client does not do
// stays a disabled "action".
func convertReplyKeyboard(rows []tg.KeyboardButtonRow) [][]model.MessageButton {
	var out [][]model.MessageButton
	for _, r := range rows {
		var row []model.MessageButton
		for _, b := range r.Buttons {
			btn := model.MessageButton{Text: b.Text, Kind: "action"}
			switch t := b.Type.(type) {
			case *tg.ButtonTypeDefault:
				btn.Kind = "text"
			case *tg.ButtonTypeSimpleWebView:
				btn.Kind, btn.URL = "simple_webview", t.URL
			}
			row = append(row, btn)
		}
		out = append(out, row)
	}
	return out
}

// storyInMessage gives out, a message, the story media carries, as
// Telegram Desktop's MediaStory shows it: forwarded, its photo or video
// with its caption; one the account was mentioned in, a line of the
// history. The story Telegram leaves out is asked for later
// (resolveChatStories); one deleted is expired. It returns where its
// media downloads from, by the story itself.
func storyInMessage(out *model.Message, media *tg.MessageMediaStory, names map[int64]string) *fileLocation {
	peer := peerID(media.Peer)
	ref := &model.StoryRef{Peer: peer, ID: media.ID, From: names[peer], Mention: media.ViaMention}
	out.StoryOf = ref
	// The message's own text, empty, is the story's caption.
	out.Kind, out.Text, out.Entities = model.MessageText, "", nil
	if media.ViaMention {
		out.Kind, out.Service = model.MessageService, &model.ServiceAction{Kind: model.ServiceStoryMention}
	}
	switch item := media.Story.(type) {
	case *tg.StoryItem:
		return storyMedia(out, peer, item)
	case *tg.StoryItemDeleted:
		ref.Expired = true
	}
	return nil
}

// storyMedia gives out, a message carrying story item of peer, the
// story's media and caption, and returns where the media downloads from.
func storyMedia(out *model.Message, peer int64, item *tg.StoryItem) *fileLocation {
	shown, loc := convertMessage("", &tg.Message{Media: item.Media}, nil)
	if shown.Media == nil || loc == nil || shown.Kind != model.MessagePhoto && shown.Kind != model.MessageVideo {
		// A story of another kind, as a live one, is not shown.
		out.StoryOf.Expired = true
		return nil
	}
	out.Media, out.StoryOf.Video, out.StoryOf.Expired = shown.Media, shown.Kind == model.MessageVideo, false
	if !out.StoryOf.Mention {
		out.Kind, out.Text, out.Entities = shown.Kind, item.Caption, convertEntities(item.Entities)
	}
	loc.StoryPeer, loc.Story = peer, item.ID
	return loc
}
