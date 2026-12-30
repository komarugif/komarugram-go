// SPDX-License-Identifier: Unlicense OR MIT
package shortcuts

import (
	"reflect"
	"testing"
)

func TestScopeConflictsAndValidation(t *testing.T) {
	c, _ := Find("app.settings")
	chord := primary("C")
	if len(Conflicts(c, chord, Commands(), nil)) == 0 {
		t.Fatal("global command collided with copy")
	}
	v, _ := Find("viewer.save")
	if len(Conflicts(v, primary("A"), Commands(), nil)) != 0 {
		t.Fatal("disjoint context collided")
	}
	for _, text := range []string{"Ctrl+Alt+T", "Shift+F9", "Ctrl+;", "Super+Space"} {
		c, err := Parse(text)
		if err != nil || !ValidKey(c.Key) {
			t.Fatal(text, err)
		}
	}
	for _, text := range []string{"Caps+Q", "Ctrl+Ctrl+", "Ctrl+unknown"} {
		if _, err := Parse(text); err == nil {
			t.Fatal(text)
		}
	}
	if Validate(c, Chord{Key: "A"}) == nil || Validate(c, Chord{Key: Return, Modifiers: ModCtrl}) == nil {
		t.Fatal("unsafe capture accepted")
	}
	b := Bindings{"example.count": {{Key: "T", Modifiers: ModCtrl | ModAlt}}}
	copy := b.Clone()
	copy["example.count"][0].Key = "Q"
	if reflect.DeepEqual(b, copy) {
		t.Fatal("mutable snapshot")
	}
}
