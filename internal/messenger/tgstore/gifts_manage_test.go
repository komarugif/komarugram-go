// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"fmt"
	"testing"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/tg"

	"komarugram/internal/messenger/model"
)

// Pinning a gift keeps those pinned before, in their order, up to the
// limit, and puts it last, as Telegram Desktop's togglePinned; unpinning
// leaves the others, and a reorder sends them all in their new order.
// Hiding names the gift by the message it came in.
func TestPinGiftAsTelegramDesktop(t *testing.T) {
	s := testStore(t)
	s.me.ID = 1
	s.pinnedGifts = 3
	var pinned [][]int
	var saved []*tg.PaymentsSaveStarGiftRequest
	s.history.api = composerAPI(func(in bin.Encoder) (bin.Encoder, error) {
		switch r := in.(type) {
		case *tg.PaymentsGetSavedStarGiftsRequest:
			if r.ExcludeUnsaved {
				t.Error("the owner's own gifts were asked without the hidden ones")
			}
			gifts := []tg.SavedStarGift{{MsgID: 10, PinnedToTop: true}, {MsgID: 11, PinnedToTop: true}, {MsgID: 12, PinnedToTop: true}, {MsgID: 13}}
			for i := range gifts {
				gifts[i].Gift = &tg.StarGiftUnique{ID: int64(i)}
			}
			return &tg.PaymentsSavedStarGifts{Count: len(gifts), Gifts: gifts}, nil
		case *tg.PaymentsToggleStarGiftsPinnedToTopRequest:
			var ids []int
			for _, g := range r.Stargift {
				ids = append(ids, g.(*tg.InputSavedStarGiftUser).MsgID)
			}
			pinned = append(pinned, ids)
			return &tg.BoolTrue{}, nil
		case *tg.PaymentsSaveStarGiftRequest:
			saved = append(saved, r)
			return &tg.BoolTrue{}, nil
		}
		return nil, fmt.Errorf("unexpected %T", in)
	})
	s.rememberPeers([]tg.UserClass{&tg.User{ID: 1, Self: true, FirstName: "Me"}}, nil)

	got, err := s.PinGift(t.Context(), 1, model.Gift{MsgID: 13, Unique: true}, true)
	if err != nil || len(got) != 3 || got[2].MsgID != 13 {
		t.Fatalf("pin: %+v, %v", got, err)
	}
	if _, err := s.PinGift(t.Context(), 1, model.Gift{MsgID: 11, Unique: true}, false); err != nil {
		t.Fatal(err)
	}
	if err := s.ReorderPinnedGifts(t.Context(), 1, []model.Gift{{MsgID: 12}, {MsgID: 10}}); err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(pinned) != "[[10 11 13] [10 12] [12 10]]" {
		t.Fatalf("pinned %v", pinned)
	}
	if err := s.ShowGift(t.Context(), 1, model.Gift{MsgID: 12}, false); err != nil || len(saved) != 1 || !saved[0].Unsave {
		t.Fatalf("hide: %v, %+v", err, saved)
	}
	if err := s.ShowGift(t.Context(), 1, model.Gift{}, true); err == nil {
		t.Fatal("a gift without its saved id was shown")
	}
}
