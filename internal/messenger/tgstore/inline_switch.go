// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"time"

	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"

	"komarugram/internal/messenger/model"
)

var _ model.InlineSwitchStore = (*Store)(nil)

func inlinePeers(types []tg.InlineQueryPeerTypeClass) model.InlinePeers {
	var peers model.InlinePeers
	for _, t := range types {
		switch t.(type) {
		case *tg.InlineQueryPeerTypeSameBotPM:
			peers |= model.InlineSameBot
		case *tg.InlineQueryPeerTypePM:
			peers |= model.InlinePM
		case *tg.InlineQueryPeerTypeBotPM:
			peers |= model.InlineBotPM
		case *tg.InlineQueryPeerTypeChat:
			peers |= model.InlineChat
		case *tg.InlineQueryPeerTypeMegagroup:
			peers |= model.InlineMegagroup
		case *tg.InlineQueryPeerTypeBroadcast:
			peers |= model.InlineBroadcast
		default:
			peers |= model.InlineOther
		}
	}
	return peers
}

// StartInlineBot starts the bot in its own private chat, never in the
// conversation that supplied the inline query.
func (s *Store) StartInlineBot(ctx context.Context, id int64, param string) (model.Chat, error) {
	api, bot, peer, err := s.webViewPeers(ctx, model.WebViewRequest{Bot: id, Chat: id})
	if err != nil {
		return model.Chat{}, err
	}
	updates, err := api.MessagesStartBot(ctx, &tg.MessagesStartBotRequest{Bot: bot, Peer: peer, RandomID: newRandomID(), StartParam: param})
	if err != nil {
		return model.Chat{}, err
	}
	if err = s.Handle(ctx, updates); err != nil {
		return model.Chat{}, err
	}
	return s.chatFor(id, nil), nil
}

func (s *Store) PreparedInlineMessage(ctx context.Context, id int64, message string) (model.PreparedInline, error) {
	api, bot, _, err := s.webViewPeers(ctx, model.WebViewRequest{Bot: id})
	if err != nil {
		return model.PreparedInline{}, err
	}
	res, err := api.MessagesGetPreparedInlineMessage(ctx, &tg.MessagesGetPreparedInlineMessageRequest{Bot: bot, ID: message})
	if tgerr.Is(err, "PREPARED_MESSAGE_EXPIRED", "PREPARED_MESSAGE_ID_INVALID", "MESSAGE_ID_INVALID") {
		return model.PreparedInline{}, model.ErrInlineExpired
	}
	if err != nil {
		return model.PreparedInline{}, err
	}
	if res.Result == nil {
		return model.PreparedInline{}, model.ErrInlineExpired
	}
	cfg, err := s.inlineConfig(ctx, api)
	if err != nil {
		return model.PreparedInline{}, err
	}
	// Use the ordinary conversion and file references, without caching this
	// single result as a reusable answer to a typed query.
	a := s.inlineAnswer(ctx, id, &tg.MessagesBotResults{QueryID: res.QueryID, Users: res.Users, Results: []tg.BotInlineResultClass{res.Result}}, cfg.webDC, time.Now())
	if len(a.Results) == 0 {
		return model.PreparedInline{}, model.ErrInlineExpired
	}
	r := a.Results[0]
	if r.Invoice || r.Kind == model.InlineGame || r.Kind == model.InlineWidget {
		return model.PreparedInline{}, model.ErrInlineExpired
	}
	choice := a.Choose(r, s.BotUsername(id))
	choice.Prepared = true
	return model.PreparedInline{Choice: choice, Peers: inlinePeers(res.PeerTypes)}, nil
}
