// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"errors"
	"image"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"gioui.org/gpu/headless"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"

	"komarugram/internal/messenger/mockstore"
	"komarugram/internal/messenger/model"
)

// moderationStore notes the requests, and fails those named in fail once.
type moderationStore struct {
	*mockstore.Store
	log  []string
	fail map[string]bool
	// person, if set, is who every sender is.
	person *model.ChannelPerson
	last   model.GroupRestrictions
}

func (s *moderationStore) note(name string) error {
	if s.fail[name] {
		delete(s.fail, name)
		return errors.New("offline")
	}
	s.log = append(s.log, name)
	return nil
}

func (s *moderationStore) ModeratedSender(ctx context.Context, m model.Message) (model.ChannelPerson, error) {
	if s.person != nil {
		p := *s.person
		p.Chat = model.Chat{ID: m.SenderID, Kind: model.KindUser, Title: m.SenderName}
		return p, nil
	}
	return s.Store.ModeratedSender(ctx, m)
}

func (s *moderationStore) DeleteMessages(ctx context.Context, chat int64, ids []model.MessageID, revoke bool) error {
	if err := s.note("delete"); err != nil {
		return err
	}
	return s.Store.DeleteMessages(ctx, chat, ids, revoke)
}
func (s *moderationStore) ReportSender(context.Context, int64, int64, []model.MessageID) error {
	return s.note("report")
}
func (s *moderationStore) DeleteReactionsFrom(context.Context, int64, int64) error {
	return s.note("reactions")
}
func (s *moderationStore) DeleteMessagesFrom(ctx context.Context, chat, sender int64) error {
	if err := s.note("messages"); err != nil {
		return err
	}
	return s.Store.DeleteMessagesFrom(ctx, chat, sender)
}
func (s *moderationStore) RestrictSender(_ context.Context, _ int64, _ model.ChannelPerson, r model.GroupRestrictions) error {
	s.last = r
	return s.note("restrict")
}

// moderated opens the deletion of the last message of another in group 3.
func moderated(t *testing.T, a *App, frame func(), s *moderationStore) (*chatPage, *messageModeration) {
	t.Helper()
	const chat = 3
	a.open(chatPick{ID: chat})
	p := a.history
	waitFor(t, "group", frame, func() bool { return p.chat == chat && len(p.messages) > 0 })
	if s.Store == nil {
		s.Store = a.store.(*mockstore.Store)
		source := p.source
		p.source = struct {
			model.ConversationStore
			model.MessageModerator
			model.MessageDeleter
		}{source, s, s}
		t.Cleanup(func() { p.source = source })
	}
	p.deletion.modal.Hide()
	frame()
	messages := s.History(chat).Messages
	i := slices.IndexFunc(messages, func(m model.Message) bool { return !m.Outgoing && m.Service == nil })
	p.openDeleteParts(layout.Context{Ops: new(op.Ops)}, messages[i:i+1], model.MessageRights{Delete: true, Revoke: true, Everyone: true})
	m := p.deletion.moderation
	if m == nil {
		t.Fatal("nothing offered about the senders")
	}
	waitFor(t, "senders", frame, func() bool { return p.deletion.modal.Entered() && m.senders[0].hasCount })
	return p, m
}

func (h *columnHarness) moderated(s *moderationStore) (*chatPage, *messageModeration) {
	h.t.Helper()
	return moderated(h.t, h.a, h.frame, s)
}

