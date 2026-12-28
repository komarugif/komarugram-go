// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"

	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/secretchat"
)

// An external sticker is an ordinary public document. Only its document
// and set identifiers cross from the private history into the catalogue.
func (s *Store) stickerLocation(ctx context.Context, id int64) (fileLocation, bool) {
	key := fmt.Sprintf("document/%d", id)
	c := s.history
	c.mu.Lock()
	ref, ok := c.refs[key]
	cache := c.cache
	c.mu.Unlock()
	if !ok && cache != nil {
		ok, _ = cache.Get(ctx, "ref/"+key, &ref)
	}
	return ref, ok && ref.ID == id && ref.DC > 0 && ref.Thumb == "" && !ref.Photo && ref.Peer == nil && ref.WebURL == ""
}

// Earlier builds kept the external document ID but discarded the set
// name. Resolve those rows locally, including offline. Never issue one
// network request per message while opening a conversation.
func (s *Store) restoreStickerSets(ctx context.Context, messages []secretchat.Message) {
	missing := make(map[int64][]*model.MessageMedia)
	for _, m := range messages {
		a := m.Attachment
		if m.StickerID == 0 || a == nil || a.Kind != model.MessageSticker || a.Media == nil || a.Media.StickerSet != nil {
			continue
		}
		missing[m.StickerID] = append(missing[m.StickerID], a.Media)
	}
	if len(missing) == 0 {
		return
	}
	resolve := func(id int64, ref *model.StickerSetRef) {
		if len(missing[id]) == 0 || ref == nil || ref.Type == "" {
			return
		}
		copyRef := *ref
		for _, media := range missing[id] {
			media.StickerSet = &copyRef
		}
		delete(missing, id)
	}
	// A later copy of the same sticker can supply the missing name even
	// when this account never installed the pack.
	for _, m := range messages {
		if a := m.Attachment; m.StickerID != 0 && a != nil && a.Media != nil {
			resolve(m.StickerID, a.Media.StickerSet)
		}
	}
	if len(missing) == 0 {
		return
	}
	page, _, _ := s.keptCatalogue(ctx, model.PickerStickers)
	for _, packs := range [][]model.PickerPack{page.Packs, page.Featured} {
		for i := range packs {
			for _, item := range packs[i].Items {
				resolve(item.DocumentID, &packs[i].Ref)
			}
		}
	}
	for _, item := range page.Recent {
		if item.Media.Media != nil {
			resolve(item.DocumentID, item.Media.Media.StickerSet)
		}
	}
	for id := range missing {
		if loc, ok := s.stickerLocation(ctx, id); ok && loc.StickerSet != 0 {
			resolve(id, &model.StickerSetRef{Type: "id", ID: loc.StickerSet, AccessHash: loc.StickerSetHash})
		}
	}
}

func containsSticker(set model.StickerSet, id int64) bool {
	for _, item := range set.Items {
		if item.DocumentID == id && item.Media.Kind == model.MessageSticker && !item.Custom {
			return true
		}
	}
	return false
}

// Secret layers carry inputStickerSetShortName, never the cloud set ID.
// Android checks the document against that set before playing a TGS.
func (s *Store) secretSticker(ctx context.Context, item model.PickerItem) (*secretchat.StickerDocument, *model.StickerSetRef, error) {
	f := item.Media.Media
	id, err := strconv.ParseInt(strings.TrimPrefix(f.ID, "document/"), 10, 64)
	if err != nil || id == 0 || f.ID != fmt.Sprintf("document/%d", id) || item.DocumentID != 0 && item.DocumentID != id || item.Custom {
		return nil, nil, secretchat.ErrOperation
	}
	loc, found := s.stickerLocation(ctx, id)
	var ref model.StickerSetRef
	if f.StickerSet != nil {
		ref = *f.StickerSet
	}
	if ref.Type == "" && found && loc.StickerSet != 0 {
		ref = model.StickerSetRef{Type: "id", ID: loc.StickerSet, AccessHash: loc.StickerSetHash}
	}
	if ref.ShortName == "" {
		page, _, _ := s.keptCatalogue(ctx, model.PickerStickers)
		for _, packs := range [][]model.PickerPack{page.Packs, page.Featured} {
			for _, p := range packs {
				if p.ID == ref.ID && p.ID != 0 && p.Ref.ShortName != "" {
					ref.ShortName = p.Ref.ShortName
					break
				}
			}
		}
	}
	if ref.Type == "id" || ref.Type == "short_name" {
		if ref.ShortName == "" || !found {
			pack, cached := s.CachedStickerSet(ctx, ref)
			if !cached || pack.Ref.ShortName == "" || !found || !containsSticker(pack, id) {
				pack, err = s.StickerSet(ctx, ref)
				if err != nil {
					return nil, nil, err
				}
				loc, found = s.stickerLocation(ctx, id)
			}
			if !containsSticker(pack, id) {
				return nil, nil, secretchat.ErrOperation
			}
			ref = pack.Ref
		}
	}
	if !found || loc.Hash == 0 || ref.ShortName == "" && f.MIMEType == "application/x-tgsticker" {
		return nil, nil, secretchat.ErrOperation
	}
	doc := &secretchat.StickerDocument{ID: id, AccessHash: loc.Hash, DC: loc.DC}
	if ref.Type == "" {
		return doc, nil, nil
	}
	return doc, &ref, nil
}

// External documents do not carry a file_reference. Try the account's
// cached bytes first, then its reference, refreshing only the public set
// if needed. The inbox validates visibility and retains the returned body.
func (s *Store) fetchSecretSticker(ctx context.Context, dc int, doc *tg.InputDocumentFileLocation, size int64, set *model.StickerSetRef, fetch secretchat.FileFetcher) ([]byte, error) {
	public := model.Message{Kind: model.MessageSticker, Media: &model.MessageMedia{ID: fmt.Sprintf("document/%d", doc.ID)}}
	if data, err := s.CachedMedia(ctx, public); err == nil && int64(len(data)) == size {
		return data, nil
	}
	loc, ok := s.stickerLocation(ctx, doc.ID)
	if ok && loc.DC == dc && len(loc.Reference) != 0 {
		doc = &tg.InputDocumentFileLocation{ID: loc.ID, AccessHash: loc.Hash, FileReference: loc.Reference}
	}
	data, err := fetch(ctx, dc, doc, size)
	if err == nil || set == nil || !tgerr.Is(err, "FILE_REFERENCE_EXPIRED", "FILE_REFERENCE_INVALID", "FILE_REFERENCE_EMPTY", "FILE_ID_INVALID", "LOCATION_INVALID", "DOCUMENT_INVALID") {
		return data, err
	}
	pack, err := s.StickerSet(ctx, *set)
	if err != nil {
		return nil, err
	}
	loc, ok = s.stickerLocation(ctx, doc.ID)
	if !ok || loc.DC != dc || !containsSticker(pack, doc.ID) {
		return nil, secretchat.ErrOperation
	}
	return fetch(ctx, dc, loc.input(), size)
}
