// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"image"
	"image/color"
	"image/png"
	"os"
	"strings"
	"testing"
	"time"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/mockstore"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/settingrules"

	"gio-mw/defaults/schemes"
	"gio-mw/wdk"

	"gioui.org/f32"
	"gioui.org/gpu/headless"
	"gioui.org/io/input"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
	"gioui.org/widget"
)

func sharedContext(ops *op.Ops, size image.Point) layout.Context {
	settleBubble()
	gtx := layout.Context{Ops: ops, Now: time.Now(), Constraints: layout.Exact(size), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Values: map[string]any{}}
	wdk.InitMaterialThemeInContext(gtx, testTheme(gtx, schemes.SchemeBaselineLight()))
	return gtx
}
func awaitShared(t *testing.T, p *chatInfo) {
	t.Helper()
	until := time.Now().Add(3 * time.Second)
	for p.loading && time.Now().Before(until) {
		settleBubble()
		p.drain()
		time.Sleep(time.Millisecond)
	}
	if p.loading || p.problem != nil {
		t.Fatalf("shared load: %v", p.problem)
	}
}

func TestGiftCardPlaysOnHoverWithoutAutoplay(t *testing.T) {
	skipFrames(t)
	t.Chdir("../../..")
	for _, global := range []bool{false, true} {
		name := "global-off"
		if global {
			name = "gift-autoplay-off"
		}
		t.Run(name, func(t *testing.T) {
			now := time.Now()
			store := mockstore.New(now, 0)
			page, err := store.SharedCollection(t.Context(), 2, model.SharedGifts, "", 1)
			if err != nil || len(page.Messages) != 1 {
				t.Fatalf("load demo gift: %v, %d gifts", err, len(page.Messages))
			}
			var images imageOps
			var router input.Router
			var ops op.Ops
			p := newChatInfo(store, &images, func() {})
			defer p.Destroy()
			l := localization.For("en")
			size := image.Pt(160, 160)
			var art image.Image
			frame := func() {
				settleBubble()
				now = now.Add(time.Second / 60)
				ops.Reset()
				gtx := sharedContext(&ops, size)
				gtx.Now, gtx.Source = now, router.Source()
				wdk.SetAnimationsEnabled(gtx, global)
				if global {
					wdk.SetDisabledAnimations(gtx, wdk.AnimationGift)
				}
				images.BeginFrame()
				end := mediaFrame(gtx, p.renderer.media)
				p.giftCard(gtx, page.Messages[0], l, global)
				end()
				images.EndFrame()
				router.Frame(&ops)
				art = nil
				for im, texture := range images.entries {
					if texture.seen == images.generation {
						art = im
					}
				}
			}
			waitFor(t, "the still gift", frame, func() bool { return art != nil })
			still := art
			for until := now.Add(time.Second / 2); now.Before(until); {
				frame()
				if art != still {
					t.Fatal("the gift animated before hover")
				}
			}
			router.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: layout.FPt(size.Div(2))})
			waitFor(t, "the gift to animate on hover", frame, func() bool { return art != nil && art != still })
			router.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: layout.FPt(size.Mul(2))})
			frame()
			if art == still || p.renderer.media.NextFrame().IsZero() {
				t.Fatal("leaving hover stopped the gift mid-loop")
			}
			waitFor(t, "the gift to finish its loop", frame, func() bool { return p.renderer.media.NextFrame().IsZero() })
			last := art
			frame()
			if last == nil || last == still || art != last || !p.renderer.media.NextFrame().IsZero() {
				t.Fatal("the gift did not stay on its last frame")
			}
		})
	}
}

func TestGiftDialogKeepsDisplayFramesRunningDuringPlayback(t *testing.T) {
	skipFrames(t)
	t.Chdir("../../..")
	store := mockstore.New(time.Now(), 0)
	page, err := store.SharedCollection(t.Context(), 2, model.SharedGifts, "", 1)
	if err != nil || len(page.Messages) != 1 {
		t.Fatalf("load demo gift: %v, %d gifts", err, len(page.Messages))
	}
	var images imageOps
	var router input.Router
	p := newChatInfo(store, &images, func() {})
	defer p.Destroy()
	p.gift = newGiftDialog(page.Messages[0])
	l := localization.For("en")
	frame := func(animate bool) bool {
		settleBubble()
		ops := new(op.Ops)
		gtx := sharedContext(ops, image.Pt(800, 800))
		gtx.Source = router.Source()
		wdk.SetDisabledAnimations(gtx, wdk.AnimationDialog)
		images.BeginFrame()
		end := mediaFrame(gtx, p.renderer.media)
		p.layoutGiftDialog(gtx, l, animate)
		end()
		images.EndFrame()
		router.Frame(ops)
		at, ok := router.WakeupTime()
		return ok && at.IsZero()
	}
	immediate := false
	waitFor(t, "the fast gift to request the next display frame", func() { immediate = frame(true) }, func() bool { return immediate })
	if frame(false) {
		t.Fatal("a paused gift still requests immediate frames")
	}
	p.renderer.media.SetPaused(true)
	if frame(true) {
		t.Fatal("a gift in an inactive window still requests immediate frames")
	}
}

