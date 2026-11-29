// SPDX-License-Identifier: Unlicense OR MIT

package historycache

import (
	"context"
	"path/filepath"
	"testing"

	"komarugram/internal/messenger/model"
)

// The height a widget settled at is kept in its message, and stays over the
// message as Telegram sends it anew, which has none.
func TestWidgetHeightKept(t *testing.T) {
	ctx := context.Background()
	c, err := Open(filepath.Join(t.TempDir(), "h.db"), "a", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	widget := model.Message{Key: model.MessageKey{AccountID: "a", ChatID: 1, MessageID: 1}, Kind: model.MessageWidget, Widget: &model.Widget{HTML: "<p>hi</p>"}}
	text := model.Message{Key: model.MessageKey{AccountID: "a", ChatID: 1, MessageID: 2}, Text: "hi"}
	if err := c.SaveMessages(ctx, []model.Message{widget, text}); err != nil {
		t.Fatal(err)
	}
	for _, id := range []int{1, 2} {
		if err := c.SetWidgetHeight(ctx, 1, id, 240); err != nil {
			t.Fatal(err)
		}
	}
	if err := c.SetWidgetHeight(ctx, 1, 1, 601); err == nil {
		t.Fatal("a height past the bubble's bound was kept")
	}
	// Telegram sends the message again, with a caption now.
	widget.Text = "caption"
	if err := c.SaveMessages(ctx, []model.Message{widget}); err != nil {
		t.Fatal(err)
	}
	m, ok, err := c.Message(ctx, 1, 1)
	if err != nil || !ok || m.Widget == nil {
		t.Fatalf("widget message: %v %v %+v", ok, err, m)
	}
	if m.Widget.Settled != 240 || m.Text != "caption" || m.Widget.HTML != "<p>hi</p>" {
		t.Fatalf("got settled %d, text %q, HTML %q", m.Widget.Settled, m.Text, m.Widget.HTML)
	}
	if m, _, _ := c.Message(ctx, 1, 2); m.Widget != nil {
		t.Fatalf("a text message got a widget: %+v", m.Widget)
	}
}
