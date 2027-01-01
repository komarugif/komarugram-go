// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/mockstore"
	"komarugram/internal/messenger/model"

	"gio-mw/defaults/schemes"
	"gio-mw/token"
	"gio-mw/wdk"

	"gioui.org/gpu/headless"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
)

// TestRenderProfiles saves the info of the demo's profiles, in a light
// theme and a dark one, for looking at them: a gift's cover (Анна), a
// profile color's (Новости Go), and a lone collectible name with the hint
// that points to it (Material Design), in Russian, and the last in English;
// then the page of a profile's QR code (Анна), with another background in
// the dark theme:
//
//	PROFILE_PNG_DIR=/tmp/profiles go test ./internal/messenger/ui -run RenderProfiles
func TestRenderProfiles(t *testing.T) { rendering(t, profilesRender) }

func profilesRender(t *testing.T) {
	dir := os.Getenv("PROFILE_PNG_DIR")
	if dir == "" {
		t.Skip("set PROFILE_PNG_DIR to a directory")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name string
		chat model.Chat
		lang string
	}{
		{"gift", model.Chat{ID: 2, Kind: model.KindUser, Title: "Анна Смирнова"}, "ru"},
		{"color", model.Chat{ID: 4, Kind: model.KindChannel, Title: "Новости Go"}, "ru"},
		{"collectible", model.Chat{ID: 8, Kind: model.KindChannel, Title: "Material Design"}, "ru"},
		{"collectible-en", model.Chat{ID: 8, Kind: model.KindChannel, Title: "Material Design"}, "en"},
	}
	for _, c := range cases {
		for _, dark := range []bool{false, true} {
			name := c.name
			if dark {
				name += "-dark"
			}
			renderProfile(t, filepath.Join(dir, "profile-"+name+".png"), c.chat, localization.For(c.lang), dark)
		}
	}
	for _, dark := range []bool{false, true} {
		name := "profile-qr.png"
		if dark {
			name = "profile-qr-dark.png"
		}
		renderProfileQR(t, filepath.Join(dir, name), cases[0].chat, localization.For("ru"), dark)
	}
	renderCollectible(t, dir)
	renderUsernameLinking(t, dir)
	// The account's own, as its page: as it is, in a dark theme, covered by
	// visual privacy, being edited, and its playlist, in a window as wide as
	// the page right of the chat list.
	for _, own := range []struct {
		name                   string
		dark, private, editing bool
		section                model.SharedKind
		cover                  bool
	}{
		{"own", false, false, false, "", false}, {"own-dark", true, false, false, "", false}, {"own-private", false, true, false, "", false},
		{"own-edit", false, false, true, "", false}, {"own-playlist", false, false, false, model.SharedSavedMusic, false},
		{"own-cover", false, false, false, "", true}, {"own-cover-dark", true, false, false, "", true},
	} {
		renderOwnProfile(t, filepath.Join(dir, "profile-"+own.name+".png"), own.dark, own.private, own.editing, own.section, own.cover)
	}
}

func renderCollectible(t *testing.T, dir string) {
	t.Helper()
	for _, c := range []struct {
		name, username, lang string
		size                 image.Point
	}{
		{"dark", "smirnova", "ru", image.Pt(720, 600)},
		{"light", "anna", "en", image.Pt(720, 600)},
		{"narrow", "a_very_long_collectible_username", "ru", image.Pt(320, 540)},
		{"fallback", "gonews", "en", image.Pt(600, 420)},
	} {
		h := newColumnHarnessLanguage(t, c.size, c.lang)
		h.dark = c.name == "dark"
		p := h.a.info
		chat, _ := chatByID(h.a.store.Chats(), mockstore.LandmarkChat)
		p.Open(chat)
		h.frames(2)
		p.openCollectible(c.username)
		waitFor(t, "the username card", h.frame, func() bool { return p.collectible.info != nil })
		win, err := headless.NewWindow(h.size.X, h.size.Y)
		if err != nil {
			t.Fatal(err)
		}
		shoot := func(name string) {
			t.Helper()
			h.frame()
			saveInfoFrame(t, win, &h.ops, h.size, filepath.Join(dir, "profile-username-"+name+".png"))
		}
		shoot(c.name)
		if h.dark {
			l := h.a.catalog()
			hover := func(name, label string) {
				t.Helper()
				// The profile under the dialog can have the same label.
				h.router.Queue(pointer.Event{Source: pointer.Mouse, Kind: pointer.Move, Position: h.middle(label, -1)})
				h.frames(12)
				shoot("hover-" + name)
			}
			hover("name", "@"+c.username)
			hover("address", l.T("wallet.receive_copy_address"))
			hover("copy", l.T("info.collectible_copy"))
			h.click(l.T("chat_menu.more"), -1)
			h.frames(12)
			hover("menu", l.T("rich.share"))
		}
		win.Release()
	}
}

