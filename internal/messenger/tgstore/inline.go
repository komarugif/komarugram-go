// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"

	"komarugram/internal/messenger/model"
)

// Inline mode (docs/INLINE_BOTS.md): bots asked with `@bot query`, their
// answers turned into model.InlineResult by one converter, which the GIF
// search uses too, and the results sent by sendInline.

// inlineAnswersKept is how many answers inlineState keeps at most: those
// of the queries typed lately, of a session.
const inlineAnswersKept = 64

// inlineState is what the account knows of inline mode for the session:
// the answers that may be reused, by query, until their cache_time ends
// (Telegram Desktop keeps them for the session, and ignores cache_time;
// the mobile clients keep them on disk for it); the usernames found to be
// no inline bots; the GIF search's bot, and the DC of web files, once
// the configuration told them.
type inlineState struct {
	recent    recentInline
	mu        sync.Mutex
	answers   map[inlineKey]model.InlineAnswer
	notInline map[string]bool
	search    *model.InlineBot
	config    *inlineConfig
}

// inlineKey is a query of an answer kept.
type inlineKey struct {
	bot, chat     int64
	query, offset string
}

// inlineConfig is what inline mode takes of help.getConfig.
type inlineConfig struct {
	ratingDecay int
	// webDC is where upload.getWebFile asks for the files bots give by
	// URL; gifBot is the username of the GIF search's bot.
	webDC  int
	gifBot string
}

// keep keeps a, for its query, until it ends; the answers that ended go,
// and the oldest when too many are kept.
func (st *inlineState) keep(k inlineKey, a model.InlineAnswer, now time.Time) {
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.answers == nil {
		st.answers = map[inlineKey]model.InlineAnswer{}
	}
	for key, kept := range st.answers {
		if !now.Before(kept.Until) {
			delete(st.answers, key)
		}
	}
	for len(st.answers) >= inlineAnswersKept {
		var oldest inlineKey
		var until time.Time
		for key, kept := range st.answers {
			if until.IsZero() || kept.Until.Before(until) {
				oldest, until = key, kept.Until
			}
		}
		delete(st.answers, oldest)
	}
	st.answers[k] = a
}

// kept is the answer kept for k while it may be reused.
func (st *inlineState) kept(k inlineKey, now time.Time) (model.InlineAnswer, bool) {
	st.mu.Lock()
	defer st.mu.Unlock()
	a, ok := st.answers[k]
	if ok && !now.Before(a.Until) {
		delete(st.answers, k)
		ok = false
	}
	return a, ok
}

// inlineConfig is what inline mode takes of the configuration, asked
// once a session.
func (s *Store) inlineConfig(ctx context.Context, api *tg.Client) (inlineConfig, error) {
	st := &s.inline
	st.mu.Lock()
	cfg := st.config
	st.mu.Unlock()
	if cfg != nil {
		return *cfg, nil
	}
	raw, err := api.HelpGetConfig(ctx)
	if err != nil {
		return inlineConfig{}, err
	}
	c := inlineConfig{webDC: raw.WebfileDCID, gifBot: raw.GifSearchUsername, ratingDecay: raw.RatingEDecay}
	if c.gifBot == "" {
		c.gifBot = "gif"
	}
	st.mu.Lock()
	st.config = &c
	st.mu.Unlock()
	return c, nil
}

// InlineBot implements model.InlineBotSource: a bot known to the account
// with its placeholder, or found by its username.
func (s *Store) InlineBot(ctx context.Context, chat int64, username string) (model.InlineBot, error) {
	if model.IsSecretDialog(chat) {
		return model.InlineBot{}, errUnknownPeer
	}
	return s.inlineBot(ctx, username, true)
}

