// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"bytes"
	"context"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"gio-mw/defaults/schemes"
	"gio-mw/exp"
	"gio-mw/token"
	"gio-mw/wdk"
	"gioui.org/io/input"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/mockstore"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/preferences"
	"komarugram/internal/messenger/secretchat"
	"komarugram/internal/messenger/secretview"
	"komarugram/internal/messenger/security"
)

type privateDemo struct {
	paid       map[int64]bool // custom emoji the account may not send
	photo      []byte
	files      *model.OutgoingFiles
	offline    bool
	upload     model.UploadStatus // of all that waits, if it has a size
	state      secretchat.Chat
	other      []secretchat.Chat
	history    []secretchat.Message
	actions    []secretchat.Action
	operations []secretchat.Operation
}

func (d *privateDemo) SecretUploadStatus(model.MessageKey) (model.UploadStatus, bool) {
	return d.upload, d.upload.Total > 0
}
func (*privateDemo) CancelSecretUpload(model.MessageKey) {}

func privateStickerPack() model.StickerSet {
	return model.StickerSet{Ref: model.StickerSetRef{Type: "id", ID: 77, ShortName: "TestCats"}, Title: "Коты", Count: 6,
		Items: []model.PickerItem{{Emoji: "😺"}, {Emoji: "😸"}, {Emoji: "😹"}, {Emoji: "😻"}, {Emoji: "😼"}, {Emoji: "😽"}}}
}

func (*privateDemo) StickerSet(_ context.Context, ref model.StickerSetRef) (model.StickerSet, error) {
	if ref.Type != "short_name" || ref.ShortName != "TestCats" {
		return model.StickerSet{}, secretchat.ErrOperation
	}
	return privateStickerPack(), nil
}
func (*privateDemo) SetStickerSetInstalled(context.Context, model.StickerSetRef, bool) error {
	return nil
}

func (d *privateDemo) SecretMedia(ctx context.Context, m model.Message) ([]byte, error) {
	if m.Key.ChatID == 0 && m.Media != nil && strings.HasPrefix(m.Media.ID, "test/emoji/") {
		return previewSource{}.Media(ctx, m)
	}
	if m.Key.ChatID != model.SecretDialogID(d.state.ID) || m.Media == nil || len(d.photo) == 0 {
		return nil, secretchat.ErrOperation
	}
	// Each read owns its plaintext. Closing the prefetch stream clears
	// that buffer before the viewer reads the same photo again.
	return slices.Clone(d.photo), nil
}
func (d *privateDemo) SecretPicker(_ context.Context, tab model.PickerTab) (model.PickerPage, error) {
	if tab != model.PickerEmoji {
		return model.PickerPage{}, nil
	}
	var items []model.PickerItem
	for id := range int64(6) {
		m, _ := d.CustomEmoji(context.Background(), id)
		items = append(items, model.PickerItem{ID: m.Media.ID, DocumentID: id, Custom: true, Emoji: "🙂", Media: m})
	}
	items[1].Keywords = "грин"
	return model.PickerPage{Packs: []model.PickerPack{{ID: 5, Title: "Рожицы", Items: items, Complete: true}}}, nil
}
func (*privateDemo) CustomEmoji(ctx context.Context, id int64) (model.Message, error) {
	m, err := previewSource{}.CustomEmoji(ctx, id)
	m.Media.StickerSet = &model.StickerSetRef{Type: "short_name", ShortName: "TestCats"}
	if id > 3 {
		m.Media.StickerSet = &model.StickerSetRef{Type: "short_name", ShortName: "Other"}
	}
	return m, err
}
func (d *privateDemo) HidesCustomEmoji(_, id int64) bool { return d.paid[id] }
func (*privateDemo) CannotSendPaid(int64, bool) bool     { return false }
func (d *privateDemo) SecretFiles(ctx context.Context, id int64, m model.OutgoingMessage) ([]secretchat.Message, error) {
	if id != model.SecretDialogID(d.state.ID) || m.Path == "" && m.Files == nil {
		return nil, secretchat.ErrOperation
	}
	d.files = m.Files
	return d.SecretMessages(ctx, id, secretchat.Operation{Kind: secretchat.SendFiles, Silent: m.Silent, Text: m.Text, ReplyTo: int(m.ReplyTo), Entities: m.Entities})
}

func (d *privateDemo) SecretStatus() (bool, bool, uint64) { return true, !d.offline, 1 }
func (d *privateDemo) SecretHasInbox() bool               { return true }
func (d *privateDemo) SecretPeerName(int64) string        { return "Анна Смирнова" }
func (d *privateDemo) SecretAction(_ context.Context, a secretchat.Action, id, peer int64) ([]secretchat.Chat, error) {
	if a != secretchat.List {
		d.actions = append(d.actions, a)
	}
	switch a {
	case secretchat.Start:
		d.state.State = secretchat.Waiting
		d.state.Peer = peer
	case secretchat.Accept:
		d.state.State, d.state.Ready, d.state.Readable = secretchat.Established, true, true
	case secretchat.Pin, secretchat.Unpin:
		d.state.Pinned = a == secretchat.Pin
	case secretchat.Discard:
		if i := slices.IndexFunc(d.other, func(c secretchat.Chat) bool { return model.SecretDialogID(c.ID) == id }); i < 0 {
			d.state = secretchat.Chat{}
		} else if d.other = slices.Clone(d.other); d.other[i].State != secretchat.Closed {
			// As the account does: closed for both, then removed.
			d.other[i] = secretchat.Chat{ID: d.other[i].ID, Peer: d.other[i].Peer, State: secretchat.Closed}
		} else {
			d.other = slices.Delete(d.other, i, i+1)
		}
	}
	if a == secretchat.List && d.state.ID == 0 && len(d.other) > 0 {
		return slices.Clone(d.other), nil
	}
	if d.state.ID == 0 {
		return nil, nil
	}
	if a == secretchat.List {
		return append([]secretchat.Chat{d.state}, d.other...), nil
	}
	return []secretchat.Chat{d.state}, nil
}
func (d *privateDemo) SecretMessages(_ context.Context, id int64, o secretchat.Operation) ([]secretchat.Message, error) {
	if o.Kind != secretchat.History {
		d.operations = append(d.operations, o)
	}
	switch o.Kind {
	case secretchat.OpenContent:
		d.history = slices.Clone(d.history)
		for i, m := range d.history {
			if m.RandomID == o.RandomID && !m.Outgoing && !m.Opened && m.TimedMedia() {
				d.history[i].Opened = true
				d.history[i].Expires = time.Now().Unix() + int64(m.TTL)
			}
		}
	case secretchat.ClearHistory:
		d.history = nil
	case secretchat.Delete:
		d.history = slices.DeleteFunc(slices.Clone(d.history), func(m secretchat.Message) bool { return slices.Contains(o.RandomIDs, m.RandomID) })
	case secretchat.SetTTL:
		d.state.TTL = o.TTL
	case secretchat.MarkRead:
		for i, m := range d.history {
			if !m.Outgoing && m.Date <= o.MaxDate {
				d.history[i].Read = true
			}
		}
		d.state.Unread = 0
	}
	return append([]secretchat.Message(nil), d.history...), nil
}

func demoSecretPage(screen string, state secretchat.State) *secretPage {
	d := &privateDemo{state: secretchat.Chat{ID: 91, State: state, Peer: 2, PeerLayer: 151, Ready: state == secretchat.Established, Readable: state == secretchat.Established, TTL: 30}}
	for i := range d.state.Verification {
		d.state.Verification[i] = byte(i*i + 19*i + 47)
	}
	p := &secretPage{store: d, invalidate: func() {}, enabled: true, online: true, provisioned: true}
	p.open(model.Chat{ID: model.SecretDialogID(91), Kind: model.KindSecret, SecretPeer: 2, Title: d.SecretPeerName(2)}, d.state, screen)
	now := int(time.Now().Unix())
	d.state.LastDate = int64(now - 3)
	d.history = []secretchat.Message{
		{LocalID: -2, RandomID: 43, Text: "Привет! Сверим ключи по телефону?", Date: now - 120, Read: true},
		{LocalID: 2, RandomID: 44, ReplyTo: -2, Text: "Да, позвоню через минуту.", Date: now - 104, Outgoing: true, Read: true},
		{LocalID: -3, RandomID: 45, Text: "Рисунок совпадает. Включила таймер на 30 секунд.", Date: now - 15, Read: true, TTL: 30},
		{LocalID: 3, RandomID: 46, Text: "И у меня совпадает!", Date: now - 3, Outgoing: true, TTL: 30, Delivered: true},
	}
	p.cancel = func() {}
	p.apply(secretSnapshot{chats: []secretchat.Chat{d.state}, messages: slices.Clone(d.history), revision: 1, listed: true}) // as a store gives them
	p.screen = screen
	p.dirty = false
	if screen == "start" {
		p.chat.ID = 0
		p.state = secretchat.Chat{}
		p.dialogs, p.messages = nil, nil
	}
	return p
}

