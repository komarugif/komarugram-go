// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"image"
	"slices"
	"testing"

	"komarugram/internal/messenger/mockstore"
	"komarugram/internal/messenger/model"
)

// refusingLinker refuses to link a name, once it is let.
type refusingLinker struct {
	model.UsernameLinker
	refuse chan error
}

func (s refusingLinker) LinkUsername(context.Context, string, int64) error { return <-s.refuse }

// namesOf are the usernames of chat's profile.
func namesOf(t *testing.T, store model.PeerProfileSource, chat int64) []string {
	t.Helper()
	profile, err := store.PeerProfile(t.Context(), chat)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, u := range profile.Usernames {
		out = append(out, u.Name)
	}
	return out
}

// A name of the account's is linked from its row in the wallet: to a channel
// in place of the profile, after a question, which Escape takes back.
func TestUsernameLinkedFromWallet(t *testing.T) {
	h := newColumnHarness(t, image.Pt(1000, 760))
	h.animated = true
	l, store := h.a.catalog(), h.a.store.(*mockstore.Store)
	h.a.section = section{kind: sectionMoney}
	h.a.wallet.active = walletTabCollectibles
	h.frames(3)
	h.a.wallet.tile(store.WalletCollectibles()[0].Address).row.click.Click()
	waitFor(t, "the card", h.frame, func() bool { return h.a.wallet.named != nil && h.a.wallet.named.info != nil })
	d := h.a.wallet.named
	waitFor(t, "the card's entrance", h.frame, d.modal.Entered)
	if !d.info.Mine || d.info.LinkedTo == nil || d.info.LinkedTo.ID != store.Me().ID {
		t.Fatalf("the card's name: %+v", d.info)
	}
	h.click(l.T("info.name_link"), -1)
	k := &d.linking
	waitFor(t, "the chats", h.frame, func() bool { return k.targets != nil && k.modal.Entered() })
	if !k.paid || slices.ContainsFunc(k.targets, func(c model.UsernameTarget) bool { return c.Chat.Kind == model.KindBot }) {
		t.Fatal("a bot is offered before its payment")
	}
	// Where the name leads already is not chosen again.
	k.picks.rows[store.Me().ID].click.Click()
	h.frames(2)
	if k.to != nil {
		t.Fatal("the name is asked to lead where it does")
	}
	choose := func() {
		t.Helper()
		k.picks.rows[8].click.Click()
		h.frames(2)
		if k.to == nil || k.to.ID != 8 || len(namesOf(t, store, 8)) != 2 {
			t.Fatal("the choice was not asked about")
		}
	}
	choose()
	k.modal.back()
	h.frames(2)
	if k.to != nil || !k.modal.Shown() {
		t.Fatal("no way back to the chats")
	}
	choose()
	h.frames(30)
	h.click(l.T("info.name_relink_proceed"), -1)
	waitFor(t, "the name linked", h.frame, func() bool { return !k.modal.Shown() })
	if d.info.LinkedTo.ID != 8 || !slices.Contains(namesOf(t, store, 8), "komo") || slices.Contains(namesOf(t, store, store.Me().ID), "komo") {
		t.Fatalf("linked to %+v; the channel has %v, the account %v", d.info.LinkedTo, namesOf(t, store, 8), namesOf(t, store, store.Me().ID))
	}
	// The row opens the channel's info in place of the card.
	d.peer.click.Click()
	h.frames(3)
	if h.a.wallet.named != nil || !h.a.info.visible || h.a.info.chat.ID != 8 {
		t.Fatal("the chat the name leads to did not open")
	}
}

// A refusal leaves the card as it was, and a request on its way keeps the
// dialog from closing.
func TestUsernameLinkRefused(t *testing.T) {
	h := newColumnHarness(t, image.Pt(1000, 760))
	l, p := h.a.catalog(), h.a.info
	p.Open(model.Chat{ID: 8, Title: "Material Design", Kind: model.KindChannel})
	h.frames(3)
	p.openCollectible("komo")
	d := p.collectible
	waitFor(t, "the card", h.frame, func() bool { return d.info != nil && d.modal.Entered() })
	refuse := make(chan error, 1)
	d.host.linker = refusingLinker{d.host.linker, refuse}
	h.click(l.T("info.name_link"), -1)
	k := &d.linking
	waitFor(t, "the chats", h.frame, func() bool { return k.targets != nil && k.picks.rows[8] != nil })
	k.picks.rows[8].click.Click()
	h.frames(20)
	h.click(l.T("info.name_relink_proceed"), -1)
	k.modal.scrim.Click()
	h.frames(3)
	if k.done == nil || k.modal.closing {
		t.Fatal("the dialog does not wait for Telegram")
	}
	refuse <- model.ErrUsernameFee
	waitFor(t, "the refusal", h.frame, func() bool { return k.done == nil })
	h.frames(2)
	if k.to != nil || !k.modal.Shown() || d.info.LinkedTo.ID == 8 || !h.shows(l.T("info.name_fee")) {
		t.Fatal("the refusal was not told")
	}
}

