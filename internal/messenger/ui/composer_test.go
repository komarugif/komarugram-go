// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"errors"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"strings"
	"testing"
	"time"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/mockstore"
	"komarugram/internal/messenger/model"

	"gio-mw/defaults/schemes"
	"gio-mw/token"
	"gio-mw/wdk"

	"gioui.org/app"
	"gioui.org/f32"
	"gioui.org/gpu/headless"
	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"komarugram/internal/messenger/preferences"
	"slices"
)

type composerHarness struct {
	light      bool
	p          *chatPage
	router     input.Router
	now        time.Time
	size       image.Point
	chat       int64
	kind       model.ChatKind
	chatTitle  string
	withHeader bool
	// animate draws with automatic animations on.
	animate bool
	// still turns the animations of widgets off, as the setting does.
	still bool
	// drop, when set, is a drag of files over the page, drawn over it.
	drop *fileDrop
	// over, when set, is drawn over the page, as a window's other parts.
	over func(gtx layout.Context)
	// transparency is the window's, in percent; under, when set, is drawn
	// under the page, as the desktop behind a translucent window.
	transparency int
	under        func(gtx layout.Context)
	// fx are the particles of the harness's window, for a view that
	// shows them.
	fx *effects
}

func newComposerHarness(t *testing.T) *composerHarness {
	skipFrames(t)
	s := mockstore.New(time.Now(), 0)
	p := newChatPage(s, func() {})
	p.images = &imageOps{}
	t.Cleanup(p.Close)
	h := &composerHarness{p: p, now: time.Now(), size: renderSize(image.Pt(680, 720), 1), chat: 1}
	h.frame()
	return h
}
func (h *composerHarness) frame() *op.Ops {
	settleBubble()
	ops := new(op.Ops)
	gtx := layout.Context{Ops: ops, Source: h.router.Source(), Now: h.now, Constraints: layout.Exact(h.size), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Values: map[string]any{}}
	palette := schemes.SchemeBaselineDark()
	if h.light {
		palette = schemes.SchemeBaselineLight()
	}
	wdk.InitMaterialThemeInContext(gtx, testTheme(gtx, palette))
	wdk.SetAnimationsEnabled(gtx, !h.still)
	if h.transparency > 0 {
		withWindowSurfaceOpacity(gtx, h.transparency, true)
	}
	if h.fx != nil {
		withEffects(gtx, h.fx, false)
	}
	if h.under != nil {
		h.under(gtx)
	}
	h.p.images.BeginFrame()
	h.p.media.BeginFrame()
	c := model.Chat{ID: h.chat, Kind: h.kind, Title: h.chatTitle}
	l := localization.For("ru")
	body := func(gtx layout.Context) layout.Dimensions { return h.p.Layout(gtx, c, l, h.animate) }
	if h.withHeader {
		layoutChatPage(gtx, c, l, avatar, nil, nil, body, h.p)
	} else {
		body(gtx)
	}
	if h.p.top() == h.p {
		h.p.layoutDialogs(gtx, localization.For("ru"))
	}
	if h.drop != nil {
		h.drop.area, h.drop.metric = image.Rectangle{Max: h.size}, gtx.Metric
		h.drop.layout(gtx, localization.For("ru"))
	}
	if h.over != nil {
		h.over(gtx)
	}
	h.p.media.EndFrame()
	h.p.images.EndFrame()
	h.router.Frame(ops)
	h.now = h.now.Add(time.Second / 60)
	return ops
}
func (h *composerHarness) click(x, y float32) {
	for _, kind := range []pointer.Kind{pointer.Press, pointer.Release} {
		h.router.Queue(pointer.Event{Kind: kind, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: f32.Pt(x, y)})
		h.frame()
	}
	h.frame()
}
func TestComposerInputAndDrafts(t *testing.T) {
	h := newComposerHarness(t)
	h.click(160, 680)
	h.router.Queue(key.EditEvent{Text: "Привет 👋"})
	h.frame()
	if got := h.p.composer.draft(1).editor.Text(); got != "Привет 👋" {
		t.Fatalf("editor did not receive input: %q", got)
	}
	h.chat = 2
	h.frame()
	if h.p.composer.draft(2).editor.Text() != "" {
		t.Fatal("draft leaked")
	}
	h.chat = 1
	h.frame()
	if h.p.composer.draft(1).editor.Text() != "Привет 👋" {
		t.Fatal("lost draft")
	}
	// Left of Send, which has the capsule's end with text written.
	h.click(580, 680)
	if !h.p.composer.pickerOpen {
		t.Fatal("smile did not open picker")
	}
	h.click(100, 100)
	if h.p.composer.pickerOpen {
		t.Fatal("outside click did not close picker")
	}
	h.click(38, 680)
	if !h.p.composer.attachOpen {
		t.Fatal("paperclip did not open menu")
	}
}

func TestPickerRowsShowFeaturedPacks(t *testing.T) {
	c := &messageComposer{tab: model.PickerStickers, page: model.PickerPage{
		Packs: []model.PickerPack{{ID: 1, Title: "Mine", Items: []model.PickerItem{{ID: "mine"}}}},
		Featured: []model.PickerPack{{ID: 2, Title: "Cats", Items: []model.PickerItem{{ID: "cover"}},
			Ref: model.StickerSetRef{Type: "id", ID: 2, AccessHash: 22}}},
	}}
	rows := c.pickerRows(300, 68, localization.For("en"))
	found := false
	for _, row := range rows {
		if row.featured != nil && row.featured.ID == 2 {
			found = true
		}
	}
	if !found {
		t.Fatalf("featured set missing from picker rows: %+v", rows)
	}
}

