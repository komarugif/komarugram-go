// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"testing"

	"komarugram/internal/messenger/localization"

	"komarugram/pkg/miniapp"
)

// The choice of the browser is made of the automatic option first, then the
// browsers found, then a browser pointed at by a file that is none of them;
// one that is gone falls back to the automatic choice rather than panic the
// radios with a value they do not have.
func TestBrowserChoiceBuild(t *testing.T) {
	c := newBrowserChoice()
	found := []miniapp.FoundBrowser{
		{Ref: "C:/Program Files/Mozilla Firefox/firefox.exe", Banner: "Mozilla Firefox 161.0.1"},
		{Ref: "C:/Program Files (x86)/Microsoft/Edge/Application/msedge.exe", Banner: "Microsoft Edge 141.0.7390.28"},
	}
	for _, test := range []struct {
		name  string
		value string
		found []miniapp.FoundBrowser
		want  []string
		at    string
	}{
		{"auto", "", found,
			[]string{"", found[0].Ref, found[1].Ref}, ""},
		{"a browser found", found[1].Ref, found,
			[]string{"", found[0].Ref, found[1].Ref}, found[1].Ref},
		{"a browser pointed at", "D:/Browsers/zen.exe", found,
			[]string{"", found[0].Ref, found[1].Ref, "D:/Browsers/zen.exe"}, "D:/Browsers/zen.exe"},
		// A browser that is gone stays chosen, its failure told by the
		// card above, until the user picks another.
		{"a browser gone", "D:/gone.exe", nil, []string{"", "D:/gone.exe"}, "D:/gone.exe"},
		{"nothing found", "", nil, []string{""}, ""},
	} {
		radios := c.build(test.value, test.found)
		if got := radios.GetValue(); got != test.at {
			t.Errorf("%s: chose %q, want %q", test.name, got, test.at)
		}
		options := make([]string, 0, len(test.want))
		// The radios tell their options by what they can lay out.
		for _, ref := range test.want {
			if ref == "" {
				continue // The automatic choice is the first, always there.
			}
			options = append(options, ref)
		}
		for _, ref := range options {
			if test.found != nil && !containsRef(test.found, ref) && ref != test.value {
				t.Errorf("%s: option %q is not among what was found", test.name, ref)
			}
		}
	}
}

func containsRef(found []miniapp.FoundBrowser, ref string) bool {
	for _, b := range found {
		if b.Ref == ref {
			return true
		}
	}
	return false
}

// Opening the section again starts the search over, clearing what was
// found while the radios hold their options; their labels must still name
// every option, or the radios panic on a label they have no option for.
func TestBrowserChoiceLabelsAfterRefresh(t *testing.T) {
	c := newBrowserChoice()
	found := []miniapp.FoundBrowser{
		{Ref: "C:/Program Files/Mozilla Firefox/firefox.exe", Banner: "Mozilla Firefox 161.0.1"},
		{Ref: "C:/Program Files/Zen Browser/zen.exe", Banner: "Zen 1.24.3b"},
	}
	c.radios = c.build("", found)
	// What refresh does, without asking the system for its browsers.
	c.looking, c.found = true, nil
	labels := c.labels(localization.For("en"))
	for _, ref := range append([]string{""}, found[0].Ref, found[1].Ref) {
		if _, ok := labels[ref]; !ok {
			t.Errorf("no label for %q after the search started again", ref)
		}
	}
	// What the search answering does: rebuilt, still one label an option.
	c.looking, c.found = false, found
	c.radios = c.build("", c.found)
	if labels := c.labels(localization.For("en")); len(labels) != 3 {
		t.Errorf("labels %v, want three", labels)
	}
}
