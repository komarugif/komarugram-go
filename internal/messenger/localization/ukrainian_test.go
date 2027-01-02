// SPDX-License-Identifier: Unlicense OR MIT

package localization

import (
	"regexp"
	"slices"
	"testing"
)

// Check the offline texts directly. A catalog would silently fill gaps
// from English or Russian, and a downloaded pack would hide missing keys.
func TestUkrainianCoverage(t *testing.T) {
	uk := bundleFor(Ukrainian).get()
	tags := regexp.MustCompile(`\{[a-zA-Z0-9_]+\}`)
	verbs := regexp.MustCompile(`%(?:\[\d+\])?(?:\.\d+)?[sdf%]`)
	for key, source := range bundleFor(Russian).get() {
		text := uk[key]
		if text == "" {
			t.Errorf("missing Ukrainian text for %s", key)
			continue
		}
		want, got := tags.FindAllString(source, -1), tags.FindAllString(text, -1)
		slices.Sort(want)
		slices.Sort(got)
		if !slices.Equal(got, want) || !slices.Equal(verbs.FindAllString(source, -1), verbs.FindAllString(text, -1)) {
			t.Errorf("%s: placeholders differ in %q and %q", key, source, text)
		}
	}
}

func TestUkrainianCatalog(t *testing.T) {
	if !slices.Contains(Languages(), Ukrainian) || Ukrainian.Name() != "Українська" {
		t.Fatal("missing Ukrainian language option")
	}
	l := For("uk-UA").WithPack(nil)
	if l.T("nav.settings") != "Налаштування" || l.T("ghost.title") != "Режим привида" || l.T("number.decimal") != "," {
		t.Fatal("regional Ukrainian catalog or local features missing")
	}
	for n, want := range map[int]string{1: "1 день тому", 2: "2 дні тому", 11: "11 днів тому", 21: "21 день тому", 114: "114 днів тому"} {
		if got := l.Count("date.days_ago", n, nil); got != want {
			t.Errorf("days: %q, want %q", got, want)
		}
	}
}
