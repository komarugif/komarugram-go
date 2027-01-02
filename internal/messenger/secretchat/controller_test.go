// SPDX-License-Identifier: Unlicense OR MIT

package secretchat

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/gotd/td/tg"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/model"
)

type delayedReceiptAPI struct {
	*endpoint
	release chan struct{}
}

func TestControllerDrainsNewMessages(t *testing.T) {
	a, b, id := conversationAt(t, int(time.Now().Unix()))
	c := NewController()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	done, changes := make(chan error, 1), make(chan struct{}, 1)
	go func() {
		defer crash.Recover("test private queue", func(p *crash.Panic) { done <- p })
		done <- c.Run(ctx, a, a.local, func() {
			select {
			case changes <- struct{}{}:
			default:
			}
		})
	}()
	defer func() { cancel(); <-done }()
	// Wait for startup recovery before adding anything. Only a new
	// enqueue can wake the idle sender now.
	if _, err := c.Do(ctx, Request{Action: List}); err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{"first", "second"} {
		if _, err := a.local.Perform(ctx, id, Operation{Kind: SendText, Text: text}); err != nil {
			t.Fatal(err)
		}
	}
	for {
		select {
		case <-ctx.Done():
			t.Fatal("sender did not drain the queue")
		case <-changes:
			rows, err := a.local.LocalHistory(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			if len(rows) == 2 && rows[0].Date != 0 && rows[1].Date != 0 {
				b.sync(t, Established)
				b.want(t, id, "first", "second")
				return
			}
		}
	}
}

func (s *delayedReceiptAPI) MessagesSendEncryptedService(ctx context.Context, r *tg.MessagesSendEncryptedServiceRequest) (tg.MessagesSentEncryptedMessageClass, error) {
	select {
	case <-s.release:
		return s.endpoint.MessagesSendEncryptedService(ctx, r)
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func TestControllerOpenReceipt(t *testing.T) {
	// Use the controller's clock from the handshake onward so resuming
	// the chat does not first need an unrelated key renewal.
	a, b, id := conversationAt(t, int(time.Now().Unix()))
	a.h.api = &testFileAPI{endpoint: a, parts: map[int64][]byte{}, files: map[int64]*tg.EncryptedFile{}}
	a.op(t, id, Operation{Kind: SetTTL, TTL: 60})
	photo := Upload{Attachment: Attachment{Kind: model.MessagePhoto, Media: &model.MessageMedia{
		MIMEType: "image/jpeg", Width: 120, Height: 120, Size: 3,
	}}, Data: []byte("abc")}
	a.op(t, id, Operation{Kind: SendFiles, Files: []Upload{photo}})
	b.sync(t, Established)
	row := b.want(t, id, "")[0]
	b.op(t, id, Operation{Kind: MarkRead, MaxDate: row.Date})
	a.sync(t, Established)

	api := &delayedReceiptAPI{endpoint: b, release: make(chan struct{})}
	controller := NewController()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	done := make(chan error, 1)
	go func() {
		defer crash.Recover("test open receipt", func(p *crash.Panic) { done <- p })
		done <- controller.Run(ctx, api, b.local, func() {})
	}()
	defer func() { cancel(); <-done }()
	rows, err := b.local.Perform(ctx, id, Operation{Kind: OpenContent, RandomID: row.RandomID})
	if err != nil || len(rows) != 2 || rows[0].Timer == nil || !rows[1].Opened || rows[1].Expires == 0 {
		t.Fatal("opening waited for the network or lacked a deadline", err)
	}
	close(api.release)
	eventually(t, "the encrypted receipt", func() bool {
		a.sync(t, Established)
		return a.want(t, id, "")[0].Opened
	})
}

// eventually waits for what the controller sends from its own goroutines.
func eventually(t *testing.T, what string, done func() bool) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); !done(); time.Sleep(2 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("still waiting for ", what)
		}
	}
}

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
