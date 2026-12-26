package localization

import "testing"

func TestReplaceTags(t *testing.T) {
	args := map[string]string{"user": "{count}", "count": "5", "text": "}"}
	for s, want := range map[string]string{
		"":                             "",
		"no tags":                      "no tags",
		"{user} has {count}, {count}!": "{count} has 5, 5!",
		"{unknown} {count":             "{unknown} {count",
		"{{count}} } {}":               "{5} } {}",
		"{un{text}":                    "{un}",
	} {
		if got := replaceTags(s, args); got != want {
			t.Errorf("%q: %q, want %q", s, got, want)
		}
	}
}