func TestGiftCardsRestorePointerStateAfterScrimCloses(t *testing.T) {
	skipFrames(t)
	for _, animate := range []bool{false, true} {
		name := "without-animations"
		if animate {
			name = "with-animations"
		}
		t.Run(name, func(t *testing.T) {
			store := mockstore.New(time.Now(), 0)
			var images imageOps
			p := newChatInfo(store, &images, func() {})
			defer p.Destroy()
			p.Open(model.Chat{ID: 2, Kind: model.KindUser})
			awaitShared(t, p)
			p.selectSection(model.SharedGifts)
			awaitShared(t, p)
			var router input.Router
			now := time.Unix(1000, 0)
			frame := func() {
				settleBubble()
				ops := new(op.Ops)
				gtx := sharedContext(ops, image.Pt(1000, 800))
				gtx.Now, gtx.Source = now, router.Source()
				wdk.SetAnimationsEnabled(gtx, animate)
				images.BeginFrame()
				p.Layout(gtx, localization.For("en"), false)
				images.EndFrame()
				router.Frame(ops)
			}
			send := func(kind pointer.Kind, pos f32.Point, buttons pointer.Buttons) {
				router.Queue(pointer.Event{Kind: kind, Source: pointer.Mouse, Position: pos, Buttons: buttons})
			}
			click := func(pos f32.Point) {
				send(pointer.Press, pos, pointer.ButtonPrimary)
				send(pointer.Release, pos, 0)
				frame()
			}
			frame()
			now = now.Add(modalEnterDuration)
			frame()
			first := f32.Pt(300, 212)
			send(pointer.Move, first, 0)
			frame()
			click(first)
			if p.gift == nil {
				t.Fatal("the first gift did not open")
			}
			now = now.Add(modalEnterDuration)
			frame()
			// Press the scrim away from the grid and release over the exposed
			// part of a different gift card.
			card := f32.Pt(790, 200)
			send(pointer.Press, f32.Pt(65, 90), pointer.ButtonPrimary)
			frame()
			send(pointer.Move, card, pointer.ButtonPrimary)
			frame()
			send(pointer.Release, card, 0)
			frame()
			if animate {
				now = now.Add(modalExitDuration)
				frame()
			}
			if p.gift != nil {
				t.Fatal("the scrim did not dismiss the dialog, or opened a gift on release")
			}
			if p.giftRows[p.messages[0].Key].click.Hovered() {
				t.Error("the original gift still thinks it is hovered")
			}
			// No movement or extra frame between the dismissal and this click.
			click(card)
			// The info takes the keyboard back as the click comes, which has
			// the router hand the click over in the frame after.
			frame()
			if p.gift == nil {
				t.Fatal("the first click after dismissal did not open the gift")
			}
			if p.gift.message.Key != p.messages[2].Key {
				t.Fatal("the first click after dismissal opened a different gift")
			}
		})
	}
}
func TestSharedPageIgnoresLateResultsAndKeepsNextOffset(t *testing.T) {
	store := mockstore.New(time.Now(), 0)
	var images imageOps
	p := newChatInfo(store, &images, func() {})
	defer p.Destroy()
	p.Open(model.Chat{ID: 2})
	awaitShared(t, p)
	old := make(chan sharedResult, 1)
	p.result = old
	p.loading = true
	p.selectSection(model.SharedPhotos)
	old <- sharedResult{page: model.SharedPage{Messages: []model.Message{{Text: "stale"}}}}
	awaitShared(t, p)
	if len(p.messages) == 0 || p.messages[0].Kind != model.MessagePhoto {
		t.Fatal("old section contaminated photos")
	}
	p.Close()
	if p.visible || p.result != nil || len(p.messages) != 0 {
		t.Fatal("close retained page")
	}
}
func TestChatHeaderClickableAndDialogBlocksOutside(t *testing.T) {
	store := mockstore.New(time.Now(), 0)
	var images imageOps
	page := newChatPage(store, func() {})
	defer page.Close()
	p := newChatInfo(store, &images, func() {})
	defer p.Destroy()
	var router input.Router
	clicked := false
	frame := func() {
		settleBubble()
		ops := new(op.Ops)
		gtx := sharedContext(ops, image.Pt(900, 800))
		gtx.Source = router.Source()
		if page.header.Clicked(gtx) {
			clicked = true
		}
		layoutChatPage(gtx, model.Chat{ID: 2, Title: "Chat"}, localization.For("en"), func(layout.Context, int64, model.ChatKind, string, unit.Dp) layout.Dimensions {
			return layout.Dimensions{}
		}, nil, nil, func(layout.Context) layout.Dimensions { return layout.Dimensions{} }, page)
		p.Layout(gtx, localization.For("en"), false)
		router.Frame(ops)
	}
	frame()
	router.Queue(pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: f32.Pt(200, 25)}, pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: f32.Pt(200, 25)})
	frame()
	frame()
	if !clicked {
		t.Fatal("header is not clickable")
	}
	clicked = false
	p.Open(model.Chat{ID: 2})
	awaitShared(t, p)
	frame()
	router.Queue(pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: f32.Pt(30, 25)}, pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: f32.Pt(30, 25)})
	// The dialog animates out before it closes.
	for until := time.Now().Add(time.Second); p.visible && time.Now().Before(until); {
		frame()
		time.Sleep(10 * time.Millisecond)
	}
	if p.visible || clicked {
		t.Fatalf("scrim did not close exclusively: visible %v, closing %v, header clicked %v", p.visible, p.modal.closing, clicked)
	}
}
func TestSharedPhotoOpensBeforeThumbnailLoads(t *testing.T) {
	store := mockstore.New(time.Now(), 0)
	var images imageOps
	p := newChatPage(store, func() {})
	defer p.Close()
	p.images = &images
	r := &messageRow{}
	r.media.Click()
	opened := false
	p.openPhoto = func(model.Message) { opened = true }
	m := store.History(2).Messages[34]
	ops := new(op.Ops)
	gtx := sharedContext(ops, image.Pt(150, 150))
	p.media.BeginFrame()
	p.mediaTile(gtx, r, m, image.Pt(150, 150), true, localization.For("en"), false)
	p.media.EndFrame()
	if !opened {
		t.Fatal("photo click only cancels thumbnail download")
	}
}
func TestRenderSharedMediaAndThemes(t *testing.T) { rendering(t, sharedMediaAndThemesRender) }

