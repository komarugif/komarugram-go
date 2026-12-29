// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"image"
	"slices"
	"testing"

	"gioui.org/layout"
	"gioui.org/op"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/mockstore"
	"komarugram/internal/messenger/model"
)

// attachHarness is a chat with an album of three photos of the account's, as
// scheduled ones in the queue or sent.
func attachHarness(t *testing.T, queue bool) (h *composerHarness, p *chatPage) {
	t.Helper()
	h = newComposerHarness(t)
	return h, h.withAlbum(t, queue)
}

func (h *composerHarness) withAlbum(t *testing.T, queue bool) *chatPage {
	t.Helper()
	if queue {
		v := scheduledHarness(t, h, "queue-album")
		h.p.composer.endEdit(h.chat)
		h.frame()
		return v.page
	}
	h.still = true
	h.p.composer.pickerOpen = false
	h.chat, h.kind = 2, model.KindUser
	s := h.p.source.(*mockstore.Store)
	for _, out := range []model.OutgoingMessage{
		{RandomID: 1, Text: "только текст"},
		{RandomID: 2, Text: "Утро у озера", Files: &model.OutgoingFiles{Paths: boxPaths(t, "photo", "photo", "photo"), Group: true}},
	} {
		if err := s.Send(t.Context(), h.chat, out); err != nil {
			t.Fatal(err)
		}
	}
	waitFor(t, "the album", h.draw, func() bool {
		n := len(h.p.messages)
		return n > 0 && len(h.p.messages[n-1].Attachments) == 3 && !h.p.messages[n-1].Sending
	})
	return h.p
}

func (h *composerHarness) draw() { h.frame() }

func attachAlbum(t *testing.T, p *chatPage) model.Message {
	t.Helper()
	for _, m := range slices.Backward(p.messages) {
		if len(m.Attachments) > 1 {
			return m
		}
	}
	t.Fatal("no album")
	return model.Message{}
}

// onPart has the menu of the album opened on its part i.
func onPart(p *chatPage, album model.Message, i int) {
	p.messageMenu.part.album, p.messageMenu.part.id = album.Key.MessageID, album.Attachments[i].Key.MessageID
	p.messageMenu.part.at = p.messageMenu.pressed
}

func (h *composerHarness) attach(t *testing.T, p *chatPage, a menuAction, m model.Message, paths []string) *filesBox {
	t.Helper()
	c := p.composer
	c.chooser = func(context.Context, *fileFilter, bool) fileChoice { return fileChoice{path: paths[0], paths: paths} }
	p.menuDo(layout.Context{Ops: new(op.Ops), Now: h.now}, a, m, localization.For("ru"))
	b := &c.files
	waitFor(t, "the box", h.draw, func() bool { return b.Shown() && b.ready() && b.edit != nil })
	return b
}

// A part of an album gets another photo, its neighbours and the caption
// staying, in a chat and among the scheduled.
func TestReplaceAlbumPart(t *testing.T) {
	for _, queue := range []bool{false, true} {
		h, p := attachHarness(t, queue)
		album := attachAlbum(t, p)
		if a := p.menuActions(album); slices.Contains(a, actionReplaceFile) || slices.Contains(a, actionDetachFile) {
			t.Fatal("a file is changed with none pointed at")
		}
		onPart(p, album, 1)
		actions := p.menuActions(album)
		if !slices.Contains(actions, actionReplaceFile) || !slices.Contains(actions, actionDetachFile) || slices.Contains(actions, actionAddFiles) != queue {
			t.Fatalf("queue %t: actions %v", queue, actions)
		}
		before := album.Attachments
		b := h.attach(t, p, actionReplaceFile, album, boxPaths(t, "photo"))
		if len(b.files) != 1 || b.caption.Text() != before[1].Text {
			t.Fatalf("box %d files, caption %q", len(b.files), b.caption.Text())
		}
		b.send.click.Click()
		waitFor(t, "the photo replaced", h.draw, func() bool {
			return !b.Shown() && attachAlbum(t, p).Attachments[1].Media.ID != before[1].Media.ID
		})
		after := attachAlbum(t, p).Attachments
		if len(after) != 3 || after[0].Media.ID != before[0].Media.ID || after[2].Media.ID != before[2].Media.ID || menuText(attachAlbum(t, p)) != "Утро у озера" {
			t.Fatalf("queue %t: the album changed otherwise", queue)
		}
		// Nothing was sent or scheduled besides.
		if p.composer.draft(h.chat).pending != nil {
			t.Fatal("the file went as a message of its own")
		}
	}
}