// A sticker of a featured set, not added, is sent as in Telegram Desktop;
// the set's title row opens it.
func TestFeaturedStickerSendsAndTitleOpensSet(t *testing.T) {
	h := newComposerHarness(t)
	open := func() {
		h.p.composer.tab = model.PickerStickers
		h.p.composer.page.Featured = []model.PickerPack{{ID: 42, Title: "Cats",
			Ref:   model.StickerSetRef{Type: "id", ID: 42, AccessHash: 4},
			Items: []model.PickerItem{{ID: "preview/1", Emoji: "🐈"}}}}
		h.p.composer.pickerOpen = true
		for range 10 {
			h.frame()
		}
	}
	open()
	h.click(350, 300)
	if !h.p.stickers.modal.Shown() || h.p.composer.pickerOpen {
		t.Fatal("featured title did not open its sticker set")
	}
	h.p.stickers.stop()
	open()
	h.click(350, 350)
	if recent := h.p.composer.recent[model.PickerStickers]; h.p.stickers.modal.Shown() || h.p.composer.pickerOpen || len(recent) == 0 || recent[0].ID != "preview/1" {
		t.Fatal("featured sticker was not sent")
	}
}
func TestComposerSendEnterAndShiftEnter(t *testing.T) {
	h := newComposerHarness(t)
	h.click(150, 680)
	h.router.Queue(key.EditEvent{Text: "hello"}, key.SelectionEvent{Start: 5, End: 5})
	h.frame()
	h.router.Queue(key.Event{Name: key.NameReturn, Modifiers: key.ModShift, State: key.Press})
	h.frame()
	if h.p.composer.draft(1).editor.Text() != "hello\n" {
		t.Fatalf("Shift+Enter: %q", h.p.composer.draft(1).editor.Text())
	}
	h.router.Queue(key.EditEvent{Range: key.Range{Start: 6, End: 6}, Text: "world"}, key.SelectionEvent{Start: 11, End: 11})
	h.frame()
	h.router.Queue(key.Event{Name: key.NameReturn, State: key.Press})
	h.frame()
	deadline := time.Now().Add(time.Second)
	for h.p.composer.draft(1).sending && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
		h.frame()
	}
	d := h.p.composer.draft(1)
	if d.err != nil || d.editor.Text() != "" {
		t.Fatalf("send failed: %v / %q", d.err, d.editor.Text())
	}
	hist := h.p.source.History(1)
	if got := hist.Messages[len(hist.Messages)-1].Text; got != "hello\nworld" {
		t.Fatalf("sent %q", got)
	}
}
func TestCustomEmojiEditOffsets(t *testing.T) {
	e := []model.Entity{{Kind: "emoji", Offset: 2, Length: 2, DocumentID: 42}}
	shifted := shiftEntities("a 🙂 z", "🦆a 🙂 z", e, -1)
	if len(shifted) != 1 || shifted[0].Offset != 4 {
		t.Fatalf("UTF16 offset: %+v", shifted)
	}
	if got := shiftEntities("a 🙂 z", "a x z", e, -1); len(got) != 0 {
		t.Fatalf("deleted emoji kept entity: %+v", got)
	}
}
func TestGIFGridFits(t *testing.T) {
	for _, width := range []int{80, 240, 352, 700} {
		items := []model.PickerItem{{Media: model.Message{Media: &model.MessageMedia{Width: 400, Height: 100}}}, {Media: model.Message{Media: &model.MessageMedia{Width: 100, Height: 400}}}}
		ws, h := gifWidths(items, width, 4)
		if h <= 0 || ws[0]+ws[1]+4 != width {
			t.Fatalf("bad layout %v %d", ws, h)
		}
	}
}
func TestComposerStaleSearchResults(t *testing.T) {
	h := newComposerHarness(t)
	c := h.p.composer
	c.generation = 2
	c.loading = true
	c.results <- pickerResult{generation: 1, page: model.PickerPage{Items: []model.PickerItem{{ID: "stale"}}}}
	h.frame()
	if len(c.page.Items) > 0 || !c.loading {
		t.Fatal("stale search replaced current search")
	}
}

type failingComposer struct{ requests chan model.OutgoingMessage }

func (f failingComposer) Picker(context.Context, model.PickerRequest) (model.PickerPage, error) {
	return model.PickerPage{}, nil
}
func (f failingComposer) Send(_ context.Context, _ int64, m model.OutgoingMessage) error {
	f.requests <- m
	return errors.New("offline")
}
func TestComposerRetryKeepsIdentity(t *testing.T) {
	h := newComposerHarness(t)
	c := h.p.composer
	f := failingComposer{make(chan model.OutgoingMessage, 2)}
	c.source = f
	d := c.draft(1)
	d.editor.SetText("keep me")
	c.submitText()
	first := <-f.requests
	deadline := time.Now().Add(time.Second)
	for d.sending && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
		h.frame()
	}
	if d.err == nil || d.editor.Text() != "keep me" {
		t.Fatal("failed send lost draft")
	}
	c.submitText()
	second := <-f.requests
	if first.RandomID != second.RandomID {
		t.Fatal("retry can duplicate a message")
	}
}
func TestRenderComposer(t *testing.T) {
	if os.Getenv("COMPOSER_VIEW") == "gif-playing" {
		// FFmpeg plays the GIFs, outside rendering's bubble.
		composerRender(t)
		return
	}
	rendering(t, composerRender)
}

