// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"errors"
	"fmt"
	"testing"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/tg"
	"komarugram/internal/messenger/model"
)

func TestFolderTagServerSettings(t *testing.T) {
	s := testStore(t)
	ctx := t.Context()
	title := tg.TextWithEntities{Text: "Design", Entities: []tg.MessageEntityClass{&tg.MessageEntityBold{Offset: 0, Length: 2}}}
	filters := &tg.MessagesDialogFilters{Filters: []tg.DialogFilterClass{&tg.DialogFilterDefault{}, &tg.DialogFilter{ID: 4, Groups: true, Title: title}, &tg.DialogFilterChatlist{ID: 7, HasMyInvites: true, Title: title}}}
	writes := 0
	reject := false
	api := composerAPI(func(in bin.Encoder) (bin.Encoder, error) {
		switch r := in.(type) {
		case *tg.MessagesGetDialogFiltersRequest:
			return filters, nil
		case *tg.MessagesToggleDialogFilterTagsRequest:
			if reject {
				return nil, errors.New("offline")
			}
			filters.SetTagsEnabled(r.Enabled)
			writes++
			return &tg.BoolTrue{}, nil
		case *tg.MessagesUpdateDialogFilterRequest:
			writes++
			switch f := r.Filter.(type) {
			case *tg.DialogFilter:
				if f.ID != 4 || !f.Groups || len(f.Title.Entities) != 1 {
					return nil, fmt.Errorf("lost rules: %v", f)
				}
				filters.Filters[1] = f
			case *tg.DialogFilterChatlist:
				if f.ID != 7 || !f.HasMyInvites || len(f.Title.Entities) != 1 {
					return nil, fmt.Errorf("lost shared filter: %v", f)
				}
				filters.Filters[2] = f
			default:
				return nil, fmt.Errorf("unexpected filter %T", f)
			}
			return &tg.BoolTrue{}, nil
		default:
			return nil, fmt.Errorf("unexpected RPC %T", r)
		}
	})
	s.history.api = api
	if err := s.loadDialogFilters(ctx, api, 1); err != nil {
		t.Fatal(err)
	}
	if err := s.SetFolderTags(ctx, true); !errors.Is(err, model.ErrFolderTagsPremium) {
		t.Fatal(err)
	}
	s.me.Premium = true
	if err := s.SetFolderTags(ctx, true); err != nil {
		t.Fatal(err)
	}
	for _, idx := range []int{1, 2} {
		if err := s.SetFolderColor(ctx, s.Folders()[idx], 0); err != nil {
			t.Fatal(err)
		}
		if f := s.Folders()[idx]; f.Color == nil || *f.Color != 0 {
			t.Fatal("red tag lost")
		}
		if err := s.SetFolderColor(ctx, s.Folders()[idx], model.FolderColorNone); err != nil {
			t.Fatal(err)
		}
		if s.Folders()[idx].Color != nil {
			t.Fatal("removed color still has a presence flag")
		}
	}
	reject = true
	if err := s.SetFolderTags(ctx, false); err == nil {
		t.Fatal("lost server refusal")
	}
	if enabled, _ := s.FolderTagSnapshot(); !enabled {
		t.Fatal("failed toggle changed state")
	}
	reject = false
	if err := s.SetFolderTags(ctx, false); err != nil {
		t.Fatal(err)
	}
	_, cached, err := cachedDialogFilters(ctx, s.Cache())
	if err != nil || cached.TagsEnabled || writes != 6 {
		t.Fatalf("cached switch %v, %d writes, %v", cached.TagsEnabled, writes, err)
	}
}
