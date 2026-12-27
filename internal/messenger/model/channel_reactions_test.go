// SPDX-License-Identifier: Unlicense OR MIT

package model

import "testing"

func TestAllowedReactions(t *testing.T) {
	heart, like, own := Reaction{Emoji: "❤"}, Reaction{Emoji: "👍"}, Reaction{DocumentID: 7}
	a := AllowedReactions{Standard: []Reaction{heart, like}}
	a.AddStandard()
	if !a.OnlyStandard() || !a.EveryStandard() {
		t.Fatal(a.Selected)
	}
	// The same reaction, as another client may have saved it.
	a.Selected[0].Emoji = "❤\ufe0f"
	if !a.Has(heart) || !a.OnlyStandard() {
		t.Fatal(a.Selected)
	}
	a.Toggle(own)
	if a.OnlyStandard() || !a.EveryStandard() || a.CustomCount() != 1 {
		t.Fatal("a custom one is not among all of Telegram's own")
	}
	a.Toggle(Reaction{Emoji: "❤", Chosen: true})
	standard, custom := a.Choices()
	if a.Has(heart) || len(standard) != 2 || standard[0].Chosen || !standard[1].Chosen || len(custom) != 1 {
		t.Fatal(standard, custom)
	}
	a.ClearStandard()
	if len(a.Selected) != 1 || a.Selected[0].DocumentID != own.DocumentID {
		t.Fatal(a.Selected)
	}
	a.Toggle(heart)
	if last := a.Selected[1]; last.Emoji != "❤" || last.Chosen {
		t.Fatal(last)
	}
}
