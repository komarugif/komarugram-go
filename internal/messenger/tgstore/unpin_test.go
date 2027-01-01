// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"fmt"
	"slices"
	"testing"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"

	"komarugram/internal/messenger/model"
)

// Messages are unpinned one by one or all at once, as often as Telegram asks,
// and are out of those pinned while it can be undone.
func TestUnpinMessages(t *testing.T) {
	s := testStore(t)
	const chat = 5
	s.history.peers[chat] = peerRecord{Kind: "user", ID: 5, Hash: 55}
	s.history.pinned = map[int64]*pinned{chat: {IDs: []model.MessageID{7, 12, 30}, loaded: true}}
	var asked []string
	var refusal error
	rest := 2
	s.history.api = composerAPI(func(in bin.Encoder) (bin.Encoder, error) {
		switch r := in.(type) {
		case *tg.MessagesUpdatePinnedMessageRequest:
			if !r.Unpin {
				t.Error("a message is pinned, not unpinned")
			}
			asked = append(asked, fmt.Sprint(r.ID))
			if refusal != nil {
				return nil, refusal
			}
			return &tg.Updates{}, nil
		case *tg.MessagesUnpinAllMessagesRequest:
			asked = append(asked, "all")
			rest--
			return &tg.MessagesAffectedHistory{Offset: rest}, nil
		}
		return nil, fmt.Errorf("unexpected %T", in)
	})
	pinned := func() []model.MessageID { return s.PinnedMessages(chat) }

	release := s.WithholdPinned(chat, []model.MessageID{12})
	if got := pinned(); !slices.Equal(got, []model.MessageID{7, 30}) || s.CanUnpin(chat, 12) || !s.CanUnpin(chat, 7) {
		t.Fatal("withheld, pinned are", got)
	}
	release()
	if got := pinned(); len(got) != 3 || len(asked) != 0 {
		t.Fatal("released, pinned are", got, "asked", asked)
	}
	refusal = tgerr.New(400, "CHAT_ADMIN_REQUIRED")
	if err := s.UnpinMessages(t.Context(), chat, []model.MessageID{12}); err == nil || len(pinned()) != 3 {
		t.Fatal("refused, pinned are", pinned())
	}
	refusal = nil
	if err := s.UnpinMessages(t.Context(), chat, []model.MessageID{12}); err != nil || !slices.Equal(pinned(), []model.MessageID{7, 30}) {
		t.Fatal(err, pinned())
	}
	asked = nil
	if err := s.UnpinMessages(t.Context(), chat, nil); err != nil || len(pinned()) != 0 || len(asked) != 2 {
		t.Fatal(err, pinned(), asked)
	}
}

func TestWhoMayUnpin(t *testing.T) {
	channel := func(change func(*tg.Channel)) peerRecord {
		ch := &tg.Channel{ID: 9, Megagroup: true}
		change(ch)
		return peerRecord{Kind: "channel", ID: 9, Rights: channelRights(ch)}
	}
	pinBanned := tg.ChatBannedRights{PinMessages: true}
	for name, c := range map[string]struct {
		peer peerRecord
		may  bool
	}{
		"private chat":      {peerRecord{Kind: "user", ID: 1}, true},
		"group open to all": {channel(func(*tg.Channel) {}), true},
		"group closed":      {channel(func(ch *tg.Channel) { ch.SetDefaultBannedRights(pinBanned) }), false},
		"member restricted": {channel(func(ch *tg.Channel) { ch.SetBannedRights(pinBanned) }), false},
		"left":              {channel(func(ch *tg.Channel) { ch.Left = true }), false},
		"admin of a closed one": {channel(func(ch *tg.Channel) {
			ch.SetDefaultBannedRights(pinBanned)
			ch.SetAdminRights(tg.ChatAdminRights{PinMessages: true})
		}), true},
		"creator":          {channel(func(ch *tg.Channel) { ch.SetDefaultBannedRights(pinBanned); ch.Creator = true }), true},
		"channel's reader": {channel(func(ch *tg.Channel) { ch.Megagroup, ch.Broadcast = false, true }), false},
		"channel's editor": {channel(func(ch *tg.Channel) {
			ch.Megagroup, ch.Broadcast = false, true
			ch.SetAdminRights(tg.ChatAdminRights{EditMessages: true})
		}), true},
		"basic group":        {peerRecord{Kind: "chat", ID: 3, Rights: groupRights(&tg.Chat{ID: 3})}, true},
		"basic group closed": {peerRecord{Kind: "chat", ID: 3, Rights: groupRights(&tg.Chat{ID: 3, DefaultBannedRights: pinBanned})}, false},
	} {
		if got := c.peer.canPin(); got != c.may {
			t.Errorf("%s: may unpin %v, want %v", name, got, c.may)
		}
	}
}

