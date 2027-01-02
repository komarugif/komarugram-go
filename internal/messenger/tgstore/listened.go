// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"time"

	"github.com/gotd/td/tg"

	"komarugram/internal/messenger/model"
)

// ReadContents implements model.ContentReader, as Telegram Desktop marks a
// voice message listened to when it plays (ApiWrap::markContentsRead):
// messages.readMessageContents, or channels.readMessageContents in a
// channel. The message loses its mark here in any case; Telegram is told
// only with Ghost.SendRead, as AyuGram tells it.
func (s *Store) ReadContents(m model.Message) {
	chat, id := m.Key.ChatID, int(m.Key.MessageID)
	if !m.MediaUnread || m.Outgoing || id <= 0 {
		return
	}
	s.changeMessage(chat, id, func(m *model.Message) { m.MediaUnread = false })
	if !s.ghostSettings().SendRead {
		return
	}
	c := s.history
	c.mu.Lock()
	peer := c.peers[chat]
	c.mu.Unlock()
	if peer.ID == 0 {
		return
	}
	s.goSend("read contents", func(ctx context.Context, api *tg.Client) error {
		return readContents(ctx, api, peer, []int{id})
	})
	// It may have named the account too.
	s.marksGone(chat, []int{id})
}

// contentsRead takes the mark off the messages ids of chat that were
// listened to, here or by who they were sent to, and the mentions and
// reactions seen in them off the chats' counts. Outside channels Telegram
// names no chat, 0 here: the ids are the account's own there, and the
// message is in one of the chats that are not channels.
func (s *Store) contentsRead(chat int64, ids []int, date int) {
	s.marksGone(chat, ids)
	chats := []int64{chat}
	if chat == 0 {
		chats = chats[:0]
		c := s.history
		c.mu.Lock()
		for id := range c.histories {
			if p, ok := c.peers[id]; ok && p.Kind != "channel" {
				chats = append(chats, id)
			}
		}
		c.mu.Unlock()
	}
	for _, chat := range chats {
		for _, id := range ids {
			s.markListened(chat, id, date)
		}
	}
}

// markListened takes the mark off message id of chat where it is shown. A
// message only the cache has keeps the mark until it is loaded again: the
// cache is not searched for ids that name no chat.
func (s *Store) markListened(chat int64, id, date int) {
	c := s.history
	c.mu.Lock()
	marked := false
	var timed model.Message
	if h := c.histories[chat]; h != nil {
		for _, m := range h.Messages {
			if int(m.Key.MessageID) == id {
				marked = m.MediaUnread
				if m.TimedMedia() {
					timed = m
				}
				break
			}
		}
	}
	c.mu.Unlock()
	if timed.Media != nil {
		// A different device opened the attachment. An echo of our own
		// receipt must neither close the current view nor extend its life.
		now := time.Now()
		if date > 0 && int64(date) < now.Unix() {
			now = time.Unix(int64(date), 0)
		}
		if _, first, _ := s.startMediaTimer(timed, now); first && timed.MediaTTL == model.ViewOnce {
			s.CloseTimedMedia(timed.Key)
		}
	}
	if marked {
		s.changeMessage(chat, id, func(m *model.Message) { m.MediaUnread = false })
	}
}

// KeepWaveform implements model.WaveformKeeper: the waveform worked out
// for a voice message sent without one stays with the message, in the
// cache too.
func (s *Store) KeepWaveform(m model.Message, waveform []byte) {
	if m.Media == nil || len(waveform) == 0 {
		return
	}
	s.changeMessage(m.Key.ChatID, int(m.Key.MessageID), func(m *model.Message) {
		if m.Media == nil || len(m.Media.Waveform) > 0 {
			return
		}
		// The media is shared with the copies of the message handed out.
		media := *m.Media
		media.Waveform = waveform
		m.Media = &media
	})
}

var (
	_ model.ContentReader  = (*Store)(nil)
	_ model.WaveformKeeper = (*Store)(nil)
)
