// SPDX-License-Identifier: Unlicense OR MIT

package model

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

// What a peer refuses is not offered to it, as Telegram Desktop's
// AllowedToSend; the birthday's gifts go first near a birthday, and those
// sold out last.
func TestGiftTakerOptions(t *testing.T) {
	plain := GiftOption{Gift: Gift{ID: "plain", Stars: 15}}
	cake := GiftOption{Gift: Gift{ID: "cake", Stars: 50}, Birthday: true}
	limited := GiftOption{Gift: Gift{ID: "limited", Stars: 50, Total: 10, Issued: 4}}
	upgradable := GiftOption{Gift: Gift{ID: "upgradable", Stars: 50, Total: 10, Issued: 4}, UpgradeStars: 25}
	premium := GiftOption{Gift: Gift{ID: "premium", Stars: 200}, RequirePremium: true}
	gone := GiftOption{Gift: Gift{ID: "gone", Stars: 5, Total: 3, Issued: 3}, SoldOut: true}
	all := []GiftOption{gone, plain, limited, upgradable, premium, cake}
	for _, c := range []struct {
		name  string
		taker GiftTaker
		want  string
	}{
		{"takes all", GiftTaker{}, "plain limited upgradable premium cake gone"},
		{"birthday", GiftTaker{Birthday: true}, "cake plain limited upgradable premium gone"},
		{"no unlimited", GiftTaker{NoUnlimited: true}, "limited upgradable gone"},
		{"no limited", GiftTaker{NoLimited: true}, "plain upgradable premium cake"},
		{"no limited, no unique", GiftTaker{NoLimited: true, NoUnique: true}, "plain premium cake"},
		{"no unique", GiftTaker{NoUnique: true}, "plain limited upgradable premium cake gone"},
		{"nothing", GiftTaker{NoUnlimited: true, NoLimited: true, NoUnique: true}, ""},
		{"channel", GiftTaker{Channel: true}, "plain cake"},
	} {
		var got []string
		for _, o := range c.taker.Options(all) {
			got = append(got, o.Gift.ID)
		}
		if strings.Join(got, " ") != c.want {
			t.Errorf("%s: %v, want %s", c.name, got, c.want)
		}
	}
	for _, c := range []struct {
		name           string
		taker          GiftTaker
		offers, forces bool
	}{
		{"takes all", GiftTaker{}, true, false},
		{"no limited", GiftTaker{NoLimited: true}, false, true},
		{"no unique", GiftTaker{NoUnique: true}, false, false},
	} {
		if c.taker.OffersUpgrade(upgradable) != c.offers || c.taker.ForcesUpgrade(upgradable) != c.forces {
			t.Errorf("%s: the upgrade is offered %v, forced %v", c.name, c.taker.OffersUpgrade(upgradable), c.taker.ForcesUpgrade(upgradable))
		}
		if c.taker.OffersUpgrade(limited) || c.taker.ForcesUpgrade(limited) {
			t.Errorf("%s: a gift without an upgrade has one", c.name)
		}
	}
	if upgradable.Price(false) != 50 || upgradable.Price(true) != 75 {
		t.Errorf("prices %d and %d", upgradable.Price(false), upgradable.Price(true))
	}
}

func TestGiftProblemOf(t *testing.T) {
	if p := GiftProblemOf(fmt.Errorf("sent: %w", &GiftError{Problem: GiftUnknown})); p.Problem != GiftUnknown {
		t.Errorf("problem %d", p.Problem)
	}
	if p := GiftProblemOf(errors.New("other")); p.Problem != GiftFailed || p.Err == nil {
		t.Errorf("another error is %+v", p)
	}
}