func composerRender(t *testing.T) {
	if os.Getenv("COMPOSER_PNG") == "" {
		t.Skip("set COMPOSER_PNG to render")
	}
	t.Chdir("../../..")
	h := newComposerHarness(t)
	h.p.composer.pickerOpen = true
	switch os.Getenv("COMPOSER_VIEW") {
	case "wallet-attach", "wallet-review", "wallet-message":
		openComposerWalletMenu(t, h)
		if os.Getenv("COMPOSER_VIEW") != "wallet-attach" {
			reviewComposerWallet(t, h)
		}
		if os.Getenv("COMPOSER_VIEW") == "wallet-message" {
			confirmComposerWallet(t, h)
			h.p.list.Position.BeforeEnd = false
			h.frame()
			h.now = h.now.Add(5 * time.Second)
		}
	case "folder-invite", "folder-invite-already", "folder-invite-selecting", "folder-invite-deselecting":
		h.p.composer.pickerOpen = false
		d := &h.p.folderInvite
		d.reset()
		d.setPreview(sampleFolderInvite(os.Getenv("COMPOSER_VIEW") == "folder-invite-already"))
		if d.preview.Folder.ID != 0 || os.Getenv("COMPOSER_VIEW") == "folder-invite-selecting" {
			delete(d.selection, -2)
		}
		d.modal.Open()
	case "forward", "forward-confirm", "forward-send", "forward-text":
		h.p.composer.pickerOpen = false
		h.p.chats = h.p.source.(*mockstore.Store).Chats
		h.p.forwarding.open(layout.Context{Ops: new(op.Ops)})
		h.p.forwarding.navigate = func(model.Chat) {}
		if os.Getenv("COMPOSER_VIEW") != "forward" {
			f := &h.p.forwarding
			f.confirming, f.allowOptions = true, true
			f.chosen = []model.Chat{{ID: 2, Kind: model.KindUser, Title: "Анна Смирнова"}}
			f.hasMedia = os.Getenv("COMPOSER_VIEW") != "forward-text"
			if os.Getenv("COMPOSER_VIEW") == "forward-send" {
				f.options = model.ForwardOptions{DropAuthor: true, DropCaptions: true}
				f.dropAuthor.SetValues([]string{"author"})
				f.dropCaptions.SetValues([]string{"captions"})
			}
		}
	case "channel-news-add", "channel-news-remove":
		inNews := os.Getenv("COMPOSER_VIEW") == "channel-news-remove"
		newsMembershipHarness(h, inNews)
		h.p.chatMenu.open = inNews
	case "channel-readonly", "channel-readonly-hover":
		restrictComposer(h, model.SendPermissions{Unavailable: true, Broadcast: true, DiscussionID: 9, DirectMessagesID: 40})
		h.p.source, h.p.sendGift = giftTakingStore{h.p.source.(*mockstore.Store)}, func() {}
		h.p.composer.pickerOpen = false
	case "restricted-text":
		restrictComposer(h, model.SendPermissions{Personal: model.SendText, Until: 1800000000})
	case "restricted-media":
		restrictComposer(h, model.SendPermissions{Default: model.SendVoice | model.SendSticker | model.SendGIF})

	case "stickers":
		h.p.composer.tab = model.PickerStickers
	case "featured-stickers", "featured-emoji":
		if os.Getenv("COMPOSER_VIEW") == "featured-stickers" {
			h.p.composer.tab = model.PickerStickers
		} else {
			h.p.composer.page.Recent = []model.PickerItem{{ID: "emoji/basic", Emoji: "🙂"}}
		}
		h.p.composer.page.Featured = []model.PickerPack{{ID: 42, Title: "Коты и собаки",
			Ref:   model.StickerSetRef{Type: "id", ID: 42, AccessHash: 4},
			Items: []model.PickerItem{{ID: "preview/1", Emoji: "🐈"}, {ID: "preview/2", Emoji: "🐕"}, {ID: "preview/3", Emoji: "🐱"}}}}
	case "gif", "gif-playing":
		// gif-playing, the GIFs playing, a row of them with one FFmpeg.
		h.p.composer.tab = model.PickerGIF
		h.animate = os.Getenv("COMPOSER_VIEW") == "gif-playing"
	case "emoji-search":
		// The emoji of the picker found for a word, before Telegram answers.
		h.p.composer.search.SetText("кот")
	case "queue-button", "queue", "queue-menu", "queue-failed", "queue-reschedule", "queue-edit", "queue-album", "queue-new", "queue-send", "queue-reminders":
		scheduledHarness(t, h, os.Getenv("COMPOSER_VIEW"))
	case "send-menu", "schedule", "reminder", "schedule-repeat":
		view := os.Getenv("COMPOSER_VIEW")
		h.chat = 2
		if view == "reminder" {
			h.kind, h.chat, h.light = model.KindSaved, 1, true
		}
		h.openSendMenu(t, false)
		if view != "send-menu" {
			m := &h.p.composer.sendMenu
			m.later.click.Click()
			h.frame()
			if view == "schedule-repeat" {
				m.dialog.repeats.click.Click()
			}
		}
	case "slow", "slow-hover", "slow-enter", "slow-long", "slow-empty", "slow-pending":
		view := os.Getenv("COMPOSER_VIEW")
		h.light = view == "slow-enter" || view == "slow-empty"
		h.chat, h.kind, h.chatTitle = 3, model.KindGroup, "Команда разработки"
		h.p.composer.pickerOpen = false
		interval, left := 30, 18
		if view == "slow-long" {
			interval, left = 3600, 3599
		}
		rights := model.SendPermissions{SlowModeSeconds: interval, SlowModePending: view == "slow-pending"}
		if !rights.SlowModePending {
			rights.SlowModeUntil = h.now.Add(time.Duration(left) * time.Second)
		}
		restrictComposer(h, rights)
		h.frame()
		if view != "slow-empty" {
			h.p.composer.draft(h.chat).editor.SetText("Проверю сборку и напишу сюда")
		}
	case "text", "text-classic":
		// A message written: Send has the microphone's place.
		h.p.composer.pickerOpen = false
		classic := os.Getenv("COMPOSER_VIEW") == "text-classic"
		h.p.classic = func() bool { return classic }
		h.chat = 2
		h.frame()
		h.p.composer.draft(2).editor.SetText("Встречаемся в субботу у фонтана")
	case "lines-two", "lines-two-classic", "lines-many", "lines-many-classic", "lines-limit", "lines-limit-classic", "lines-reply", "lines-reply-classic", "lines-picker":
		// The bar as tall as its text: two lines, four, more than it makes
		// room for, a reply's strip over them, and the picker over the bar.
		h.p.composer.pickerOpen = false
		view := os.Getenv("COMPOSER_VIEW")
		classic := strings.HasSuffix(view, "-classic")
		h.p.classic = func() bool { return classic }
		h.chat = 2
		h.frame()
		lines := 4
		switch {
		case strings.HasPrefix(view, "lines-two"):
			lines = 2
		case strings.HasPrefix(view, "lines-limit"):
			lines = 14
		}
		d := h.p.composer.draft(2)
		fillField(&d.editor, composerLines(lines))
		if strings.HasPrefix(view, "lines-reply") {
			m := h.p.messages[len(h.p.messages)-1]
			d.reply = &m
		}
		h.p.composer.pickerOpen = view == "lines-picker"
	case "custom-emoji":
		h.p.composer.pickerOpen = false
		h.chat = 2
		h.frame()
		d := h.p.composer.draft(2)
		d.editor.SetText("Локальный Premium 🙂")
		d.text = d.editor.Text()
		d.entities = []model.Entity{{Kind: model.EntityEmoji, Offset: u16Len("Локальный Premium "), Length: 2, DocumentID: 77}}
	case "classic-translucent", "floating-translucent":
		// The window half transparent over stripes, as over a desktop: the
		// classic bar shows them, as the sidebar does; the history and the
		// floating capsule, with its shadow, do not.
		h.p.composer.pickerOpen = false
		classic := strings.HasPrefix(os.Getenv("COMPOSER_VIEW"), "classic")
		h.p.classic = func() bool { return classic }
		h.chat = 2
		h.transparency = 50
		h.under = desktopStripes
	case "classic", "floating", "toast", "toast-classic":
		h.p.composer.pickerOpen = false
		classic := strings.HasSuffix(os.Getenv("COMPOSER_VIEW"), "classic")
		h.p.classic = func() bool { return classic }
		h.chat = 2
		if strings.HasPrefix(os.Getenv("COMPOSER_VIEW"), "toast") {
			h.p.toast.Show("Не удалось отправить сообщение: нет соединения с Telegram")
		}
	case "edit", "edit-classic", "edit-menu":
		// A message of the account's own edited: the strip over the field
		// tells it, the check saves it, and the field shows the formatting
		// of the text; edit-menu has the field's menu of formatting open.
		h.p.composer.pickerOpen = false
		classic := os.Getenv("COMPOSER_VIEW") == "edit-classic"
		h.p.classic = func() bool { return classic }
		h.chat = 2
		h.frame()
		m, ok := h.p.lastEditable()
		if !ok {
			t.Fatal("no message of the account's own to edit")
		}
		text := "Жирный, курсив, подчёркнутый, зачёркнутый, ссылка, код и спойлер"
		u := func(word string) (int, int) {
			at := strings.Index(text, word)
			return u16Len(text[:at]), u16Len(word)
		}
		var entities []model.Entity
		for word, kind := range map[string]string{"Жирный": model.EntityBold, "курсив": model.EntityItalic, "подчёркнутый": model.EntityUnderline, "зачёркнутый": model.EntityStrike, "ссылка": model.EntityURL, "код": model.EntityCode, "спойлер": model.EntitySpoiler} {
			o, n := u(word)
			entities = append(entities, model.Entity{Kind: kind, Offset: o, Length: n, URL: map[bool]string{true: "https://telegram.org"}[kind == model.EntityURL]})
		}
		m.Text, m.Entities = text, entities
		d := h.p.composer.draft(2)
		d.before = &draftBefore{}
		d.editing, d.editKind = &m, model.KindUser
		d.editor.SetText(text)
		d.text, d.entities = text, model.SortEntities(model.EditableEntities(m))
		if os.Getenv("COMPOSER_VIEW") == "edit-menu" {
			d.editor.SetCaret(0, 6)
			h.p.composer.fieldMenu = fieldMenu{open: true, at: image.Pt(120, 560)}
		}
	case "bot-keyboard", "bot-keyboard-hidden":
		// A bot's keyboard over the composer, whose button hides it; hidden,
		// the button shows it again.
		h.p.composer.pickerOpen = false
		h.chat, h.kind = mockstore.DemoNotesBot, model.KindBot
		h.frame()
		waitBotPage(t, h, "the empty chat of a bot", func() bool { return h.p.bot.empty })
		h.click(float32(h.size.X/2), float32(h.size.Y-40))
		waitBotPage(t, h, "the keyboard the bot sets", func() bool { return h.p.bot.keyboard != nil })
		if os.Getenv("COMPOSER_VIEW") == "bot-keyboard-hidden" {
			h.click(float32(h.size.X-150), float32(h.size.Y-40))
			waitBotPage(t, h, "the keyboard hidden", func() bool { return h.p.bot.keyboard == nil })
		}
	case "blur":
		// The history scrolled so that messages pass behind the blurred capsule.
		h.p.composer.pickerOpen = false
		h.chat = 2
		h.p.blur = func() bool { return os.Getenv("COMPOSER_BLUR") != "off" }
		h.frame()
		h.p.list.Position.BeforeEnd = true
		h.p.list.Position.First = len(h.p.messages) - 4
		h.p.list.Position.Offset = 120
	case "avatars":
		// A group chat scrolled so that a message ends behind the capsule.
		h.p.composer.pickerOpen = false
		h.chat, h.kind = 2, model.KindGroup
		h.p.avatar = func(gtx layout.Context, id int64, kind model.ChatKind, name string, size unit.Dp) layout.Dimensions {
			return avatar(gtx, id, kind, name, size)
		}
		h.frame()
		h.p.list.Position.BeforeEnd = true
		h.p.list.Position.First = len(h.p.messages) - 4
		h.p.list.Position.Offset = 120
	case "files-convert":
		// The dialog that asks about a WebM before it goes.
		h.p.composer.pickerOpen = false
		h.chat = 2
		h.frame()
		h.p.composer.files.addPaths(h.p.composer, boxPaths(t, "webm"), false)
		for range 200 {
			h.frame()
			time.Sleep(5 * time.Millisecond)
			if h.p.composer.files.ready() {
				break
			}
		}
		h.p.composer.files.convert.askConvert()
	case "gif-caption", "gif-caption-emoji":
		h.gifBox(t)
		if os.Getenv("COMPOSER_VIEW") == "gif-caption-emoji" {
			h.p.composer.files.emoji.toggle.click.Click()
			waitFor(t, "the picker", h.draw, func() bool { return h.p.composer.files.emoji.drawn })
		}
	case "files-emoji", "files-emoji-narrow":
		if os.Getenv("COMPOSER_VIEW") == "files-emoji" {
			h.size.X = renderSize(image.Pt(1000, 720), 1).X
		}
		h.emojiBox(t)
	case "attach-replace", "attach-progress", "attach-add", "attach-add-progress", "attach-menu":
		attachRender(t, h, os.Getenv("COMPOSER_VIEW"))
	case "forward-schedule":
		h.scheduleForward(t)
	case "inline-schedule":
		h.openInlineSchedule(t)
	case "media-menu", "media-schedule":
		b := h.scheduledFiles(t, false, "photo", "photo", "photo")
		if os.Getenv("COMPOSER_VIEW") == "media-schedule" {
			b.sendMenu.later.click.Click()
		}
	case "files", "files-one", "files-documents", "files-many", "files-caption", "files-music", "files-spoiler", "files-drag", "files-timer", "files-timer-menu":
		// The box for sending files, with what it shows for each way.
		h.p.composer.pickerOpen = false
		h.chat = 2
		// The composer moves to the chat before files are put in its box.
		h.frame()
		kinds := map[string][]string{
			"files":            {"photo", "photo", "photo", "video", "file"},
			"files-one":        {"photo"},
			"files-documents":  {"photo", "photo", "video", "file"},
			"files-many":       {"photo", "photo", "photo", "photo", "photo", "photo", "photo"},
			"files-caption":    {"photo", "photo"},
			"files-music":      {"song", "track", "file"},
			"files-spoiler":    {"pattern", "pattern", "photo"},
			"files-timer":      {"photo", "photo", "photo"},
			"files-timer-menu": {"photo", "photo", "photo"},
			"files-drag":       {"photo", "photo", "photo", "photo", "photo"},
		}[os.Getenv("COMPOSER_VIEW")]
		h.p.composer.files.addPaths(h.p.composer, boxPaths(t, kinds...), os.Getenv("COMPOSER_VIEW") == "files-documents")
		if os.Getenv("COMPOSER_VIEW") == "files-caption" {
			h.p.composer.files.caption.SetText("Закат над озером, вид с вершины")
		}
		for range 200 {
			h.frame()
			time.Sleep(5 * time.Millisecond)
			if h.p.composer.files.ready() {
				break
			}
		}
		b := &h.p.composer.files
		switch os.Getenv("COMPOSER_VIEW") {
		case "files-timer", "files-timer-menu":
			b.files[0].ttl, b.files[1].ttl = model.ViewOnce, 10
			if os.Getenv("COMPOSER_VIEW") == "files-timer-menu" {
				b.timer = newAttachmentTimer(b.files[1], false)
			}
		case "files-spoiler":
			// The first and the last hidden under a spoiler; the pointer rests on
			// the first's spoiler button below.
			b.files[0].spoiler, b.files[2].spoiler = true, true
			h.fx = new(effects)
		case "files-drag":
			// The first dragged over the third's place, the others making room.
			b.drag = boxDrag{file: b.files[0], active: true, target: 2, at: f32.Pt(330, 70), grab: f32.Pt(60, 60)}
		}
	case "drop-photos", "drop-media", "drop-files":
		// Files dragged over the chat, the pointer over the area of
		// photos or of documents.
		h.p.composer.pickerOpen = false
		h.chat = 2
		h.frame()
		kinds := map[string][]string{"drop-photos": {"photo", "photo"}, "drop-media": {"photo", "video"}, "drop-files": {"photo", "file"}}[os.Getenv("COMPOSER_VIEW")]
		h.drop = &fileDrop{page: h.p}
		h.drop.take(app.DropEvent{Kind: app.DropEnter, Position: f32.Pt(340, 600), Paths: boxPaths(t, kinds...)})
	case "round-mic", "round-camera", "round-hover", "round-press", "round-hold", "round-menu", "round-dark", "round-light", "round-switch", "round-send", "round-narrow":
		renderRecord(t, h, os.Getenv("COMPOSER_VIEW"))
	case "voice":
		// A voice message being recorded.
		h.p.composer.pickerOpen = false
		h.chat = 2
		h.frame()
		levels := make([]float32, 200)
		for i := range levels {
			levels[i] = float32(math.Abs(math.Sin(float64(i)/5))) * 0.6
		}
		h.p.composer.recording = &voiceRecording{rec: &fakeRecorder{}, chat: 2, levels: levels, sampled: h.now.Add(time.Hour)}
	case "tasks":
		h.p.composer.pickerOpen = false
		h.p.composer.form = 3
		h.p.composer.title.SetText("Планы на сегодня")
		h.p.composer.tasks.SetText("Проверить интерфейс\nОтправить обновление")
	}
	if h.p.composer.tab != model.PickerEmoji && !strings.HasPrefix(os.Getenv("COMPOSER_VIEW"), "featured-") {
		h.p.composer.page, _ = h.p.composer.source.(model.ComposerStore).Picker(context.Background(), model.PickerRequest{Tab: h.p.composer.tab})
	}
	// Let asynchronous media decoders produce their first frame for visual QA.
	for i := 0; i < 20; i++ {
		h.frame()
		time.Sleep(15 * time.Millisecond)
	}
	if os.Getenv("COMPOSER_VIEW") == "gif-playing" {
		// The rows' FFmpeg start, and play a while.
		for range 120 {
			h.frame()
			time.Sleep(15 * time.Millisecond)
		}
	}
	if view := os.Getenv("COMPOSER_VIEW"); view == "files-timer" || view == "files-timer-menu" {
		key := "secret_chat.file_timer"
		if view == "files-timer-menu" {
			key = "files.timer_once"
		}
		hoverLabel(t, &h.router, localization.For("ru").T(key))
		h.frame()
		h.now = h.now.Add(600 * time.Millisecond)
		h.frame()
	}
	if os.Getenv("COMPOSER_VIEW") == "files-spoiler" {
		// The tooltip of the first picture's spoiler button, once the box has
		// settled: a button that moves leaves the pointer, and its tooltip goes.
		hoverLabel(t, &h.router, localization.For("ru").T("files.spoiler_off"))
		h.frame()
		h.now = h.now.Add(600 * time.Millisecond)
		h.frame()
	}
	if os.Getenv("COMPOSER_VIEW") == "channel-readonly-hover" {
		// The pointer rests on Mute, whose text shows beside its icon.
		hoverLabel(t, &h.router, "Выключить уведомления")
		for range 30 {
			h.frame()
		}
	}

	if strings.HasPrefix(os.Getenv("COMPOSER_VIEW"), "folder-invite") {
		var first image.Image
		var advanced bool
		h.over = func(gtx layout.Context) {
			side := emojiBox(gtx, wdk.GetMaterialTheme(gtx).Typescale[token.TypestyleLabelLarge].Size).Size
			status := h.p.media.StatusFit(customEmojiMessage(77, side.X), true, side, false)
			if status.Err != nil {
				t.Fatal(status.Err)
			}
			if first == nil {
				first = status.Frame
			} else if status.Frame != nil && status.Frame != first {
				advanced = true
			}
		}
		waitFor(t, "animated folder emoji", func() { h.frame() }, func() bool { return advanced })
		h.over = nil
	}
	if view := os.Getenv("COMPOSER_VIEW"); view == "folder-invite-selecting" || view == "folder-invite-deselecting" {
		h.p.folderInvite.rows[-2].click.Click()
		h.frame()
		h.now = h.now.Add(35 * time.Millisecond)
	}
	switch os.Getenv("COMPOSER_VIEW") {
	case "slow-hover", "slow-long", "slow-pending":
		hoverLabel(t, &h.router, h.p.composer.slow.text)
		h.frame()
		h.now = h.now.Add(600 * time.Millisecond)
		h.frame()
	case "slow-enter":
		h.click(110, float32(h.size.Y-40))
		h.router.Queue(key.Event{Name: key.NameReturn, State: key.Press})
		h.frame()
	case "round-send":
		renderRoundSend(t, h)
	case "round-press":
		h.now = h.p.composer.control.held.Add(80 * time.Millisecond)
	case "round-hold":
		h.now = h.p.composer.control.held.Add(400 * time.Millisecond)
	case "round-hover":
		h.now = h.now.Add(time.Second)
	}
	im := h.screenshot(t)
	f, err := os.Create(os.Getenv("COMPOSER_PNG"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err = png.Encode(f, windowSurfacePNG(im)); err != nil {
		t.Fatal(err)
	}
}

func openComposerWalletMenu(t *testing.T, h *composerHarness) {
	t.Helper()
	h.chat, h.kind, h.chatTitle = mockstore.LandmarkChat, model.KindUser, "Анна Смирнова"
	h.p.composer.pickerOpen = false
	h.frame()
	h.p.composer.attach.click.Click()
	h.frame()
	h.now = h.now.Add(time.Second)
	h.frame()
	if !h.p.composer.attachOpen || !slices.Contains(h.p.composer.attachmentOrder(), attachGram) {
		t.Fatal("the paperclip menu did not offer a wallet transfer")
	}
}

func reviewComposerWallet(t *testing.T, h *composerHarness) {
	t.Helper()
	c := h.p.composer
	c.attachmentActions[attachGram].click.Click()
	h.frame()
	waitFor(t, "the demo recipient wallet", func() { h.frame() }, func() bool {
		return c.wallet.stage == chatWalletAmount
	})
	c.wallet.amount.editor.SetText("0,15")
	c.wallet.submit.click.Click()
	h.frame()
	waitFor(t, "the demo wallet quote", func() { h.frame() }, func() bool {
		return c.wallet.stage == chatWalletReview
	})
	if q := c.wallet.quote; q.Amount != 150_000_000 || q.Total != q.Amount || q.Fee != 0 ||
		!q.Gasless || q.FallbackFee != 494_942 || q.Target.ChatID != h.chat {
		t.Fatalf("mismatched transfer quote: %+v", q)
	}
}

func confirmComposerWallet(t *testing.T, h *composerHarness) {
	t.Helper()
	c := h.p.composer
	c.wallet.approve.click.Click()
	h.frame()
	waitFor(t, "the demo wallet receipt", func() { h.frame() }, func() bool {
		return !c.wallet.Shown()
	})
	messages := h.p.source.(*mockstore.Store).History(h.chat).Messages
	if last := messages[len(messages)-1]; last.Service == nil || last.Service.Kind != model.ServiceGramTransfer ||
		last.Service.Count != 150_000_000 || !last.Outgoing {
		t.Fatal("the confirmed wallet transfer did not produce a message in this chat")
	}
}

func TestComposerWalletTransfer(t *testing.T) {
	h := newComposerHarness(t)
	openComposerWalletMenu(t, h)
	store := h.p.source.(*mockstore.Store)
	previous := len(store.History(h.chat).Messages)
	reviewComposerWallet(t, h)
	if len(store.History(h.chat).Messages) != previous {
		t.Fatal("review submitted the transfer before confirmation")
	}
	confirmComposerWallet(t, h)
	if len(store.History(h.chat).Messages) != previous+1 {
		t.Fatal("confirmation must add exactly one transfer message")
	}
	if !store.WalletTransactions()[0].Gasless || store.WalletAccount().FreeTransfers != 4 {
		t.Fatal("a sponsored transfer must use one slot and appear in the Money history")
	}
}

// screenshot draws a frame of the harness on the GPU and returns its
// pixels, premultiplied, over a transparent window; without a GPU the
// test is skipped.
func (h *composerHarness) screenshot(t *testing.T) *image.RGBA {
	t.Helper()
	win, err := headless.NewWindow(h.size.X, h.size.Y)
	if err != nil {
		t.Skip("no GPU for headless rendering:", err)
	}
	defer win.Release()
	if err := win.Frame(h.frame()); err != nil {
		t.Fatal(err)
	}
	im := image.NewRGBA(image.Rectangle{Max: h.size})
	if err := win.Screenshot(im); err != nil {
		t.Fatal(err)
	}
	return im
}

// desktopStripes draws diagonal stripes over the whole frame, as a desktop
// behind the window.
func desktopStripes(gtx layout.Context) {
	size := gtx.Constraints.Max
	paint.FillShape(gtx.Ops, color.NRGBA{R: 0x20, G: 0x70, B: 0xd0, A: 0xff}, clip.Rect{Max: size}.Op())
	for x := -size.Y; x < size.X; x += 48 {
		var p clip.Path
		p.Begin(gtx.Ops)
		p.MoveTo(f32.Pt(float32(x), float32(size.Y)))
		p.LineTo(f32.Pt(float32(x+size.Y), 0))
		p.LineTo(f32.Pt(float32(x+size.Y+24), 0))
		p.LineTo(f32.Pt(float32(x+24), float32(size.Y)))
		p.Close()
		paint.FillShape(gtx.Ops, color.NRGBA{R: 0xf0, G: 0xb0, B: 0x30, A: 0xff}, clip.Outline{Path: p.End()}.Op())
	}
}
func TestComposerSmallWindows(t *testing.T) {
	h := newComposerHarness(t)
	for _, size := range []image.Point{image.Pt(260, 400), image.Pt(180, 240), image.Pt(80, 80)} {
		h.size = size
		h.p.composer.pickerOpen = true
		h.frame()
		h.p.composer.pickerOpen = false
		h.p.composer.form = 3
		h.frame()
		h.p.composer.form = 0
	}
}

// TestRenderComposerMotion saves frames of the context menus opening and
// of a picker tab switch, part way through, for looking at them:
//
//	COMPOSER_MOTION_PNG=/tmp/motion go test ./internal/messenger/ui -run RenderComposerMotion
func TestRenderComposerMotion(t *testing.T) { rendering(t, composerMotionRender) }

func composerMotionRender(t *testing.T) {
	prefix := os.Getenv("COMPOSER_MOTION_PNG")
	if prefix == "" {
		t.Skip("set COMPOSER_MOTION_PNG to a path prefix")
	}
	t.Chdir("../../..")
	win, err := headless.NewWindow(680, 720)
	if err != nil {
		t.Fatal(err)
	}
	defer win.Release()
	save := func(h *composerHarness, name string) {
		ops := h.frame()
		if err := win.Frame(ops); err != nil {
			t.Fatal(err)
		}
		im := image.NewRGBA(image.Rectangle{Max: h.size})
		if err := win.Screenshot(im); err != nil {
			t.Fatal(err)
		}
		f, err := os.Create(prefix + "-" + name + ".png")
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, im); err != nil {
			t.Fatal(err)
		}
	}
	// frames advances the harness's clock by n frames of 1/60 s.
	frames := func(h *composerHarness, n int) {
		for range n {
			h.frame()
		}
	}
	for _, menu := range []string{"picker", "attach", "picker-blur"} {
		h := newComposerHarness(t)
		h.chat = 2
		if strings.HasSuffix(menu, "-blur") {
			h.p.overlays = func() overlayPrefs { return overlayPrefs{menus: true, opacity: 0.5} }
		}
		frames(h, 2)
		if strings.HasPrefix(menu, "picker") {
			h.p.composer.pickerOpen = true
		} else {
			h.p.composer.attachOpen = true
		}
		frames(h, 4)
		save(h, menu+"-opening")
		frames(h, 30)
		save(h, menu+"-open")
	}
	// Press the emoji button, left of the microphone at the capsule's end,
	// and catch its ripple.
	h := newComposerHarness(t)
	h.chat = 2
	frames(h, 2)
	smile := f32.Pt(float32(h.size.X-16-56-28), float32(h.size.Y-12-28))
	h.router.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: smile})
	frames(h, 2)
	h.router.Queue(pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: smile})
	frames(h, 6)
	save(h, "ripple")

	// The first letter typed: the microphone shrinks and fades as Send
	// grows in its place, part way.
	h = newComposerHarness(t)
	h.chat = 2
	frames(h, 2)
	h.router.Queue(key.EditEvent{Text: "П"})
	frames(h, 3)
	save(h, "send-switching")

	h = newComposerHarness(t)
	h.chat = 2
	frames(h, 2)
	h.p.composer.pickerOpen = true
	frames(h, 30)
	// Switch from emoji to GIFs, as a click on the tab does.
	h.p.composer.tabs.Switch(int(h.p.composer.tab), int(model.PickerGIF))
	h.p.composer.tab = model.PickerGIF
	frames(h, 5)
	save(h, "tab-switching")

	// A message sent, in the middle of its flight from the composer.
	h = newComposerHarness(t)
	h.chat, h.animate = 2, true
	frames(h, 3)
	before := len(h.p.messages)
	h.p.composer.submit(h.chat, model.OutgoingMessage{Text: "Отправлено из композера"})
	for deadline := time.Now().Add(3 * time.Second); len(h.p.messages) == before && time.Now().Before(deadline); {
		time.Sleep(2 * time.Millisecond)
		h.frame()
	}
	frames(h, 2)
	save(h, "sending-start")
	frames(h, 6)
	save(h, "sending")
}

