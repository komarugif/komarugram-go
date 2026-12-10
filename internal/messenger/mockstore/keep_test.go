// SPDX-License-Identifier: Unlicense OR MIT

package mockstore

import "testing"

// A url entity of the demo's marked words opens the address the word
// itself is: the demo's feed sends a post whose link is a site of its own,
// not always the demo's one site.
func TestDemoEntitiesURL(t *testing.T) {
	entities := demoEntities("Пример: spring()\nhttps://m3.material.io/", [][2]string{{"url", "https://m3.material.io/"}})
	if len(entities) != 1 {
		t.Fatalf("the url entity was not found: %+v", entities)
	}
	if entities[0].URL != "https://m3.material.io/" {
		t.Fatalf("the link of a word that is an address is not the address: %q", entities[0].URL)
	}
	// A word that is not an address keeps the demo's own site.
	entities = demoEntities("Смотрите Telegram", [][2]string{{"url", "Telegram"}})
	if len(entities) != 1 || entities[0].URL != "https://telegram.org" {
		t.Fatalf("the demo's own link was lost: %+v", entities)
	}
}