func demoSecretChoices() *secretPage {
	p := demoSecretPage("start", secretchat.Established)
	d := p.store.(*privateDemo)
	now := time.Now().Unix()
	d.state.LastDate = now - 3600
	d.other = []secretchat.Chat{
		{ID: 92, Peer: 2, State: secretchat.Waiting, LastDate: now - 90000},
		{ID: 93, Peer: 2, State: secretchat.Established, Ready: true, Readable: true, Unread: 2, LastDate: now - 30},
		{ID: 94, Peer: 3, State: secretchat.Established, Ready: true, Readable: true, LastDate: now},
		{ID: 95, Peer: 2, State: secretchat.Closed},
		{ID: 96, Peer: 2, State: secretchat.Closing},
	}
	p.cancel = func() {}
	p.apply(secretSnapshot{chats: append([]secretchat.Chat{d.state}, d.other...), revision: 1, listed: true})
	return p
}

func TestSecretChatChoice(t *testing.T) {
	skipFrames(t)
	rendering(t, func(t *testing.T) {
		h := newColumnHarness(t, phoneSize)
		p := &h.a.secrets
		*p = *demoSecretChoices()
		d := p.store.(*privateDemo)
		d.offline = true
		h.frame()
		chats := p.existingChats()
		if len(chats) != 3 || chats[0].state.ID != 93 || chats[1].state.ID != 91 || chats[2].state.ID != 92 {
			t.Fatal("expected only this peer's open chats, most recent first")
		}
		if p.messages != nil || !h.shows(h.a.catalog().T("secret_chat.choose")) {
			t.Fatal("choosing a chat needs no transcript")
		}
		clickLabel(t, &h.router, p.choice(chats[1]).label, 0)
		h.frame()
		waitFor(t, "chosen private history", h.frame, func() bool {
			return p.page != nil && len(p.page.messages) > 0
		})
		if p.chat.ID != model.SecretDialogID(91) || !h.shows(d.history[0].Text) || len(d.actions) != 0 || len(d.operations) != 0 {
			t.Fatal("opening the chosen chat should only read its local history")
		}
		p.open(model.Chat{Kind: model.KindSecret, SecretPeer: 2}, secretchat.Chat{}, "start")
		waitFor(t, "existing conversations", h.frame, func() bool { return !p.dirty && p.results == nil })
		clickLabel(t, &h.router, p.choice(p.existingChats()[2]).label, 0)
		h.frame()
		if p.screen != "chat" || p.state.State != secretchat.Waiting || p.chat.ID != model.SecretDialogID(92) || len(d.actions) != 0 {
			t.Fatal("opening a pending request should show its status")
		}
		p.open(model.Chat{Kind: model.KindSecret, SecretPeer: 4}, secretchat.Chat{}, "start")
		h.frame()
		if h.shows(h.a.catalog().T("secret_chat.choose")) || !h.shows(h.a.catalog().T("secret_chat.start")) {
			t.Fatal("other users' chats changed the first chat prompt")
		}
	})
}

func TestSecretPageInput(t *testing.T) {
	skipFrames(t)
	rendering(t, func(t *testing.T) {
		p := demoSecretPage("chat", secretchat.Established)
		d := p.store.(*privateDemo)
		l := localization.For("en")
		var router input.Router
		manager, err := security.OpenPath(filepath.Join(t.TempDir(), "security.json"), &renderTPM{access: security.Access{Kind: security.AccessReady}})
		if err != nil {
			t.Fatal(err)
		}
		a := &App{security: newSecurityView(manager, func() {})}
		frame := func() {
			settleBubble()
			gtx := layout.Context{Ops: new(op.Ops), Source: router.Source(), Now: time.Now(), Constraints: layout.Exact(image.Pt(760, 660)), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Values: map[string]any{}}
			wdk.InitMaterialThemeInContext(gtx, testTheme(gtx, schemes.SchemeBaselineLight()))
			overlay := p.update(a, gtx)
			if p.inChat() {
				p.layoutConversation(a, gtx, l, false)
			} else if overlay {
				p.layout(gtx, l)
			} else if len(p.dialogs) != 0 {
				p.layoutRow(gtx, l, false, &chatList{}, p.dialogs[0])
			}
			router.Frame(gtx.Ops)
		}
		frame()
		clickLabel(t, &router, l.T("secret_chat.key_title"), 0)
		frame()
		if p.screen != "key" {
			t.Fatal("key not shown")
		}
		clickLabel(t, &router, l.T("page.back"), 0)
		frame()
		draft := p.page.composer.draft(p.chat.ID)
		msg := p.page.messages[0]
		if actions := p.page.menuActions(msg); !slices.Equal(actions, []menuAction{actionReply, actionCopyText, actionDelete, actionSelect}) || p.page.messages[1].ReplyToMessageID != msg.Key.MessageID {
			t.Fatal("private message menu or reply target")
		}
		p.page.menuDo(layout.Context{Ops: new(op.Ops), Source: router.Source()}, actionReply, msg, l)
		draft.editor.SetText("only here")
		frame()
		draft.editor.SetCaret(0, 4)
		p.page.composer.applyFormat(layout.Context{Ops: new(op.Ops), Source: router.Source()}, draft, formatAction{kind: model.EntityBold})
		clickLabel(t, &router, l.T("composer.send"), 0)
		frame()
		settleBubble()
		frame()
		if len(d.operations) != 1 || d.operations[0].Kind != secretchat.SendText || d.operations[0].ReplyTo != -2 || d.operations[0].Text != "only here" || len(d.operations[0].Entities) != 1 || d.operations[0].Entities[0].Kind != model.EntityBold || p.page.composer.draft(p.chat.ID).editor.Text() != "" {
			t.Fatal("private send")
		}
		p.clear()
		if p.messages != nil || p.page != nil || p.data != nil || p.state.Verification != (secretchat.Verification{}) || p.dialogs != nil {
			t.Fatal("retained private view")
		}

		p = demoSecretPage("chat", secretchat.Established)
		d = p.store.(*privateDemo)
		// The set can open even if the sticker itself could not load.
		p.messages = p.messages[:1]
		p.messages[0].Text = ""
		p.messages[0].Attachment = &secretchat.Attachment{Kind: model.MessageSticker, Media: &model.MessageMedia{ID: "secret/demo", MIMEType: "image/webp", Width: 128, Height: 128, StickerSet: &model.StickerSetRef{Type: "short_name", ShortName: "TestCats"}}}
		frame()
		frame()
		clickLabel(t, &router, l.T("stickers.open"), 0)
		frame()
		waitFor(t, "private set preview", frame, func() bool { return p.page.stickers.pack != nil || p.page.stickers.err != nil })
		if !p.page.stickers.modal.Shown() || p.page.stickers.pack == nil || p.page.stickers.pack.Title != "Коты" || len(d.operations) != 0 {
			t.Fatal("private sticker preview", p.page.stickers.err)
		}
		p.clear()
		p = demoSecretPage("chat", secretchat.Invited)
		d = p.store.(*privateDemo)
		p.leave()
		frame()
		clickLabel(t, &router, l.T("secret_chat.title")+", "+d.SecretPeerName(2), 0)
		frame()
		waitFor(t, "invitation", frame, func() bool { return p.screen == "chat" && p.results == nil })
		clickLabel(t, &router, l.T("secret_chat.accept"), 0)
		frame()
		if p.screen != "setup" || len(d.actions) != 0 {
			t.Fatal("invitation bypassed protection")
		}
		p.dirty = true
		frame()
		waitFor(t, "refreshed invitation", frame, func() bool { return p.results == nil })
		if p.screen != "setup" {
			t.Fatal("refresh interrupted protection")
		}
		if err := manager.Enable(t.Context(), "test password"); err != nil {
			t.Fatal(err)
		}
		frame()
		waitFor(t, "explicit confirmation", frame, func() bool { return p.screen == "chat" && p.results == nil })
		if len(d.actions) != 0 {
			t.Fatal("enabling protection accepted the invitation")
		}
		clickLabel(t, &router, l.T("secret_chat.accept"), 0)
		frame()
		waitFor(t, "acceptance", frame, func() bool { return p.results == nil })
		if !p.state.Ready || len(d.actions) != 1 || d.actions[0] != secretchat.Accept {
			t.Fatal("acceptance did not open the conversation")
		}
		clickLabel(t, &router, l.T("chat_menu.more"), 0)
		frame()
		time.Sleep(time.Second)
		frame()
		clickLabel(t, &router, l.T("secret_chat.timer"), 0)
		frame()
		frame()
		clickLabel(t, &router, l.T("secret_chat.t10"), 0)
		frame()
		waitFor(t, "timer", frame, func() bool { return p.results == nil })
		if p.state.TTL != 10 || len(d.operations) != 1 || d.operations[0].Kind != secretchat.SetTTL {
			t.Fatal("timer action")
		}
		d.history[2].Read = false
		d.state.Unread = 1
		p.dirty = true
		frame()
		waitFor(t, "unread history", frame, func() bool { return p.results == nil })
		if p.readThrough == 0 || len(d.operations) != 1 {
			t.Fatal("receipt while unfocused")
		}
		a.focused = true
		frame()
		waitFor(t, "read receipt", frame, func() bool { return p.results == nil })
		if len(d.operations) != 2 || d.operations[1].Kind != secretchat.MarkRead || p.chat.Unread != 0 {
			t.Fatalf("expected one read receipt after the timer change, got %d operations and %d unread", len(d.operations), p.chat.Unread)
		}
		clickLabel(t, &router, l.T("composer.attach"), 0)
		frame()
		time.Sleep(time.Second)
		frame()
		clickLabel(t, &router, l.T("composer.place"), 0)
		frame()
		c := p.page.composer
		if c.form != attachPlace+1 {
			t.Fatal("missing private coordinates form")
		}
		c.title.SetText("55,75")
		c.path.SetText("37.62")
		time.Sleep(time.Second)
		frame()
		c.confirm.click.Click()
		frame()
		waitFor(t, "private location", frame, func() bool { return p.results == nil })
		if len(d.operations) != 3 || d.operations[2].Kind != secretchat.SendFiles || len(d.operations[2].Files) != 1 || d.operations[2].Files[0].Place == nil || d.operations[2].Files[0].Place.Lat != 55.75 {
			t.Fatal("location did not use private sender")
		}
		search := &p.page.chatSearch
		search.open = true
		search.start(p.page, "СВЕРИМ")
		if search.count != 1 || search.results[0].Key.MessageID != -2 || search.results[0].Text != "" {
			t.Fatal("private search")
		}
		p.messages[0].Expires = time.Now().Unix()
		p.prepare(a, layout.Context{Now: time.Now(), Ops: new(op.Ops)}, l)
		if search.count != 0 || len(search.results) != 0 {
			t.Fatal("search retained expired result")
		}
		p.page.closeChatSearch()
		draft = c.draft(p.chat.ID)
		draft.editor.SetText("  😺 caption ")
		frame()
		draft.reply = &p.data.history.Messages[1]
		draft.entities = []model.Entity{{Kind: model.EntitySpoiler, Offset: 5, Length: 7}}
		c.files.addPaths(c, []string{pictureFile(t, t.TempDir(), "test.png", 120, 85, 1)}, false)
		waitFor(t, "private photo selection", frame, func() bool { return c.files.ready() })
		c.sendFiles(l)
		waitFor(t, "private photo", frame, func() bool { return !c.draft(p.chat.ID).sending })
		if len(d.operations) != 4 || d.operations[3].Kind != secretchat.SendFiles || d.operations[3].Text != "😺 caption" || d.operations[3].ReplyTo != -3 || len(d.operations[3].Entities) != 1 || d.operations[3].Entities[0].Offset != 3 {
			t.Fatal("photo bypassed private sender")
		}
		p.clear()
		p = demoSecretChoices()
		d = p.store.(*privateDemo)
		frame()
		// The server assigns a new ID, distinct from every existing choice.
		d.state = secretchat.Chat{ID: 97}
		clickLabel(t, &router, l.T("secret_chat.start_new"), 0)
		frame()
		waitFor(t, "additional private chat", frame, func() bool { return p.results == nil })
		if p.chat.ID != model.SecretDialogID(97) || p.chat.SecretPeer != 2 || !slices.Equal(d.actions, []secretchat.Action{secretchat.Start}) {
			t.Fatal("new chat button did not create a separate conversation")
		}
		p.clear()
		p = demoSecretPage("start", secretchat.Waiting)
		d = p.store.(*privateDemo)
		frame()
		clickLabel(t, &router, l.T("secret_chat.start"), 0)
		frame()
		waitFor(t, "outgoing request", frame, func() bool { return p.results == nil })
		if p.screen != "chat" || p.state.State != secretchat.Waiting || p.chat.ID != model.SecretDialogID(91) || p.chat.SecretPeer != 2 || len(d.actions) != 1 || d.actions[0] != secretchat.Start {
			t.Fatal("outgoing request")
		}
		clickLabel(t, &router, l.T("secret_chat.discard"), 0)
		frame()
		if p.screen != "discard" || len(d.actions) != 1 {
			t.Fatal("closing needs confirmation")
		}
		clickLabel(t, &router, l.T("secret_chat.discard"), 0)
		frame()
		waitFor(t, "closed chat", frame, func() bool { return p.screen == "" && p.results == nil })
		if len(d.actions) != 2 || d.actions[1] != secretchat.Discard {
			t.Fatal("discard request")
		}
	})
}

