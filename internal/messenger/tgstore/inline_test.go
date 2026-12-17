// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"

	"komarugram/internal/messenger/model"
)

// inlineStore is a store with a chat (5) and an inline bot (77) known, whose
// API answers botResults with res and counts the queries.
func inlineStore(t *testing.T, res *tg.MessagesBotResults, asked *int) *Store {
	t.Helper()
	s := testStore(t)
	s.history.peers[5] = peerRecord{Kind: "user", ID: 5, Hash: 55}
	s.history.peers[77] = peerRecord{Kind: "user", ID: 77, Hash: 7, Username: "pics", InlinePlaceholder: "Search", Rights: peerRights{Known: true, Bot: true}}
	s.history.histories[5] = &model.History{}
	s.history.api = composerAPI(func(in bin.Encoder) (bin.Encoder, error) {
		switch r := in.(type) {
		case *tg.HelpGetConfigRequest:
			return &tg.Config{WebfileDCID: 4}, nil
		case *tg.MessagesGetInlineBotResultsRequest:
			*asked++
			if _, ok := r.GetGeoPoint(); ok {
				t.Error("a location went with the query")
			}
			if p, ok := r.Peer.(*tg.InputPeerUser); !ok || p.UserID != 5 {
				t.Errorf("asked from %+v", r.Peer)
			}
			return res, nil
		}
		return nil, fmt.Errorf("unexpected %T", in)
	})
	return s
}

func TestInlineAudioDocuments(t *testing.T) {
	voice := &tg.DocumentAttributeAudio{Voice: true, Duration: 4, Waveform: []byte{1, 2, 3}}
	res := &tg.MessagesBotResults{QueryID: 9, Results: []tg.BotInlineResultClass{
		&tg.BotInlineResult{ID: "web", Type: "file", Content: &tg.WebDocumentNoProxy{
			URL: "https://example.com/voice.ogg", MimeType: "audio/ogg", Size: 100,
			Attributes: []tg.DocumentAttributeClass{voice},
		}, SendMessage: &tg.BotInlineMessageText{Message: "link"}},
		&tg.BotInlineMediaResult{ID: "voice", Type: "voice", Document: &tg.Document{
			ID: 10, AccessHash: 1, MimeType: "audio/ogg",
		}, SendMessage: &tg.BotInlineMessageMediaAuto{}},
		&tg.BotInlineMediaResult{ID: "track", Type: "audio", Document: &tg.Document{
			ID: 11, AccessHash: 2, MimeType: "audio/mpeg",
			Attributes: []tg.DocumentAttributeClass{&tg.DocumentAttributeAudio{Title: "Track", Performer: "Band"}},
		}, SendMessage: &tg.BotInlineMessageMediaAuto{}},
	}}
	s := inlineStore(t, res, new(int))
	a, err := s.InlineResults(t.Context(), model.InlineQuery{Chat: 5, Bot: 77})
	if err != nil || len(a.Results) != 3 {
		t.Fatalf("audio results %v: %v", a.Results, err)
	}
	if r := a.Results[0]; r.ContentKind != model.MessageVoice || len(r.Content.Waveform) != 3 || r.Message.Text != "link" || r.Message.Media != nil {
		t.Fatalf("web voice or send payload lost: %+v", r)
	}
	if r := a.Results[1]; r.ContentKind != model.MessageVoice || r.Message.Kind != model.MessageVoice {
		t.Fatalf("voice without audio attributes: %+v", r)
	}
	if r := a.Results[2]; r.ContentKind != model.MessageMusic || r.Content.Title != "Track" || r.Content.Performer != "Band" {
		t.Fatalf("track metadata lost: %+v", r)
	}
}