// inlineBot finds the bot of username; of inline mode alone when inline,
// as every client takes a bot without a placeholder for one that does not
// answer queries.
func (s *Store) inlineBot(ctx context.Context, username string, inline bool) (model.InlineBot, error) {
	username = strings.TrimPrefix(username, "@")
	if username == "" {
		return model.InlineBot{}, model.ErrNotInlineBot
	}
	lower := strings.ToLower(username)
	c := s.history
	c.mu.Lock()
	api := c.api
	for _, p := range c.peers {
		if p.Kind == "user" && p.Rights.Bot && strings.ToLower(p.Username) == lower && (p.InlinePlaceholder != "" || !inline) {
			c.mu.Unlock()
			return model.InlineBot{ID: p.key(), Username: p.Username, Placeholder: p.InlinePlaceholder}, nil
		}
	}
	c.mu.Unlock()
	st := &s.inline
	st.mu.Lock()
	known := inline && st.notInline[lower]
	st.mu.Unlock()
	if known {
		return model.InlineBot{}, model.ErrNotInlineBot
	}
	if api == nil {
		return model.InlineBot{}, errNotConnected
	}
	resolved, err := api.ContactsResolveUsername(ctx, &tg.ContactsResolveUsernameRequest{Username: username})
	if tgerr.Is(err, "USERNAME_NOT_OCCUPIED", "USERNAME_INVALID") {
		err = model.ErrNotInlineBot
	}
	if err != nil {
		return model.InlineBot{}, err
	}
	s.rememberPeers(resolved.Users, resolved.Chats)
	if p, ok := resolved.Peer.(*tg.PeerUser); ok {
		for _, raw := range resolved.Users {
			u, ok := raw.(*tg.User)
			if !ok || u.ID != p.UserID || !u.Bot {
				continue
			}
			placeholder, _ := u.GetBotInlinePlaceholder()
			if inline && placeholder == "" {
				break
			}
			return model.InlineBot{ID: peerID(p), Username: userUsername(u), Placeholder: placeholder}, nil
		}
	}
	if inline {
		st.mu.Lock()
		if st.notInline == nil {
			st.notInline = map[string]bool{}
		}
		st.notInline[lower] = true
		st.mu.Unlock()
	}
	return model.InlineBot{}, model.ErrNotInlineBot
}

// gifSearchBot is the bot the configuration names for the GIF search,
// found once a session, as Telegram Desktop finds it.
func (s *Store) gifSearchBot(ctx context.Context, api *tg.Client) (model.InlineBot, error) {
	st := &s.inline
	st.mu.Lock()
	bot := st.search
	st.mu.Unlock()
	if bot != nil {
		return *bot, nil
	}
	cfg, err := s.inlineConfig(ctx, api)
	if err != nil {
		return model.InlineBot{}, err
	}
	found, err := s.inlineBot(ctx, cfg.gifBot, false)
	if errors.Is(err, model.ErrNotInlineBot) {
		err = errors.New("GIF search provider unavailable")
	}
	if err != nil {
		return model.InlineBot{}, err
	}
	st.mu.Lock()
	st.search = &found
	st.mu.Unlock()
	return found, nil
}

// CachedInlineResults lets the composer skip its typing delay on a hit.
func (s *Store) CachedInlineResults(q model.InlineQuery) (model.InlineAnswer, bool) {
	if model.IsSecretDialog(q.Chat) {
		return model.InlineAnswer{}, false
	}
	return s.inline.kept(inlineKey{bot: q.Bot, chat: q.Chat, query: q.Query, offset: q.Offset}, time.Now())
}