// emojiPage is an emoji tab with nothing of its own but the recent emoji.
// reply, when set, holds its response until the test has checked loading.
type emojiPage struct{ reply <-chan struct{} }

func (p emojiPage) Picker(ctx context.Context, r model.PickerRequest) (model.PickerPage, error) {
	if p.reply != nil {
		select {
		case <-p.reply:
		case <-ctx.Done():
			return model.PickerPage{}, ctx.Err()
		}
	}
	return model.PickerPage{Recent: []model.PickerItem{{ID: "emoji/🅰", Emoji: "🅰"}}}, nil
}
func (emojiPage) Send(context.Context, int64, model.OutgoingMessage) error { return nil }

func rowsItems(rows []pickerRow) map[string]bool {
	ids := map[string]bool{}
	for _, row := range rows {
		for _, item := range row.items {
			ids[item.ID] = true
		}
	}
	return ids
}

// The emoji tab has Telegram Desktop's seven sections, each with its title,
// and no emoji in two of them.
func TestEmojiSections(t *testing.T) {
	c := &messageComposer{tab: model.PickerEmoji}
	l := localization.For("en")
	rows := c.pickerRows(320, 40, l)
	var titles []string
	for _, row := range rows {
		if row.title != "" {
			titles = append(titles, row.title)
			if row.section != len(titles) {
				t.Fatalf("%q is section %d, want %d", row.title, row.section, len(titles))
			}
		}
	}
	want := []string{"Emoji & People", "Nature", "Food & Drink", "Activity", "Travel & Places", "Objects", "Symbols & Flags"}
	if strings.Join(titles, "|") != strings.Join(want, "|") {
		t.Fatalf("the titles are %q", titles)
	}
	seen := map[string]int{}
	for _, row := range rows {
		for _, item := range row.items {
			if row.section == 0 {
				t.Fatalf("%q is in no section", item.Emoji)
			}
			if seen[item.Emoji] != 0 {
				t.Fatalf("%q is in sections %d and %d", item.Emoji, seen[item.Emoji], row.section)
			}
			seen[item.Emoji] = row.section
		}
	}
	// One of each kind: a face, an animal, a fruit, a ball, a car, a bulb, a
	// heart and a flag are where a user looks for them.
	for emoji, section := range map[string]int{"😀": 1, "🐶": 2, "🍎": 3, "⚽": 4, "🚗": 5, "💡": 6, "🇺🇦": 7, "🏁": 7} {
		if seen[emoji] != section && seen[emoji+"\ufe0f"] != section {
			t.Errorf("%q is in section %d, want %d", emoji, seen[emoji], section)
		}
	}
	if len(seen) < 1800 {
		t.Errorf("only %d emoji", len(seen))
	}
}