func sharedMediaAndThemesRender(t *testing.T) {
	prefix := os.Getenv("SHARED_PNG")
	if prefix == "" {
		t.Skip("set SHARED_PNG to a path prefix")
	}
	t.Chdir("../../..")
	store := mockstore.New(time.Now(), 0)
	var images imageOps
	info := newChatInfo(store, &images, func() {})
	defer info.Destroy()
	themes := newChatThemeController(store, &images, func() {})
	defer themes.Close()
	info.themes = themes
	info.drawAvatar = avatar
	history := newChatPage(store, func() {})
	defer history.Close()
	history.images = &images
	history.appearance = themes
	size := renderSize(image.Pt(1000, 800), 1)
	win, err := headless.NewWindow(size.X, size.Y)
	if err != nil {
		t.Fatal(err)
	}
	defer win.Release()
	chat := model.Chat{ID: 2, Title: "Анна Смирнова", Kind: model.KindUser}
	themes.Update(2, false)
	choices, _ := store.ChatThemes(context.Background())
	themes.choose(choices[0])
	info.Open(chat)
	awaitShared(t, info)
	shoot := func(name string, ops *op.Ops) {
		if err := win.Frame(ops); err != nil {
			t.Fatal(err)
		}
		im := image.NewRGBA(image.Rectangle{Max: size})
		if err := win.Screenshot(im); err != nil {
			t.Fatal(err)
		}
		f, e := os.Create(prefix + "-" + name + ".png")
		if e != nil {
			t.Fatal(e)
		}
		defer f.Close()
		if e = png.Encode(f, im); e != nil {
			t.Fatal(e)
		}
	}
	render := func(name string) {
		ops := new(op.Ops)
		for i := 0; i < 25; i++ {
			ops.Reset()
			gtx := sharedContext(ops, size)
			images.BeginFrame()
			history.media.BeginFrame()
			history.Layout(gtx, chat, localization.For("ru"), true)
			history.media.EndFrame()
			info.Layout(gtx, localization.For("ru"), true)
			images.EndFrame()
			time.Sleep(20 * time.Millisecond)
		}
		shoot(name, ops)
	}
	counts := info.counts
	info.counts = nil
	info.loading = true
	render("loading")
	info.counts = counts
	info.loading = false
	render("info")
	info.openCollectible("anna")
	render("collectible")
	info.closeCollectible()
	info.list.Position.Offset = 60
	render("info-scrolling")
	info.list.Position.Offset = 400
	render("info-scrolled")
	info.list.Position = layout.Position{}

	// Motion blur, in frames a 60th of a second apart: the gifts a few
	// frames into their flight, and the avatar halfway to the header as the
	// info scrolls fast, a picture of its own.
	info.avatarSprite = func(gtx layout.Context, _ int64, _ model.ChatKind, _ string, px int) image.Image {
		photo := image.NewRGBA(image.Rect(0, 0, 96, 96))
		for y := range 96 {
			for x := range 96 {
				photo.SetRGBA(x, y, color.RGBA{uint8(40 + x*2), uint8(90 + y), 200, 255})
			}
		}
		return roundedSprite(photo, px, avatarRadius(gtx, px))
	}
	now := time.Now()
	motion := func(ops *op.Ops) {
		ops.Reset()
		gtx := sharedContext(ops, size)
		gtx.Now = now
		images.BeginFrame()
		info.Layout(gtx, localization.For("ru"), true)
		images.EndFrame()
		now = now.Add(time.Second / 60)
	}
	ops := new(op.Ops)
	info.Open(chat)
	for i := 0; i < 500; i++ {
		motion(ops)
		st := info.renderer.media.StatusFullRate(info.profile.Gifts[0], true, image.Pt(24, 24), false)
		if info.modal.Entered() && (st.Frame != nil || st.Preview != nil) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	for range 3 {
		motion(ops)
	}
	shoot("info-gifts-flying", ops)
	for range 40 {
		motion(ops)
	}
	for i := range 4 {
		info.list.Position.Offset = i * 20
		motion(ops)
	}
	shoot("info-avatar-moving", ops)
	info.list.Position = layout.Position{}
	info.avatarSprite = nil
	info.selectSection(model.SharedPhotos)
	awaitShared(t, info)
	render("photos")
	// Two photos selected, the selection's buttons in the header; then the
	// menu of one of them.
	info.toggleSelected(info.messages[1])
	info.toggleSelected(info.messages[2])
	render("photos-selected")
	info.sharedMenu.open, info.sharedMenu.id, info.sharedMenu.at = true, info.messages[1].Key.MessageID, image.Pt(420, 260)
	info.sharedMenu.shown = info.sharedMenuActions(info.messages[1])
	render("photos-menu")
	info.sharedMenu.open = false
	info.renderer.clearSelection()
	info.sharedMenu.id = info.messages[4].Key.MessageID
	info.sharedMenu.shown = info.sharedMenuActions(info.messages[4])
	info.sharedMenu.open = true
	render("photos-menu-one")
	info.sharedMenu.open = false
	// The ways a drag selects, by the three dots in the header.
	info.setSelectionMode = func(string) error { return nil }
	info.setColumns = func(int) error { return nil }
	info.mode.open, info.mode.at = true, image.Pt(744, 80)
	render("photos-selection-mode")
	info.mode.open = false
	info.selectSection(model.SharedVideos)
	awaitShared(t, info)
	render("videos")
	info.selectSection(model.SharedGIFs)
	awaitShared(t, info)
	render("gifs")
	info.selectSection(model.SharedLinks)
	awaitShared(t, info)
	render("links")
	for _, kind := range []model.SharedKind{model.SharedFiles, model.SharedMusic, model.SharedVoice} {
		info.selectSection(kind)
		awaitShared(t, info)
		render(string(kind))
	}
	info.selectSection(model.SharedFiles)
	awaitShared(t, info)
	info.toggleSelected(info.messages[0])
	render("files-selected")
	info.renderer.clearSelection()
	info.selectSection(model.SharedGifts)
	awaitShared(t, info)
	info.messages[0].Gift.SenderHidden = true
	render("gifts")
	// A unique gift its owner has, one kept on the blockchain that an
	// account hosts, and one that is not unique, with the terms of Stars.
	info.gift = newGiftDialog(info.messages[1])
	render("gift-details")
	info.gift = newGiftDialog(info.messages[3])
	render("gift-details-blockchain")
	info.gift = newGiftDialog(info.messages[0])
	render("gift-details-regular")
	info.gift = nil
	info.selectSection(model.SharedPolls)
	awaitShared(t, info)
	render("polls")
	info.goBack()
	info.themePage = true
	themes.choose(choices[0])
	themes.LoadChoices()
	render("themes")
	info.Close()
	themes.choose(choices[0])
	render("chat")
	info.Open(model.Chat{ID: 4, Title: "Новости Go", Kind: model.KindChannel, Members: 48210, Badges: model.Badges{Verified: true}})
	awaitShared(t, info)
	render("channel")
}

func TestInfoThumbDragStableAcrossUnequalContent(t *testing.T) {
	store := mockstore.New(time.Now(), 0)
	var images imageOps
	p := newChatInfo(store, &images, func() {})
	defer p.Destroy()
	p.list.Axis = layout.Vertical
	p.kinds = append(append([]model.SharedKind{}, model.SharedKinds...), model.SharedGifts, model.SharedStories, model.SharedGroups)
	p.counts = map[model.SharedKind]int{}
	for _, k := range p.kinds {
		p.counts[k] = 100
	}
	var router input.Router
	now := time.Now()
	frame := func() {
		settleBubble()
		ops := new(op.Ops)
		gtx := sharedContext(ops, image.Pt(640, 360))
		gtx.Source = router.Source()
		gtx.Now = now
		p.layoutInfo(gtx, localization.For("en"), false)
		router.Frame(ops)
		now = now.Add(16 * time.Millisecond)
	}
	frame()
	length := p.list.Position.Length
	send := func(kind pointer.Kind, y float32) {
		buttons := pointer.ButtonPrimary
		if kind == pointer.Move {
			buttons = 0
		}
		if kind == pointer.Drag {
			kind = pointer.Move
		}
		router.Queue(pointer.Event{Kind: kind, Source: pointer.Mouse, Buttons: buttons, Position: f32.Pt(637, y)})
		frame()
	}
	send(pointer.Move, 20)
	frame()
	send(pointer.Press, 20)
	free := float32(356) - float32(356*360)/float32(length)
	for _, dy := range []float32{20, 45, 75, 100, 60, 25} {
		send(pointer.Drag, 20+dy)
		frame()
		want := int(dy / free * float32(length-360))
		got := p.list.Position.Offset
		if p.list.Position.First != 0 || got < want-5 || got > want+5 {
			t.Fatalf("thumb jump at %v: position %+v, want offset %d", dy, p.list.Position, want)
		}
	}
	send(pointer.Release, 45)
	offset := p.list.Position.Offset
	for i := 0; i < 8; i++ {
		frame()
	}
	if p.list.Position.Offset != offset {
		t.Fatal("jump after release")
	}
}
func TestEmptySharedSectionsHidden(t *testing.T) {
	p := chatInfo{kinds: []model.SharedKind{model.SharedPhotos, model.SharedVideos, model.SharedGifts}, counts: map[model.SharedKind]int{model.SharedPhotos: 3, model.SharedVideos: 0}}
	kinds := p.visibleKinds()
	if len(kinds) != 2 || kinds[0] != model.SharedPhotos || kinds[1] != model.SharedGifts {
		t.Fatal(kinds)
	}
	p.counts[model.SharedGifts] = 0
	if len(p.visibleKinds()) != 1 {
		t.Fatal("empty collection remains")
	}
}
func TestSharedLinksPlainUTF16AndNoMarkup(t *testing.T) {
	m := model.Message{Text: "😀 First bold link secret", Entities: []model.Entity{{Kind: "url", Offset: 3, Length: 5, URL: "https://example.org/a"}, {Kind: "bold", Offset: 9, Length: 4}, {Kind: "spoiler", Offset: 19, Length: 6}}}
	links := sharedURLs(m)
	if len(links) != 1 || links[0] != "https://example.org/a" {
		t.Fatal(links)
	}
	if snippet := sharedSnippet(m); snippet != "😀 First bold link •••" {
		t.Fatal(snippet)
	}
	m = model.Message{Text: "😀 https://telegram.org", Entities: []model.Entity{{Kind: "url", Offset: 3, Length: 20}}}
	if links := sharedURLs(m); len(links) != 1 || links[0] != "https://telegram.org" {
		t.Fatal(links)
	}
}

func TestSharedReleaseDropsGiftPixelsWithoutLosingNavigation(t *testing.T) {
	source := mockstore.New(time.Now(), 0)
	var images imageOps
	p := newChatInfo(source, &images, func() {})
	defer p.Destroy()
	p.section = model.SharedGifts
	p.visible = true
	p.list.Position.Offset = 24
	im := image.NewRGBA(image.Rect(0, 0, 64, 64))
	row := &giftRow{background: im, patternSource: im, patternTint: im}
	p.giftRows[model.MessageKey{MessageID: 1}] = row
	p.Release()
	if row.background != nil || row.patternSource != nil || row.patternTint != nil {
		t.Fatal("derived gift pixels retained in tray")
	}
	if !p.visible || p.section != model.SharedGifts || p.list.Position.Offset != 24 {
		t.Fatal("release changed navigation")
	}
}

// usernameStore is the demo store whose chat 2 is public.
type usernameStore struct{ *mockstore.Store }

func (usernameStore) Username(chat int64) string {
	if chat == 2 {
		return "public_chat"
	}
	return ""
}

// The info of a public chat copies its @username and its link, as
// AyuGram's; a chat without one shows neither.
func TestChatInfoCopiesUsername(t *testing.T) {
	store := usernameStore{mockstore.New(time.Now(), 0)}
	var images imageOps
	p := newChatInfo(store, &images, func() {})
	defer p.Destroy()
	var router input.Router
	frame := func() {
		settleBubble()
		ops := new(op.Ops)
		gtx := sharedContext(ops, image.Pt(900, 800))
		gtx.Source = router.Source()
		p.Layout(gtx, localization.For("en"), false)
		router.Frame(ops)
	}
	p.Open(model.Chat{ID: 3})
	awaitShared(t, p)
	if p.chatUsername() != "" {
		t.Fatal("a private chat has a username")
	}
	p.Open(model.Chat{ID: 2})
	awaitShared(t, p)
	frame()
	for _, c := range []struct {
		item *settingsItem
		want string
	}{{&p.username, "@public_chat"}, {&p.usernameLink, "https://t.me/public_chat"}} {
		c.item.click.Click()
		frame()
		if _, text, ok := router.WriteClipboard(); !ok || string(text) != c.want {
			t.Fatalf("copied %q, want %q", text, c.want)
		}
		if p.modal.toast.Text() == "" {
			t.Fatal("no notice of the copy")
		}
	}
}

// A user's info estimates the registration from the id, and tells where
// the photo is kept, as materialgram's; a click copies the row.
func TestChatInfoDetails(t *testing.T) {
	store := mockstore.New(time.Now(), 0)
	var images imageOps
	p := newChatInfo(store, &images, func() {})
	defer p.Destroy()
	l := localization.For("en")
	p.Open(model.Chat{ID: 2, Kind: model.KindUser})
	awaitShared(t, p)
	registration, dataCenter := p.detailTexts(l)
	if registration != "before 09.2013" || dataCenter != "DC 3, Miami" {
		t.Fatalf("details %q, %q", registration, dataCenter)
	}
	p.Open(model.Chat{ID: 3, Kind: model.KindGroup})
	awaitShared(t, p)
	if registration, dataCenter := p.detailTexts(l); registration != "" || dataCenter != "DC 4, Amsterdam" {
		t.Fatalf("group's details %q, %q", registration, dataCenter)
	}
	var router input.Router
	frame := func() {
		settleBubble()
		ops := new(op.Ops)
		gtx := sharedContext(ops, image.Pt(900, 800))
		gtx.Source = router.Source()
		p.Layout(gtx, l, false)
		router.Frame(ops)
	}
	frame()
	p.dataCenter.click.Click()
	frame()
	if _, text, ok := router.WriteClipboard(); !ok || string(text) != "DC 4, Amsterdam" {
		t.Fatalf("copied %q", text)
	}
}

// A user's info tells their ID over the registration, and their phone
// number, where Telegram tells it, over the username; a click copies each.
// A group has neither.
func TestChatInfoIDAndPhone(t *testing.T) {
	store := mockstore.New(time.Now(), 0)
	var images imageOps
	p := newChatInfo(store, &images, func() {})
	defer p.Destroy()
	l := localization.For("en")
	var router input.Router
	frame := func() {
		settleBubble()
		ops := new(op.Ops)
		gtx := sharedContext(ops, image.Pt(900, 2000))
		gtx.Source = router.Source()
		p.Layout(gtx, l, false)
		router.Frame(ops)
	}
	p.Open(model.Chat{ID: 2, Kind: model.KindUser})
	awaitShared(t, p)
	frame()
	if id, phone := p.userIDText(), p.phoneText(); id != "2" || phone != "+7 900 123 45 67" {
		t.Fatalf("ID %q, phone %q", id, phone)
	}
	for _, c := range []struct {
		item *settingsItem
		want string
	}{{&p.userID, "2"}, {&p.phone, "+7 900 123 45 67"}} {
		c.item.click.Click()
		frame()
		if _, text, ok := router.WriteClipboard(); !ok || string(text) != c.want {
			t.Fatalf("copied %q, want %q", text, c.want)
		}
	}
	p.Open(model.Chat{ID: 3, Kind: model.KindGroup})
	awaitShared(t, p)
	if id, phone := p.userIDText(), p.phoneText(); id != "" || phone != "" {
		t.Fatalf("a group's ID %q, phone %q", id, phone)
	}
}

// TestOwnUsernameFollowsCollectibles shows a channel that put its
// collectible username first: its own follows the chips, which the card
// above does not show then, and the username of the card is not repeated.
func TestOwnUsernameFollowsCollectibles(t *testing.T) {
	store := mockstore.New(time.Now(), 0)
	var images imageOps
	p := newChatInfo(store, &images, func() {})
	defer p.Destroy()
	p.chat = model.Chat{ID: 4, Kind: model.KindChannel}
	p.profile.Usernames = []model.Username{{Name: "gonews", Collectible: true, Active: true}, {Name: "golang_news", Active: true}}
	if p.chatUsername() != "gonews" {
		t.Fatal("the card does not show the collectible username put first")
	}
	gtx := sharedContext(new(op.Ops), image.Pt(600, 200))
	p.layoutCollectibles(gtx, localization.For("en"))
	if p.chips["gonews"] == nil || p.plainNames["golang_news"] == nil {
		t.Fatal("the own username is not shown after the collectible one")
	}
	p.plainNames = map[string]*widget.Clickable{}
	p.chat.ID = 2
	p.profile.Usernames = []model.Username{{Name: "anna_smirnova", Active: true}, {Name: "anna", Collectible: true, Active: true}}
	p.layoutCollectibles(gtx, localization.For("en"))
	if p.plainNames["anna_smirnova"] != nil {
		t.Fatal("the username of the card is shown again")
	}
}

// A video's plate tells its time as a GIF's and a video message's do, and
// that it is a video, unless all around are, as the info's section of them.
func TestVideoPlateText(t *testing.T) {
	l := localization.For("en")
	m := model.Message{Kind: model.MessageVideo, Media: &model.MessageMedia{Duration: 96 * time.Second}}
	for _, c := range []struct {
		gif, only bool
		want      string
	}{{false, false, "1:36 · Video"}, {false, true, "1:36"}, {true, false, "GIF"}} {
		if got := videoPlateText(m, c.gif, c.only, l); got != c.want {
			t.Errorf("gif %v, time only %v: %q, want %q", c.gif, c.only, got, c.want)
		}
	}
}

// The info's section of videos tells each one's time alone; the others
// say what it is too.
func TestSharedVideosTellTimeOnly(t *testing.T) {
	store := mockstore.New(time.Now(), 0)
	var images imageOps
	info := newChatInfo(store, &images, func() {})
	defer info.Destroy()
	info.drawAvatar = avatar
	info.Open(model.Chat{ID: 2, Title: "Анна Смирнова", Kind: model.KindUser})
	awaitShared(t, info)
	for _, c := range []struct {
		kind model.SharedKind
		want bool
	}{{model.SharedVideos, true}, {model.SharedPhotos, false}} {
		info.selectSection(c.kind)
		awaitShared(t, info)
		ops := new(op.Ops)
		for range 3 {
			ops.Reset()
			images.BeginFrame()
			info.Layout(sharedContext(ops, image.Pt(1000, 800)), localization.For("en"), false)
			images.EndFrame()
		}
		if info.renderer.videoTimeOnly != c.want {
			t.Errorf("%v: time only %v", c.kind, info.renderer.videoTimeOnly)
		}
	}
}

// A channel's info tells its ID, and when it was created, which its first
// message tells; a click copies the ID. A channel that began as another
// kind of chat has no such message, and no date.
func TestChatInfoChannelIDAndCreation(t *testing.T) {
	store := mockstore.New(time.Now(), 0)
	var images imageOps
	p := newChatInfo(store, &images, func() {})
	defer p.Destroy()
	l := localization.For("en")
	var router input.Router
	frame := func() {
		settleBubble()
		ops := new(op.Ops)
		gtx := sharedContext(ops, image.Pt(900, 2000))
		gtx.Source = router.Source()
		p.Layout(gtx, l, false)
		router.Frame(ops)
	}
	p.Open(model.Chat{ID: 4, Kind: model.KindChannel})
	awaitShared(t, p)
	frame()
	created, ok := p.channelCreated()
	if !ok {
		t.Fatal("no creation date")
	}
	if registration, _ := p.detailTexts(l); registration != created.Local().Format("02.01.2006") {
		t.Fatalf("creation row %q, want the date of %v", registration, created)
	}
	if id := p.userIDText(); id != "4" {
		t.Fatalf("channel's ID %q", id)
	}
	p.userID.click.Click()
	frame()
	if _, text, ok := router.WriteClipboard(); !ok || string(text) != "4" {
		t.Fatalf("copied %q", text)
	}
	p.Open(model.Chat{ID: -1000000000007, Kind: model.KindChannel})
	if id := p.userIDText(); id != "-1000000000007" {
		t.Fatalf("a real channel's ID %q", id)
	}
	if _, ok := p.channelCreated(); ok {
		t.Fatal("a creation date for a channel whose first message is not the creation")
	}
}

// quietLookup is a store that knows each channel's first message.
type quietLookup struct {
	*mockstore.Store
	first map[int64]model.Message
}

func (q quietLookup) LookupMessage(chat int64, id model.MessageID) (model.Message, model.LookupState) {
	if m, ok := q.first[chat]; ok && id == 1 {
		return m, model.LookupFound
	}
	return model.Message{}, model.LookupGone
}

// A supergroup's info tells its ID and creation as a channel's does; a
// group of the old kind, whose first message is not the creation, tells
// neither.
func TestChatInfoSupergroupIDAndCreation(t *testing.T) {
	const super, plain = int64(-1000000000009), int64(-4)
	created := time.Date(2021, time.March, 5, 12, 0, 0, 0, time.Local)
	first := model.Message{Key: model.MessageKey{ChatID: super, MessageID: 1}, Date: created, Service: &model.ServiceAction{Kind: model.ServiceCreateChannel}}
	store := quietLookup{Store: mockstore.New(time.Now(), 0), first: map[int64]model.Message{super: first, plain: first}}
	var images imageOps
	p := newChatInfo(store, &images, func() {})
	defer p.Destroy()
	l := localization.For("en")
	p.Open(model.Chat{ID: super, Kind: model.KindGroup})
	if id := p.userIDText(); id != "-1000000000009" {
		t.Fatalf("supergroup's ID %q", id)
	}
	if registration, _ := p.detailTexts(l); registration != "05.03.2021" {
		t.Fatalf("creation row %q", registration)
	}
	p.Open(model.Chat{ID: plain, Kind: model.KindGroup})
	if id := p.userIDText(); id != "" {
		t.Fatalf("a group's ID %q", id)
	}
	if registration, _ := p.detailTexts(l); registration != "" {
		t.Fatalf("a group's creation row %q", registration)
	}
	// One that was a group before has the hidden message of the move first.
	moved := first
	moved.Service = &model.ServiceAction{Kind: model.ServiceHidden}
	store.first[super] = moved
	p.Open(model.Chat{ID: super, Kind: model.KindGroup})
	if registration, _ := p.detailTexts(l); registration != "05.03.2021" {
		t.Fatalf("a moved supergroup's creation row %q", registration)
	}
	store.first[super] = model.Message{Key: first.Key, Date: created, Service: &model.ServiceAction{Kind: model.ServicePin}}
	if registration, _ := p.detailTexts(l); registration != "" {
		t.Fatalf("a creation row %q for another message", registration)
	}
}

// The last row of the details tells how many messages the chat has and how
// many the cache holds; a click saves the rest in a dialog with a progress
// bar, which can be stopped, and a click again goes on from what was saved.
func TestChatInfoSavesMessagesToTheCache(t *testing.T) {
	skipFrames(t)
	store := mockstore.New(time.Now(), 0)
	var images imageOps
	p := newChatInfo(store, &images, func() {})
	defer p.Destroy()
	l := localization.For("en")
	var router input.Router
	frame := func() {
		settleBubble()
		ops := new(op.Ops)
		gtx := sharedContext(ops, image.Pt(900, 2000))
		gtx.Source = router.Source()
		p.Layout(gtx, l, false)
		router.Frame(ops)
	}
	until := func(what string, ok func() bool) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for !ok() {
			if time.Now().After(deadline) {
				t.Fatalf("timed out: %s", what)
			}
			frame()
			time.Sleep(5 * time.Millisecond)
		}
	}
	p.Open(model.Chat{ID: 4, Kind: model.KindChannel})
	awaitShared(t, p)
	total, _ := store.MessageTotal(context.Background(), 4)
	cached, _ := store.CachedMessages(context.Background(), 4)
	want := l.Count("info.messages", total, map[string]string{"count": settingrules.GroupDigits(total), "cached": settingrules.GroupDigits(cached)})
	until("the counts", func() bool { return p.messagesText(l) == want })
	if cached >= total {
		t.Fatalf("the demo chat has all its %d messages cached", total)
	}
	// Stopped by its button, midway.
	p.msgs.item.click.Click()
	frame()
	if p.msgs.dialog.job == nil || !p.msgs.dialog.modal.Shown() {
		t.Fatal("the click began no saving")
	}
	until("some saved", func() bool { return p.msgs.dialog.job.state().Cached > cached })
	p.msgs.dialog.cancel.click.Click()
	until("the saving stopped", func() bool { return p.msgs.dialog.job == nil })
	part, _ := store.CachedMessages(context.Background(), 4)
	if part <= cached || part >= total {
		t.Fatalf("%d cached after a stopped saving, want more than %d and less than %d", part, cached, total)
	}
	until("the dialog closed and the count came", func() bool { return !p.msgs.dialog.modal.Shown() && p.msgs.cached == part })
	// Again, to the end.
	p.msgs.item.click.Click()
	frame()
	if p.msgs.dialog.job == nil {
		t.Fatal("no saving after one was stopped")
	}
	until("all saved", func() bool { return p.msgs.dialog.job == nil && p.msgs.cached == total })
	if text := p.messagesText(l); !strings.Contains(text, "("+settingrules.GroupDigits(total)+" in the local cache)") {
		t.Fatalf("row %q once all are saved", text)
	}
}