// InlineResults implements model.InlineBotSource. The query goes with the
// chat it is typed in and never with a location, also to a bot that asks
// for one (bot_inline_geo): the client sends none (docs/INLINE_BOTS.md,
// decision 1).
func (s *Store) InlineResults(ctx context.Context, q model.InlineQuery) (model.InlineAnswer, error) {
	if model.IsSecretDialog(q.Chat) {
		return model.InlineAnswer{}, errUnknownPeer
	}
	key := inlineKey{bot: q.Bot, chat: q.Chat, query: q.Query, offset: q.Offset}
	if a, ok := s.inline.kept(key, time.Now()); ok {
		return a, nil
	}
	c := s.history
	c.mu.Lock()
	api := c.api
	bot, known := c.peers[q.Bot]
	var peer tg.InputPeerClass = &tg.InputPeerEmpty{}
	if q.Chat != 0 {
		real, _ := c.threadChat(q.Chat)
		if p, ok := c.peers[real]; ok {
			peer = p.input()
		}
	}
	c.mu.Unlock()
	if api == nil {
		return model.InlineAnswer{}, errNotConnected
	}
	if !known || bot.Kind != "user" {
		return model.InlineAnswer{}, model.ErrNotInlineBot
	}
	cfg, err := s.inlineConfig(ctx, api)
	if err != nil {
		return model.InlineAnswer{}, err
	}
	res, err := api.MessagesGetInlineBotResults(ctx, &tg.MessagesGetInlineBotResultsRequest{Bot: &tg.InputUser{UserID: bot.ID, AccessHash: bot.Hash}, Peer: peer, Query: q.Query, Offset: q.Offset})
	if err != nil {
		return model.InlineAnswer{}, err
	}
	now := time.Now()
	a := s.inlineAnswer(ctx, q.Bot, res, cfg.webDC, now)
	if res.CacheTime > 0 {
		s.inline.keep(key, a, now)
	}
	return a, nil
}

// inlineAnswer is res, of bot, as the model has it; the media of its
// results are located for downloads, as the history's are.
func (s *Store) inlineAnswer(ctx context.Context, bot int64, res *tg.MessagesBotResults, webDC int, now time.Time) model.InlineAnswer {
	s.rememberPeers(res.Users, nil)
	a := model.InlineAnswer{QueryID: res.QueryID, Bot: bot, Gallery: res.Gallery, Next: res.NextOffset, Until: now.Add(time.Duration(res.CacheTime) * time.Second)}
	if sw, ok := res.GetSwitchPm(); ok {
		a.Switch = &model.InlineSwitch{Text: sw.Text, StartParam: sw.StartParam}
	} else if wv, ok := res.GetSwitchWebview(); ok {
		a.Switch = &model.InlineSwitch{Text: wv.Text, URL: wv.URL}
	}
	c := s.history
	c.mu.Lock()
	account, cache := c.account, c.cache
	names, _ := c.peerNames()
	c.mu.Unlock()
	refs := map[string]fileLocation{}
	var inlines []*model.MessageMedia
	kinds := map[string]model.MediaKind{}
	for _, raw := range res.Results {
		start := len(inlines)
		if r, ok := inlineResult(account, raw, webDC, names, refs, &inlines); ok {
			for _, item := range inlines[start:] {
				k := model.KindOfMessage(r.ContentKind)
				if k == model.MediaUnknown {
					k = r.Message.CachedKind(item.ID)
				}
				kinds[item.ID] = k
			}
			a.Results = append(a.Results, r)
		}
	}
	c.mu.Lock()
	for id, ref := range refs {
		c.refs[id] = ref
	}
	c.mu.Unlock()
	if cache != nil {
		values := make(map[string]any, len(refs))
		for id, ref := range refs {
			values["ref/"+id] = ref
		}
		if len(values) > 0 {
			_ = cache.PutAll(ctx, values)
		}
		for _, inline := range inlines {
			_ = cache.SaveMediaKind(ctx, inline.ID, inline.Preview, kinds[inline.ID])
		}
	}
	return a
}

// inlineKinds are the types of results Telegram Desktop draws
// (inline_bot_result.cpp, kStringToTypeMap); a result of another is
// dropped.
var inlineKinds = map[string]model.InlineResultKind{
	"article": model.InlineArticle,
	"photo":   model.InlinePhoto,
	"gif":     model.InlineGIF,
	"sticker": model.InlineSticker,
	"video":   model.InlineVideo,
	"audio":   model.InlineAudio,
	"voice":   model.InlineAudio,
	"file":    model.InlineFile,
	"contact": model.InlineContact,
	"geo":     model.InlineGeo,
	"venue":   model.InlineVenue,
	"game":    model.InlineGame,
}