// The results of every kind come through one converter, as Telegram
// Desktop reads them: those it drops are dropped, and each sends the
// message Telegram will make of it.
func TestInlineResultsOfEveryKind(t *testing.T) {
	web := func(url, mime string) *tg.WebDocumentNoProxy {
		return &tg.WebDocumentNoProxy{URL: url, MimeType: mime, Size: 10, Attributes: []tg.DocumentAttributeClass{&tg.DocumentAttributeImageSize{W: 64, H: 48}}}
	}
	point := &tg.GeoPoint{Lat: 55.75, Long: 37.62}
	res := &tg.MessagesBotResults{QueryID: 9, NextOffset: "10", CacheTime: 0, Gallery: true, Results: []tg.BotInlineResultClass{
		&tg.BotInlineResult{ID: "article", Type: "article", Title: "Title", Description: "About", URL: "https://example.com/a", Thumb: web("https://example.com/t.jpg", "image/jpeg"),
			SendMessage: &tg.BotInlineMessageText{Message: "hello", Entities: []tg.MessageEntityClass{&tg.MessageEntityBold{Offset: 0, Length: 5}}, ReplyMarkup: &tg.ReplyInlineMarkup{Rows: []tg.KeyboardInlineButtonRow{{Buttons: []tg.KeyboardInlineButton{{Text: "Open", Type: &tg.InlineButtonTypeURL{URL: "https://example.com"}}}}}}}},
		&tg.BotInlineResult{ID: "gif", Type: "gif", Content: web("https://example.com/a.mp4", "video/mp4"), SendMessage: &tg.BotInlineMessageMediaAuto{Message: "caption"}},
		&tg.BotInlineMediaResult{ID: "photo", Type: "photo", Photo: &tg.Photo{ID: 3, AccessHash: 4, Sizes: []tg.PhotoSizeClass{&tg.PhotoSize{Type: "x", W: 800, H: 600, Size: 100}}}, SendMessage: &tg.BotInlineMessageMediaAuto{}},
		&tg.BotInlineMediaResult{ID: "file", Type: "file", Document: &tg.Document{ID: 8, AccessHash: 1, MimeType: "application/pdf", Attributes: []tg.DocumentAttributeClass{&tg.DocumentAttributeFilename{FileName: "a.pdf"}}}, SendMessage: &tg.BotInlineMessageMediaAuto{}},
		&tg.BotInlineResult{ID: "geo", Type: "geo", SendMessage: &tg.BotInlineMessageMediaGeo{Geo: point}},
		&tg.BotInlineResult{ID: "venue", Type: "venue", SendMessage: &tg.BotInlineMessageMediaVenue{Geo: point, Title: "Square", Address: "Moscow"}},
		&tg.BotInlineResult{ID: "contact", Type: "contact", SendMessage: &tg.BotInlineMessageMediaContact{PhoneNumber: "+100", FirstName: "Ann"}},
		&tg.BotInlineResult{ID: "widget", Type: "article", SendMessage: &tg.BotInlineMessageWidget{Message: "widget"}},
		&tg.BotInlineResult{ID: "bill", Type: "article", SendMessage: &tg.BotInlineMessageMediaInvoice{Title: "Bill", Currency: "XTR", TotalAmount: 1}},
		// Dropped: an unknown type, a sticker with no document, a photo
		// that is empty, a contact with no phone, a text with none.
		&tg.BotInlineResult{ID: "unknown", Type: "location", SendMessage: &tg.BotInlineMessageText{Message: "x"}},
		&tg.BotInlineResult{ID: "sticker", Type: "sticker", SendMessage: &tg.BotInlineMessageMediaAuto{}},
		&tg.BotInlineMediaResult{ID: "empty", Type: "photo", Photo: &tg.PhotoEmpty{ID: 1}, SendMessage: &tg.BotInlineMessageMediaAuto{}},
		&tg.BotInlineResult{ID: "nophone", Type: "contact", SendMessage: &tg.BotInlineMessageMediaContact{FirstName: "Ann"}},
		&tg.BotInlineResult{ID: "notext", Type: "article", SendMessage: &tg.BotInlineMessageText{}},
	}}
	res.SetSwitchPm(tg.InlineBotSwitchPM{Text: "Settings", StartParam: "inline"})
	asked := 0
	s := inlineStore(t, res, &asked)
	a, err := s.InlineResults(context.Background(), model.InlineQuery{Chat: 5, Bot: 77, Query: "q"})
	if err != nil {
		t.Fatal(err)
	}
	if a.QueryID != 9 || a.Bot != 77 || a.Next != "10" || !a.Gallery || a.Switch == nil || a.Switch.StartParam != "inline" {
		t.Fatalf("answer %+v", a)
	}
	got := map[string]model.InlineResult{}
	var ids []string
	for _, r := range a.Results {
		got[r.ID] = r
		ids = append(ids, r.ID)
	}
	if fmt.Sprint(ids) != "[article gif photo file geo venue contact widget bill]" || !got["bill"].Invoice {
		t.Fatalf("results %v", ids)
	}
	article := got["article"]
	if article.Kind != model.InlineArticle || article.Title != "Title" || article.URL != "https://example.com/a" || article.Thumb == nil || article.Content != nil {
		t.Fatalf("article %+v", article)
	}
	if m := article.Message; m.Text != "hello" || len(m.Entities) != 1 || len(m.Buttons) != 1 {
		t.Fatalf("article sends %+v", m)
	}
	gif := got["gif"]
	if gif.ContentKind != model.MessageGIF || gif.Message.Kind != model.MessageGIF || gif.Message.Media != gif.Content || gif.Message.Text != "caption" {
		t.Fatalf("gif %+v", gif)
	}
	if photo := got["photo"]; photo.Kind != model.InlinePhoto || photo.Message.Kind != model.MessagePhoto || photo.Content == nil {
		t.Fatalf("photo %+v", photo)
	}
	if file := got["file"]; file.DocumentID != 8 || file.Message.Kind != model.MessageFile || file.Message.Media.FileName != "a.pdf" {
		t.Fatalf("file %+v", file)
	}
	// What the history draws of them (stage 2).
	if geo, venue, contact := got["geo"].Message, got["venue"].Message, got["contact"].Message; geo.Place == nil || venue.Place == nil || venue.Place.Title != "Square" || contact.Contact == nil || contact.Contact.Phone != "+100" {
		t.Fatalf("geo %+v, venue %+v, contact %+v", geo.Place, venue.Place, contact.Contact)
	}
	if w := got["widget"]; w.Kind != model.InlineWidget || w.Message.Text != "widget" {
		t.Fatalf("widget %+v", w)
	}
	// Where their media download from, as the history's.
	s.history.mu.Lock()
	ref, ok := s.history.refs[gif.Content.ID]
	_, thumb := s.history.refs[article.Thumb.ID]
	_, photo := s.history.refs[got["photo"].Content.ID]
	s.history.mu.Unlock()
	if !ok || ref.WebURL != "https://example.com/a.mp4" || ref.DC != 4 || !ref.WebNoProxy || !thumb || !photo {
		t.Fatalf("media not located: %+v %v %v %v", ref, ok, thumb, photo)
	}
}