func TestRenderSecretChats(t *testing.T) {
	rendering(t, func(t *testing.T) {
		dir := os.Getenv("ACCOUNTS_PNG_DIR")
		if dir == "" {
			t.Skip("set ACCOUNTS_PNG_DIR")
		}
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
		l := localization.For("ru")
		for _, tc := range []struct {
			name, screen string
			state        secretchat.State
			hover        string
		}{
			{"active", "chat", secretchat.Established, "secret_chat.t30"},
			{"attachments", "chat", secretchat.Established, "composer.contact"},
			{"location", "chat", secretchat.Established, "composer.cancel"},
			{"contact", "chat", secretchat.Established, "composer.send"},
			{"cards", "chat", secretchat.Established, ""},
			{"search", "chat", secretchat.Established, ""},
			{"format", "chat", secretchat.Established, ""},
			{"stickers", "chat", secretchat.Established, "stickers.close"},
			{"picker", "chat", secretchat.Established, ""},
			{"empty", "chat", secretchat.Established, "secret_chat.key"},
			{"setup", "setup", secretchat.Invited, ""},
			{"phone", "chat", secretchat.Established, "composer.send"},
			{"consent", "chat", secretchat.Established, "preview.fetch"},
			{"send-menu", "chat", secretchat.Established, "schedule.silent"},
			{"offline", "chat", secretchat.Established, ""},
			{"pending", "chat", secretchat.Established, ""},
			{"stopped", "chat", secretchat.Established, ""},
			{"timed", "chat", secretchat.Established, ""},
			{"timed-download", "chat", secretchat.Established, ""},
			{"countdown", "chat", secretchat.Established, ""},
			{"countdown-dark", "chat", secretchat.Established, ""},
			{"timed-upload", "chat", secretchat.Established, ""},
			{"dark", "chat", secretchat.Established, "secret_chat.key_title"},
			{"transparent", "chat", secretchat.Established, ""},
			{"key", "key", secretchat.Established, "page.back"},
			{"options", "chat", secretchat.Established, "secret_chat.timer"},
			{"events", "chat", secretchat.Established, ""},
			{"timer", "timer", secretchat.Established, "secret_chat.t10"},
			{"delete", "chat", secretchat.Established, "history.cancel"},
			{"delete-phone", "chat", secretchat.Established, "delete.confirm"},
			{"selection", "chat", secretchat.Established, "history.select_delete"},
			{"delete-selected", "chat", secretchat.Established, "delete.confirm"},
			{"start", "start", secretchat.Established, "secret_chat.start"},
			{"choose", "start", secretchat.Established, "secret_chat.start_new"},
			{"choose-phone", "start", secretchat.Established, ""},
			{"invite", "chat", secretchat.Invited, "secret_chat.accept"},
			{"decline", "discard", secretchat.Invited, "secret_chat.decline"},
			{"waiting", "chat", secretchat.Waiting, ""},
			{"closed", "chat", secretchat.Closed, ""},
			{"closed-kept", "chat", secretchat.Established, ""},
			{"remove", "remove", secretchat.Closed, "secret_chat.remove"},
			{"row", "chat", secretchat.Invited, ""},
			{"narrow", "chat", secretchat.Established, ""},
		} {
			p := demoSecretPage(tc.screen, tc.state)
			if tc.name == "choose" || tc.name == "choose-phone" {
				p = demoSecretChoices()
			}
			size := image.Pt(920, 740)
			if tc.name == "consent" || tc.name == "phone" || tc.name == "choose-phone" || tc.name == "delete-phone" || tc.name == "invite" || tc.name == "timer" || tc.name == "location" || tc.name == "contact" || tc.name == "attachments" {
				size = image.Pt(400, 730)
			}
			if tc.name == "closed-kept" {
				size = image.Pt(400, 730)
				p.state.State, p.state.Ready, p.state.Kept = secretchat.Closed, false, true
				p.state.Verification = secretchat.Verification{}
			}
			if tc.name == "events" {
				on, off := 13, 0
				p.messages[2].Timer, p.messages[3].Timer = &on, &off
				for i := 2; i < 4; i++ {
					p.messages[i].Text = ""
					p.messages[i].TTL = 0
					p.messages[i].Read = true
				}
			}
			if tc.name == "format" {
				p.messages[0].Entities = []model.Entity{{Kind: model.EntityBold, Length: 7}}
				p.messages[1].Entities = []model.Entity{{Kind: model.EntityItalic, Offset: 4, Length: 7}}
				p.messages[2].Entities = []model.Entity{{Kind: model.EntitySpoiler, Offset: 8, Length: 9}}
				p.messages[3].Entities = []model.Entity{{Kind: model.EntityCode, Length: len([]rune(p.messages[3].Text))}}
			}
			if tc.name == "cards" {
				p.messages[0].Text, p.messages[1].Text, p.messages[2].Text = "", "", ""
				p.messages[0].Attachment = &secretchat.Attachment{Contact: &model.Contact{FirstName: "Анна", Phone: "+12025550123"}}
				p.messages[1].Attachment = &secretchat.Attachment{Place: &model.Place{Lat: 55.75, Long: 37.62}}
				p.messages[2].Attachment = &secretchat.Attachment{Kind: model.MessageFile, Media: &model.MessageMedia{ID: "secret/demo", FileName: "example.pdf", Size: 15323}}
			}
			if tc.name == "row" {
				size = image.Pt(375, 80)
			}
			if tc.name == "narrow" {
				size = image.Pt(78, 80)
			}
			if tc.name == "offline" {
				p.online = false
				p.store.(*privateDemo).offline = true
			}
			if tc.name == "pending" || tc.name == "stopped" {
				p.state.Stuck = tc.name == "stopped"
				p.messages = append(p.messages[:2], secretchat.Message{LocalID: 4, RandomID: 47, Outgoing: true, Attachment: demoPendingFile()},
					secretchat.Message{LocalID: 5, RandomID: 48, Outgoing: true, Text: "И текст следом"})
			}
			if strings.HasPrefix(tc.name, "countdown") {
				now := time.Now().Unix()
				p.messages[1].TTL, p.messages[1].Expires = 604800, now+300000
				p.messages[2].Expires = now + 22
				p.messages[3].Read, p.messages[3].Expires = true, now+7
				p.messages = append(p.messages, secretchat.Message{LocalID: 4, RandomID: 47, Outgoing: true, Read: true, TTL: 3600, Expires: now + 2000, Date: int(now), Attachment: demoPendingFile()})
			}
			if tc.name == "timed-download" {
				var thumb bytes.Buffer
				if err := jpeg.Encode(&thumb, gradientImage(90, 60, 1), nil); err != nil {
					t.Fatal(err)
				}
				p.messages = append(p.messages[:1],
					secretchat.Message{LocalID: -4, RandomID: 47, Read: true, TTL: 10, Attachment: &secretchat.Attachment{
						Kind: model.MessageVideo, Media: &model.MessageMedia{ID: "secret/timed", FileName: "video.mp4", MIMEType: "video/mp4", Duration: 14 * time.Second, Size: 24 << 20, Width: 960, Height: 640, Preview: thumb.Bytes()}}},
					secretchat.Message{LocalID: -5, RandomID: 48, Read: true, TTL: 10, Attachment: &secretchat.Attachment{
						Kind: model.MessageVoice, Media: &model.MessageMedia{ID: "secret/voice", MIMEType: "audio/ogg", Duration: 5 * time.Second, Size: 40 << 10}}})
				p.opening = &secretOpening{message: model.Message{Key: model.MessageKey{ChatID: p.chat.ID, MessageID: -4}}, ready: make(chan error), cancel: func() {}}
				p.opening.progress.Store(9 << 20)
			}
			if tc.name == "timed" || tc.name == "timed-upload" {
				if tc.name == "timed-upload" {
					p.store.(*privateDemo).upload = model.UploadStatus{Done: 400 << 10, Total: 1 << 20}
				}
				var thumb bytes.Buffer
				if err := jpeg.Encode(&thumb, gradientImage(90, 60, 1), nil); err != nil {
					t.Fatal(err)
				}
				p.messages = append(p.messages[:1], secretchat.Message{LocalID: 4, RandomID: 47, Outgoing: true, TTL: 10, Attachment: &secretchat.Attachment{
					Kind: model.MessagePhoto, Media: &model.MessageMedia{ID: "secret/timed", FileName: "photo.jpg", MIMEType: "image/jpeg", Size: 1 << 20, Width: 960, Height: 640, Preview: thumb.Bytes()}}})
			}
			if tc.name == "transparent" {
				p.state.TTL = 0
				p.messages = p.messages[:2]
			}
			if tc.name == "empty" {
				p.messages = nil
			}
			if tc.name == "setup" {
				manager, err := security.OpenPath(filepath.Join(t.TempDir(), "security.json"), &renderTPM{access: security.Access{Kind: security.AccessReady}})
				if err != nil {
					t.Fatal(err)
				}
				p.setup = newSecurityView(manager, func() {})
			}
			a := &App{oneColumn: tc.name == "phone"}
			var router input.Router
			step := 0
			renderPNG(t, filepath.Join(dir, "private-"+tc.name+".png"), size, 6, func(gtx layout.Context) {
				gtx.Now = gtx.Now.Add(time.Duration(step) * 100 * time.Millisecond)
				gtx.Source = router.Source()
				if tc.name == "dark" || tc.name == "countdown-dark" || tc.name == "transparent" || tc.name == "delete-phone" || tc.name == "choose-phone" {
					wdk.InitMaterialThemeInContext(gtx, testTheme(gtx, schemes.SchemeBaselineDark()))
					exp.Background(gtx)
				}
				if tc.name == "transparent" {
					// A bright desktop makes gaps between the header and history visible.
					fillRect(gtx, token.NewMatColorFromHexRGB(0x9CC58A), size)
					withWindowSurfaceOpacity(gtx, 30, true)
				}
				if tc.name == "row" || tc.name == "narrow" {
					p.screen = ""
					fillWindowSurface(gtx, scheme(gtx).Surface.Color, gtx.Constraints.Max)
					p.layoutRow(gtx, l, tc.name == "narrow", &chatList{}, p.dialogs[0])
				} else if p.inChat() {
					if step == 0 {
						p.prepare(a, gtx, l)
						p.page.composer.draft(p.chat.ID).editor.SetText("Проверка связи")
					}
					if step == 1 && tc.name == "options" {
						p.page.chatMenu.open = true
					}
					if step == 1 {
						c := p.page.composer
						switch tc.name {
						case "consent":
							const target = "https://example.org/article"
							c.draft(p.chat.ID).editor.SetText(target)
							c.consent.open(p.chat.ID, target, &model.OutgoingMessage{Text: target})
						case "selection", "delete-selected":
							for _, index := range []int{0, 1, 3} {
								p.page.menuDo(gtx, actionSelect, p.page.messages[index], l)
							}
							if tc.name == "delete-selected" {
								p.page.menuDo(gtx, actionDeleteSelected, p.page.messages[0], l)
							}
						case "delete", "delete-phone":
							p.page.menuDo(gtx, actionDelete, p.page.messages[0], l)
						case "stickers":
							set := privateStickerPack()
							p.page.stickers.chat = p.chat.ID
							p.page.stickers.setPack(&set)
							p.page.stickers.modal.Open()
						case "picker":
							set := privateStickerPack()
							c.tab = model.PickerStickers
							c.pickerOpen = true
							c.page = model.PickerPage{Packs: []model.PickerPack{{ID: set.Ref.ID, Title: set.Title, Ref: set.Ref, Items: set.Items, Complete: true}}}
						case "search":
							p.page.openChatSearch(gtx)
							p.page.chatSearch.field.SetText("ключи")
						case "attachments":
							c.attachOpen = true
						case "send-menu":
							c.sendMenu.show(gtx, c.targetFor(p.page, true, false))
						case "contact":
							c.form = attachContact + 1
							c.title.SetText("Анна")
							c.path.SetText("+12025550123")
						case "location":
							c.form = attachPlace + 1
						case "phone":
							c.draft(p.chat.ID).reply = &p.data.history.Messages[0]
						}
					}
					p.layoutConversation(a, gtx, l, false)
				} else {
					p.layout(gtx, l)
				}
				router.Frame(gtx.Ops)
				if step == 3 && tc.hover != "" {
					hoverLabel(t, &router, l.T(tc.hover))
				}
				if step == 3 && tc.name == "choose-phone" {
					hoverLabel(t, &router, p.choice(p.existingChats()[0]).label)
				}
				if step == 3 && tc.name == "picker" {
					hoverLabel(t, &router, l.T("composer.view_pack")+" "+privateStickerPack().Title)
				}
				if step == 1 && (tc.name == "row" || tc.name == "narrow") {
					hoverLabel(t, &router, l.T("secret_chat.title")+", "+p.chat.Title)
				}
				step++
			})
			p.clear()
		}
		var images imageOps
		info := newChatInfo(mockstore.New(time.Now(), 0), &images, func() {})
		defer info.Destroy()
		info.offerSecret = func(model.Chat) bool { return true }
		info.drawAvatar = avatar
		info.Open(model.Chat{ID: 2, Kind: model.KindUser, Title: "Анна Смирнова"})
		awaitShared(t, info)
		var router input.Router
		start := time.Now()
		renderInfoFrames(t, filepath.Join(dir, "private-profile.png"), image.Pt(900, 1150), false, &images, func(gtx layout.Context) {
			gtx.Source = router.Source()
			info.Layout(gtx, l, false)
			router.Frame(gtx.Ops)
			if gtx.Now.Sub(start) == time.Second {
				hoverLabel(t, &router, l.T("secret_chat.start"))
			}
		})
		info.secretView = demoSecretPage("chat", secretchat.Established)
		defer info.secretView.clear()
		info.secretView.data = &secretConversation{id: info.secretView.chat.ID, history: model.History{Revision: 1, Messages: demoPrivateMedia(info.secretView.chat.ID)}}
		info.Open(model.Chat{ID: 2, Kind: model.KindUser, Title: "Анна Смирнова"})
		start = time.Now()
		renderInfoFrames(t, filepath.Join(dir, "private-details.png"), image.Pt(900, 1150), false, &images, func(gtx layout.Context) {
			gtx.Source = router.Source()
			info.Layout(gtx, l, false)
			router.Frame(gtx.Ops)
			if gtx.Now.Sub(start) == time.Second {
				hoverLabel(t, &router, l.T("secret_chat.timer"))
			}
		})
		h := newColumnHarness(t, image.Pt(1210, 790))
		h.a.secrets = *demoSecretPage("chat", secretchat.Established)
		h.frame()
		h.a.secrets.page.composer.draft(h.a.secrets.chat.ID).editor.SetText("Проверка связи")
		h.idle(time.Second)
		img, err := renderSnapshot(&h.ops, h.size)
		if err != nil {
			t.Fatal(err)
		}
		out, err := os.Create(filepath.Join(dir, "private-window.png"))
		if err != nil {
			t.Fatal(err)
		}
		defer out.Close()
		if err := png.Encode(out, img); err != nil {
			t.Fatal(err)
		}

		h = newColumnHarness(t, phoneSize)
		p := &h.a.secrets
		*p = *demoSecretPage("chat", secretchat.Established)
		p.messages[0].Text, p.messages[0].Entities = "🙂 Свои эмодзи 🙂", []model.Entity{{Kind: model.EntityEmoji, Length: 2, DocumentID: 1}, {Kind: model.EntityEmoji, Offset: u16Len("🙂 Свои эмодзи "), Length: 2, DocumentID: 2}}
		h.frame()
		c := p.page.composer
		d := c.draft(p.chat.ID)
		d.editor.SetText("Отвечу тем же 🙂")
		c.textChanged(d)
		d.entities = []model.Entity{{Kind: model.EntityEmoji, Offset: u16Len("Отвечу тем же "), Length: 2, DocumentID: 1}}
		c.tab, c.pickerOpen = model.PickerEmoji, true
		c.request(l, false)
		waitFor(t, "the emoji sets", h.frame, func() bool { return len(c.page.Packs) == 1 })
		c.selectedPack = 5
		for _, name := range []string{"emoji-picker", "emoji"} {
			// The pictures come between frames.
			for range 60 {
				h.frame()
				time.Sleep(10 * time.Millisecond)
				h.idle(time.Second / 30)
			}
			if img, err = renderSnapshot(&h.ops, h.size); err != nil {
				t.Fatal(err)
			}
			var picture bytes.Buffer
			if err := png.Encode(&picture, img); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "private-"+name+".png"), picture.Bytes(), 0o644); err != nil {
				t.Fatal(err)
			}
			c.pickerOpen = false
		}
		h.messageMenu(p.page, 0)
		for range 60 {
			h.frame()
			time.Sleep(10 * time.Millisecond)
			h.idle(time.Second / 30)
		}
		hoverLabel(t, &h.router, p.page.menuLabel(actionEmojiPacks, l))
		h.idle(time.Second)
		if img, err = renderSnapshot(&h.ops, h.size); err != nil {
			t.Fatal(err)
		}
		var picture bytes.Buffer
		if err := png.Encode(&picture, img); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "private-emoji-menu.png"), picture.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
	})
}