func TestModerateSender(t *testing.T) {
	h := newColumnHarness(t, phoneSize)
	s := &moderationStore{fail: map[string]bool{"reactions": true}}
	p, m := h.moderated(s)
	l := h.a.catalog()
	name := l.ChatTitle(m.senders[0].chat)
	all := l.Format("moderate.all_from", map[string]string{"user": name})
	if !h.shows("Удалить это сообщение") || h.shows("Удалить все реакции") || !h.shows("0/2") {
		t.Fatal("wrong first look")
	}
	h.tap(all)
	if !m.messages.any() || !m.reactions.any() || !h.shows("2/2") || !h.shows(l.Count("moderate.title", m.senders[0].count, nil)) {
		t.Fatal("the box does not take both, or the title does not count them")
	}
	h.tap(l.Format("moderate.expand", map[string]string{"option": all}))
	h.tap("Удалить все сообщения")
	if m.messages.any() || !m.reactions.any() || !h.shows("1/2") || !h.shows("Удалить это сообщение") {
		t.Fatal("one of the two cannot be chosen")
	}
	h.tap("Удалить все сообщения")
	h.tap("Сообщить о спаме")

	// A permission switched off is a restriction to make, not a ban.
	if !h.shows(l.Format("moderate.ban", map[string]string{"user": name})) {
		t.Fatal("no ban offered")
	}
	h.tap("Частично ограничить пользователя")
	h.frames(20)
	if !h.shows("Ограничить права") || m.restrict.any() {
		t.Fatal("opening the permissions chose them")
	}
	h.tap("Отправка сообщений")
	if !m.restrict.any() || m.permissions.value.Flags&model.RestrictText == 0 {
		t.Fatal("the switch did not choose to restrict")
	}
	h.tap(l.T("delete.confirm"))
	waitFor(t, "failure", h.frame, func() bool { return !p.deletion.busy })
	if want := []string{"report", "restrict", "delete"}; !slices.Equal(s.log, want) || !p.deletion.modal.Shown() {
		t.Fatal(s.log, want)
	}
	h.tap(l.T("delete.confirm"))
	waitFor(t, "the rest", h.frame, func() bool { return !p.deletion.modal.Shown() })
	if want := []string{"report", "restrict", "delete", "reactions", "messages"}; !slices.Equal(s.log, want) {
		t.Fatal("a retry repeated what was done", s.log)
	}
	h.frame()
	if s.last.Flags&model.RestrictView != 0 || s.last.Flags&model.RestrictText == 0 || p.deletion.moderation != nil {
		t.Fatal(s.last)
	}
}

func TestModerateBan(t *testing.T) {
	h := newColumnHarness(t, phoneSize)
	s := &moderationStore{}
	p, m := h.moderated(s)
	l := h.a.catalog()
	h.tap(l.Format("moderate.ban", map[string]string{"user": l.ChatTitle(m.senders[0].chat)}))
	h.tap(l.T("delete.confirm"))
	waitFor(t, "ban", h.frame, func() bool { return !p.deletion.modal.Shown() })
	if s.last.Flags != model.RestrictView || !slices.Equal(s.log, []string{"restrict", "delete"}) {
		t.Fatal("not a ban", s.log, s.last)
	}
}

// Enter deletes the message, and does not carry out what else was chosen.
func TestModerateEnter(t *testing.T) {
	w := newKeyWindow(t, section{kind: sectionAll})
	s := &moderationStore{}
	p, m := moderated(t, w.app, func() { w.frames(1) }, s)
	m.report.set(true)
	w.frames(2)
	w.press(key.NameReturn)
	w.frames(5)
	if p.deletion.busy || len(s.log) != 0 {
		t.Fatal("Enter carried out what was chosen", s.log)
	}
	m.report.set(false)
	w.frames(2)
	w.press(key.NameReturn)
	waitFor(t, "plain deletion", func() { w.frames(1) }, func() bool { return !p.deletion.modal.Shown() })
	if !slices.Equal(s.log, []string{"delete"}) {
		t.Fatal(s.log)
	}
}

