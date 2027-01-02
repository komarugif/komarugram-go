// SPDX-License-Identifier: Unlicense OR MIT

package mockstore

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"komarugram/internal/messenger/model"
)

var _ model.StickerSetStore = (*Store)(nil)

// The IDs of the demo's sticker sets. Those of a directory's (UseDir) go on
// from dirPacks.
const (
	// demoPacks sets are in the picker, 1 and on.
	demoPacks = 12
	// demoVideoPack is of the video sticker, and is not added at first.
	demoVideoPack = demoPacks + 1
	demoEmojiPack = 100
	dirPacks      = 1000
)

var errNoStickerSet = errors.New("the demo has no such sticker set")

// demoSetRef names the demo's set id, as the media of its stickers do.
func demoSetRef(id int64) *model.StickerSetRef { return &model.StickerSetRef{Type: "id", ID: id} }

// demoPack is the demo's own set id.
func demoPack(id int64) model.PickerPack {
	if id == demoVideoPack {
		media := model.Message{Kind: model.MessageSticker, Media: &model.MessageMedia{ID: "demo/webm", MIMEType: "video/webm", Width: 512, Height: 512, StickerSet: demoSetRef(id)}}
		return model.PickerPack{ID: id, Title: "Demo video", Ref: *demoSetRef(id), Items: []model.PickerItem{{ID: "demo/webm", Emoji: "🙂", Media: media}}}
	}
	p := model.PickerPack{ID: id, Title: fmt.Sprintf("Demo %d", id), Ref: *demoSetRef(id)}
	for i := range 20 {
		media := model.Message{Kind: model.MessageSticker, Media: &model.MessageMedia{ID: "demo/tgs", MIMEType: "application/x-tgsticker", Width: 512, Height: 512, StickerSet: demoSetRef(id)}}
		p.Items = append(p.Items, model.PickerItem{ID: fmt.Sprintf("demo/sticker/%d/%d", id, i), Emoji: "🙂", Media: media})
	}
	return p
}

func demoEmoji() model.PickerPack {
	ref := *demoSetRef(demoEmojiPack)
	ref.ShortName = "DemoEmoji"
	p := model.PickerPack{ID: ref.ID, Title: "Demo Emoji", Ref: ref, Complete: true}
	for i, alt := range []string{"💎", "🌱", "🔥"} {
		media := model.Message{Kind: model.MessageSticker, Media: &model.MessageMedia{ID: "demo/tgs", MIMEType: "application/x-tgsticker", Width: 512, Height: 512, StickerSet: &ref}}
		p.Items = append(p.Items, model.PickerItem{ID: fmt.Sprintf("demo/emoji/%d", i), Emoji: alt, Media: media, Custom: true, DocumentID: int64(i + 1)})
	}
	return p
}

// packs are all the sets of the demo, those of files first.
func (s *Store) packs() []model.PickerPack {
	var packs []model.PickerPack
	if s.dir != nil {
		packs = append(packs, s.dir.packs...)
	}
	if s.stickers != nil {
		packs = append(packs, s.stickers.pack)
	}
	for id := int64(1); id <= demoVideoPack; id++ {
		packs = append(packs, demoPack(id))
	}
	return packs
}

// packAdded tells whether the set id is among the user's; s.mu is held.
func (s *Store) packAdded(id int64) bool {
	if added, changed := s.packsChanged[id]; changed {
		return added
	}
	return id != demoVideoPack && id != demoEmojiPack
}

// StickerSet implements model.StickerSetStore.
func (s *Store) StickerSet(ctx context.Context, ref model.StickerSetRef) (model.StickerSet, error) {
	if err := ctx.Err(); err != nil {
		return model.StickerSet{}, err
	}
	if ref.Type == "id" && ref.ID == demoEmojiPack || ref.Type == "short_name" && strings.EqualFold(ref.ShortName, "DemoEmoji") {
		p := demoEmoji()
		s.mu.Lock()
		defer s.mu.Unlock()
		return model.StickerSet{Ref: p.Ref, Title: p.Title, Count: len(p.Items), Items: p.Items, Emoji: true, Installed: s.packAdded(p.ID)}, nil
	}
	for _, p := range s.packs() {
		if ref.Type == "id" && p.ID == ref.ID || ref.Type == "short_name" && p.ID <= demoVideoPack && strings.EqualFold(ref.ShortName, fmt.Sprintf("Demo%d", p.ID)) {
			ref = p.Ref
			if p.ID <= demoVideoPack {
				ref.ShortName = fmt.Sprintf("Demo%d", p.ID)
			}
			s.mu.Lock()
			defer s.mu.Unlock()
			return model.StickerSet{Ref: ref, Title: p.Title, Count: len(p.Items), Items: p.Items, Installed: s.packAdded(p.ID)}, nil
		}
	}
	return model.StickerSet{}, errNoStickerSet
}

// SetStickerSetInstalled implements model.StickerSetStore in memory: the
// picker shows the sets that are added.
func (s *Store) SetStickerSetInstalled(ctx context.Context, ref model.StickerSetRef, installed bool) error {
	if _, err := s.StickerSet(ctx, ref); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.packsChanged == nil {
		s.packsChanged = map[int64]bool{}
	}
	s.packsChanged[ref.ID] = installed
	return nil
}

// StickerSetOrder implements model.StickerSetRestorer.
func (s *Store) StickerSetOrder(ctx context.Context, emoji bool) []int64 {
	tab := model.PickerStickers
	if emoji {
		tab = model.PickerEmoji
	}
	page, err := s.Picker(ctx, model.PickerRequest{Tab: tab})
	if err != nil {
		return nil
	}
	var order []int64
	for _, p := range page.Packs {
		order = append(order, p.ID)
	}
	return order
}

// RestoreStickerSet implements model.StickerSetRestorer: the demo's sets keep
// their places.
func (s *Store) RestoreStickerSet(ctx context.Context, ref model.StickerSetRef, _ bool, _ []int64) error {
	return s.SetStickerSetInstalled(ctx, ref, true)
}
