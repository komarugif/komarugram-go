// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"bytes"
	"compress/zlib"
	"context"
	"io"
	"time"
	"unicode/utf8"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/model"

	"github.com/gotd/td/tg"
)

// maxWidgetHTML bounds a widget's page as it inflates. Telegram's server
// takes at most 32 KB of HTML and 4 KB packed (widget-sandbox's
// docs/tgw-format.md); the bound is eight times that, for the server's to
// move without the client's, and keeps a payload that inflates without end
// from taking the client's memory.
const maxWidgetHTML = 256 << 10

// convertWidget reads a widget of a message. Its HTML stays empty where the
// payload does not inflate to text within maxWidgetHTML: a broken message,
// shown as unsupported media.
func convertWidget(m *tg.MessageMediaWidget) *model.Widget {
	w := &model.Widget{Width: m.Width, Height: m.Height, IsCopy: m.IsCopy, CanQuery: m.CanQuery, BackgroundQuery: m.BackgroundQuery}
	w.PublicData, _ = m.GetPublicData()
	w.PublicDataHash, _ = m.GetPublicDataHash()
	w.ChatData, _ = m.GetChatData()
	w.WidgetID, _ = m.GetWidgetID()
	w.HTML, _ = inflateWidget(m.Payload)
	return w
}

// convertInlineWidget reads a widget of a bot's inline result, a preview
// of what sending it makes: its state, its anchors and its object, and no
// flags, which only a message has.
func convertInlineWidget(m *tg.BotInlineMessageWidget) *model.Widget {
	w := &model.Widget{Width: m.Width, Height: m.Height, Preview: true}
	w.PublicData, _ = m.GetPublicData()
	w.PublicDataHash, _ = m.GetPublicDataHash()
	w.ChatData, _ = m.GetChatData()
	w.WidgetID, _ = m.GetWidgetID()
	w.HTML, _ = inflateWidget(m.Payload)
	return w
}

// inflateWidget inflates a widget's payload, a zlib stream (RFC 1950, not
// gzip nor raw deflate), to its HTML: false for a stream that fails, a page
// past maxWidgetHTML, or one that is not UTF-8 without NUL, which the server
// never sends.
func inflateWidget(payload []byte) (string, bool) {
	z, err := zlib.NewReader(bytes.NewReader(payload))
	if err != nil {
		return "", false
	}
	defer z.Close()
	b, err := io.ReadAll(io.LimitReader(z, maxWidgetHTML+1))
	if err != nil || len(b) == 0 || len(b) > maxWidgetHTML || !utf8.Valid(b) || bytes.IndexByte(b, 0) >= 0 {
		return "", false
	}
	return string(b), true
}

// SetWidgetStorage implements model.WidgetStorageStore: the cache keeps
// the widget's localStorage in its message, and drops it with the message.
// It is called from a frame: the cache is reached on a goroutine.
func (s *Store) SetWidgetStorage(key model.MessageKey, local map[string]string) {
	go func() {
		defer crash.Recover("tgstore: keeping a widget's storage", nil)
		cache := s.Cache()
		if cache == nil {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = cache.SetWidgetStorage(ctx, key.ChatID, int(key.MessageID), local)
	}()
}

// SetWidgetHeight implements model.WidgetStore: the cache keeps the height
// in its message, over the message as Telegram sends it anew. It is called
// from a frame: the cache is reached on a goroutine.
func (s *Store) SetWidgetHeight(key model.MessageKey, height int) {
	go func() {
		defer crash.Recover("tgstore: keeping a widget's height", nil)
		cache := s.Cache()
		if cache == nil {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = cache.SetWidgetHeight(ctx, key.ChatID, int(key.MessageID), height)
	}()
}