// renderUsernameLinking draws a name of the account's own: its card, the chats
// it may lead to, and the question of what it leaves.
func renderUsernameLinking(t *testing.T, dir string) {
	t.Helper()
	for _, c := range []struct {
		name, lang string
		dark       bool
		size       image.Point
	}{
		{"light", "en", false, image.Pt(720, 680)},
		{"dark", "ru", true, image.Pt(720, 680)},
		{"narrow", "ru", false, image.Pt(360, 640)},
	} {
		h := newColumnHarnessLanguage(t, c.size, c.lang)
		h.dark = c.dark
		p, l := h.a.info, h.a.catalog()
		chat, _ := chatByID(h.a.store.Chats(), mockstore.LandmarkChat)
		p.Open(chat)
		h.frames(2)
		p.openCollectible("komo")
		waitFor(t, "the username card", h.frame, func() bool { return p.collectible.info != nil })
		win, err := headless.NewWindow(h.size.X, h.size.Y)
		if err != nil {
			t.Fatal(err)
		}
		shoot := func(name string) {
			t.Helper()
			h.frames(30)
			saveInfoFrame(t, win, &h.ops, h.size, filepath.Join(dir, "profile-username-link-"+c.name+"-"+name+".png"))
		}
		hover := func(label string) {
			t.Helper()
			h.router.Queue(pointer.Event{Source: pointer.Mouse, Kind: pointer.Move, Position: h.middle(label, -1)})
		}
		shoot("card")
		hover(l.T("info.name_link"))
		shoot("card-hover")
		hover(l.T("info.name_profile"))
		shoot("card-hover-peer")
		h.click(l.T("info.name_link"), -1)
		waitFor(t, "the chats", h.frame, func() bool { return p.collectible.linking.targets != nil })
		h.frames(20)
		hover("Material Design")
		shoot("targets")
		h.click("Material Design", -1)
		shoot("question")
		win.Release()
	}
}

func renderOwnProfile(t *testing.T, path string, dark, private, editing bool, section model.SharedKind, cover bool) {
	t.Helper()
	store := mockstore.New(time.Now(), 0)
	p := newOwnProfile(t, store, func() {})
	me := store.Me()
	p.open(me)
	awaitShared(t, p.info)
	until := time.Now().Add(3 * time.Second)
	for p.info.profileResult != nil && time.Now().Before(until) {
		p.info.drainProfile()
		time.Sleep(time.Millisecond)
	}
	if cover {
		p.info.profile.Cover = model.ProfileCover{Colors: []uint32{0x5a8fd6, 0x82b4ee}, DarkColors: []uint32{0x2a4f80, 0x3f6aa3}}
		// Show all three rows of the account's summary card.
		p.info.profile.Channel = &model.PersonalChannel{
			Chat: model.Chat{ID: 4, Kind: model.KindChannel, Title: "Новости Go", Members: 48210},
			Post: model.Preview{Text: "Новая версия Go"},
		}
		p.info.drawAvatar = avatar
	}
	if section != "" {
		p.info.selectSection(section)
		awaitShared(t, p.info)
	}
	if editing {
		p.editing = true
		p.first.editor.SetText(me.FirstName)
		p.last.editor.SetText(me.LastName)
		p.username.editor.SetText(me.Username)
		p.bio.editor.SetText(me.Bio)
	}
	l := localization.For("ru")
	renderInfoFrames(t, path, image.Pt(1000, 1250), dark, p.info.renderer.images, func(gtx layout.Context) {
		p.Update(gtx, me, func() {})
		p.Layout(gtx, me, l, private, false)
	})
}

