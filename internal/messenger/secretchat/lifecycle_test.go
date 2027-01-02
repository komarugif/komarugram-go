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
	"komarugram/internal/messenger/model"
)

// heldUpload keeps a file on its way until the test lets it go.
type heldUpload struct {
	*testFileAPI
	started, release chan struct{}
}

func (h *heldUpload) UploadSaveFilePart(ctx context.Context, r *tg.UploadSaveFilePartRequest) (bool, error) {
	select {
	case h.started <- struct{}{}:
	default:
	}
	select {
	case <-h.release:
		return h.testFileAPI.UploadSaveFilePart(ctx, r)
	case <-ctx.Done():
		return false, ctx.Err()
	}
}

func note(size int) Upload {
	return Upload{Attachment: Attachment{Kind: model.MessageFile, Media: &model.MessageMedia{FileName: "file.txt", MIMEType: "text/plain", Size: int64(size)}}, Data: make([]byte, size)}
}

// A file on its way used to hold back texts, what arrives, and closing.
func TestChatDuringUpload(t *testing.T) {
	a, b, id := conversationAt(t, int(time.Now().Unix()))
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	api := &heldUpload{&testFileAPI{endpoint: a, parts: map[int64][]byte{}, files: map[int64]*tg.EncryptedFile{}}, make(chan struct{}, 1), make(chan struct{})}
	c := NewController()
	done := make(chan error, 1)
	go func() {
		defer crash.Recover("test private worker", func(p *crash.Panic) { done <- p })
		done <- c.Run(ctx, api, a.local, func() {})
	}()
	defer func() { cancel(); <-done }()
	if _, err := a.local.Perform(ctx, id, Operation{Kind: SendFiles, Files: []Upload{note(100)}}); err != nil {
		t.Fatal(err)
	}
	<-api.started
	brief, end := context.WithTimeout(ctx, 3*time.Second)
	defer end()
	if _, err := a.local.Perform(brief, id, Operation{Kind: SendText, Text: "meanwhile"}); err != nil {
		t.Fatal("a text waited for the file", err)
	}
	b.send(t, id, "incoming")
	eventually(t, "the message received during the upload", func() bool {
		v, err := a.local.LocalHistory(ctx, id)
		return err == nil && len(v) == 3
	})
	if _, err := a.local.Perform(brief, id, Operation{Kind: SetTTL, TTL: 5}); err != nil {
		t.Fatal("the timer waited for the file", err)
	}
	if _, err := c.Do(brief, Request{Action: Discard, ChatID: id}); err != nil {
		t.Fatal("closing waited for the file", err)
	}
	if x := a.snapshot(t, id); x.State != Closed || x.Key != nil {
		t.Fatal("the chat outlived its closing")
	}
	eventually(t, "the upload to stop", func() bool {
		stopped := true
		a.local.uploads.Range(func(any, any) bool { stopped = false; return false })
		return stopped
	})
	var parts int
	if err := a.local.db.QueryRow("SELECT count(*) FROM secret_parts").Scan(&parts); err != nil || parts != 0 {
		t.Fatal("the file stayed", parts, err)
	}
}

// Everything goes once the file does, in the order it was queued.
func TestQueueBehindUpload(t *testing.T) {
	a, b, id := conversationAt(t, int(time.Now().Unix()))
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	api := &heldUpload{&testFileAPI{endpoint: a, parts: map[int64][]byte{}, files: map[int64]*tg.EncryptedFile{}}, make(chan struct{}, 1), make(chan struct{})}
	c := NewController()
	done := make(chan error, 1)
	go func() {
		defer crash.Recover("test private worker", func(p *crash.Panic) { done <- p })
		done <- c.Run(ctx, api, a.local, func() {})
	}()
	defer func() { cancel(); <-done }()
	if _, err := a.local.Perform(ctx, id, Operation{Kind: SendFiles, Text: "file", Files: []Upload{note(100)}}); err != nil {
		t.Fatal(err)
	}
	<-api.started
	for _, text := range []string{"one", "two"} {
		if _, err := a.local.Perform(ctx, id, Operation{Kind: SendText, Text: text}); err != nil {
			t.Fatal(err)
		}
	}
	close(api.release)
	eventually(t, "the queue", func() bool {
		b.sync(t, Established)
		return len(b.op(t, id, Operation{})) == 3
	})
	b.want(t, id, "file", "one", "two")
	eventually(t, "the dates", func() bool {
		for _, v := range a.op(t, id, Operation{}) {
			if v.Date == 0 {
				return false
			}
		}
		return true
	})
}

// The packet arrives, its reply does not, and the peer's answer comes first.
func TestAcknowledgedWithoutReply(t *testing.T) {
	a, b, id := conversation(t)
	a.op(t, id, Operation{Kind: SetTTL, TTL: 100})
	a.failText = true
	if _, err := a.h.Messages(t.Context(), id, Operation{Kind: SendText, Text: "timed"}); !errors.Is(err, offline) {
		t.Fatal(err)
	}
	b.sync(t, Established)
	b.op(t, id, Operation{Kind: MarkRead, MaxDate: epoch})
	b.send(t, id, "seen")
	a.failText = false
	a.restart(t)
	a.sync(t, Established)
	v := a.want(t, id, "timed", "seen")[0]
	if v.Date == 0 || !v.Read || v.Expires == 0 {
		t.Fatal("no timer for a message the peer has read", v.Date, v.Read, v.Expires)
	}
	a.clock(epoch + 5000)
	a.want(t, id, "seen")
}

func TestClockAheadOnce(t *testing.T) {
	a, b, id := conversation(t)
	a.op(t, id, Operation{Kind: SetTTL, TTL: 11})
	a.send(t, id, "short")
	b.sync(t, Established)
	const year = 365 * 24 * 3600
	b.clock(epoch + year)
	b.op(t, id, Operation{Kind: MarkRead, MaxDate: epoch})
	b.clock(epoch + 60)
	if err := b.h.capDeadlines(t.Context()); err != nil {
		t.Fatal(err)
	}
	b.want(t, id, "short")
	b.clock(epoch + 60 + 12)
	b.want(t, id)
}

// The peer's message with the number of one of ours says nothing, and stops
// nothing after it.
func TestRepeatedRandomID(t *testing.T) {
	a, b, id := conversation(t)
	ours := b.send(t, id, "ours")
	a.inject(t, id, 3, &e2e.DecryptedMessage{RandomID: ours.RandomID, Message: "the same number"})
	a.inject(t, id, 5, &e2e.DecryptedMessage{RandomID: 8, Message: "after"})
	b.sync(t, Established)
	b.want(t, id, "after", "ours")
}

// Files prepared for a message that was not queued leave nothing.
func TestStagedPartsDropped(t *testing.T) {
	a, _, id := conversation(t)
	count := func() (n int) {
		if err := a.local.db.QueryRow("SELECT count(*) FROM secret_parts").Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	bad := errors.New("unreadable")
	files := []Upload{note(10), {Prepare: func() (Upload, error) { return Upload{}, bad }}}
	if _, err := a.local.Perform(t.Context(), id, Operation{Kind: SendFiles, Files: files}); !errors.Is(err, bad) || count() != 0 {
		t.Fatal(err, count())
	}
	// As after a crash between the two.
	if _, _, err := a.local.stage(t.Context(), id, []Upload{note(10)}); err != nil || count() != 1 {
		t.Fatal(err, count())
	}
	a.restart(t)
	if count() != 0 {
		t.Fatal("parts nobody refers to")
	}
}