func TestSecretDialogOrder(t *testing.T) {
	at := func(seconds int64) time.Time { return time.Unix(seconds, 0) }
	h := newListHarness(t, []model.Chat{
		{ID: 1, Kind: model.KindUser, Title: "Pinned", Pinned: true, PinRank: 1, LastTime: at(1)},
		{ID: 2, Kind: model.KindUser, Title: "Draft", LastTime: at(2), Draft: &model.Draft{Text: "draft", Date: at(40)}},
		{ID: 3, Kind: model.KindUser, Title: "Older", LastTime: at(20)},
	})
	p := demoSecretPage("", secretchat.Established)
	defer p.clear()
	h.list.secrets = p
	d := p.dialogs[0]
	d.LastTime, d.Unread = at(30), 1
	private := h.l.T("secret_chat.title") + ", " + d.Title
	check := func(labels ...string) {
		t.Helper()
		h.frames(1)
		tree := semanticsOf(&h.router)
		previous := -1
		for _, label := range labels {
			rows := tree.labeled(label)
			if len(rows) == 0 || rows[0].Desc.Bounds.Min.Y <= previous {
				t.Fatalf("dialog %q out of order, want %v", label, labels)
			}
			previous = rows[0].Desc.Bounds.Min.Y
		}
	}
	check("Pinned", "Draft", private, "Older")
	d.LastTime = at(50)
	check("Pinned", private, "Draft", "Older")
	d.LastTime = at(10)
	check("Pinned", "Draft", "Older", private)
	d.Pinned = true
	check("Pinned", private, "Draft", "Older")
	if matches := p.matching(" смИРн "); len(matches) != 1 || matches[0] != d || len(p.matching("ключи")) != 0 {
		t.Fatal("secret name search")
	}
}