func TestModerateSeveralAndLocked(t *testing.T) {
	h := newColumnHarness(t, phoneSize)
	s := &moderationStore{person: &model.ChannelPerson{Member: true, Restrictions: model.GroupRestrictions{Flags: model.RestrictPhotos}}}
	_, m := h.moderated(s)
	if m.permissions.value.Flags != model.RestrictPhotos {
		t.Fatal("the switches do not show what the sender may do now")
	}
	s.person = &model.ChannelPerson{Member: true, Owner: true, Admin: true}
	_, m = h.moderated(s)
	l := h.a.catalog()
	h.frames(2)
	h.tap(l.Format("moderate.ban", map[string]string{"user": l.ChatTitle(m.senders[0].chat)}))
	if m.restrict.any() || !h.shows(l.T("moderate.locked")) || h.shows("Частично ограничить пользователя") {
		t.Fatal("the owner can be restricted")
	}
	// Of several, one can be picked, and nobody's own restrictions are lifted.
	s.person = &model.ChannelPerson{Member: true, Restrictions: model.GroupRestrictions{Flags: model.RestrictPhotos}}
	h.a.history.deletion.modal.Hide()
	h.frame()
	parts := []model.Message{}
	for i, name := range []string{"Анна", "Игорь"} {
		parts = append(parts, model.Message{Key: model.MessageKey{ChatID: 3, MessageID: model.MessageID(i + 1)}, SenderID: int64(i + 2), SenderName: name})
	}
	p := h.a.history
	p.openDeleteParts(h.context(), parts, model.MessageRights{Delete: true, Everyone: true})
	m = p.deletion.moderation
	h.frames(20)
	m.restrict.people.SetValues([]int64{3})
	m.restrict.sync()
	m.partial = true
	m.permissions.value.Flags = model.RestrictPolls
	h.frames(2)
	if !h.shows("1/2") || m.restrict.picked(2) {
		t.Fatal("cannot pick one of two")
	}
	h.tap(l.T("delete.confirm"))
	waitFor(t, "restriction", h.frame, func() bool { return !p.deletion.modal.Shown() })
	if !slices.Equal(s.log, []string{"restrict", "delete"}) || s.last.Flags != model.RestrictPolls|model.RestrictPhotos {
		t.Fatal(s.log, s.last)
	}
}

func TestRenderModerate(t *testing.T) {
	dir := os.Getenv("GROUP_MANAGE_PNG_DIR")
	if dir == "" {
		t.Skip("set GROUP_MANAGE_PNG_DIR")
	}
	dir, err := filepath.Abs(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(assetsRoot)
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"light", "dark", "phone", "english"} {
		t.Run(mode, func(t *testing.T) {
			rendering(t, func(t *testing.T) {
				size, lang := image.Pt(1000, 900), "ru"
				if mode == "phone" || mode == "english" {
					size = phoneSize
				}
				if mode == "english" {
					lang = "en"
				}
				h := newColumnHarnessLanguage(t, size, lang)
				h.dark = mode == "dark"
				win, err := headless.NewWindow(size.X, size.Y)
				if err != nil {
					t.Fatal(err)
				}
				defer win.Release()
				l := h.a.catalog()
				shot := func(name string) {
					t.Helper()
					h.frames(20)
					saveInfoFrame(t, win, &h.ops, size, filepath.Join(dir, "moderate-"+name+"-"+mode+".png"))
				}
				hover := func(name, label string) {
					t.Helper()
					h.frames(20)
					hoverLabel(t, &h.router, label)
					h.frames(12)
					shot("hover-" + name)
					h.router.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: layout.FPt(image.Pt(1, 1))})
					h.frames(12)
				}
				s := &moderationStore{}
				p, m := h.moderated(s)
				shot("first")
				all := l.Format("moderate.all_from", map[string]string{"user": l.ChatTitle(m.senders[0].chat)})
				hover("box", all)
				hover("expander", l.Format("moderate.expand", map[string]string{"option": all}))
				h.tap(l.Format("moderate.expand", map[string]string{"option": all}))
				h.tap(l.T("moderate.reactions"))
				hover("partly", l.Count("moderate.partly", 1, nil))
				h.tap(l.Count("moderate.partly", 1, nil))
				shot("permissions")
				h.tap(l.T("manage_group.sendText"))
				hover("fully", l.Count("moderate.fully", 1, nil))
				p.deletion.modal.Hide()
				h.frame()
				s.person = &model.ChannelPerson{Member: true, Owner: true, Admin: true}
				p, _ = h.moderated(s)
				shot("locked")
				p.deletion.modal.Hide()
				h.frame()
				var parts []model.Message
				for i, name := range []string{"Анна Смирнова", "Игорь", "Дмитрий Козлов"} {
					parts = append(parts, model.Message{Key: model.MessageKey{ChatID: 3, MessageID: model.MessageID(i + 1)}, SenderID: int64(4*i + 2), SenderName: name})
				}
				s.person = &model.ChannelPerson{Member: true}
				p.openDeleteParts(h.context(), parts, model.MessageRights{Delete: true, Everyone: true})
				m = p.deletion.moderation
				h.frames(20)
				m.messages.open = true
				m.messages.people.SetValues([]int64{6})
				m.messages.sync()
				shot("several")
			})
		})
	}
}