// The emoji tab, opened for the first time, does not show sections and then
// others above them: what shows while the page loads is still there when it
// has come, and the recent emoji, which come with it, are above the sections
// only once.
func TestEmojiPickerDoesNotReplaceWhatItShows(t *testing.T) {
	withEmojiPack(t, "🅰")
	h := newComposerHarness(t)
	h.chat = 2
	c := h.p.composer
	reply := make(chan struct{})
	c.source = emojiPage{reply: reply}
	h.frame()
	l := localization.For("en")
	c.pickerOpen = true
	c.request(l, false)
	h.frame()
	if !c.loading {
		t.Fatal("the page did not start to load")
	}
	before := rowsItems(c.pickerRows(320, 40, l))
	if len(before) != 0 {
		t.Fatalf("%d emoji shown while the page loads", len(before))
	}
	close(reply)
	for deadline := time.Now().Add(3 * time.Second); c.loading && time.Now().Before(deadline); {
		time.Sleep(5 * time.Millisecond)
		h.frame()
	}
	after := rowsItems(c.pickerRows(320, 40, l))
	if !after["emoji/🅰"] || !after["emoji/😀"] {
		t.Fatalf("the loaded tab shows %d emoji, without the recent one or the sections", len(after))
	}

	// A page that did not come leaves the sections, which need none.
	c.page, c.loading = model.PickerPage{}, false
	if !rowsItems(c.pickerRows(320, 40, l))["emoji/😀"] {
		t.Fatal("no emoji when Telegram sent none")
	}
}

