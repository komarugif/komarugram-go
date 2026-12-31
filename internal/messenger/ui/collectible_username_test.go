// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"errors"
	"image"
	"testing"

	"gio-mw/wdk"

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
	waitFor(h.t, "the username dialog", h.frame, p.collectible.modal.Entered)
	return p, let
}

type heldBackdrop struct {
	model.PeerProfileSource
	release chan struct{}
}

func (s heldBackdrop) CachedCollectibleBackdrop(ctx context.Context, name string) (*model.CollectibleBackdrop, bool) {
	select {
	case <-s.release:
		return s.PeerProfileSource.CachedCollectibleBackdrop(ctx, name)
	case <-ctx.Done():
		return nil, false
	}
}

func TestCollectibleCoverFirstAndCached(t *testing.T) {
	h := newColumnHarness(t, image.Pt(800, 640))
	h.animated = true
	p, let := openHeldCollectible(h)
	d := p.collectible
	if d.background != nil {
		t.Fatal("the first load showed a guessed background")
	}
	let <- nil
	waitFor(t, "the first answer", h.frame, func() bool { return d.info != nil })
	h.frame()
	if v := d.fade.AnimateFor(h.context(), wdk.AnimationDialog, 1); v <= 0 || v >= 1 {
		t.Fatalf("expected a fade after the first answer, got %v", v)
	}
	waitFor(t, "the end of the fade", h.frame, func() bool { return d.next == nil })
	want := *d.info.Backdrop
	if d.background == nil || d.background.colors != want {
		t.Fatal("the first cover did not settle on the server colors")
	}

	p.closeCollectible()
	release := make(chan struct{})
	p.profiles = heldBackdrop{p.profiles, release}
	p.openCollectible("Anna")
	d = p.collectible
	h.frame()
	if d.modal.height.initialized {
		t.Fatal("the dialog painted before the cache answered")
	}
	close(release)
	waitFor(t, "the first frame after the cache lookup", h.frame, func() bool { return d.modal.height.initialized })
	if d.info != nil || d.background == nil || d.background.colors != want || d.next != nil {
		t.Fatal("the cached cover was not ready in the first frame")
	}
	cached := d.background
	let <- nil
	waitFor(t, "the refresh", h.frame, func() bool { return d.info != nil })
	if d.background != cached || d.next != nil {
		t.Fatal("the same colors restarted the fade")
	}
	p.openCollectible("anna")
	d = p.collectible
	let <- errors.New("offline")
	waitFor(t, "the failed refresh", h.frame, func() bool { return d.err != nil })
	if d.background == nil || d.background.colors != want || d.next != nil {
		t.Fatal("a failed refresh displaced the cached cover")
	}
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

func TestCollectibleDialogActions(t *testing.T) {
	h := newColumnHarness(t, image.Pt(800, 640))
	l := h.a.catalog()
	p, let := openHeldCollectible(h)
	d := p.collectible
	let <- nil
	waitFor(t, "the owner", h.frame, func() bool { return d.info != nil })
	copied := func(label, want string) {
		t.Helper()
		h.click(label, -1)
		if _, data, ok := h.router.WriteClipboard(); !ok || string(data) != want {
			t.Fatalf("%q copied %q, want %q", label, data, want)
		}
	}
	copied("@anna", "@anna")
	copied(l.T("wallet.receive_copy_address"), d.info.OwnerAddress)
	copied(l.T("info.collectible_copy"), "https://t.me/anna")
	more := func() {
		t.Helper()
		h.click(l.T("chat_menu.more"), -1)
		waitFor(t, "the username menu", h.frame, func() bool { return h.shows(l.T("info.collectible_fragment")) })
	}
	more()
	h.escape()
	if d.menu.open || p.collectible != d || d.modal.closing {
		t.Fatal("Escape should close only the menu")
	}
	more()
	copied(l.T("info.copy_link"), "https://t.me/anna")
	more()
	h.click(l.T("rich.share"), -1)
	if !d.share.modal.Shown() || d.share.shareURL != "https://t.me/anna" {
		t.Fatal("Share did not open the picker for the username link")
	}
	h.escape()
	if d.share.modal.Shown() || p.collectible != d || d.modal.closing {
		t.Fatal("Escape should return from the picker to the username")
	}
	more()
	var opened string
	p.renderer.openSite = func(url string) bool { opened = url; return true }
	h.click(l.T("info.collectible_fragment"), -1)
	if opened != d.info.URL {
		t.Fatalf("Fragment opened %q, want %q", opened, d.info.URL)
	}
	h.escape()
	if p.collectible != nil || !p.visible {
		t.Fatal("Escape should return to the profile")
	}
}