// inlineResult is raw as the model has it, its media's locations put in
// refs and its inline thumbnails in inlines; false for a result Telegram
// Desktop drops (Result::Create returns nullptr, or its send data is not
// valid): of an unknown type, without the media its type needs, or
// sending nothing.
func inlineResult(account string, raw tg.BotInlineResultClass, webDC int, names map[int64]string, refs map[string]fileLocation, inlines *[]*model.MessageMedia) (model.InlineResult, bool) {
	send := raw.GetSendMessage()
	kind, ok := inlineKinds[raw.GetType()]
	if _, widget := send.(*tg.BotInlineMessageWidget); widget {
		kind, ok = model.InlineWidget, true
	}
	if !ok || send == nil {
		return model.InlineResult{}, false
	}
	out := model.InlineResult{ID: raw.GetID(), Kind: kind}
	out.Title, _ = raw.GetTitle()
	out.Description, _ = raw.GetDescription()
	locate := func(media *model.MessageMedia, ref *fileLocation) {
		if media != nil && ref != nil {
			if inline := addMediaRefs(refs, media, *ref); inline != nil {
				*inlines = append(*inlines, inline)
			}
		}
	}
	switch r := raw.(type) {
	case *tg.BotInlineResult:
		out.URL = r.URL
		// A page given as the content (a video on a site) is no media,
		// unless the result is a photo (Telegram Desktop's
		// documentFromWeb and photoFromWeb).
		if content, ok := r.GetContent(); ok && (kind == model.InlinePhoto || content.GetMimeType() != "text/html") {
			out.Content = webMedia(content, webDC, refs)
			out.ContentKind = webKind(kind, raw.GetType(), content.GetMimeType())
			if kind == model.InlineAudio || kind == model.InlineFile {
				for _, attr := range content.GetAttributes() {
					if audio, ok := attr.(*tg.DocumentAttributeAudio); ok {
						out.ContentKind = model.MessageMusic
						if audio.Voice || raw.GetType() == "voice" {
							out.ContentKind = model.MessageVoice
						}
					}
				}
			}
		}
		if thumb, ok := r.GetThumb(); ok {
			out.Thumb = webMedia(thumb, webDC, refs)
		}
	case *tg.BotInlineMediaResult:
		var media tg.MessageMediaClass
		if p, ok := r.GetPhoto(); ok {
			if _, ok := p.(*tg.Photo); !ok {
				return model.InlineResult{}, false
			}
			media = &tg.MessageMediaPhoto{Photo: p}
		}
		if d, ok := r.GetDocument(); ok {
			doc, ok := d.(*tg.Document)
			if !ok {
				return model.InlineResult{}, false
			}
			out.DocumentID = doc.ID
			media = &tg.MessageMediaDocument{Document: d}
		}
		if media != nil {
			m, ref := convertMessage(account, &tg.Message{Media: media}, names)
			out.Content, out.ContentKind = m.Media, m.Kind
			if kind == model.InlineAudio && m.Kind == model.MessageFile && m.Media != nil {
				out.ContentKind = webKind(kind, raw.GetType(), m.Media.MIMEType)
			}
			locate(m.Media, ref)
		}
		if out.Content != nil {
			out.Thumb = out.Content.Thumbnail
		}
	}
	switch kind {
	case model.InlinePhoto:
		if out.Content == nil || out.ContentKind != model.MessagePhoto {
			return model.InlineResult{}, false
		}
	case model.InlineAudio, model.InlineFile, model.InlineSticker, model.InlineGIF:
		if out.Content == nil || out.ContentKind == model.MessagePhoto {
			return model.InlineResult{}, false
		}
	}
	// What the result sends, as the message Telegram makes of it, through
	// the history's own converter; the media are the result's.
	msg := &tg.Message{}
	if markup, ok := send.GetReplyMarkup(); ok {
		msg.ReplyMarkup = markup
	}
	var rich *tg.RichMessage
	switch m := send.(type) {
	case *tg.BotInlineMessageMediaAuto:
		// A game is made of the result in Telegram Desktop; the client
		// has no games (docs/INLINE_BOTS.md, 4.4).
		if out.Content == nil && kind != model.InlineGame {
			return model.InlineResult{}, false
		}
		msg.Message, msg.Entities, msg.InvertMedia = m.Message, m.Entities, m.InvertMedia
	case *tg.BotInlineMessageText:
		if m.Message == "" {
			return model.InlineResult{}, false
		}
		msg.Message, msg.Entities, msg.InvertMedia = m.Message, m.Entities, m.InvertMedia
	case *tg.BotInlineMessageMediaWebPage:
		// Text, as Telegram Desktop shows it until Telegram has the
		// message with its preview.
		if m.Message == "" {
			return model.InlineResult{}, false
		}
		msg.Message, msg.Entities, msg.InvertMedia = m.Message, m.Entities, m.InvertMedia
	case *tg.BotInlineMessageMediaGeo:
		geo, ok := m.Geo.(*tg.GeoPoint)
		if !ok {
			return model.InlineResult{}, false
		}
		if m.Period > 0 {
			live := &tg.MessageMediaGeoLive{Geo: geo, Period: m.Period}
			if heading, ok := m.GetHeading(); ok {
				live.SetHeading(heading)
			}
			if radius, ok := m.GetProximityNotificationRadius(); ok {
				live.SetProximityNotificationRadius(radius)
			}
			msg.Media = live
		} else {
			msg.Media = &tg.MessageMediaGeo{Geo: geo}
		}
	case *tg.BotInlineMessageMediaVenue:
		geo, ok := m.Geo.(*tg.GeoPoint)
		if !ok {
			return model.InlineResult{}, false
		}
		msg.Media = &tg.MessageMediaVenue{Geo: geo, Title: m.Title, Address: m.Address, Provider: m.Provider, VenueID: m.VenueID, VenueType: m.VenueType}
	case *tg.BotInlineMessageMediaContact:
		if m.FirstName == "" && m.LastName == "" || m.PhoneNumber == "" {
			return model.InlineResult{}, false
		}
		msg.Media = &tg.MessageMediaContact{PhoneNumber: m.PhoneNumber, FirstName: m.FirstName, LastName: m.LastName, Vcard: m.Vcard}
	case *tg.BotInlineMessageMediaInvoice:
		out.Invoice = true
		invoice := &tg.MessageMediaInvoice{ShippingAddressRequested: m.ShippingAddressRequested, Test: m.Test, Title: m.Title, Description: m.Description, Currency: m.Currency, TotalAmount: m.TotalAmount}
		if photo, ok := m.GetPhoto(); ok {
			invoice.SetPhoto(photo)
		}
		msg.Media = invoice
	case *tg.BotInlineMessageRichMessage:
		msg.SetRichMessage(m.RichMessage)
		rich = &m.RichMessage
	case *tg.BotInlineMessageWidget:
		// HTML widgets are not in this client: the message's text stands
		// for the widget, as it does in the history.
		msg.Message, msg.Entities, msg.InvertMedia = m.Message, m.Entities, m.InvertMedia
	default:
		return model.InlineResult{}, false
	}
	shown, ref := convertMessage(account, msg, names)
	locate(shown.Media, ref)
	if rich != nil {
		*inlines = append(*inlines, richRefs(*rich, refs)...)
	}
	if _, auto := send.(*tg.BotInlineMessageMediaAuto); auto && out.Content != nil {
		shown.Kind, shown.Media = out.ContentKind, out.Content
		if result, ok := raw.(*tg.BotInlineMediaResult); ok && result.Transcribed && shown.Text != "" &&
			(shown.Kind == model.MessageVoice || shown.Kind == model.MessageRound) {
			attachTranscript(&shown, shown.Kind == model.MessageRound, result.TranscriptionTimestamps)
		}
	}
	shown.Key = model.MessageKey{}
	out.Message = shown
	return out, true
}