// A button of the footer takes the list to its section, and the button of the
// section in view is the one that is lit.
func TestEmojiFooterGoesToSection(t *testing.T) {
	withEmojiPack(t, "🅰")
	h := newComposerHarness(t)
	h.chat = 2
	c := h.p.composer
	c.source = emojiPage{}
	h.frame()
	c.pickerOpen = true
	c.request(localization.For("en"), false)
	for deadline := time.Now().Add(3 * time.Second); (c.loading || len(c.page.Recent) == 0) && time.Now().Before(deadline); {
		time.Sleep(5 * time.Millisecond)
		h.frame()
	}
	for range 30 {
		h.frame()
	}
	rows := c.pickerRows(352, 40, localization.For("en"))
	// The footer's buttons are 44 dp wide from the picker's left edge; the
	// first is the recent, then the seven sections.
	button := func(n int) (float32, float32) { return 292 + 44*float32(n) + 22, 620 }
	x, y := button(4)
	h.click(x, y)
	for range 5 {
		h.frame()
	}
	if want := sectionRow(rows, 4); want <= 0 || c.list.Position.First != want {
		t.Fatalf("the list is at row %d, section 4 starts at %d", c.list.Position.First, want)
	}
}

// staleStore gives the picker's page kept first, and the one up to date
// once asked to refresh it.
type staleStore struct{ *mockstore.Store }