// A set put back is added, which makes it the first, and goes to its place.
func TestRestoreStickerSet(t *testing.T) {
	s := testStore(t)
	s.picker.mu.Lock()
	s.picker.init()
	s.picker.pages[model.PickerStickers] = model.PickerPage{Packs: []model.PickerPack{{ID: 1}, {ID: 2}, {ID: 3}}}
	s.picker.mu.Unlock()
	var asked []string
	s.history.api = composerAPI(func(in bin.Encoder) (bin.Encoder, error) {
		switch r := in.(type) {
		case *tg.MessagesInstallStickerSetRequest:
			asked = append(asked, "install")
			return &tg.MessagesStickerSetInstallResultSuccess{}, nil
		case *tg.MessagesReorderStickerSetsRequest:
			asked = append(asked, fmt.Sprint(r.Order))
			return &tg.BoolTrue{}, nil
		}
		return nil, fmt.Errorf("unexpected %T", in)
	})
	order := s.StickerSetOrder(t.Context(), false)
	if err := s.RestoreStickerSet(t.Context(), model.StickerSetRef{Type: "id", ID: 2}, false, order); err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(asked) != "[install [1 2 3]]" {
		t.Fatal("asked", asked)
	}
}

// A message pinned is among those pinned at once, and shows the bar the
// account had hidden.
func TestPinMessage(t *testing.T) {
	s := testStore(t)
	const chat = 5
	s.history.peers[chat] = peerRecord{Kind: "user", ID: 5, Hash: 55}
	s.history.pinned = map[int64]*pinned{chat: {IDs: []model.MessageID{12, 30}, Hidden: 30, loaded: true}}
	var asked *tg.MessagesUpdatePinnedMessageRequest
	var refusal error
	s.history.api = composerAPI(func(in bin.Encoder) (bin.Encoder, error) {
		r, ok := in.(*tg.MessagesUpdatePinnedMessageRequest)
		if !ok {
			return nil, fmt.Errorf("unexpected %T", in)
		}
		asked = r
		if refusal != nil {
			return nil, refusal
		}
		return &tg.Updates{Updates: []tg.UpdateClass{&tg.UpdatePinnedMessages{Pinned: true, Peer: &tg.PeerUser{UserID: 5}, Messages: []int{r.ID}}}}, nil
	})
	if s.CanPin(chat, 12) || !s.CanPin(chat, 20) || s.CanPin(chat, -3) {
		t.Fatal("may pin", s.CanPin(chat, 12), s.CanPin(chat, 20), s.CanPin(chat, -3))
	}
	refusal = tgerr.New(400, "CHAT_ADMIN_REQUIRED")
	if err := s.PinMessages(t.Context(), chat, []model.MessageID{20}, model.PinOptions{}); err == nil || len(s.PinnedMessages(chat)) != 0 {
		t.Fatal("refused, pinned are", s.PinnedMessages(chat))
	}
	refusal = nil
	if err := s.PinMessages(t.Context(), chat, []model.MessageID{20}, model.PinOptions{OnlyMe: true}); err != nil {
		t.Fatal(err)
	}
	if !asked.PmOneside || asked.Silent || asked.Unpin || asked.ID != 20 {
		t.Fatalf("asked %+v", asked)
	}
	if got := s.PinnedMessages(chat); !slices.Equal(got, []model.MessageID{12, 20, 30}) {
		t.Fatal("pinned are", got)
	}
	// While its unpinning can be undone it is neither pinned nor not.
	release := s.WithholdPinned(chat, []model.MessageID{20})
	defer release()
	if s.CanPin(chat, 20) || s.CanUnpin(chat, 20) {
		t.Fatal("a message being unpinned can be pinned")
	}
}
