// SPDX-License-Identifier: Unlicense OR MIT

package secretchat

import (
	"errors"
	"reflect"
	"testing"

	"github.com/gotd/td/tg/e2e"
	"komarugram/internal/messenger/model"
)

func TestPrivateFormatting(t *testing.T) {
	a, b, id := conversation(t)
	const text = "😺 hello"
	for _, kind := range []string{model.EntityBold, model.EntityItalic, model.EntityUnderline, model.EntityStrike, model.EntityQuote, model.EntityCode, model.EntityPre, model.EntityURL, model.EntitySpoiler} {
		e := model.Entity{Kind: kind, Offset: 3, Length: 5}
		if kind == model.EntityURL {
			e.URL = "https://example.org/"
		}
		if kind == model.EntityPre {
			e.Language = "go"
		}
		op := Operation{Kind: SendText, Text: text, Entities: []model.Entity{e}}
		sent := a.op(t, id, op)
		b.sync(t, Established)
		got := b.op(t, id, Operation{})
		if len(got) != len(sent) || !reflect.DeepEqual(got[len(got)-1].Entities, op.Entities) || !reflect.DeepEqual(sent[len(sent)-1].Entities, op.Entities) {
			t.Fatal("format lost", kind)
		}
	}
	emoji := []model.Entity{{Kind: model.EntityEmoji, Length: 2, DocumentID: 7}, {Kind: model.EntityBold, Offset: 3, Length: 5}}
	sent := a.op(t, id, Operation{Kind: SendText, Text: text, Entities: emoji})
	b.sync(t, Established)
	if got := b.op(t, id, Operation{}); !reflect.DeepEqual(got[len(got)-1].Entities, emoji) || !reflect.DeepEqual(sent[len(sent)-1].Entities, emoji) {
		t.Fatal("custom emoji", got[len(got)-1].Entities)
	}
	b.restart(t)
	v, err := b.local.LocalHistory(t.Context(), id)
	if err != nil || len(v) == 0 || len(v[0].Entities) != 1 || v[0].Entities[0].Kind != model.EntityBold {
		t.Fatal("lost formatting offline", err)
	}
	b.op(t, id, Operation{Kind: ClearHistory})
	var n int
	if err := b.local.db.QueryRow("SELECT count(*) FROM secret_format").Scan(&n); err != nil || n != 0 {
		t.Fatal("retained formatting", err)
	}
}

func TestPrivateFormatBoundaries(t *testing.T) {
	a, b, id := conversation(t)
	invalid := Operation{Kind: SendText, Text: "😺", Entities: []model.Entity{{Kind: model.EntityBold, Offset: 1, Length: 1}}}
	if _, err := a.h.Messages(t.Context(), id, invalid); !errors.Is(err, ErrOperation) || len(a.wire) != 0 {
		t.Fatal("split surrogate", err)
	}
	x := a.snapshot(t, id)
	x.PeerLayer = minimumLayer
	if err := a.h.save(t.Context(), &x, 0); err != nil {
		t.Fatal(err)
	}
	invalid.Entities = []model.Entity{{Kind: model.EntitySpoiler, Length: 2}}
	if _, err := a.h.Messages(t.Context(), id, invalid); !errors.Is(err, ErrUnsupported) || len(a.wire) != 0 {
		t.Fatal("sent unsupported spoiler", err)
	}
	// The ordinary emoji is left in the text, for the sender to see as well.
	got, err := a.h.Messages(t.Context(), id, Operation{Kind: SendText, Text: "😺", Entities: []model.Entity{{Kind: model.EntityEmoji, Length: 2, DocumentID: 7}}})
	if err != nil || len(got) != 1 || len(got[0].Entities) != 0 {
		t.Fatal("custom emoji to an older peer", got, err)
	}
	b.sync(t, Established)
	b.want(t, id, "😺")
	a.send(t, id, "plain")
	b.sync(t, Established)
	b.want(t, id, "😺", "plain")
	a.inject(t, id, 7, &e2e.DecryptedMessage{RandomID: 111, Message: "ok", Entities: []e2e.MessageEntityClass{&e2e.MessageEntityBold{Offset: -1, Length: 5}}})
	b.sync(t, Established)
	if len(b.want(t, id, "😺", "plain", "ok")[2].Entities) != 0 {
		t.Fatal("accepted out-of-range formatting")
	}
}
