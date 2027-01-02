// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/preferences"

	"gioui.org/io/pointer"
)

// TestRenderPlain saves the demo's chats with others' messages drawn without
// bubbles, as PNGs in PLAIN_PNG_DIR: a group from its start and where it has
// media, polls, video messages and replies, a chat with one person in its own
// theme, a bot's and a channel's; the pointer over a reply, and messages
// selected. The dark theme and a phone's width have those that look otherwise
// in them.
func TestRenderPlain(t *testing.T) {
	dir := os.Getenv("PLAIN_PNG_DIR")
	if dir == "" {
		t.Skip("PLAIN_PNG_DIR is not set")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	const group, user, bot, channel = 3, 2, 6, 4
	for _, v := range []struct {
		name string
		size image.Point
		dark bool
	}{{"light", image.Pt(1000, 1500), false}, {"dark", image.Pt(1000, 1500), true}, {"phone", phoneSize, false}} {
		t.Run(v.name, func(t *testing.T) {
			rendering(t, func(t *testing.T) {
				h := newColumnHarness(t, v.size)
				h.dark = v.dark
				a := h.a
				look := a.preferences.Global().Look
				look.Plain = true
				if err := a.preferences.SetLook(look); err != nil {
					t.Fatal(err)
				}
				p := a.history
				shoot := func(name string) {
					t.Helper()
					img, err := renderSnapshot(&h.ops, h.size)
					if err != nil {
						t.Fatal(err)
					}
					f, err := os.Create(filepath.Join(dir, "plain-"+v.name+"-"+name+".png"))
					if err != nil {
						t.Fatal(err)
					}
					defer f.Close()
					if err := png.Encode(f, img); err != nil {
						t.Fatal(err)
					}
				}
				save := func(name string) {
					t.Helper()
					h.frames(40)
					p.toast.Hide()
					h.frame()
					shoot(name)
				}
				// at has the message whose text has part at the top.
				at := func(part string) {
					t.Helper()
					for i, m := range p.messages {
						if strings.Contains(m.Text, part) {
							p.list.Position.First, p.list.Position.Offset, p.list.Position.BeforeEnd = i, 0, true
							return
						}
					}
					t.Fatalf("no message with %q", part)
				}
				a.open(chatPick{ID: group})
				h.frames(20)
				at("Сообщение 1.")
				save("group")
				at("Видео играет")
				save("group-rounds")
				if v.name == "light" {
					at("Сообщение 320.")
					save("group-polls")
					at("Альбом")
					save("group-album")
				}
				at("Самое интересное")
				save("group-replies")
				if v.name == "light" {
					hoverLabel(t, &h.router, "Демонстрация")
					h.frames(20)
					shoot("group-reply-hover")
					h.router.Queue(pointer.Event{Kind: pointer.Cancel, Source: pointer.Mouse})
					p.selection.selected = map[model.MessageID]bool{}
					for _, m := range p.messages[len(p.messages)-20 : len(p.messages)-6] {
						p.selection.selected[m.Key.MessageID] = true
					}
					save("group-selection")
					p.clearSelection()
				}
				for _, c := range []struct {
					name string
					id   int64
				}{{"user", user}, {"bot", bot}, {"channel", channel}} {
					if v.dark && c.id == user {
						continue
					}
					a.open(chatPick{ID: c.id})
					save(c.name)
				}
				if v.name == "light" {
					// Wider than a bubble may be: the text goes on, the rest
					// stays as wide.
					h.size.X = 1600
					a.open(chatPick{ID: group})
					h.frames(20)
					at("Сообщение 320.")
					save("wide")
					at("Выделите часть")
					save("wide-article")
					h.size = v.size
					if err := a.preferences.SetComposer(preferences.ComposerClassic); err != nil {
						t.Fatal(err)
					}
					a.open(chatPick{ID: group})
					save("classic-composer")
				}
			})
		})
	}
}