func TestSecretDeleteSelection(t *testing.T) {
	skipFrames(t)
	rendering(t, func(t *testing.T) {
		h := newColumnHarness(t, phoneSize)
		p := &h.a.secrets
		*p = *demoSecretPage("chat", secretchat.Established)
		d := p.store.(*privateDemo)
		p.messages = slices.Clone(d.history)
		l := h.a.catalog()
		h.frame()
		page := p.page
		// Drag across incoming, outgoing and incoming messages. The IDs
		// in display order are -2, 2, -3, 3.
		drag := func(kind pointer.Kind, row int) {
			at := h.middle(d.history[row].Text, 0)
			at.X = 2
			h.router.Queue(pointer.Event{Kind: kind, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: at})
			h.frame()
		}
		drag(pointer.Press, 2)
		drag(pointer.Move, 0)
		drag(pointer.Release, 0)
		if page.selectionCount() != 3 || page.selection.selected[3] || !page.selection.selected[2] {
			t.Fatalf("private range selected %v", page.selection.selected)
		}
		h.escape()
		if !p.inChat() || page.selectionCount() != 0 {
			t.Fatal("Escape should only clear the selection")
		}
		at := h.middle(d.history[0].Text, 0)
		h.router.Queue(pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonSecondary, Position: at},
			pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: at})
		waitFor(t, "private message menu", h.frame, func() bool { return h.shows(l.T("menu.select")) })
		h.click(l.T("menu.select"), 0)
		h.tap(d.history[2].Text)
		h.click(d.history[3].Text, 0)
		if page.selectionCount() != 3 || page.selection.selected[2] {
			t.Fatalf("private selection by tap and click: %v", page.selection.selected)
		}
		if actions := page.menuActions(page.messages[0]); !slices.Equal(actions, []menuAction{actionDeleteSelected, actionClearSelection}) {
			t.Fatal("unexpected private selection actions", actions)
		}
		if rights := page.selectionRights(); rights.Save || rights.Forward || !rights.Delete || !rights.Everyone {
			t.Fatal("unexpected private selection rights", rights)
		}
		h.click(l.T("history.select_delete"), 0)
		if !h.shows(l.Count("delete.sure", 3, nil)) || !h.shows(l.T("secret_chat.delete_selected_hint")) || len(d.operations) != 0 {
			t.Fatal("missing confirmation for the whole selection")
		}
		p.messages[2].Expires = h.now.Unix()
		d.history = slices.Delete(d.history, 2, 3)
		h.frame()
		if !h.shows(l.Count("delete.sure", 2, nil)) || page.selectionCount() != 2 {
			t.Fatal("expiry did not update the pending selection")
		}
		h.escape()
		if page.deletion.modal.Shown() || page.selectionCount() != 2 || len(d.operations) != 0 {
			t.Fatal("dismissal should preserve the remaining selection")
		}
		page.menuDo(layout.Context{Ops: new(op.Ops), Source: h.router.Source()}, actionDeleteSelected, page.messages[0], l)
		h.frame()
		h.click(l.T("delete.confirm"), -1)
		waitFor(t, "private deletion", h.frame, func() bool { return !page.deletion.modal.Shown() && p.results == nil })
		if len(d.operations) != 1 || d.operations[0].Kind != secretchat.Delete || !slices.Equal(d.operations[0].RandomIDs, []int64{43, 46}) {
			t.Fatal("expected one private operation for the remaining selection")
		}
		if page.selectionCount() != 0 || len(page.messages) != 1 || !page.hasMessage(2) {
			t.Fatal("wrong messages left in private history")
		}
	})
}

func TestSecretDeleteDialog(t *testing.T) {
	skipFrames(t)
	rendering(t, func(t *testing.T) {
		h := newColumnHarness(t, phoneSize)
		p := &h.a.secrets
		*p = *demoSecretPage("chat", secretchat.Established)
		d := p.store.(*privateDemo)
		l := h.a.catalog()
		h.frame()
		page := p.page
		draft := page.composer.draft(p.chat.ID)
		draft.editor.SetText("keep this draft")
		ask := func(i int) {
			t.Helper()
			page.menuDo(layout.Context{Ops: new(op.Ops), Source: h.router.Source()}, actionDelete, page.messages[i], l)
			h.frame()
			if !p.inChat() || !page.deletion.modal.Shown() || !h.shows(d.history[0].Text) || !h.shows(l.T("secret_chat.delete_hint")) || h.shows(l.T("delete.self")) {
				t.Fatal("expected a confirmation for both participants over the open history")
			}
		}
		ask(0)
		h.tap(l.T("history.cancel"))
		if !p.inChat() || page.deletion.modal.Shown() || len(d.operations) != 0 {
			t.Fatal("cancelling did not return to the conversation")
		}
		ask(0)
		h.escape()
		if !p.inChat() || page.deletion.modal.Shown() || draft.editor.Text() != "keep this draft" || len(d.operations) != 0 {
			t.Fatal("dismissal left the chat, changed the draft or sent a deletion")
		}
		ask(2)
		p.messages[2].Expires = h.now.Unix()
		h.frame()
		if page.deletion.modal.Shown() || len(d.operations) != 0 {
			t.Fatal("confirmation survived message expiry")
		}
		ask(0)
		h.tap(l.T("delete.confirm"))
		waitFor(t, "private deletion", h.frame, func() bool { return !page.deletion.modal.Shown() && p.results == nil })
		if len(d.operations) != 1 || d.operations[0].Kind != secretchat.Delete || !slices.Equal(d.operations[0].RandomIDs, []int64{43}) || page.hasMessage(-2) || !p.inChat() || p.page != page {
			t.Fatal("confirmation did not delete just the chosen private message in place")
		}
	})
}

