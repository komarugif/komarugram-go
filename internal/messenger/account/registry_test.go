// SPDX-License-Identifier: Unlicense OR MIT

package account

import (
	"testing"

	"github.com/gotd/td/tg"
)

// An account whose usernames come as a list has the first active one on its
// card.
func TestUserCardUsername(t *testing.T) {
	listed := &tg.User{Usernames: []tg.Username{{Username: "off"}, {Username: "bought", Active: true}, {Username: "chosen", Active: true, Editable: true}}}
	if got := userCard(listed).Username; got != "bought" {
		t.Errorf("of a list: %q", got)
	}
	if got := userCard(&tg.User{Username: "plain"}).Username; got != "plain" {
		t.Errorf("of a lone one: %q", got)
	}
}
