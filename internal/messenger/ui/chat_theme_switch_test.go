// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"image"
	"testing"
	"time"

	"komarugram/internal/messenger/chattheme"
	"komarugram/internal/messenger/model"
)

// slowThemes answers for a chat's look after wait on the bubble's clock, as
// Telegram does; cached, it has the looks at hand before that.
type slowThemes struct {
	model.ChatThemeSource
	wait   time.Duration
	cached bool
}

func (s slowThemes) ChatAppearance(ctx context.Context, chat int64) (model.ChatAppearance, error) {
	time.Sleep(s.wait)
	return s.ChatThemeSource.ChatAppearance(ctx, chat)
}

func (s slowThemes) CachedChatAppearances(ctx context.Context, visit func(int64, model.ChatAppearance)) {
	if s.cached {
		s.ChatThemeSource.(model.CachedChatThemeSource).CachedChatAppearances(ctx, visit)
	}
}

// themedChats is a window with chats 2 and 5 of different themes, chat 3 of
// none, and the pinned bar over the histories of 2 and 3 alone.
func themedChats(t *testing.T, size image.Point, cached bool) *columnHarness {
	h := newColumnHarness(t, size)
	themes := h.a.themes
	choices, err := themes.source.ChatThemes(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if err := themes.source.SetChatTheme(t.Context(), 5, choices[1].ID); err != nil {
		t.Fatal(err)
	}
	h.a.store.(interface{ HidePinned(int64) }).HidePinned(5)
	themes.source = slowThemes{themes.source, time.Second, cached}
	return h
}

// wallpaperOf is the average color of the wallpaper of the chat's own theme.
func wallpaperOf(t *testing.T, h *columnHarness, chat int64) [3]int {
	t.Helper()
	a, err := h.a.themes.source.ChatAppearance(t.Context(), chat)
	if err != nil {
		t.Fatal(err)
	}
	b, err := chattheme.Prepare(a.Theme.Light.Wallpaper, a.Theme.Light.Wallpaper.Image)
	if err != nil {
		t.Fatal(err)
	}
	return averageOf(b.Render(image.Pt(400, 800)))
}

func averageOf(im *image.RGBA) (average [3]int) {
	for i := 0; i < len(im.Pix); i += 4 {
		for c := range average {
			average[c] += int(im.Pix[i+c])
		}
	}
	for c := range average {
		average[c] /= len(im.Pix) / 4
	}
	return average
}

// drawnWallpaper is the wallpaper the last frame drew, nil for none.
func drawnWallpaper(h *columnHarness) *image.RGBA {
	im := h.a.themes.image
	if im == nil || h.a.images.entries[im].seen != h.a.images.generation {
		return nil
	}
	return im
}

// looksLike tells whether im is a wallpaper of the average color: the plain
// colors under a pattern are a little lighter than it.
func looksLike(im *image.RGBA, average [3]int) bool {
	if im == nil {
		return false
	}
	for c, v := range averageOf(im) {
		if d := v - average[c]; d < -10 || d > 10 {
			return false
		}
	}
	return true
}

// A chat opened is on its own wallpaper from the first frame, not on the one
// of the chat before until its own is made; and the wallpaper stays where it
// is when only one of the chats has a bar over its history.
func TestChatSwitchDrawsTheChatsOwnWallpaper(t *testing.T) {
	for name, size := range map[string]image.Point{"wide": image.Pt(1100, 800), "phone": phoneSize} {
		t.Run(name, func(t *testing.T) {
			rendering(t, func(t *testing.T) {
				h := themedChats(t, size, true)
				average := map[int64][3]int{2: wallpaperOf(t, h, 2), 5: wallpaperOf(t, h, 5)}
				// The first chat brings what the cache knows of the others.
				h.a.open(chatPick{ID: 3})
				h.frames(3)
				made := map[int64]*image.RGBA{}
				for i, chat := range []int64{2, 5, 2, 3, 5, 2} {
					h.a.open(chatPick{ID: chat})
					h.frame()
					first := drawnWallpaper(h)
					if chat == 3 {
						if first != nil {
							t.Errorf("switch %d: a chat with no theme is on the wallpaper of the chat before", i)
						}
					} else if !looksLike(first, average[chat]) {
						t.Errorf("switch %d: the first frame of chat %d is not on its own wallpaper", i, chat)
					}
					if was := made[chat]; was != nil && first != was {
						t.Errorf("switch %d: the wallpaper of chat %d, drawn before, was not drawn at once", i, chat)
					}
					// The look comes, and the wallpaper with it.
					time.Sleep(2 * time.Second)
					h.frames(3)
					if chat != 3 {
						made[chat] = drawnWallpaper(h)
						if !looksLike(made[chat], average[chat]) {
							t.Fatalf("switch %d: chat %d is not on its own wallpaper", i, chat)
						}
					}
				}
				if a, b := made[2].Bounds(), made[5].Bounds(); a != b {
					t.Errorf("the wallpaper is %v under a pinned bar and %v without one: it moves", a.Size(), b.Size())
				}
			})
		})
	}
}

// A chat whose look only Telegram knows waits for it as the settings say,
// not on the wallpaper of the chat before.
func TestChatOfUnknownLookIsNotOnTheLastWallpaper(t *testing.T) {
	rendering(t, func(t *testing.T) {
		h := themedChats(t, phoneSize, false)
		average := wallpaperOf(t, h, 5)
		h.a.open(chatPick{ID: 2})
		h.frame()
		time.Sleep(2 * time.Second)
		h.frames(3)
		h.a.open(chatPick{ID: 5})
		for range 5 {
			h.frame()
			if drawnWallpaper(h) != nil {
				t.Fatal("a chat of a look not known yet is on the wallpaper of the chat before")
			}
		}
		time.Sleep(2 * time.Second)
		h.frames(3)
		if !looksLike(drawnWallpaper(h), average) {
			t.Fatal("the chat's own wallpaper did not come")
		}
	})
}

// The wallpapers kept for the chats switched between are bounded, and a
// hidden window keeps none.
func TestWallpapersKeptAreBounded(t *testing.T) {
	var images imageOps
	c := &chatThemeController{images: &images, invalidate: func() {}}
	defer c.Close()
	c.page.init(c)
	c.want = image.Pt(1000, 1000)
	for i := range 12 {
		w := &model.ChatWallpaper{Colors: []uint32{uint32(i)}}
		c.show(chatLook{wallpaper: w, key: wallpaperKey(w, "")})
		c.image, c.size, c.whole = c.background.Render(c.want), c.want, true
		total := 0
		for _, k := range c.kept {
			total += k.bytes()
		}
		if len(c.kept) > keptWallpapers || total > keptWallpaperBytes {
			t.Fatalf("%d wallpapers of %d bytes are kept", len(c.kept), total)
		}
	}
	if len(c.kept) == 0 {
		t.Fatal("no wallpaper is kept")
	}
	c.Release()
	if len(c.kept) != 0 || c.image != nil {
		t.Fatal("a hidden window keeps wallpapers")
	}
}
