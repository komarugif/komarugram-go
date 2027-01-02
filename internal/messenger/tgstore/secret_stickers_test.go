// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"fmt"
	"testing"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"

	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/secretchat"
)

func secretTestPack() *tg.MessagesStickerSet {
	return &tg.MessagesStickerSet{
		Set: tg.StickerSet{ID: 99, AccessHash: 77, ShortName: "TestCats", Title: "Test cats", Count: 1},
		Documents: []tg.DocumentClass{&tg.Document{ID: 42, DCID: 2, AccessHash: 31, FileReference: []byte("fresh"), Size: 3, MimeType: "application/x-tgsticker", Attributes: []tg.DocumentAttributeClass{
			&tg.DocumentAttributeSticker{Alt: "😺", Stickerset: &tg.InputStickerSetID{ID: 99, AccessHash: 77}},
		}}},
	}
}

func TestSecretStickerAndroid(t *testing.T) {
	s := testStore(t)
	ctx := t.Context()
	item := s.pickerItems(ctx, secretTestPack().Documents)[0]
	calls := 0
	s.history.api = composerAPI(func(in bin.Encoder) (bin.Encoder, error) {
		calls++
		r, ok := in.(*tg.MessagesGetStickerSetRequest)
		if !ok {
			return nil, fmt.Errorf("unexpected RPC %T", in)
		}
		id, ok := r.Stickerset.(*tg.InputStickerSetID)
		if !ok || id.ID != 99 || id.AccessHash != 77 {
			return nil, fmt.Errorf("wrong set")
		}
		return secretTestPack(), nil
	})
	for range 2 {
		doc, ref, err := s.secretSticker(ctx, item)
		if err != nil || doc == nil || doc.ID != 42 || doc.DC != 2 || doc.AccessHash != 31 || ref == nil || ref.ShortName != "TestCats" {
			t.Fatalf("incomplete external sticker: %v %v %v", doc, ref, err)
		}
	}
	if calls != 1 || item.Media.Media.StickerSet.ShortName != "" {
		t.Fatal("did not reuse the pack or modified a shared item")
	}
	if _, ok := s.CachedStickerSet(ctx, model.StickerSetRef{Type: "short_name", ShortName: "testcats"}); !ok {
		t.Fatal("set not available by its secret layer name")
	}
	item.DocumentID = 123
	if _, _, err := s.secretSticker(ctx, item); err == nil {
		t.Fatal("accepted wrong sticker identity")
	}
}

func TestSecretStickerHistory(t *testing.T) {
	s := testStore(t)
	ctx := t.Context()
	s.pickerItems(ctx, secretTestPack().Documents)
	clear(s.history.refs)
	old := []secretchat.Message{{StickerID: 42, Attachment: &secretchat.Attachment{Kind: model.MessageSticker, Media: &model.MessageMedia{ID: "secret/8/9"}}}}
	s.restoreStickerSets(ctx, old)
	f := old[0].Attachment.Media
	if f.StickerSet == nil || f.StickerSet.ID != 99 || f.ID != "secret/8/9" {
		t.Fatal("lost set or private identity on restart")
	}
	if err := s.Cache().SaveMedia(ctx, "document/42", []byte("cat")); err != nil {
		t.Fatal(err)
	}
	data, err := s.fetchSecretSticker(ctx, 2, &tg.InputDocumentFileLocation{ID: 42}, 3, f.StickerSet, func(context.Context, int, tg.InputFileLocationClass, int64) ([]byte, error) {
		t.Fatal("network access for cached sticker")
		return nil, nil
	})
	if err != nil || string(data) != "cat" {
		t.Fatal("offline public sticker", err)
	}
	// No public cache entry for this one. The set arrived on a repeat.
	old[0].StickerID = 73
	f.StickerSet = nil
	name := &model.StickerSetRef{Type: "short_name", ShortName: "Repeated"}
	old = append(old, secretchat.Message{StickerID: 73, Attachment: &secretchat.Attachment{Kind: model.MessageSticker, Media: &model.MessageMedia{StickerSet: name}}})
	s.restoreStickerSets(ctx, old)
	if f.StickerSet == nil || f.StickerSet.ShortName != "Repeated" {
		t.Fatal("did not recover from the later copy")
	}
}

func TestSecretStickerRefresh(t *testing.T) {
	s := testStore(t)
	ctx := t.Context()
	set := &model.StickerSetRef{Type: "short_name", ShortName: "TestCats"}
	s.history.api = composerAPI(func(in bin.Encoder) (bin.Encoder, error) {
		r, ok := in.(*tg.MessagesGetStickerSetRequest)
		if !ok {
			return nil, fmt.Errorf("unexpected RPC %T", in)
		}
		name, ok := r.Stickerset.(*tg.InputStickerSetShortName)
		if !ok || name.ShortName != "TestCats" {
			return nil, fmt.Errorf("wrong name")
		}
		return secretTestPack(), nil
	})
	calls := 0
	data, err := s.fetchSecretSticker(ctx, 2, &tg.InputDocumentFileLocation{ID: 42, AccessHash: 7}, 3, set, func(_ context.Context, dc int, loc tg.InputFileLocationClass, size int64) ([]byte, error) {
		calls++
		doc := loc.(*tg.InputDocumentFileLocation)
		if len(doc.FileReference) == 0 {
			return nil, tgerr.New(400, "FILE_REFERENCE_EXPIRED")
		}
		if doc.ID != 42 || dc != 2 || doc.AccessHash != 31 || string(doc.FileReference) != "fresh" || size != 3 {
			t.Fatal("invalid renewed document")
		}
		return []byte("cat"), nil
	})
	if err != nil || string(data) != "cat" || calls != 2 {
		t.Fatal("named set refresh", calls, err)
	}
}
