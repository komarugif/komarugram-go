// SPDX-License-Identifier: Unlicense OR MIT

package secretchat

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/gotd/td/tg"

	"komarugram/internal/crash"
)

func TestSwitchOnConsent(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	a, b := pair(t)
	first, err := a.h.Start(ctx, tg.InputUser{UserID: b.id, AccessHash: 77})
	if err != nil {
		t.Fatal(err)
	}
	// Simulate the still unprotected account receiving the invitation.
	events, err := b.local.Pending(ctx, first.ID, 0, 1)
	if err != nil || len(events) != 1 {
		t.Fatal(err)
	}
	controller := NewController()
	controller.Observe(events[0].Update.(*tg.UpdateEncryption).Chat, b.id)
	if _, err := b.local.db.ExecContext(ctx, "DELETE FROM secret_inbox"); err != nil {
		t.Fatal(err)
	}
	start := func(inbox *Inbox) <-chan error {
		done := make(chan error, 1)
		go func() {
			defer crash.Recover("test secret exchanges", func(p *crash.Panic) { done <- p })
			done <- controller.Run(ctx, b, inbox, func() {})
		}()
		return done
	}
	plain := start(nil)
	list, err := controller.Do(ctx, Request{Action: List})
	if err != nil || len(list) != 1 || list[0].State != Invited || b.sent != nil {
		t.Fatal("missing invitation", err)
	}
	accepted := make(chan result, 1)
	accept := func() {
		defer crash.Recover("test acceptance", func(p *crash.Panic) { accepted <- result{err: p} })
		chats, err := controller.Do(ctx, Request{Action: Accept, ChatID: first.ID})
		accepted <- result{chats, err}
	}
	go accept()
	if err := <-plain; !errors.Is(err, ErrSwitch) {
		t.Fatal(err)
	}
	unprotected := errors.New("protection required")
	controller.Switch(ctx, func(context.Context) error { return unprotected }, nil)
	if r := <-accepted; !errors.Is(r.err, unprotected) || b.sent != nil {
		t.Fatal("accepted before protection")
	}
	plain = start(nil)
	go accept()
	if err := <-plain; !errors.Is(err, ErrSwitch) {
		t.Fatal(err)
	}
	controller.Switch(ctx, func(context.Context) error { return nil }, nil)
	if b.sent != nil {
		t.Fatal("accepted before protected manager")
	}
	protected := start(b.local)
	r := <-accepted
	if r.err != nil || len(r.chats) != 1 || r.chats[0].State != Established {
		t.Fatal("acceptance", r.err)
	}
	if ok, err := b.local.CanRetire(ctx); err != nil || ok {
		t.Fatal("active chat can be removed", err)
	}
	if _, err := controller.Do(ctx, Request{Action: Discard, ChatID: first.ID}); err != nil {
		t.Fatal(err)
	}
	cancel()
	if err := <-protected; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if ok, err := b.local.CanRetire(t.Context()); err != nil || !ok {
		t.Fatal("closed store still required", err)
	}
}

func TestAcceptanceElsewhere(t *testing.T) {
	ctx := t.Context()
	a, b := pair(t)
	c, err := a.h.Start(ctx, tg.InputUser{UserID: b.id, AccessHash: 99})
	if err != nil {
		t.Fatal(err)
	}
	b.sync(t, Invited)
	if err := b.push(ctx, &tg.EncryptedChatDiscarded{ID: c.ID}); err != nil {
		t.Fatal(err)
	}
	b.open(t)
	b.sync(t, Closed)
	if _, err := b.h.Accept(ctx, c.ID); !errors.Is(err, ErrExchange) || b.sent != nil || b.discards != 0 {
		t.Fatal("interfered with other authorization", err)
	}
}

func TestInvalidInvitation(t *testing.T) {
	ctx := t.Context()
	a, b := pair(t)
	if err := b.push(ctx, &tg.EncryptedChatRequested{ID: 91, AdminID: a.id, ParticipantID: b.id, GA: []byte{1}}); err != nil {
		t.Fatal(err)
	}
	b.sync(t, Invited)
	c, err := b.h.Accept(ctx, 91)
	if !errors.Is(err, ErrExchange) || c.State != Closed || b.sent != nil || b.discards != 1 {
		t.Fatal("invalid invitation not closed", err)
	}
	b.sync(t, Closed)
}