// A read reveals a timed message, and expiry removes it. Neither makes
// the other messages arrive again, even when the last ID is negative.
func TestSecretTimerDoesNotScrollHistory(t *testing.T) {
	skipFrames(t)
	rendering(t, func(t *testing.T) {
		h := newColumnHarness(t, phoneSize)
		h.now, h.animated = time.Now(), true
		fadeDeleted(t, h.a)
		p := &h.a.secrets
		*p = *demoSecretPage("chat", secretchat.Established)
		p.store.(*privateDemo).offline = true
		p.messages = p.messages[:3]
		// All rows are recent enough to qualify for the arrival animation.
		for i := range p.messages {
			p.messages[i].Date = int(h.now.Unix()) - 3 + i
		}
		p.messages[1].TTL, p.messages[1].Read = 30, false
		p.messages[2].Read = false
		h.frame()
		if p.page.messages[2].Text != h.a.catalog().T("secret_chat.hidden") {
			t.Fatal("timed message was not hidden before reading")
		}
		still := func(stage string) {
			t.Helper()
			if p.page.glide != nil || len(p.page.flights) != 0 {
				t.Errorf("%s started a scroll or replayed arrivals (count %d)", stage, len(p.page.flights))
			}
		}
		p.messages[2].Read, p.messages[2].Expires = true, h.now.Unix()+30
		p.refresh = true
		h.frame()
		if p.page.messages[2].Text != p.messages[2].Text {
			t.Fatal("read did not reveal the timed message")
		}
		still("read")
		h.now = h.now.Add(30 * time.Second)
		h.frame()
		if len(p.page.messages) != 2 {
			t.Fatal("timed message did not expire")
		}
		still("expiry")
		if len(p.page.leavings) != 1 || p.page.leavings[0].dissolves || p.page.leavings[0].rows[0].msg.Key.MessageID != -3 {
			t.Fatal("only the expired message should fade offline")
		}

		// A real arrival must still lift the history, even after an
		// outgoing message with a numerically greater ID.
		p.messages = append(p.messages, secretchat.Message{LocalID: -4, Text: "new", Date: int(h.now.Unix()), Read: true})
		p.refresh = true
		h.frame()
		if f := p.page.flights[-4]; f == nil || !f.arrival || len(p.page.flights) != 1 {
			t.Fatal("the new incoming message alone should rise")
		}
		// Delivery and read receipts can also change the status of an
		// earlier outgoing message while the incoming one is still rising.
		arrival := p.page.flights[-4]
		p.messages[1].Delivered = true
		p.refresh = true
		h.frame()
		if p.page.flights[-4] != arrival || len(p.page.flights) != 1 {
			t.Fatal("delivery changed the animation already in progress")
		}
		h.now = h.now.Add(time.Second)
		p.messages[1].Read, p.messages[1].Expires = true, h.now.Unix()+30
		p.refresh = true
		h.frame()
		still("outgoing read receipt")
	})
}

func fadeDeleted(t *testing.T, a *App) {
	t.Helper()
	if err := a.preferences.SetDeleteEffect(preferences.DeleteFade); err != nil {
		t.Fatal(err)
	}
}

func TestSecretLastMessagesLeave(t *testing.T) {
	skipFrames(t)
	rendering(t, func(t *testing.T) {
		h := newColumnHarness(t, phoneSize)
		fadeDeleted(t, h.a)
		p := &h.a.secrets
		*p = *demoSecretPage("chat", secretchat.Established)
		p.messages = p.messages[:2]
		h.frame()
		page := p.page
		page.selection.setRow(-2, true)
		page.selection.setRow(2, true)
		h.frame()
		h.click(h.a.catalog().T("history.select_delete"), 0)
		d := p.store.(*privateDemo)
		d.history = d.history[:2]
		h.animated = true
		h.click(h.a.catalog().T("delete.confirm"), -1)
		waitFor(t, "private history cleared", h.frame, func() bool { return len(page.messages) == 0 })
		if len(page.leavings) != 1 || len(page.leavings[0].rows) != 2 || page.moves != nil {
			t.Fatal("the last two messages should leave together")
		}
		h.now = h.now.Add(leaveMove)
		h.frame()
		if len(page.leavings) != 0 || !h.shows(h.a.catalog().T("secret_chat.key")) {
			t.Fatal("empty history did not replace the effect")
		}
	})
}

func TestSecretDeletionAndArrival(t *testing.T) {
	skipFrames(t)
	rendering(t, func(t *testing.T) {
		h := newColumnHarness(t, phoneSize)
		h.now, h.animated = time.Now(), true
		fadeDeleted(t, h.a)
		p := &h.a.secrets
		*p = *demoSecretPage("chat", secretchat.Established)
		d := p.store.(*privateDemo)
		h.frame()
		// The peer deleted one message and sent another between frames.
		d.history = append(slices.Clone(d.history[1:]), secretchat.Message{LocalID: -4, Text: "new", Read: true, Date: int(h.now.Unix())})
		p.dirty = true
		h.frame()
		waitFor(t, "new private message", h.frame, func() bool { return p.page.hasMessage(-4) })
		if len(p.page.leavings) != 1 || p.page.leavings[0].rows[0].msg.Key.MessageID != -2 || p.page.flights[-4] == nil {
			t.Fatal("an arrival masked a deletion")
		}
		h.disabled = wdk.AnimationMessageDelete
		p.messages[0].Expires = h.now.Unix()
		h.frame()
		if len(p.page.leavings) != 0 || p.page.moves != nil || p.page.hasMessage(2) {
			t.Fatal("disabled deletion effect kept expired content")
		}
	})
}

func prepareSecretPhoto(t *testing.T, h *columnHarness, incoming bool) {
	t.Helper()
	p := &h.a.secrets
	keep := func() { p.store.(*privateDemo).history = slices.Clone(p.messages) }
	*p = *demoSecretPage("chat", secretchat.Established)
	var photo bytes.Buffer
	if err := png.Encode(&photo, gradientImage(640, 480, 2)); err != nil {
		t.Fatal(err)
	}
	p.store.(*privateDemo).photo = photo.Bytes()
	p.messages[3].Attachment = &secretchat.Attachment{Kind: model.MessagePhoto, Media: &model.MessageMedia{ID: "secret/expiry", Width: 640, Height: 480, Size: int64(photo.Len()), MIMEType: "image/png"}}
	if incoming {
		m := &p.messages[3]
		m.LocalID, m.Outgoing, m.Read, m.TTL = -4, false, true, 5
		var thumb bytes.Buffer
		if err := png.Encode(&thumb, gradientImage(80, 60, 2)); err != nil {
			t.Fatal(err)
		}
		m.Attachment.Media.Preview = thumb.Bytes()
		keep()
		h.frame()
		return
	}
	p.messages[3].TTL = 0
	keep()
	h.frame()
	waitFor(t, "private photo decoded", h.frame, func() bool {
		_, size := p.page.media.Stats()
		return size > 0
	})
	h.frame()
}

func clickSecretPhoto(h *columnHarness) image.Point {
	p := &h.a.secrets
	page := p.page
	r := page.rows[model.MessageID(p.messages[3].LocalID)]
	pos := page.list.Position
	top := h.size.Y - page.viewHeight + int(page.heights.Prefix(3)-page.heights.Prefix(pos.First)) - pos.Offset
	at := image.Pt(r.bodyLeft, top+r.bodyTop).Add(r.bodySize.Div(2))
	h.mouse(layout.FPt(at), pointer.ButtonPrimary)
	return at
}

func openSecretPhoto(t *testing.T, h *columnHarness) *mediaViewer {
	t.Helper()
	prepareSecretPhoto(t, h, false)
	at := clickSecretPhoto(h)
	p := &h.a.secrets
	v := p.viewer
	if v == nil || !v.open || v.current != 3 || h.a.viewer.open || v.opening.source == nil || v.opening.tile.picture == nil || !at.In(v.opening.tile.visible) {
		t.Fatalf("first click at %v did not open the private viewer from its tile", at)
	}
	return v
}