// The name others have no right to is only shown.
func TestUsernameOfAnotherIsNotLinked(t *testing.T) {
	h := newColumnHarness(t, image.Pt(1000, 760))
	p := h.a.info
	p.Open(model.Chat{ID: 4, Title: "Новости Go", Kind: model.KindChannel})
	p.openCollectible("gonews")
	waitFor(t, "the card", h.frame, func() bool { return p.collectible.info != nil })
	h.frames(20)
	if h.shows(h.a.catalog().T("info.name_link")) {
		t.Fatal("another's name is offered to be linked")
	}
}

// A bot's own username gives way to a collectible one, while there is such;
// that of the account or a channel never does.
func TestToggleOwnUsername(t *testing.T) {
	links := []model.Username{{Name: "own_bot", Active: true}, {Name: "bot", Collectible: true, Active: true}}
	for _, bot := range []bool{false, true} {
		e := linksEditor{bot: bot, links: slices.Clone(links)}
		e.toggleLink("own_bot")
		if off := !e.links[slices.IndexFunc(e.links, func(u model.Username) bool { return u.Name == "own_bot" })].Active; off != bot {
			t.Errorf("bot %v: switched off %v", bot, off)
		}
	}
	e := linksEditor{bot: true, links: []model.Username{{Name: "own_bot", Active: true}, {Name: "bot", Collectible: true}}}
	if e.toggleLink("own_bot"); !e.links[0].Active {
		t.Error("the bot is left without a username")
	}
}

func TestWalletUsername(t *testing.T) {
	for name, want := range map[string]string{"komo.t.me": "komo", "@Komo": "Komo", " komo ": "komo", "Gift 773": "", "a/b": ""} {
		if got := walletUsername(model.WalletCollectible{Name: name, Kind: model.WalletCollectibleUsername}); got != want {
			t.Errorf("%q: %q, want %q", name, got, want)
		}
	}
	if got := walletUsername(model.WalletCollectible{Name: "komo", Kind: model.WalletCollectibleGift}); got != "" {
		t.Errorf("a gift has the username %q", got)
	}
}

// The account's own page shows its collectible usernames, and edits which are
// shown, as a channel's does; visual privacy covers them with the username.
func TestOwnProfileUsernames(t *testing.T) {
	h := newColumnHarness(t, image.Pt(1000, 900))
	l, store := h.a.catalog(), h.a.store.(*mockstore.Store)
	me := store.Me()
	h.a.section = section{kind: sectionProfile}
	h.a.profile.open(me)
	p := h.a.profile.info
	waitFor(t, "the links", h.frame, p.linksShown)
	h.frames(3)
	if !h.shows("@komo") {
		t.Fatal("no chip of the collectible username")
	}
	p.beginLinks()
	p.links.toggleLink("komo")
	p.links.toggleLink(me.Username)
	p.saveLinks()
	waitFor(t, "the change", h.frame, func() bool {
		return slices.Equal(p.profile.Usernames, []model.Username{{Name: me.Username, Active: true}, {Name: "komo", Collectible: true}})
	})
	// Its form edits the username the account chose, whatever it shows.
	if err := store.ToggleChatUsername(t.Context(), me.ID, "komo", true); err != nil {
		t.Fatal(err)
	}
	if err := store.ReorderChatUsernames(t.Context(), me.ID, []string{"komo", me.Username}); err != nil {
		t.Fatal(err)
	}
	h.frames(2)
	if store.Me().Username != "komo" || !h.shows("@komo") {
		t.Fatal("the account is not shown by its first username")
	}
	h.a.profile.edit.click.Click()
	h.frames(2)
	if got := h.a.profile.username.Text(); got != me.Username {
		t.Fatalf("the form edits %q", got)
	}
	h.a.profile.cancel.Clickable().Click()
	h.frames(2)
	h.a.profile.private = true
	gtx := h.context()
	gtx.Constraints.Max = h.size
	if p.layoutCollectibles(gtx, l).Size.Y != 0 {
		t.Fatal("visual privacy leaves the usernames uncovered")
	}
}