func renderProfile(t *testing.T, path string, chat model.Chat, l localization.Catalog, dark bool) {
	t.Helper()
	store := mockstore.New(time.Now(), 0)
	var images imageOps
	p := newChatInfo(store, &images, func() {})
	defer p.Destroy()
	// Avatars are plain circles, to compare the pictures of the cards with.
	p.drawAvatar = func(gtx layout.Context, _ int64, _ model.ChatKind, _ string, size unit.Dp) layout.Dimensions {
		side := image.Pt(gtx.Dp(size), gtx.Dp(size))
		paint.FillShape(gtx.Ops, scheme(gtx).Tertiary.Color.AsNRGBA(), clip.Ellipse{Max: side}.Op(gtx.Ops))
		return layout.Dimensions{Size: side}
	}
	p.Open(chat)
	awaitShared(t, p)
	until := time.Now().Add(3 * time.Second)
	for p.profileResult != nil && time.Now().Before(until) {
		p.drainProfile()
		time.Sleep(time.Millisecond)
	}
	renderInfoFrames(t, path, image.Pt(800, 1000), dark, &images, func(gtx layout.Context) {
		fillRect(gtx, scheme(gtx).Surface.Color, gtx.Constraints.Max)
		p.Layout(gtx, l, false)
	})
}

// renderProfileQR saves the page of the QR code of chat's info, opened by
// the button in the info's header; a dark theme has the fifth background.
func renderProfileQR(t *testing.T, path string, chat model.Chat, l localization.Catalog, dark bool) {
	t.Helper()
	store := mockstore.New(time.Now(), 0)
	var images imageOps
	p := newChatInfo(store, &images, func() {})
	defer p.Destroy()
	p.drawAvatar = func(gtx layout.Context, _ int64, _ model.ChatKind, _ string, size unit.Dp) layout.Dimensions {
		side := image.Pt(gtx.Dp(size), gtx.Dp(size))
		paint.FillShape(gtx.Ops, scheme(gtx).Tertiary.Color.AsNRGBA(), clip.Ellipse{Max: side}.Op(gtx.Ops))
		return layout.Dimensions{Size: side}
	}
	p.Open(chat)
	awaitShared(t, p)
	p.OpenQR()
	if !p.qr.shown {
		t.Fatalf("the info of %q has no QR code", chat.Title)
	}
	if dark {
		p.qr.choice = 4
	}
	renderInfoFrames(t, path, image.Pt(800, 1000), dark, &images, func(gtx layout.Context) {
		fillRect(gtx, scheme(gtx).Surface.Color, gtx.Constraints.Max)
		p.Layout(gtx, l, false)
	})
}

// renderInfoFrames draws 30 frames of draw, 50 ms apart, and saves the last
// at path.
func renderInfoFrames(t *testing.T, path string, size image.Point, dark bool, images *imageOps, draw func(gtx layout.Context)) {
	t.Helper()
	size = renderSize(size, 1.25)
	win, err := headless.NewWindow(size.X, size.Y)
	if err != nil {
		t.Fatal(err)
	}
	defer win.Release()
	sc := schemes.SchemeBaselineLight()
	if dark {
		sc = schemes.SchemeBaselineDark()
	}
	ops := new(op.Ops)
	now := time.Now()
	var theme *token.Theme
	for range 30 {
		ops.Reset()
		gtx := layout.Context{Ops: ops, Now: now, Constraints: layout.Exact(size), Metric: unit.Metric{PxPerDp: 1.25, PxPerSp: 1.25}, Values: map[string]any{}}
		if theme == nil {
			theme = testTheme(gtx, sc)
		}
		wdk.InitMaterialThemeInContext(gtx, theme)
		images.BeginFrame()
		draw(gtx)
		images.EndFrame()
		now = now.Add(50 * time.Millisecond)
		// What loads in the background, as a song's cover, comes.
		time.Sleep(10 * time.Millisecond)
	}
	saveInfoFrame(t, win, ops, size, path)
}

func saveInfoFrame(t *testing.T, win *headless.Window, ops *op.Ops, size image.Point, path string) {
	t.Helper()
	if err := win.Frame(ops); err != nil {
		t.Fatal(err)
	}
	img := image.NewRGBA(image.Rectangle{Max: size})
	if err := win.Screenshot(img); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
}
