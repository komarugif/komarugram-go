// SPDX-License-Identifier: Unlicense OR MIT

package secretchat

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/gotd/td/tg"
	"github.com/gotd/td/tg/e2e"

	"komarugram/internal/crash"
)

func TestAtomicMessageWrite(t *testing.T) {
	ctx := t.Context()
	a, b, id := conversation(t)
	before := a.snapshot(t, id).Stream.Out
	// Fail statement two, after adding history but before committing the slot.
	if _, err := a.local.db.ExecContext(ctx, `CREATE TEMP TRIGGER fail_queue BEFORE INSERT ON secret_outbox BEGIN SELECT RAISE(ABORT,'test outbox full'); END`); err != nil {
		t.Fatal(err)
	}
	if _, err := a.h.Messages(ctx, id, Operation{Kind: SendText, Text: "never sent"}); err == nil {
		t.Fatal("failed queue reported success")
	}
	if len(a.wire) != 0 || a.snapshot(t, id).Stream.Out != before {
		t.Fatal("sent or allocated before commit")
	}
	a.restart(t)
	a.want(t, id)
	a.send(t, id, "once")
	// Roll back the sequence advance, message insertion and acknowledgement
	// if the receipt cannot be consumed. Restart must reapply exactly once.
	if _, err := b.local.db.ExecContext(ctx, `CREATE TEMP TRIGGER fail_receipt BEFORE INSERT ON secret_consumed BEGIN SELECT RAISE(ABORT,'test inbox full'); END`); err != nil {
		t.Fatal(err)
	}
	if err := b.h.Sync(ctx); err == nil {
		t.Fatal("failed receipt reported success")
	}
	b.want(t, id)
	if b.snapshot(t, id).Stream.In != before {
		t.Fatal("lost receive slot")
	}
	b.restart(t)
	if err := b.h.resume(ctx); err != nil {
		t.Fatal(err)
	}
	b.want(t, id, "once")
}

func TestIndependentChatRecovery(t *testing.T) {
	ctx := t.Context()
	a, b, id := conversation(t)
	// Create a second, independent chat with the same participant.
	a.request = nil
	c, err := a.h.Start(ctx, tg.InputUser{UserID: b.id, AccessHash: 77})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.h.Accept(ctx, c.ID); err != nil {
		t.Fatal(err)
	}
	for _, e := range []*endpoint{a, b} {
		if err := e.h.Sync(ctx); err != nil {
			t.Fatal(err)
		}
	}
	a.inject(t, id, 3, &e2e.DecryptedMessageService{RandomID: 44, Action: &e2e.DecryptedMessageActionNotifyLayer{Layer: 1}})
	b.hold, b.failText = true, true
	if _, err := b.h.Messages(ctx, c.ID, Operation{Kind: SendText, Text: "independent"}); !errors.Is(err, offline) {
		t.Fatal(err)
	}
	b.restart(t)
	b.hold, b.failText = false, false
	if err := b.h.resume(ctx); !errors.Is(err, ErrUnsupported) {
		t.Fatal(err)
	}
	if err := a.h.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	a.want(t, c.ID, "independent")
	a.want(t, id)
	if _, err := b.h.Messages(ctx, id, Operation{Kind: SendText, Text: "blocked"}); !errors.Is(err, ErrUnsupported) {
		t.Fatal("blocked chat resumed", err)
	}
	// What was said before stays readable.
	b.want(t, id)
}

func TestMissingResendSlot(t *testing.T) {
	a, b, id := conversation(t)
	// Slot zero has already been acknowledged and retired.
	a.send(t, id, "ack")
	b.sync(t, Established)
	a.inject(t, id, 5, &e2e.DecryptedMessageService{RandomID: 81, Action: &e2e.DecryptedMessageActionResend{StartSeqNo: 0, EndSeqNo: 0}})
	if err := b.h.Sync(t.Context()); !errors.Is(err, ErrExchange) {
		t.Fatal(err)
	}
	b.sync(t, Closed)
}

func TestControllerPrivateMessages(t *testing.T) {
	a, b, id := conversation(t)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	c := NewController()
	done := make(chan error, 1)
	go func() {
		defer crash.Recover("test private worker", func(p *crash.Panic) { done <- p })
		done <- c.Run(ctx, a, a.local, func() {})
	}()
	defer func() {
		cancel()
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Error(err)
		}
	}()
	if _, err := a.local.Perform(ctx, id, Operation{Kind: SendText, Text: "private"}); err != nil {
		t.Fatal(err)
	}
	history := func(n int) func() bool {
		return func() bool {
			b.sync(t, Established)
			return len(b.op(t, id, Operation{})) == n
		}
	}
	eventually(t, "the text", history(1))
	b.want(t, id, "private")
	if _, err := a.local.Perform(ctx, id, Operation{Kind: ClearHistory}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the text to go", history(0))
}

func TestExpiryDuringBlockedExchange(t *testing.T) {
	a, b, id := conversation(t)
	a.op(t, id, Operation{Kind: SetTTL, TTL: 1})
	a.send(t, id, "temporary")
	b.sync(t, Established)
	b.op(t, id, Operation{Kind: MarkRead, MaxDate: epoch})
	b.clock(epoch + 1)
	// Simulate the command worker being held by a slow RPC. The expiry
	// worker must still notify the view after committing deletion.
	b.local.exchanges.Lock()
	defer b.local.exchanges.Unlock()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	changed := false
	err := b.h.watchExpiry(ctx, func() {
		changed = true
		cancel()
	})
	if !changed || err != nil && !errors.Is(err, context.Canceled) {
		t.Fatal("expiry notification", err)
	}
	var count int
	if err := b.local.db.QueryRow("SELECT count(*) FROM secret_messages WHERE chat=? AND ttl>0", id).Scan(&count); err != nil || count != 0 {
		t.Fatal("expired text survived", err)
	}
}