// An answer is reused for its query while its cache_time lasts, and only
// then: each page and each query is its own.
func TestInlineAnswersKeptForTheirTime(t *testing.T) {
	asked := 0
	res := &tg.MessagesBotResults{QueryID: 1, CacheTime: 300, Results: []tg.BotInlineResultClass{&tg.BotInlineResult{ID: "a", Type: "article", SendMessage: &tg.BotInlineMessageText{Message: "a"}}}}
	s := inlineStore(t, res, &asked)
	ctx := context.Background()
	q := model.InlineQuery{Chat: 5, Bot: 77, Query: "cat"}
	for range 2 {
		if _, err := s.InlineResults(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	if asked != 1 {
		t.Fatalf("asked %d times for one query", asked)
	}
	q.Offset = "next"
	if _, err := s.InlineResults(ctx, q); err != nil || asked != 2 {
		t.Fatalf("next page from the first: %d %v", asked, err)
	}
	// Ended, it is asked again.
	key := inlineKey{bot: 77, chat: 5, query: "cat"}
	s.inline.mu.Lock()
	a := s.inline.answers[key]
	a.Until = time.Now().Add(-time.Second)
	s.inline.answers[key] = a
	s.inline.mu.Unlock()
	q.Offset = ""
	if _, err := s.InlineResults(ctx, q); err != nil || asked != 3 {
		t.Fatalf("ended answer reused: %d %v", asked, err)
	}
	// An answer of no cache_time is not kept.
	res.CacheTime = 0
	q.Query = "dog"
	for range 2 {
		if _, err := s.InlineResults(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	if asked != 5 {
		t.Fatalf("an answer of no cache_time was kept: %d", asked)
	}
}

// A bot is of inline mode when it has a placeholder: one without is found
// once, and not asked for again.
func TestInlineBotNeedsAPlaceholder(t *testing.T) {
	s := testStore(t)
	resolved := 0
	s.history.api = composerAPI(func(in bin.Encoder) (bin.Encoder, error) {
		r, ok := in.(*tg.ContactsResolveUsernameRequest)
		if !ok {
			return nil, fmt.Errorf("unexpected %T", in)
		}
		resolved++
		bot := &tg.User{ID: 30, AccessHash: 3, Bot: true, Username: r.Username}
		if r.Username == "Pics" {
			bot.SetBotInlinePlaceholder("Search pictures")
		}
		return &tg.ContactsResolvedPeer{Peer: &tg.PeerUser{UserID: 30}, Users: []tg.UserClass{bot}}, nil
	})
	ctx := context.Background()
	bot, err := s.InlineBot(ctx, 5, "@Pics")
	if err != nil || bot.ID != 30 || bot.Placeholder != "Search pictures" || bot.Username != "Pics" {
		t.Fatalf("bot %+v %v", bot, err)
	}
	// Known now, by its username in any case.
	if again, err := s.InlineBot(ctx, 5, "pics"); err != nil || again != bot || resolved != 1 {
		t.Fatalf("known bot asked for again: %+v %v %d", again, err, resolved)
	}
	for range 2 {
		if _, err := s.InlineBot(ctx, 5, "plain"); !errors.Is(err, model.ErrNotInlineBot) {
			t.Fatalf("a bot without a placeholder: %v", err)
		}
	}
	if resolved != 2 {
		t.Fatalf("resolved %d times", resolved)
	}
}

// A result is sent as chosen, shown at once with "via @bot"; the GIF
// search's goes without it, as Telegram Desktop sends them.
func TestSendInlineResult(t *testing.T) {
	s := testStore(t)
	s.chats = []model.Chat{{ID: 5, Draft: &model.Draft{Text: "@pics test", Date: time.Unix(1, 0)}}}
	s.history.peers[5] = peerRecord{Kind: "user", ID: 5, Hash: 55}
	s.history.histories[5] = &model.History{}
	var sent []*tg.MessagesSendInlineBotResultRequest
	s.history.api = composerAPI(func(in bin.Encoder) (bin.Encoder, error) {
		if r, ok := in.(*tg.MessagesSendInlineBotResultRequest); ok {
			sent = append(sent, r)
			return nil, tgerr.New(400, "CHAT_WRITE_FORBIDDEN")
		}
		return nil, fmt.Errorf("unexpected %T", in)
	})
	ctx := context.Background()
	choice := (model.InlineAnswer{QueryID: 9, Bot: 77}).Choose(model.InlineResult{ID: "r", Message: model.Message{Text: "hello"}}, "pics")
	if err := s.Send(ctx, 5, model.OutgoingMessage{RandomID: 1, Inline: choice}); err == nil {
		t.Fatal("refused send lost")
	}
	gif := model.PickerItem{ID: "inline/x", Media: model.Message{Kind: model.MessageGIF, Media: &model.MessageMedia{ID: "inline/x"}}, Inline: &model.InlineChoice{Bot: 78, QueryID: 10, ResultID: "g", HideVia: true}}
	if err := s.Send(ctx, 5, model.OutgoingMessage{RandomID: 2, Item: &gif}); err == nil {
		t.Fatal("refused send lost")
	}
	if len(sent) != 2 || sent[0].QueryID != 9 || sent[0].ID != "r" || sent[0].HideVia || !sent[0].ClearDraft || sent[1].ClearDraft || sent[1].QueryID != 10 || !sent[1].HideVia {
		t.Fatalf("sent %+v", sent)
	}
	shown := s.History(5).Messages
	if len(shown) != 2 || shown[0].Text != "hello" || shown[0].ViaBotID != 77 || shown[0].ViaBot != "pics" || shown[1].ViaBotID != 0 || shown[1].Kind != model.MessageGIF {
		t.Fatalf("shown %+v", shown)
	}
}

// A result chosen too long ago fails for good, and says to choose it again.
func TestInlineResultExpiredFailsForGood(t *testing.T) {
	s := testStore(t)
	s.history.peers[5] = peerRecord{Kind: "user", ID: 5, Hash: 55}
	s.history.histories[5] = &model.History{}
	s.history.api = composerAPI(func(in bin.Encoder) (bin.Encoder, error) {
		return nil, tgerr.New(400, "INLINE_RESULT_EXPIRED")
	})
	choice := &model.InlineChoice{Bot: 77, QueryID: 9, ResultID: "r", Shown: &model.Message{Text: "hello"}}
	err := s.Send(context.Background(), 5, model.OutgoingMessage{RandomID: 1, Inline: choice})
	if !errors.Is(err, model.ErrInlineExpired) {
		t.Fatalf("error %v", err)
	}
	if _, retry := outgoingRetry(err, 0); retry {
		t.Fatal("an expired result is tried again")
	}
	if f, ok := s.TakeSendFailure(); !ok || !f.InlineExpired {
		t.Fatalf("told %+v %v", f, ok)
	}
}

// A message sent through a bot, from any client, names the bot by its
// username.
func TestMessageViaBotNamesItsUsername(t *testing.T) {
	s := testStore(t)
	s.rememberPeers([]tg.UserClass{&tg.User{ID: 77, AccessHash: 7, Bot: true, Username: "pics", FirstName: "Pictures"}}, nil)
	raw := &tg.Message{ID: 1, PeerID: &tg.PeerUser{UserID: 5}, Message: "hi"}
	raw.SetViaBotID(77)
	msgs, err := s.convert(context.Background(), []tg.MessageClass{raw}, true, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) != 1 || msgs[0].ViaBotID != 77 || msgs[0].ViaBot != "pics" {
		t.Fatalf("converted %+v", msgs)
	}
}

func TestInlineSwitch(t *testing.T) {
	btn := inlineButton("Search", &tg.InlineButtonTypeSwitchInline{SamePeer: true, Query: "here", PeerTypes: []tg.InlineQueryPeerTypeClass{&tg.InlineQueryPeerTypeSameBotPM{}, &tg.InlineQueryPeerTypeBroadcast{}}})
	if btn.Switch == nil || !btn.Switch.SamePeer || btn.Switch.Query != "here" || btn.Switch.Peers != model.InlineSameBot|model.InlineBroadcast {
		t.Fatalf("button %+v", btn)
	}
	s := inlineStore(t, nil, nil)
	ctx := context.Background()
	var sent *tg.MessagesSendInlineBotResultRequest
	s.history.api = composerAPI(func(in bin.Encoder) (bin.Encoder, error) {
		switch r := in.(type) {
		case *tg.MessagesStartBotRequest:
			if r.Bot.(*tg.InputUser).UserID != 77 || r.Peer.(*tg.InputPeerUser).UserID != 77 || r.StartParam != "forecast" || r.RandomID == 0 {
				t.Errorf("start %+v", r)
			}
			return &tg.Updates{}, nil
		case *tg.MessagesRequestSimpleWebViewRequest:
			if !r.FromSwitchWebview || r.URL != "https://app.example" {
				t.Errorf("webview %+v", r)
			}
			return &tg.WebViewResultURL{URL: r.URL}, nil
		case *tg.HelpGetConfigRequest:
			return &tg.Config{WebfileDCID: 4}, nil
		case *tg.MessagesGetPreparedInlineMessageRequest:
			if r.Bot.(*tg.InputUser).UserID != 77 || r.ID != "forecast" {
				t.Errorf("prepared %+v", r)
			}
			return &tg.MessagesPreparedInlineMessage{QueryID: 44, Result: &tg.BotInlineResult{ID: "result", Type: "article", SendMessage: &tg.BotInlineMessageText{Message: "sunny"}}, PeerTypes: []tg.InlineQueryPeerTypeClass{&tg.InlineQueryPeerTypePM{}}}, nil
		case *tg.MessagesSendInlineBotResultRequest:
			sent = r
			return nil, tgerr.New(400, "CHAT_WRITE_FORBIDDEN")
		}
		return nil, fmt.Errorf("unexpected %T", in)
	})
	if c, err := s.StartInlineBot(ctx, 77, "forecast"); err != nil || c.ID != 77 {
		t.Fatalf("chat %+v: %v", c, err)
	}
	if v, err := s.RequestWebView(ctx, model.WebViewRequest{Kind: model.WebViewSwitch, Bot: 77, Chat: 5, URL: "https://app.example"}); err != nil || !v.BotInline || v.Bot != 77 {
		t.Fatalf("view %+v: %v", v, err)
	}
	m, err := s.PreparedInlineMessage(ctx, 77, "forecast")
	if err != nil || m.Peers != model.InlinePM || m.Choice == nil || m.Choice.Shown.Text != "sunny" {
		t.Fatalf("prepared %+v: %v", m, err)
	}
	err = s.Send(ctx, 5, model.OutgoingMessage{Inline: m.Choice, RandomID: 3})
	if err == nil || sent == nil || sent.QueryID != 44 || sent.ID != "result" || sent.ClearDraft {
		t.Fatalf("send %+v: %v", sent, err)
	}
}

func TestInlinePeerTypes(t *testing.T) {
	const bot = 7
	chats := []model.Chat{
		{ID: bot, Kind: model.KindBot}, {ID: 8, Kind: model.KindBot},
		{ID: 9, Kind: model.KindUser}, {ID: 10, Kind: model.KindSaved},
		{ID: -11, Kind: model.KindGroup}, {ID: -1000000000012, Kind: model.KindGroup},
		{ID: -1000000000013, Kind: model.KindChannel},
	}
	for _, tc := range []struct {
		types []tg.InlineQueryPeerTypeClass
		want  string
	}{
		{nil, "[0 1 2 3 4 5 6]"},
		{[]tg.InlineQueryPeerTypeClass{&tg.InlineQueryPeerTypeSameBotPM{}}, "[0]"},
		{[]tg.InlineQueryPeerTypeClass{&tg.InlineQueryPeerTypeBotPM{}}, "[0 1]"},
		{[]tg.InlineQueryPeerTypeClass{&tg.InlineQueryPeerTypePM{}}, "[2 3]"},
		{[]tg.InlineQueryPeerTypeClass{&tg.InlineQueryPeerTypeChat{}}, "[4]"},
		{[]tg.InlineQueryPeerTypeClass{&tg.InlineQueryPeerTypeMegagroup{}}, "[5]"},
		{[]tg.InlineQueryPeerTypeClass{&tg.InlineQueryPeerTypeBroadcast{}}, "[6]"},
		{[]tg.InlineQueryPeerTypeClass{nil}, "[]"},
	} {
		var got []int
		peers := inlinePeers(tc.types)
		for i, c := range chats {
			if peers.Allows(c, bot) {
				got = append(got, i)
			}
		}
		if fmt.Sprint(got) != tc.want {
			t.Errorf("filter %v: got %v, want %s", tc.types, got, tc.want)
		}
	}
}