func TestSecretAttachmentTimer(t *testing.T) {
	skipFrames(t)
	rendering(t, func(t *testing.T) {
		h := newColumnHarness(t, phoneSize)
		p := &h.a.secrets
		*p = *demoSecretPage("chat", secretchat.Established)
		d := p.store.(*privateDemo)
		p.state.TTL, d.state.TTL = 0, 0
		h.frame()
		c, l := p.page.composer, h.a.catalog()
		b := &c.files
		paths := boxPaths(t, "photo", "photo", "file")
		b.addPaths(c, paths, false)
		waitFor(t, "private attachment previews", h.frame, b.ready)
		f := filmstrip{h: h, dir: os.Getenv("EFFECTS_PNG_DIR"), scale: .9, cols: 3}
		capture := func(label string) {
			if f.dir != "" {
				hoverLabel(t, &h.router, label)
				h.frame()
				h.idle(200 * time.Millisecond)
				h.frame()
				f.take()
			}
		}
		if f.dir != "" {
			if err := os.MkdirAll(f.dir, 0755); err != nil {
				t.Fatal(err)
			}
		}
		button := l.T("secret_chat.file_timer")
		// The frame that dismisses the picker still draws the file box
		// disabled. Wait until it has taken focus back before clicking.
		boxReady := func() bool { return b.timer == nil && !b.modal.focus }
		capture(button)
		clickLabel(t, &h.router, button, 0)
		h.frame()
		if b.timer == nil || !h.shows(l.T("secret_chat.file_timer_open")) {
			t.Fatal("no opening timer on the photo")
		}
		capture(l.T("secret_chat.t10"))
		choose := func(text string) {
			t.Helper()
			h.mouse(center(semanticsOf(&h.router).node(t, text).Desc.Bounds), pointer.ButtonPrimary)
		}
		choose(l.T("secret_chat.t10"))
		waitFor(t, "timer picker closed", h.frame, boxReady)
		chosen := l.Format("secret_chat.timer_value", map[string]string{"time": secretview.Duration(l, 10)})
		capture(chosen)
		if f.dir != "" {
			f.save("private-attachment-timer")
		}
		// Leave a mouse over the clock while resetting it on a touchscreen,
		// then use that same mouse button without moving the pointer away.
		hoverLabel(t, &h.router, chosen)
		h.frame()
		h.tap(chosen)
		h.tap(l.Format("secret_chat.file_timer_default", map[string]string{"time": secretview.Duration(l, 0)}))
		waitFor(t, "use chat timer", h.frame, boxReady)
		if b.files[0].ttl != 0 {
			t.Fatal("returning to the chat default retained the override")
		}
		choose(button)
		if b.timer == nil || b.timer.file != b.files[0] {
			t.Fatal("could not reopen the first photo's timer after resetting it")
		}
		choose(l.T("secret_chat.t10"))
		waitFor(t, "photo timer restored", h.frame, boxReady)
		clickLabel(t, &h.router, button, 1)
		h.frame()
		if b.timer == nil || !h.shows(l.T("secret_chat.file_timer_read")) {
			t.Fatal("no read timer on the document")
		}
		h.tap(l.T("secret_chat.t5"))
		waitFor(t, "document timer set", h.frame, boxReady)
		b.files = reorderTiles(b.files, b.files[:2], 0, 1)
		h.frame()
		b.send.click.Click()
		h.frame()
		waitFor(t, "private upload", h.frame, func() bool { return !c.draft(p.chat.ID).sending && !b.Shown() })
		if d.files == nil || !slices.Equal(d.files.Paths, []string{paths[1], paths[0], paths[2]}) ||
			!slices.Equal(d.files.TTLs, []int{0, 10, 5}) || len(d.files.Spoilers) != 0 ||
			len(d.operations) != 1 || d.operations[0].Kind != secretchat.SendFiles || p.state.TTL != 0 {
			t.Fatalf("unexpected private files or chat timer: %+v, %v", d.files, d.operations)
		}
		b.addPaths(c, paths[:1], false)
		waitFor(t, "fresh selection", h.frame, b.ready)
		if b.files[0].ttl != 0 || !h.shows(button) {
			t.Fatal("timer leaked into the next selection")
		}
	})
}

func TestSecretTimedPhoto(t *testing.T) {
	skipFrames(t)
	rendering(t, func(t *testing.T) {
		h := newColumnHarness(t, phoneSize)
		h.now, h.animated = time.Now(), true
		prepareSecretPhoto(t, h, true)
		p := &h.a.secrets
		d := p.store.(*privateDemo)
		if n, _ := p.page.media.Stats(); n != 0 || !p.page.messages[3].MediaSpoiler || len(d.operations) != 0 || p.viewer.open {
			t.Fatal("reading or decoding a timed photo revealed it")
		}
		f := filmstrip{h: h, dir: os.Getenv("EFFECTS_PNG_DIR"), scale: .9, cols: 3}
		if f.dir != "" {
			if err := os.MkdirAll(f.dir, 0755); err != nil {
				t.Fatal(err)
			}
			f.take()
		}
		clickSecretPhoto(h)
		waitFor(t, "opened timed photo", h.frame, func() bool { return p.viewer.open || p.problem != "" || p.opening == nil })
		v := p.viewer
		if !v.open || v.opening.source == nil || !p.messages[3].Opened || len(d.operations) != 1 || d.operations[0].Kind != secretchat.OpenContent || d.operations[0].RandomID != p.messages[3].RandomID {
			t.Fatalf("opening failed: viewer=%v, error=%q, operations=%v", v.open, p.problem, d.operations)
		}
		if len(v.items) != 1 || v.isStory(v.items[0]) {
			t.Fatal("expected a single private photo, without stories or gallery neighbours")
		}
		waitFor(t, "the viewer to decode the timed photo", h.frame, func() bool {
			status := v.full.StatusFit(v.items[0], false, h.size, false)
			if status.Err != nil {
				t.Fatal(status.Err)
			}
			return status.Frame != nil
		})
		deadline := time.Unix(p.messages[3].Expires, 0)
		for _, left := range []time.Duration{4, 1} {
			h.now = deadline.Add(-left * time.Second)
			h.frame()
			if f.dir != "" {
				f.take()
			}
		}
		if f.dir != "" {
			f.save("private-timed-photo")
		}
		v.Close()
		h.frame()
		clickSecretPhoto(h)
		if !v.open || len(d.operations) != 1 {
			t.Fatal("reopening must not reset the timer or send another receipt")
		}
		p.messages[2].Attachment = &secretchat.Attachment{Kind: model.MessagePhoto, Media: &model.MessageMedia{ID: "secret/other", Width: 80, Height: 60}}
		p.refresh = true
		h.frame()
		p.messages[2].Expires = h.now.Unix()
		h.frame()
		if !v.open || p.page.hasMessage(-3) {
			t.Fatal("expiring a neighbour interrupted the current photo")
		}
		h.now = deadline
		h.frame()
		if v.open || p.page.hasMessage(-4) || p.viewer != nil {
			t.Fatal("photo stayed open past its deadline")
		}
	})
}

// slowSecrets gives a timed file as it is let to.
type slowSecrets struct {
	*privateDemo
	parts chan []byte
}

func (s slowSecrets) SecretStream(ctx context.Context, m model.Message) (io.ReaderAt, int64, func(), error) {
	return &slowFile{ctx: ctx, parts: s.parts}, m.Media.Size, func() {}, nil
}

type slowFile struct {
	ctx   context.Context
	parts chan []byte
}

func (f *slowFile) ReadAt(b []byte, _ int64) (int, error) {
	select {
	case <-f.ctx.Done():
		return 0, f.ctx.Err()
	case part := <-f.parts:
		return copy(b, part), nil
	}
}

// A timed file tells how far it has come where it lies, and a click there
// stops it before its timer starts. The line over the chat stays as it was.
func TestSecretTimedDownloadProgress(t *testing.T) {
	skipFrames(t)
	for _, kind := range []model.MessageKind{model.MessageVideo, model.MessageRound, model.MessageVoice} {
		rendering(t, func(t *testing.T) {
			h := newColumnHarness(t, phoneSize)
			h.now = time.Now()
			prepareSecretPhoto(t, h, true)
			p, l := &h.a.secrets, h.a.catalog()
			d := p.store.(*privateDemo)
			slow := slowSecrets{d, make(chan []byte)}
			p.store = slow
			a := p.messages[3].Attachment
			a.Kind, a.Media.Size, a.Media.MIMEType, a.Media.Duration = kind, 1<<20, "video/mp4", 5*time.Second
			if kind == model.MessageVoice {
				a.Media.MIMEType = "audio/ogg"
			}
			p.data.store = slow
			p.refresh = true
			h.frame()
			m := func() model.Message { return p.page.messages[3] }
			start := func() {
				p.showMedia(h.a, m(), -1, false)
				if p.opening == nil {
					t.Fatal("not opened")
				}
			}
			start()
			slow.parts <- make([]byte, 10<<10)
			waitFor(t, "the first part", h.frame, func() bool { return p.opening != nil && p.opening.progress.Load() > 0 })
			h.frame()
			told := transferText(10<<10, 1<<20)
			if kind == model.MessageVideo && !h.shows(told) {
				t.Fatal("the tile does not tell how far it came")
			}
			if !h.shows(l.T("secret_chat.device")) || h.shows(l.T("history.cancel")) {
				t.Fatal("the line over the chat tells of the file")
			}
			if s, ok := p.page.transferring(h.context(), m()); !ok || s.Done != 10<<10 || s.Total != 1<<20 {
				t.Fatal("no ring", s, ok)
			}
			switch kind {
			case model.MessageVoice:
				r, pos := p.page.rows[-4], p.page.list.Position
				top := h.size.Y - p.page.viewHeight + int(p.page.heights.Prefix(3)-p.page.heights.Prefix(pos.First)) - pos.Offset
				h.mouse(layout.FPt(image.Pt(r.bodyLeft+34, top+r.bodyTop+30)), pointer.ButtonPrimary)
			default:
				clickSecretPhoto(h)
			}
			h.frames(2)
			if p.opening != nil || len(d.operations) != 0 || p.messages[3].Expires != 0 {
				t.Fatal("a click did not stop it before its timer")
			}
			if _, ok := p.page.transferring(h.context(), m()); ok {
				t.Fatal("the ring stayed")
			}
		})
	}
}

