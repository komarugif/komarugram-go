// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"errors"
	"image"
	"testing"

	"komarugram/internal/messenger/mockstore"
	"komarugram/internal/messenger/model"
)

// heldCollectible tells of a username once let to, or fails.
type heldCollectible struct {
	model.PeerProfileSource
	let chan error
}

func (s heldCollectible) CollectibleUsername(ctx context.Context, name string) (model.CollectibleUsername, error) {
	select {
	case err := <-s.let:
		if err != nil {
			return model.CollectibleUsername{}, err
		}
	case <-ctx.Done():
		return model.CollectibleUsername{}, ctx.Err()
	}
	return s.PeerProfileSource.CollectibleUsername(ctx, name)
}

// openHeldCollectible opens the dialog of a username, which waits for let.
func openHeldCollectible(h *columnHarness) (p *chatInfo, let chan error) {
	h.t.Helper()
	chat, _ := chatByID(h.a.store.Chats(), mockstore.LandmarkChat)
	p = h.a.info
	let = make(chan error)
	p.Open(chat)
	h.frames(40)
	p.profiles = heldCollectible{p.profiles, let}
	p.openCollectible("anna")
	h.frames(40)
	return p, let
}

// The dialog of a collectible username grows to what Telegram tells of it,
// rather than jump, when its ring gives way.
func TestCollectibleDialogGrows(t *testing.T) {
	for _, failed := range []bool{false, true} {
		h := newColumnHarness(t, image.Pt(1000, 760))
		h.animated = true
		p, let := openHeldCollectible(h)
		d := p.collectible
		if d == nil || d.info != nil {
			t.Fatal("the dialog does not wait")
		}
		was := d.modal.height.value
		var err error
		if failed {
			err = errors.New("no such username, and a reason for it that takes more than the one line the ring is as high as")
		}
		let <- err
		waitFor(t, "the answer", h.frame, func() bool { return d.info != nil || d.err != nil })
		if d.modal.height.value != was || d.modal.height.target <= was {
			t.Fatalf("failed %t: the height is %d on the way from %d to %d", failed, d.modal.height.value, was, d.modal.height.target)
		}
		for last := was; d.modal.height.value < d.modal.height.target; last = d.modal.height.value {
			h.frame()
			if v := d.modal.height.value; v < last || v-last > d.modal.height.target/4 {
				t.Fatalf("failed %t: from %d to %d in a frame", failed, last, v)
			}
		}
	}
}