// Text gets its first file from the edit in the composer, keeping what is
// typed and its formatting.
func TestAttachToText(t *testing.T) {
	for _, queue := range []bool{false, true} {
		h, p := attachHarness(t, queue)
		c := p.composer
		var text model.Message
		for _, m := range p.messages {
			if _, ok := p.editablePart(m); ok && m.Media == nil {
				text = m
			}
		}
		if text.Text == "" {
			t.Fatal("no text to edit")
		}
		c.startEdit(layout.Context{Ops: new(op.Ops), Now: h.now}, h.chat, text, h.kind)
		h.frame()
		d := c.draft(h.chat)
		d.editor.SetText("жирный текст")
		c.textChanged(d)
		d.entities = []model.Entity{{Kind: model.EntityBold, Offset: 0, Length: 6}}
		paths := boxPaths(t, "photo")
		c.chooser = func(context.Context, *fileFilter, bool) fileChoice { return fileChoice{path: paths[0], paths: paths} }
		c.attach.click.Click()
		b := &c.files
		waitFor(t, "the box", h.draw, func() bool { return b.Shown() && b.ready() })
		if b.edit == nil || c.attachOpen {
			t.Fatal("the button offers to send another message")
		}
		b.send.click.Click()
		find := func() (model.Message, bool) {
			for _, m := range p.messages {
				if m.Text == "жирный текст" {
					return m, m.Kind == model.MessagePhoto
				}
			}
			return model.Message{}, false
		}
		waitFor(t, "the photo attached", h.draw, func() bool { _, ok := find(); return ok && !b.Shown() })
		if m, _ := find(); len(m.Entities) != 1 || m.Entities[0].Kind != model.EntityBold {
			t.Fatal("the formatting is lost")
		}
		if d.editing != nil {
			t.Fatal("the edit goes on")
		}
	}
}

func TestAddToScheduledAlbum(t *testing.T) {
	h, p := attachHarness(t, true)
	album := attachAlbum(t, p)
	// Music joins no photos: the box does not take it.
	if (&boxEdit{m: album.Attachments[0]}).album() != model.AlbumVisual {
		t.Fatal("wrong kind of album")
	}
	b := h.attach(t, p, actionAddFiles, album, boxPaths(t, "photo", "photo"))
	if len(b.files) != 2 || b.edit.room != 7 {
		t.Fatalf("%d files, room for %d", len(b.files), b.edit.room)
	}
	b.send.click.Click()
	waitFor(t, "the photos added", h.draw, func() bool { return !b.Shown() && len(attachAlbum(t, p).Attachments) == 5 })
	if got := attachAlbum(t, p); menuText(got) != "Утро у озера" || !got.Date.Equal(album.Date) {
		t.Fatal("the caption or the date is lost")
	}
}

// What has the caption leaves the album, and the caption does not go with it.
func TestDetachKeepsCaption(t *testing.T) {
	for _, queue := range []bool{false, true} {
		h, p := attachHarness(t, queue)
		album := attachAlbum(t, p)
		at := slices.IndexFunc(album.Attachments, func(m model.Message) bool { return m.Text != "" })
		onPart(p, album, at)
		p.menuDo(layout.Context{Ops: new(op.Ops), Now: h.now}, actionDetachFile, album, localization.For("ru"))
		h.frame()
		if queue {
			p.queue.action.confirm.click.Click()
		} else {
			p.deletion.all.click.Click()
			if p.deletion.rights.Everyone || p.deletion.rights.Revoke == false {
				t.Fatalf("rights %+v", p.deletion.rights)
			}
		}
		waitFor(t, "the photo gone", h.draw, func() bool { return len(attachAlbum(t, p).Attachments) == 2 })
		if got := menuText(attachAlbum(t, p)); got != "Утро у озера" {
			t.Fatalf("queue %t: caption %q", queue, got)
		}
	}
}