// webMedia is a file a bot gives by URL, located in refs: Telegram's
// proxy (with an access hash) or the site itself serve it, through
// upload.getWebFile on the configuration's webfile_dc_id.
func webMedia(doc tg.WebDocumentClass, dc int, refs map[string]fileLocation) *model.MessageMedia {
	id := fmt.Sprintf("inline/%x", sha256.Sum256([]byte(doc.GetURL())))
	m := &model.MessageMedia{ID: id, MIMEType: doc.GetMimeType(), Size: int64(doc.GetSize())}
	for _, attr := range doc.GetAttributes() {
		switch a := attr.(type) {
		case *tg.DocumentAttributeVideo:
			m.Width, m.Height = a.W, a.H
			m.Duration = time.Duration(a.Duration * float64(time.Second))
		case *tg.DocumentAttributeImageSize:
			m.Width, m.Height = a.W, a.H
		case *tg.DocumentAttributeAudio:
			m.Duration = time.Duration(a.Duration) * time.Second
			m.Title, m.Performer = a.Title, a.Performer
			m.Waveform = a.Waveform
		case *tg.DocumentAttributeFilename:
			m.FileName = a.FileName
		}
	}
	ref := fileLocation{WebURL: doc.GetURL(), DC: dc}
	if d, ok := doc.(*tg.WebDocument); ok {
		ref.WebHash = d.AccessHash
	} else {
		ref.WebNoProxy = true
	}
	refs[id] = ref
	return m
}

