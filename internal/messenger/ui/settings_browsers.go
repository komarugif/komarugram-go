// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"path/filepath"
	"slices"

	"gio-mw/token"
	"gio-mw/widget/radio"

	"gioui.org/layout"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/localization"
	"komarugram/pkg/miniapp"
)

// browserChoice is the browser Mini Apps run in, as the settings offer it:
// the automatic choice, which takes the best browser found, or one browser
// of those found that the user picks. A browser the user pointed at by a
// file is among them too, named by where it is.
type browserChoice struct {
	height heightTransition
	// chosen is the browser the user pointed Mini Apps at, "" for the
	// automatic choice; save keeps a new one.
	chosen func() string
	save   func(string)

	// radios holds the choice; rebuilt as the browsers are found, so the
	// options are what this system has.
	radios *radio.Radios[string]
	// builtOf are the browsers the radios were built of, which their
	// labels are made of too: a search answered since changes neither,
	// or the radios are asked for a label they have no option for.
	builtOf []miniapp.FoundBrowser
	// found are the browsers found, nil until they are.
	found []miniapp.FoundBrowser
	// looking is while they are being asked for; results is what the
	// search answers, and invalidate redraws the window.
	looking    bool
	results    chan []miniapp.FoundBrowser
	invalidate func()
}

func newBrowserChoice() *browserChoice {
	c := &browserChoice{results: make(chan []miniapp.FoundBrowser, 1)}
	c.radios = c.build("", nil)
	return c
}

// refresh asks what browsers this system has, off the frame: the question
// runs every candidate, which takes a moment.
func (c *browserChoice) refresh(ctx context.Context, invalidate func()) {
	c.invalidate = invalidate
	if c.looking {
		return
	}
	c.looking, c.found = true, nil
	go func() {
		// A browser that panics the question is one not offered.
		defer crash.Recover("find browsers", func(*crash.Panic) {
			c.results <- nil
			if invalidate != nil {
				invalidate()
			}
		})
		c.results <- miniapp.FoundBrowsers()
		if invalidate != nil {
			invalidate()
		}
	}()
}

// build makes the radios of the choice: the automatic one first, then the
// browsers found, then a browser the user pointed at that is none of them.
// value is the browser named, "" for the automatic choice.
func (c *browserChoice) build(value string, found []miniapp.FoundBrowser) *radio.Radios[string] {
	var options []string
	for _, b := range found {
		if b.Ref != "" {
			options = append(options, b.Ref)
		}
	}
	if value != "" && !slices.Contains(options, value) {
		options = append(options, value)
	}
	if !slices.Contains(options, value) {
		value = ""
	}
	// The automatic choice comes last, its browser written under it.
	options = append(options, "")
	c.builtOf = found
	return radio.NewRadios(options, value, func(ref string) {
		if c.save != nil {
			c.save(ref)
		}
	})
}

func (c *browserChoice) Update(gtx layout.Context) {
	select {
	case found := <-c.results:
		c.looking, c.found = false, found
		c.radios = c.build(c.named(), c.found)
	default:
	}
	// The browser named may have been pointed at by a file since; the
	// choice follows.
	if value := c.named(); value != c.radios.GetValue() {
		c.radios = c.build(value, c.found)
	}
	c.radios.Update(gtx)
}

// named is the browser the user pointed Mini Apps at, "" until wired.
func (c *browserChoice) named() string {
	if c.chosen == nil {
		return ""
	}
	return c.chosen()
}

// autoBanner is what the automatic choice runs, told by a small line
// under it, the way file paths are written in the cards above; empty when
// no browser is known yet.
func (c *browserChoice) autoBanner() string {
	if len(c.builtOf) == 0 {
		return ""
	}
	return c.builtOf[0].Banner
}

// labels are the radios' labels: the browsers they were built of, the
// automatic choice, and a browser pointed at that is none of them — named
// by where it is; what it said it is tells the card above.
func (c *browserChoice) labels(l localization.Catalog) map[string]string {
	labels := map[string]string{"": l.T("browserchoice.auto")}
	for _, b := range c.builtOf {
		if b.Ref != "" {
			labels[b.Ref] = b.Banner
		}
	}
	if v := c.named(); v != "" {
		if _, ok := labels[v]; !ok {
			labels[v] = filepath.Base(v)
		}
	}
	return labels
}

func (c *browserChoice) Layout(gtx layout.Context, l localization.Catalog) layout.Dimensions {
	hint := l.T("browserchoice.hint")
	if c.looking && len(c.found) == 0 {
		hint = l.T("program.searching")
	} else if len(c.found) == 0 {
		hint = l.T("browserchoice.none")
	}
	return settingsChoiceCard(gtx, &c.height, l.T("browserchoice.title"), hint, func(gtx layout.Context) layout.Dimensions {
		children := []layout.FlexChild{layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return c.radios.Layout(gtx, radio.LeadingKind, c.labels(l))
		})}
		// The browser of the automatic choice, under the choice, in the
		// small writing of the file paths in the cards above.
		if banner := c.autoBanner(); banner != "" {
			children = append(children, vspace(4), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return label(gtx, banner, token.TypestyleBodyMedium, scheme(gtx).SurfaceVariant.OnColor, 0)
			}))
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
	})
}
