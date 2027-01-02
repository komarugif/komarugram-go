// SPDX-License-Identifier: Unlicense OR MIT

package main

import (
	"database/sql"
	"path/filepath"
	"testing"

	"komarugram/internal/appwindow"
	"komarugram/internal/messenger/account"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/preferences"
	"komarugram/internal/messenger/secretchat"
	"komarugram/internal/messenger/tgstore"
)

// What a notification shows follows the settings, as in Telegram Desktop;
// a muted chat, a kind of chat turned off, another account and the chat
// the focused window shows get none.
func TestNoticeFor(t *testing.T) {
	l := localization.For("en")
	all := preferences.Notify{Desktop: true, Sound: true, Name: true, Text: true, Private: true, Groups: true, Channels: true, AllAccounts: true}
	group := model.MessageNotice{Chat: model.Chat{ID: -7, Kind: model.KindGroup, Title: "Team"}, Message: model.Preview{Sender: "Alice", Text: "hello"}}
	private := model.MessageNotice{Chat: model.Chat{ID: 5, Kind: model.KindBot, Title: "Bot"}, Message: model.Preview{Text: "hi"}}
	channel := model.MessageNotice{Chat: model.Chat{ID: -9, Kind: model.KindChannel, Title: "News"}, Message: model.Preview{Text: "post"}}
	with := func(f func(*preferences.Notify)) preferences.Global {
		g := preferences.Global{Notify: all, LastAccountID: "a"}
		f(&g.Notify)
		return g
	}
	same := func(*preferences.Notify) {}
	for _, c := range []struct {
		name        string
		g           preferences.Global
		account     string
		view        noticeView
		n           model.MessageNotice
		title, body string
		sound       bool
	}{
		{"group", with(same), "a", noticeView{}, group, "Team", "Alice: hello", true},
		{"secret", with(same), "a", noticeView{}, model.MessageNotice{Chat: model.Chat{ID: model.SecretDialogID(7), Kind: model.KindSecret, Title: "private peer"}, Message: model.Preview{Text: "private text"}, Silent: true}, l.T("app.title"), l.T("notify.new_message"), false},
		{"private", with(same), "b", noticeView{chat: 5}, private, "Bot", "hi", true},
		{"other chat focused", with(same), "a", noticeView{chat: 5, focused: true}, group, "Team", "Alice: hello", true},
		{"no name", with(func(n *preferences.Notify) { n.Name = false }), "a", noticeView{}, group, l.T("app.title"), "You have a new message", true},
		{"no text", with(func(n *preferences.Notify) { n.Text = false }), "a", noticeView{}, group, "Team", "You have a new message", true},
		{"locked", with(same), "a", noticeView{locked: true}, group, l.T("app.title"), "You have a new message", true},
		{"no sound", with(func(n *preferences.Notify) { n.Sound = false }), "a", noticeView{}, private, "Bot", "hi", false},
		{"silent", with(same), "a", noticeView{}, model.MessageNotice{Chat: private.Chat, Message: model.Preview{Text: "hi"}, Silent: true}, "Bot", "hi", false},
		{"this account only", with(func(n *preferences.Notify) { n.AllAccounts = false }), "a", noticeView{}, channel, "News", "post", true},
	} {
		note, ok := noticeFor(c.g, c.account, c.view, c.n, l)
		if !ok || note.Title != c.title || note.Body != c.body || note.Sound != c.sound {
			t.Errorf("%s: %v %+v", c.name, ok, note)
		}
	}
	muted := group
	muted.Chat.Muted = true
	for _, c := range []struct {
		name    string
		g       preferences.Global
		account string
		view    noticeView
		n       model.MessageNotice
	}{
		{"off", with(func(n *preferences.Notify) { n.Desktop = false }), "a", noticeView{}, group},
		{"muted", with(same), "a", noticeView{}, muted},
		{"groups off", with(func(n *preferences.Notify) { n.Groups = false }), "a", noticeView{}, group},
		{"channels off", with(func(n *preferences.Notify) { n.Channels = false }), "a", noticeView{}, channel},
		{"private off", with(func(n *preferences.Notify) { n.Private = false }), "a", noticeView{}, private},
		{"other account", with(func(n *preferences.Notify) { n.AllAccounts = false }), "b", noticeView{}, group},
		{"shown", with(same), "a", noticeView{chat: -7, focused: true}, group},
	} {
		if note, ok := noticeFor(c.g, c.account, c.view, c.n, l); ok {
			t.Errorf("%s: %+v", c.name, note)
		}
	}
	a, _ := noticeFor(with(same), "a", noticeView{}, group, l)
	b, _ := noticeFor(with(same), "b", noticeView{}, group, l)
	if a.Tag == b.Tag || a.Tag == "" {
		t.Error("tags", a.Tag, b.Tag)
	}
}

