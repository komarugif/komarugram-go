package model

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestOutgoingValidation(t *testing.T) {
	for _, m := range []OutgoingMessage{{RandomID: 1}, {RandomID: 1, Text: strings.Repeat("😀", 2049)}, {RandomID: 1, Text: "Tasks", Tasks: []string{""}}} {
		if m.Validate() == nil {
			t.Fatalf("accepted invalid draft: %+v", m)
		}
	}
	if err := (OutgoingMessage{RandomID: 1, Text: "hello"}).Validate(); err != nil {
		t.Fatal(err)
	}
}
func TestSavedSearchPriority(t *testing.T) {
	got := PreferSaved([]PickerItem{{ID: "saved"}, {ID: "shared"}}, []PickerItem{{ID: "global"}, {ID: "shared"}})
	if len(got) != 3 || got[0].ID != "saved" || got[1].ID != "shared" || got[2].ID != "global" {
		t.Fatalf("wrong order: %+v", got)
	}
}

// A GIF of the search queued before its result was an InlineChoice is
// sent as the result it was, without "via".
func TestPickerItemReadsItsResultAsKeptBefore(t *testing.T) {
	var msg OutgoingMessage
	if err := json.Unmarshal([]byte(`{"RandomID":1,"Item":{"ID":"inline/ab","QueryID":42,"ResultID":"one","Media":{"Kind":7}}}`), &msg); err != nil {
		t.Fatal(err)
	}
	c := msg.InlineChoice()
	if c == nil || c.QueryID != 42 || c.ResultID != "one" || !c.HideVia || msg.Item.ID != "inline/ab" || msg.Item.Media.Kind != MessageGIF {
		t.Fatalf("read %+v %+v", msg.Item, c)
	}
	// And kept again as it is now.
	b, err := json.Marshal(msg)
	if err != nil {
		t.Fatal(err)
	}
	var again OutgoingMessage
	if err := json.Unmarshal(b, &again); err != nil || again.InlineChoice() == nil || *again.InlineChoice() != *c {
		t.Fatalf("kept %s: %v", b, err)
	}
}

// An inline result goes alone in its message.
func TestInlineResultGoesAlone(t *testing.T) {
	c := &InlineChoice{QueryID: 1, ResultID: "r"}
	if err := (OutgoingMessage{RandomID: 1, Inline: c}).Validate(); err != nil {
		t.Fatal(err)
	}
	for _, m := range []OutgoingMessage{{RandomID: 1, Inline: &InlineChoice{}}, {RandomID: 1, Inline: c, Path: "a.jpg"}, {RandomID: 1, Inline: c, Item: &PickerItem{ID: "x"}}} {
		if m.Validate() == nil {
			t.Fatalf("accepted %+v", m)
		}
	}
}