func (s staleStore) Picker(context.Context, model.PickerRequest) (model.PickerPage, error) {
	return model.PickerPage{Stale: true, Packs: []model.PickerPack{{ID: 1, Title: "kept"}}, Featured: []model.PickerPack{{ID: 9}}}, nil
}

func (s staleStore) RefreshPicker(context.Context, model.PickerRequest) (model.PickerPage, error) {
	return model.PickerPage{Packs: []model.PickerPack{{ID: 1, Title: "fresh"}, {ID: 2}}, Featured: []model.PickerPack{{ID: 9}}}, nil
}

// The picker shows the page kept at once, then the one up to date, which
// keeps the featured set shown in full.
func TestPickerShowsKeptThenFresh(t *testing.T) {
	c := newMessageComposer(staleStore{mockstore.New(time.Now(), 0)}, func() {})
	defer c.cancel()
	c.request(localization.For("en"), false)
	take := func() pickerResult {
		select {
		case r := <-c.results:
			return r
		case <-time.After(5 * time.Second):
			t.Fatal("no page")
			return pickerResult{}
		}
	}
	kept := take()
	if !kept.page.Stale || kept.refreshed || kept.page.Packs[0].Title != "kept" {
		t.Fatalf("first page %+v", kept)
	}
	fresh := take()
	if !fresh.refreshed || fresh.generation != kept.generation || len(fresh.page.Packs) != 2 {
		t.Fatalf("second page %+v", fresh)
	}
	shown := kept.page
	shown.Featured[0] = model.PickerPack{ID: 9, Complete: true, Items: []model.PickerItem{{ID: "a"}, {ID: "b"}}}
	keepFeatured(&fresh.page, shown)
	if !fresh.page.Featured[0].Complete || len(fresh.page.Featured[0].Items) != 2 {
		t.Fatalf("featured set shown lost: %+v", fresh.page.Featured)
	}
}