// A notification that started the client chooses the account that opens, and
// its chat: Android keeps them past the process that showed them.
func TestNoticeStartsTheClient(t *testing.T) {
	settings, err := preferences.OpenPath(filepath.Join(t.TempDir(), "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	h := newAccountWindows(nil, appwindow.Options{}, nil, nil, nil, settings, nil, nil)
	h.openNotice("nothing of ours")
	h.openNotice(noticeTag("b", -7))
	h.addAccounts(&account.Account{ID: "a"}, &account.Account{ID: "b"})
	if id := h.InitialAccountID(); id != "b" {
		t.Errorf("opens account %q", id)
	}
	if chat := h.takeNotice("a"); chat != 0 {
		t.Errorf("another account opens chat %d", chat)
	}
	if chat := h.takeNotice("b"); chat != -7 {
		t.Errorf("opens chat %d", chat)
	}
	if h.takeNotice("b") != 0 || h.InitialAccountID() != "a" {
		t.Error("the notification is opened twice")
	}
	read := h.noticeReader()
	if read(noticeTag("a", 1)) || !read(noticeTag("gone", 1)) {
		t.Error("only the notifications of an account that is gone are taken away before it runs")
	}
	chats := []model.Chat{{ID: 1, Unread: 2}, {ID: 2}}
	if chatRead(chats, 1) || !chatRead(chats, 2) || chatRead(chats, 3) {
		t.Error("read chats are told wrongly")
	}
}

func TestSecretNoticeRead(t *testing.T) {
	ctx := t.Context()
	s := &accountSession{ctx: ctx, store: tgstore.New(nil)}
	defer s.store.Close()
	h := &accountWindows{accounts: map[string]*account.Account{"a": {ID: "a"}}, sessions: map[string]*accountSession{"a": s}}
	tag := noticeTag("a", model.SecretDialogID(7))
	if h.noticeReader()(tag) {
		t.Fatal("withdrew notice before unlocking")
	}
	db, err := sql.Open("sqlite3", filepath.Join(t.TempDir(), "inbox"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	inbox, err := secretchat.Open(ctx, db, 1, "test")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.store.UseSecretInbox(inbox); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO secret_exchanges(chat,payload) VALUES(7,?)`, []byte(`{"ID":7,"State":"established"}`)); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO secret_messages(chat,random,outgoing,position,seq,date,ttl,payload,media) VALUES(7,1,0,1,1,100,0,?,0)`, []byte("")); err != nil {
		t.Fatal(err)
	}
	if h.noticeReader()(tag) {
		t.Fatal("withdrew unread notice")
	}
	if _, err := db.ExecContext(ctx, "UPDATE secret_messages SET seen=1 WHERE chat=7"); err != nil {
		t.Fatal(err)
	}
	if !h.noticeReader()(tag) {
		t.Fatal("kept read notice")
	}
}

// The client asks to be kept running only while an account runs, and there
// are messages to tell of.
func TestStanding(t *testing.T) {
	on := preferences.Notify{Desktop: true, Background: true}
	for _, c := range []struct {
		n    preferences.Notify
		runs bool
		want bool
	}{{on, true, true}, {on, false, false}, {preferences.Notify{Desktop: true}, true, false}, {preferences.Notify{Background: true}, true, false}} {
		if s := standing(preferences.Global{Notify: c.n, Language: "en"}, c.runs); (s != nil) != c.want || s != nil && (s.Title == "" || s.KindName == "") {
			t.Errorf("%+v, runs %v: %+v", c.n, c.runs, s)
		}
	}
}