// webKind is what a file on the web is, as the result's kind tells, or
// its MIME type where the kind tells nothing of it (an article's).
func webKind(kind model.InlineResultKind, typ, mime string) model.MessageKind {
	switch kind {
	case model.InlinePhoto:
		return model.MessagePhoto
	case model.InlineGIF:
		return model.MessageGIF
	case model.InlineSticker:
		return model.MessageSticker
	case model.InlineVideo:
		return model.MessageVideo
	case model.InlineAudio:
		if typ == "voice" {
			return model.MessageVoice
		}
		return model.MessageMusic
	case model.InlineFile:
		return model.MessageFile
	}
	switch {
	case strings.HasPrefix(mime, "image/"):
		return model.MessagePhoto
	case strings.HasPrefix(mime, "video/"):
		return model.MessageVideo
	}
	return model.MessageFile
}

// inlineExpired tells the errors of sendInlineBotResult that say the
// answer is too old: the result must be chosen again, from a new one.
func inlineExpired(err error) bool {
	return tgerr.Is(err, "INLINE_RESULT_EXPIRED", "QUERY_ID_EMPTY", "RESULT_ID_INVALID")
}

// sendInline sends the result c chose: as it is, or without "via @bot"
// when it is the GIF search's.
func (s *Store) sendInline(ctx context.Context, api *tg.Client, peer peerRecord, replyTo tg.InputReplyToClass, msg model.OutgoingMessage, c model.InlineChoice, outgoing *outgoingEntry) error {
	req := &tg.MessagesSendInlineBotResultRequest{Silent: msg.Silent, Peer: peer.input(), RandomID: msg.RandomID, QueryID: c.QueryID, ID: c.ResultID, HideVia: c.HideVia, ClearDraft: msg.Inline != nil && !c.Prepared && s.outgoingClearDraft(outgoing)}
	if replyTo != nil {
		req.SetReplyTo(replyTo)
	}
	date, err := s.scheduleRequest(outgoing, req, sendLaterFileAfter)
	if err != nil {
		return err
	}
	res, err := api.MessagesSendInlineBotResult(ctx, req)
	if inlineExpired(err) {
		return fmt.Errorf("%w: %w", model.ErrInlineExpired, err)
	}
	if err != nil {
		return fmt.Errorf("send: %w", err)
	}
	if err := s.acceptOutgoing(ctx, outgoing, res, []int64{msg.RandomID}, date); err != nil {
		return err
	}
	if req.ClearDraft && s.outgoingClearDraft(outgoing) {
		s.setDraft(outgoing.Chat, nil)
	}
	_ = s.Handle(ctx, res)
	if !c.HideVia && !c.Prepared {
		s.bumpInlineBot(c.Bot, time.Now())
	}
	return nil
}
