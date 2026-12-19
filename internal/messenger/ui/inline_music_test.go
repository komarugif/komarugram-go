// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"testing"

	"gioui.org/io/key"
	"gioui.org/io/semantic"
)

// A track link pasted alone into the field asks the save bot inline, as if
// its name were typed before the link, without the field changing.
func TestInlineMusicLink(t *testing.T) {
	h := newComposerHarness(t)
	c := h.p.composer
	h.click(160, 680) // the field takes the keyboard
	const spotify = "https://open.spotify.com/track/4PTG3R6ic1NnM3Yv7nDdeI?si=demo"
	h.inlineQuery(t, spotify)
	b := &c.inline
	if !b.implicit || b.name != "komarusavebot" || b.query != spotify || len(b.rows) != 1 {
		t.Fatalf("a track link did not ask the save bot: %+v", *b)
	}
	if text := c.draft(h.chat).editor.Text(); text != spotify {
		t.Fatalf("the field was rewritten: %q", text)
	}
	// Send stays Send while the query is the user's own message to be.
	if buttons := semanticsOf(&h.router).controls(semantic.Button, "Отменить запрос боту"); len(buttons) != 0 {
		t.Fatal("the implicit query turned Send into Cancel")
	}
	if buttons := semanticsOf(&h.router).controls(semantic.Button, "Отправить"); len(buttons) == 0 {
		t.Fatal("the Send button is gone")
	}
	// Enter sends the link as the message it is while nothing is chosen.
	h.router.Queue(key.Event{Name: key.NameReturn, State: key.Press})
	h.frame()
	d := c.draft(h.chat)
	if d.pending == nil || d.pending.Inline != nil || d.pending.Text != spotify {
		t.Fatal("Enter did not send the link as text")
	}
	waitFor(t, "the link sent", h.drawInline, func() bool { return c.draft(h.chat).editor.Text() == "" })

	// The same link again opens the panel; Escape closes it without
	// touching the field, and the same text does not reopen it.
	h.inlineQuery(t, spotify)
	h.inlineKey(key.NameEscape)
	if c.inline.active() {
		t.Fatal("Escape did not close the implicit panel")
	}
	if text := c.draft(h.chat).editor.Text(); text != spotify {
		t.Fatal("Escape rewrote the field")
	}
	for range 10 {
		h.frame()
	}
	if c.inline.active() {
		t.Fatal("a dismissed link reopened its panel")
	}

	// Another link, a SoundCloud one, asks again.
	const soundcloud = "https://soundcloud.com/artist/night-tram"
	h.inlineQuery(t, soundcloud)
	b = &c.inline
	if !b.implicit || b.query != soundcloud || len(b.rows) != 1 {
		t.Fatal("a SoundCloud link did not ask the save bot")
	}

	// Clicking the row sends the result, not the link. The row's label
	// carries its description, the link the panel was asked for.
	clickLabel(t, &h.router, "Ночной трамвай "+soundcloud, 0)
	h.frame()
	d = c.draft(h.chat)
	if d.pending == nil || d.pending.Inline == nil || d.pending.Inline.ResultID != "track" || d.pending.Inline.Bot != 900104 {
		t.Fatal("clicking the row did not send the bot's result")
	}
	waitFor(t, "the result sent", h.drawInline, func() bool { return c.draft(h.chat).editor.Text() == "" })
}

func TestInlineMusicLinkNotAlone(t *testing.T) {
	h := newComposerHarness(t)
	c := h.p.composer
	// A link inside a sentence is the message, not a query.
	c.draft(h.chat).editor.SetText("глянь этот трек https://open.spotify.com/track/4PTG3R6ic1NnM3Yv7nDdeI")
	for range 30 {
		h.frame()
	}
	if c.inline.active() {
		t.Fatal("a link with text around it opened the inline panel")
	}
	// A spotify: URI on its own asks too.
	h.inlineQuery(t, "spotify:track:4PTG3R6ic1NnM3Yv7nDdeI")
	b := &c.inline
	if !b.implicit || len(b.rows) != 1 {
		t.Fatal("a spotify: URI did not ask the save bot")
	}
	// Naming the bot is still the explicit query it always was.
	h.inlineQuery(t, "@komarusavebot ночной трамвай")
	b = &c.inline
	if b.implicit || b.query != "ночной трамвай" || len(b.rows) != 1 {
		t.Fatal("the explicit query of the save bot broke")
	}
}

func TestInlineMusicLinkRestricted(t *testing.T) {
	h := newComposerHarness(t)
	c := h.p.composer
	h.chat = 7 // "Соседи по дому" of the demo restricts inline messages
	h.inlineQuery(t, "https://open.spotify.com/track/4PTG3R6ic1NnM3Yv7nDdeI")
	b := &c.inline
	if !b.restricted || !b.implicit {
		t.Fatal("a restricted chat did not restrict the implicit query")
	}
}