func TestSecretTimedDownloadFailure(t *testing.T) {
	skipFrames(t)
	rendering(t, func(t *testing.T) {
		h := newColumnHarness(t, phoneSize)
		h.now = time.Now()
		prepareSecretPhoto(t, h, true)
		p := &h.a.secrets
		d := p.store.(*privateDemo)
		d.photo = nil
		clickSecretPhoto(h)
		waitFor(t, "private download failed", h.frame, func() bool { return p.problem != "" })
		if p.opening != nil || len(d.operations) != 0 || p.viewer.open || p.messages[3].Expires != 0 {
			t.Fatal("failed download started a timer")
		}
	})
}

func TestSecretTimedRecording(t *testing.T) {
	skipFrames(t)
	rendering(t, func(t *testing.T) {
		h := newColumnHarness(t, phoneSize)
		h.now = time.Now()
		p := &h.a.secrets
		*p = *demoSecretPage("chat", secretchat.Established)
		d := p.store.(*privateDemo)
		d.photo = []byte("voice")
		p.messages[2].Attachment = &secretchat.Attachment{Kind: model.MessageVoice, Media: &model.MessageMedia{
			ID: "secret/voice", MIMEType: "audio/ogg", Duration: 5 * time.Second, Size: 5,
		}}
		h.frame()
		m := p.page.messages[2]
		previous := m
		previous.Key.MessageID, previous.MediaSpoiler = -2, false
		if _, ok := nextAudio([]model.Message{previous, m}, previous); ok {
			t.Fatal("a timed recording was queued for autoplay")
		}
		p.page.audio.toggle(p.page, m, -1)
		if p.opening == nil || p.page.audio.state(m).active {
			t.Fatal("playback bypassed the opening receipt")
		}
		h.a.SetMinimized(true)
		h.a.SetMinimized(false)
		h.frame()
		if p.opening != nil || len(d.operations) != 0 || p.page.audio.state(m).active {
			t.Fatal("minimizing during loading must cancel opening")
		}
	})
}

func TestSecretPhotoExpiry(t *testing.T) {
	skipFrames(t)
	rendering(t, func(t *testing.T) {
		h := newColumnHarness(t, phoneSize)
		h.animated = true
		fadeDeleted(t, h.a)
		v := openSecretPhoto(t, h)
		h.frame()
		p := &h.a.secrets
		p.messages[3].Expires = h.now.Unix()
		h.frame()
		if v.open || v.opening.tile.picture != nil || p.page.tileViewer != nil || p.viewer != nil {
			t.Fatal("expiry during opening kept the private viewer or its thumbnail")
		}
		h.frame()
		if entries, _ := p.page.media.Stats(); entries != 0 || p.page.hasMessage(3) || len(p.page.leavings) != 1 {
			t.Fatal("fading a photo retained or reloaded its media")
		}
		h.a.SetMinimized(true)
		p.messages[2].Expires = h.now.Unix()
		h.a.SetMinimized(false)
		h.frame()
		if len(p.page.leavings) != 0 || p.page.hasMessage(-3) {
			t.Fatal("returning to the window replayed expired messages")
		}
	})
}

func TestRenderSecretViewer(t *testing.T) {
	dir := os.Getenv("EFFECTS_PNG_DIR")
	if dir == "" {
		t.Skip("set EFFECTS_PNG_DIR")
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	rendering(t, func(t *testing.T) {
		h := newColumnHarness(t, phoneSize)
		h.now, h.animated = time.Now(), true
		v := openSecretPhoto(t, h)
		f := filmstrip{h: h, dir: dir, scale: .8, cols: 3}
		f.film(5, 4)
		h.now = h.now.Add(viewerOpenFade + viewerOpenMove)
		h.frame()
		if !v.open || !v.opening.start.IsZero() {
			t.Fatal("private viewer did not finish opening")
		}
		f.take()
		f.save("private-viewer")
	})
}

func TestRenderSecretExpiry(t *testing.T) {
	dir := os.Getenv("EFFECTS_PNG_DIR")
	if dir == "" {
		t.Skip("set EFFECTS_PNG_DIR")
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	rendering(t, func(t *testing.T) {
		h := newColumnHarness(t, phoneSize)
		h.now, h.animated = time.Now(), true
		h.a.history.deleteEffect = func() preferences.DeleteEffect { return preferences.DeleteDissolve }
		p := &h.a.secrets
		*p = *demoSecretPage("chat", secretchat.Established)
		h.frame()
		f := filmstrip{h: h, dir: dir, scale: .8, cols: 3}
		f.take()
		p.messages[2].Expires = h.now.Unix()
		h.frame()
		if len(p.page.leavings) != 1 || !p.page.leavings[0].dissolves {
			t.Fatal("the timer did not start the configured effect")
		}
		lv := p.page.leavings[0]
		waitFor(t, "private dissolve", func() {
			h.now = h.now.Add(-time.Second / 60)
			h.frame()
		}, func() bool { return lv.dust != nil || !lv.dissolves })
		if lv.dust == nil {
			t.Skip("no GPU to draw the picture of the messages off the frame")
		}
		h.frames(8)
		f.film(7, 13)
		f.take()
		if len(p.page.leavings) != 0 || p.page.moves != nil {
			t.Fatal("the expired message is still leaving")
		}
		f.save("private-expiry")
	})
}

func TestSecretWindow(t *testing.T) {
	skipFrames(t)
	rendering(t, func(t *testing.T) {
		h := newColumnHarness(t, phoneSize)
		a := h.a
		p := &a.secrets
		*p = *demoSecretPage("chat", secretchat.Established)
		d := p.store.(*privateDemo)
		d.offline = true
		d.history = slices.Clone(d.history) // leaving wipes the page's own
		p.leave()
		h.frame()
		clickLabel(t, &h.router, a.catalog().T("secret_chat.title")+", "+d.SecretPeerName(2), 0)
		h.frame()
		waitFor(t, "private history without a connection", h.frame, func() bool { return p.page != nil && len(p.page.messages) > 0 })
		if a.selected != 0 || !a.chatOpen() || !h.shows(d.history[0].Text) || !p.page.canSearchChat() || p.page.composer.source != p.data || p.page.composer.permissions(p.chat.ID).Any(model.SendAll&^secretview.SendKinds) {
			t.Fatal("private conversation did not use the isolated source")
		}
		if !h.shows(a.catalog().T("composer.attach")) || !h.shows(a.catalog().T("composer.emoji")) {
			t.Fatal("missing private attachment buttons")
		}
		// The demo does not normally register secret chat actions.
		a.info.secretView = p
		clickLabel(t, &h.router, p.chat.Title, 0)
		h.frame()
		waitFor(t, "private profile", h.frame, func() bool { return a.info.visible && h.shows(a.catalog().T("secret_chat.timer")) })
		h.tap(a.catalog().T("secret_chat.timer"))
		if p.screen != "timer" || a.info.visible {
			t.Fatal("timer did not open from the peer's profile")
		}
		h.tap(a.catalog().T("page.back"))
		draft := p.page.composer.draft(p.chat.ID)
		draft.editor.SetText("private draft")
		h.frame()
		h.tap(a.catalog().T("composer.send"))
		waitFor(t, "offline enqueue", h.frame, func() bool { return !draft.sending })
		if draft.err != nil || p.page.composer.draft(p.chat.ID).editor.Text() != "" || len(d.operations) != 1 || d.operations[0].Text != "private draft" {
			t.Fatal("offline message did not enter the private queue")
		}
		var photo bytes.Buffer
		if err := png.Encode(&photo, image.NewRGBA(image.Rect(0, 0, 120, 90))); err != nil {
			t.Fatal(err)
		}
		d.photo = photo.Bytes()
		for i, id := range []string{"secret/a", "secret/b", "secret/c"} {
			p.messages[i].Attachment = &secretchat.Attachment{Kind: model.MessagePhoto, Media: &model.MessageMedia{ID: id, Width: 120, Height: 90, Size: int64(photo.Len()), MIMEType: "image/png"}}
		}
		p.refresh = true
		h.frame()
		p.page.openPhoto(p.page.messages[1])
		h.frame()
		if p.viewer == nil || !p.viewer.open || a.viewer.open || len(p.viewer.items) != 2 || p.viewer.items[0].Key.MessageID != -2 || p.viewer.items[1].Key.MessageID != 2 {
			t.Fatal("private viewer must preserve order and exclude the third, timed photo")
		}
		previous := p.viewer
		p.messages[1].Expires = h.now.Unix()
		h.frame()
		if previous.open || len(previous.items) != 0 || p.viewer == previous || p.viewer != nil && p.viewer.open {
			t.Fatal("viewer retained expired photo")
		}
		h.tap("Назад")
		if p.page != nil || p.messages != nil || a.chatOpen() {
			t.Fatal("private page kept on back")
		}
		a.open(chatPick{ID: 3})
		h.frame()
		if a.history.chat != 3 || a.history.composer.draft(3).editor.Text() != "" || len(d.operations) != 1 || d.operations[0].Kind != secretchat.SendText {
			t.Fatal("private input crossed into ordinary history")
		}
	})
}