// Files dropped while a message is edited are for it, and one that cannot be
// in its album is refused.
func TestDropWhileEditing(t *testing.T) {
	h, p := attachHarness(t, false)
	c := p.composer
	part, ok := p.editablePart(attachAlbum(t, p))
	if !ok {
		t.Fatal("cannot edit the album")
	}
	c.startEdit(layout.Context{Ops: new(op.Ops), Now: h.now}, h.chat, part, h.kind)
	h.frame()
	c.files.addPaths(c, boxPaths(t, "photo", "photo"), true)
	if c.files.edit == nil || len(c.files.files) != 1 || c.files.way.Documents {
		t.Fatal("the drop is not for the message edited")
	}
	c.files.close()
	c.files.addPaths(c, boxPaths(t, "file"), true)
	waitFor(t, "the refusal", h.draw, func() bool { return !c.files.Shown() })
	if d := c.draft(h.chat); d.editing == nil || d.pending != nil {
		t.Fatal("the refusal changed the edit")
	}
}

// The viewer of a scheduled photo goes through the scheduled alone, offers
// nothing that needs a message sent, and may replace it.
func TestQueueViewer(t *testing.T) {
	h := newColumnHarness(t, image.Pt(1000, 800))
	h.a.open(chatPick{ID: 2})
	h.frames(3)
	s := h.a.store.(*mockstore.Store)
	p := h.a.history
	if err := s.Send(t.Context(), 2, model.OutgoingMessage{RandomID: 1, Schedule: model.Schedule{At: h.now.AddDate(0, 0, 1)}, Files: &model.OutgoingFiles{Paths: boxPaths(t, "photo", "photo"), Group: true}}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the queue", h.frame, func() bool { return len(p.scheduled.items) == 2 })
	p.openScheduled()
	h.frames(3)
	page := p.scheduled.page
	album := attachAlbum(t, page)
	page.openPhoto(album.Attachments[0])
	h.frames(5)
	v := h.a.viewer
	v.mu.Lock()
	items := slices.Clone(v.items)
	v.mu.Unlock()
	if !v.open || v.gallery != galleryQueue || len(items) != 2 || items[0].Scheduled == nil || items[1].Scheduled == nil {
		t.Fatalf("gallery %d with %d items", v.gallery, len(items))
	}
	m := items[0]
	if v.canForward(m) || v.canMakeGIF(m) || v.canReplyEdit(m) || v.isStory(m) {
		t.Fatal("offers what a scheduled message cannot have")
	}
	if !v.canEditNow(m) || !slices.Contains(v.editActions(m), editReplace) || slices.Contains(v.editActions(m), editReply) {
		t.Fatalf("edit actions %v", v.editActions(m))
	}
	got, err := deliverEdited(t.Context(), v.source, m, 2, boxPaths(t, "photo")[0], "", false, editReplace, func(editStage, float64) {})
	if err != nil || got.Key != m.Key || got.Scheduled == nil || got.Media.ID == m.Media.ID {
		t.Fatalf("replaced %+v, %v", got, err)
	}
	waitFor(t, "the page's photo", h.frame, func() bool { return attachAlbum(t, page).Attachments[0].Media.ID == got.Media.ID })
}

// attachRender sets the harness up for the renders of the box that changes
// files, and of the menu on a part of an album.
func attachRender(t *testing.T, h *composerHarness, view string) {
	p := h.withAlbum(t, view != "attach-replace")
	album := attachAlbum(t, p)
	switch view {
	case "attach-menu":
		onPart(p, album, 1)
		m := &p.messageMenu
		m.open, m.id, m.at = true, album.Key.MessageID, image.Pt(h.size.X-250, 200)
		m.pressed = m.part.at
	case "attach-add":
		h.attach(t, p, actionAddFiles, album, boxPaths(t, "photo", "photo"))
	case "attach-replace", "attach-progress":
		onPart(p, album, 1)
		b := h.attach(t, p, actionReplaceFile, album, boxPaths(t, "photo"))
		if view == "attach-progress" {
			h.p.composer.source = &slowAttach{Store: h.p.source.(*mockstore.Store)}
			b.send.click.Click()
		}
	case "attach-add-progress":
		b := h.attach(t, p, actionAddFiles, album, boxPaths(t, "photo", "photo"))
		h.p.composer.source = &slowAttach{Store: h.p.source.(*mockstore.Store)}
		b.send.click.Click()
	}
	for range 30 {
		h.frame()
	}
	h.frame()
}

// slowAttach is a store whose uploads stay at two fifths until they are
// stopped, or let go with what they came to.
type slowAttach struct {
	*mockstore.Store
	end chan error
}

func (s *slowAttach) wait(ctx context.Context, progress func(done, total int64)) error {
	progress(4<<20, 10<<20)
	select {
	case <-ctx.Done():
		return ctx.Err()
	case err := <-s.end:
		return err
	}
}

func (s *slowAttach) EditAttachment(ctx context.Context, m model.Message, edit model.AttachmentEdit, progress func(done, total int64)) (model.Message, error) {
	if err := s.wait(ctx, progress); err != nil {
		return model.Message{}, err
	}
	return s.Store.EditAttachment(ctx, m, edit, nil)
}

func (s *slowAttach) AddScheduledFiles(ctx context.Context, chat int64, ids []model.ScheduledID, files model.OutgoingFiles, ffmpeg string, progress func(done, total int64)) error {
	if err := s.wait(ctx, progress); err != nil {
		return err
	}
	return s.Store.AddScheduledFiles(ctx, chat, ids, files, ffmpeg, nil)
}

// uploadContext is a frame's context for asking how far an upload went.
func (h *composerHarness) uploadContext() layout.Context {
	return layout.Context{Ops: new(op.Ops), Now: h.now, Values: map[string]any{}}
}

// The box closes at once, and the message shows the new file and how far it
// went; a click stops it, and a failure opens the box as it was.
func TestAttachProgressOnMessage(t *testing.T) {
	for _, add := range []bool{false, true} {
		h, p := attachHarness(t, true)
		c := p.composer
		slow := &slowAttach{Store: h.p.source.(*mockstore.Store), end: make(chan error, 1)}
		c.source = slow
		album := attachAlbum(t, p)
		action, at, want := actionReplaceFile, 1, 3
		if add {
			action, at, want = actionAddFiles, 3, 4
		}
		start := func() model.Message {
			onPart(p, album, 1)
			b := h.attach(t, p, action, album, boxPaths(t, "photo"))
			b.send.click.Click()
			waitFor(t, "the upload on the message", h.draw, func() bool {
				parts := attachAlbum(t, p).Attachments
				if len(parts) != want {
					return false
				}
				up, ok := p.uploading(h.uploadContext(), parts[at])
				return ok && up.Done == 4<<20 && up.Total == 10<<20 && !b.Shown()
			})
			part := attachAlbum(t, p).Attachments[at]
			if c.fileEditPicture(part) == nil {
				t.Fatal("the message does not show the new photo")
			}
			return part
		}
		back := func() bool {
			parts := attachAlbum(t, p).Attachments
			return len(c.fileEdits) == 0 && len(parts) == 3 && parts[1].Media.ID == album.Attachments[1].Media.ID
		}
		part := start()
		if a := p.menuActions(attachAlbum(t, p)); slices.Contains(a, actionReplaceFile) || slices.Contains(a, actionAddFiles) {
			t.Fatal("another change is offered meanwhile")
		}
		p.cancelUpload(part)
		waitFor(t, "the album as it was", h.draw, back)

		start()
		slow.end <- model.ErrMediaInvalid
		waitFor(t, "the box again", h.draw, func() bool { return back() && c.files.Shown() && c.files.edit != nil && c.files.ready() })
		slow.end <- nil
		c.files.send.click.Click()
		waitFor(t, "the change", h.draw, func() bool {
			parts := attachAlbum(t, p).Attachments
			return len(c.fileEdits) == 0 && !c.files.Shown() && (add && len(parts) == 4 || !add && parts[1].Media.ID != album.Attachments[1].Media.ID)
		})
	}
}
