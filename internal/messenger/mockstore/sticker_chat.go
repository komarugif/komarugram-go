// SPDX-License-Identifier: Unlicense OR MIT

package mockstore

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"komarugram/internal/messenger/model"
	"komarugram/pkg/webm"
)

// The demo has a chat of real stickers, each unlike the others, where its own
// are one animation many times over: Rigby's, of assets/rigby. They are read
// from there, as the demo's video is, and are not built in for their eight
// megabytes: a client run away from the repository, in a browser or on Android
// has no such chat.

const (
	// DemoStickerChat is that chat, there once UseStickers took a set, and
	// demoStickerPack its set.
	DemoStickerChat = DemoDirChat + 1
	demoStickerPack = demoVideoPack + 1
	// DemoStickers is where the demo has the set, from the repository's root.
	DemoStickers = "assets/rigby"
	// demoStickerFile begins the IDs of its media.
	demoStickerFile = "demo/rigby/"
)

// stickerChat is the set of the chat of stickers, and where its files are.
type stickerChat struct {
	dir  string
	pack model.PickerPack
}

// UseStickers adds the chat of the stickers in dir, as its manifest.json lists
// them. It is for a store just made, before anything reads it.
func (s *Store) UseStickers(dir string) error {
	data, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
	if err != nil {
		return err
	}
	var manifest struct {
		Title string
		Items []struct{ File, Emoji string }
	}
	if err := json.Unmarshal(data, &manifest); err != nil {
		return err
	}
	const name = "Rigby"
	chat := &stickerChat{dir: dir, pack: model.PickerPack{ID: demoStickerPack, Title: manifest.Title, Ref: *demoSetRef(demoStickerPack)}}
	last := s.created.Add(-10 * time.Minute)
	var messages []model.Message
	add := func(m model.Message) {
		m.Key = model.MessageKey{AccountID: "demo", ChatID: DemoStickerChat, MessageID: model.MessageID(len(messages) + 1)}
		m.Date = last.Add(time.Duration(len(messages)-len(manifest.Items)) * time.Minute)
		m.ContentRevision = 1
		if m.Outgoing = len(messages)%5 == 4; !m.Outgoing {
			m.SenderID, m.SenderName = DemoStickerChat, name
		}
		messages = append(messages, m)
	}
	add(model.Message{Text: "Лови все мои стикеры 🦝"})
	for _, item := range manifest.Items {
		file := filepath.Join(dir, filepath.Base(item.File))
		info, err := os.Stat(file)
		if err != nil {
			return err
		}
		meta, err := readMeta(file, info.Size(), webm.ReadMeta)
		if err != nil {
			return fmt.Errorf("%s: %w", file, err)
		}
		media := &model.MessageMedia{ID: demoStickerFile + filepath.Base(file), MIMEType: "video/webm", Size: info.Size(),
			Width: meta.Width, Height: meta.Height, Emoji: item.Emoji, StickerSet: demoSetRef(demoStickerPack)}
		m := model.Message{Kind: model.MessageSticker, Media: media}
		chat.pack.Items = append(chat.pack.Items, model.PickerItem{ID: media.ID, Emoji: item.Emoji, Media: m})
		add(m)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stickers = chat
	if s.histories == nil {
		s.histories = map[int64]model.History{}
	}
	s.histories[DemoStickerChat] = model.History{Messages: messages, Revision: 1}
	s.chats = append(s.chats, model.Chat{ID: DemoStickerChat, Kind: model.KindUser, Title: name, ReadOutbox: demoReadOutbox})
	s.setLast(DemoStickerChat, messages)
	model.Renumbered(s.chats)
	return nil
}
