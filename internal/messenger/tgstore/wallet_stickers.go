// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"crypto/sha256"
	"fmt"
	"strings"

	"github.com/gotd/td/tg"

	"komarugram/internal/messenger/model"
)

// walletCardStickers converts Telegram's wallet.cardSticker list into model
// stickers and registers their media references for download via chatmedia.
func (s *Store) walletCardStickers(ctx context.Context, raw []tg.WalletCardSticker) []model.WalletCardSticker {
	if len(raw) == 0 {
		return nil
	}
	out := make([]model.WalletCardSticker, 0, len(raw))
	for _, item := range raw {
		kind, media := s.walletNftMedia(ctx, item.Nft)
		if media == nil {
			continue
		}
		out = append(out, model.WalletCardSticker{
			Address:  item.Nft.Address,
			X:        item.Coordinates.X,
			Y:        item.Coordinates.Y,
			W:        item.Coordinates.W,
			H:        item.Coordinates.H,
			Rotation: item.Coordinates.Rotation,
			Kind:     kind,
			Media:    media,
		})
	}
	return out
}

// walletNftMedia extracts a displayable sticker or image from a WalletNftItem
// and records its fileLocation so chatmedia can fetch and decode it.
func (s *Store) walletNftMedia(ctx context.Context, nft tg.WalletNftItem) (model.MessageKind, *model.MessageMedia) {
	// Prefer an attached Telegram StarGift sticker/model document when present.
	if gift, ok := nft.GetGift(); ok && gift != nil {
		if doc := walletGiftDocument(gift); doc != nil {
			kind, meta, ref := documentMedia(doc)
			if meta != nil && ref != nil {
				s.storeWalletMediaRef(ctx, meta, *ref)
				return kind, meta
			}
		}
	}
	// Otherwise fall back to the NFT's image (or small image, or Lottie).
	for _, candidate := range []struct {
		doc  func() (tg.WebDocumentClass, bool)
		kind model.MessageKind
	}{
		{nft.GetImage, model.MessageSticker},
		{nft.GetImageSmall, model.MessageSticker},
		{nft.GetLottie, model.MessageSticker},
	} {
		doc, ok := candidate.doc()
		if !ok || doc == nil || doc.GetURL() == "" {
			continue
		}
		meta := s.registerWalletWebDoc(ctx, doc)
		if meta != nil {
			return candidate.kind, meta
		}
	}
	return model.MessagePhoto, nil
}

func walletGiftDocument(gift tg.StarGiftClass) *tg.Document {
	switch g := gift.(type) {
	case *tg.StarGift:
		if d, ok := g.Sticker.(*tg.Document); ok {
			return d
		}
	case *tg.StarGiftUnique:
		for _, attr := range g.Attributes {
			if m, ok := attr.(*tg.StarGiftAttributeModel); ok {
				if d, ok := m.Document.(*tg.Document); ok {
					return d
				}
			}
		}
	}
	return nil
}

func (s *Store) storeWalletMediaRef(ctx context.Context, meta *model.MessageMedia, ref fileLocation) {
	refs := map[string]fileLocation{meta.ID: ref}
	if thumb := meta.Thumbnail; thumb != nil && thumb.Width > 0 {
		if idx := strings.LastIndexByte(thumb.ID, '/'); idx >= 0 {
			r := ref
			r.Thumb = thumb.ID[idx+1:]
			refs[thumb.ID] = r
		}
	}
	s.history.mu.Lock()
	for id, r := range refs {
		s.history.refs[id] = r
	}
	cache := s.history.cache
	s.history.mu.Unlock()
	if cache != nil {
		for id, r := range refs {
			_ = cache.Put(ctx, "ref/"+id, r)
		}
	}
}

func (s *Store) registerWalletWebDoc(ctx context.Context, doc tg.WebDocumentClass) *model.MessageMedia {
	rawURL := doc.GetURL()
	if rawURL == "" {
		return nil
	}
	id := fmt.Sprintf("wallet-nft/%x", sha256.Sum256([]byte(rawURL)))
	mime := doc.GetMimeType()
	m := &model.MessageMedia{
		ID:       id,
		MIMEType: mime,
		Size:     int64(doc.GetSize()),
	}
	for _, attr := range doc.GetAttributes() {
		switch a := attr.(type) {
		case *tg.DocumentAttributeImageSize:
			m.Width, m.Height = a.W, a.H
		case *tg.DocumentAttributeVideo:
			m.Width, m.Height = a.W, a.H
		}
	}
	// Telegram's webfile DC is typically 4 when proxied; WebDocumentNoProxy
	// fetches directly over HTTPS and ignores DC.
	ref := fileLocation{WebURL: rawURL, DC: 4}
	if d, ok := doc.(*tg.WebDocument); ok {
		ref.WebHash = d.AccessHash
	} else {
		ref.WebNoProxy = true
	}
	s.history.mu.Lock()
	s.history.refs[id] = ref
	cache := s.history.cache
	s.history.mu.Unlock()
	if cache != nil {
		_ = cache.Put(ctx, "ref/"+id, ref)
	}
	return m
}