// paidStore is a store whose paid stickers cannot be sent, unless can.
type paidStore struct {
	*mockstore.Store
	can bool
}

func (s paidStore) HidesCustomEmoji(_, _ int64) bool { return false }
func (s paidStore) CannotSendPaid(int64, bool) bool  { return !s.can }
func (s paidStore) Picker(context.Context, model.PickerRequest) (model.PickerPage, error) {
	item := func(id string, paid bool) model.PickerItem {
		return model.PickerItem{ID: id, Media: model.Message{Kind: model.MessageSticker, Media: &model.MessageMedia{ID: id, Premium: paid}}}
	}
	return model.PickerPage{
		Recent:   []model.PickerItem{item("recent-paid", true), item("recent-free", false)},
		Packs:    []model.PickerPack{{ID: 1, Items: []model.PickerItem{item("paid", true), item("free", false)}}, {ID: 2, Title: "all paid", Items: []model.PickerItem{item("paid2", true)}}},
		Featured: []model.PickerPack{{ID: 3, Items: []model.PickerItem{item("paid3", true)}}},
	}, nil
}

// The calm takes paid stickers out of the panel at once, and only when they could
// not be sent; the page comes back whole when it no longer does.
func TestPickerHidesPaidWithTheCalm(t *testing.T) {
	for _, tc := range []struct {
		name string
		calm preferences.Calm
		can  bool
		hide bool
	}{
		{"not asked", preferences.Calm{On: true}, false, false},
		{"asked", preferences.Calm{On: true, HidePaid: true}, false, true},
		{"the calm off", preferences.Calm{HidePaid: true}, false, false},
		{"they can be sent", preferences.Calm{On: true, HidePaid: true}, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := newChatPage(paidStore{mockstore.New(time.Now(), 0), tc.can}, func() {})
			defer p.Close()
			c := p.composer
			c.pickerOpen = true
			l := localization.For("en")
			var last bool
			deadline := time.Now().Add(5 * time.Second)
			for time.Now().Before(deadline) {
				gtx := layout.Context{Ops: new(op.Ops), Now: time.Now(), Constraints: layout.Exact(image.Pt(400, 500)), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Values: map[string]any{}}
				wdk.InitMaterialThemeInContext(gtx, testTheme(gtx, schemes.SchemeBaselineLight()))
				withCalm(gtx, tc.calm)
				c.update(gtx, 5, l, p)
				c.pickerOpen = true
				if !c.pageLoaded && !c.loading {
					c.request(l, false)
				}
				if last = c.pageLoaded; last {
					break
				}
				time.Sleep(2 * time.Millisecond)
			}
			if !last {
				t.Fatal("no page")
			}
			// What was chosen here is among the recent ones, kept apart.
			c.recent[c.tab] = []model.PickerItem{{ID: "chosen-paid", Media: model.Message{Kind: model.MessageSticker, Media: &model.MessageMedia{ID: "chosen-paid", Premium: true}}}}
			var ids []string
			for _, row := range c.pickerRows(400, 60, l) {
				for _, item := range row.items {
					ids = append(ids, item.ID)
				}
			}
			if slices.Contains(ids, "chosen-paid") == tc.hide {
				t.Fatalf("chosen, hide %v: %v", tc.hide, ids)
			}
			paid := slices.Contains(ids, "paid") || slices.Contains(ids, "paid2") || slices.Contains(ids, "paid3") || slices.Contains(ids, "recent-paid")
			if paid == tc.hide || !slices.Contains(ids, "free") {
				t.Fatalf("hide %v: %v", tc.hide, ids)
			}
			if tc.hide && len(c.page.Packs) != 1 {
				t.Fatalf("a pack of nothing else stayed: %+v", c.page.Packs)
			}
		})
	}
}
