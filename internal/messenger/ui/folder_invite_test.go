// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"errors"
	"slices"
	"testing"

	"komarugram/internal/messenger/mockstore"
	"komarugram/internal/messenger/model"
)

func sampleFolderInvite(existing bool) model.FolderInvite {
	inv := model.FolderInvite{Folder: model.Folder{Title: "Мастерская ⭐", TitleEntities: []model.Entity{{Kind: "emoji", Offset: 11, Length: 1, DocumentID: 77}}, Emoticon: "🎨"}, Peers: []model.FolderInvitePeer{
		{Chat: model.Chat{ID: -1, Title: "Иллюстрация", Kind: model.KindChannel, Members: 1280}},
		{Chat: model.Chat{ID: -2, Title: "Типографика", Kind: model.KindGroup, Members: 46}},
		{Chat: model.Chat{ID: -3, Title: "Дизайн и книги", Kind: model.KindChannel, Members: 309}, Member: true},
		{Chat: model.Chat{ID: -4, Title: "Архитектура", Kind: model.KindGroup, Members: 157}, Member: true},
		{Chat: model.Chat{ID: -5, Title: "Архив выставок", Kind: model.KindGroup}, Unavailable: true},
	}}
	if existing {
		inv.Folder.ID = 7
		inv.Peers[2].Already = true
		inv.Peers[3].Already = true
	}
	return inv
}

type folderLinkStore struct {
	*mockstore.Store
	preview       model.FolderInvite
	refused       int64
	subscriptions []int64
	joins         [][]int64
	fail          bool
	delayed       chan struct{}
}

func (s *folderLinkStore) JoinChat(_ context.Context, id int64) error {
	s.subscriptions = append(s.subscriptions, id)
	if id == s.refused {
		return model.ErrChatInaccessible
	}
	return nil
}

func (s *folderLinkStore) CheckFolderInvite(ctx context.Context, slug string) (model.FolderInvite, error) {
	if slug == "Slow" {
		<-ctx.Done()
		close(s.delayed)
		return model.FolderInvite{}, ctx.Err()
	}
	return s.preview, nil
}
func (s *folderLinkStore) JoinFolderInvite(_ context.Context, slug string, folder int64, ids []int64) (int64, error) {
	s.joins = append(s.joins, ids)
	if s.fail || slug != "Works" || folder != s.preview.Folder.ID {
		return 0, errors.New("join failed")
	}
	return 7, nil
}

func TestFolderInviteSharedLinks(t *testing.T) {
	m := model.Message{Entities: []model.Entity{
		{Kind: "url", URL: "tg://addlist?slug=Works"}, {Kind: "url", URL: "https://t.me/addlist/Works"},
	}}
	if got := sharedURLs(m); !slices.Equal(got, []string{"https://t.me/addlist/Works"}) {
		t.Fatalf("shared links: %v", got)
	}
}

func TestFolderInviteSelection(t *testing.T) {
	h := newComposerHarness(t)
	s := &folderLinkStore{Store: h.p.source.(*mockstore.Store), preview: sampleFolderInvite(true)}
	h.p.source = s
	var opened int64
	h.p.openFolder = func(id int64) { opened = id }
	d := &h.p.folderInvite
	wait := func(what string, done func() bool) { t.Helper(); waitFor(t, what, func() { h.frame() }, done) }
	open := func() {
		h.p.askLink("tg://addlist?slug=Works")
		wait("folder preview", func() bool { return d.ready })
		h.frame()
	}
	open()
	d.rows[-2].click.Click()
	h.frame()
	d.subscribe.click.Click()
	h.frame()
	wait("subscription", func() bool { return !d.joining })
	if !slices.Equal(s.subscriptions, []int64{-1}) || len(s.joins) != 0 || opened != 0 {
		t.Fatalf("subscribed %v, folder joins %v, opened %d", s.subscriptions, s.joins, opened)
	}
	open()
	s.refused = -2
	d.subscribe.click.Click()
	h.frame()
	wait("partial subscription", func() bool { return !d.joining })
	if !d.selection[-2] || len(d.selection) != 1 || len(s.joins) != 0 || d.modal.closing {
		t.Fatalf("partial join lost remaining selection: %v", d.selection)
	}
	// A late result from the previous link must not close this preview.
	s.delayed = make(chan struct{})
	h.p.askLink("t.me/addlist/Slow")
	open()
	wait("previous check cancellation", func() bool {
		select {
		case <-s.delayed:
			return true
		default:
			return false
		}
	})
	h.frame()
	if !d.ready || d.modal.closing {
		t.Fatal("previous check dismissed the replacement")
	}
	if d.eligible != 2 || len(d.selection) != 2 {
		t.Fatalf("preset %v", d.selection)
	}
	d.toggle.click.Click()
	h.frame()
	if len(d.selection) != 0 {
		t.Fatal("deselect all retained candidates")
	}
	d.apply.click.Click()
	h.frame()
	if len(s.joins) != 0 || d.modal.Shown() && !d.modal.closing {
		t.Fatal("empty selection did not dismiss without joining")
	}

	open()
	d.rows[-1].click.Click()
	h.frame()
	s.fail = true
	d.apply.click.Click()
	h.frame()
	wait("join error", func() bool { return d.result == nil })
	if !d.modal.Shown() || !d.selection[-2] || len(d.selection) != 1 {
		t.Fatal("network failure lost the selection")
	}
	s.fail = false
	d.apply.click.Click()
	d.apply.click.Click()
	h.frame()
	wait("imported folder", func() bool { return opened == 7 })
	if len(s.joins) != 2 || !slices.Equal(s.joins[0], []int64{-2}) || !slices.Equal(s.joins[1], []int64{-2}) {
		t.Fatalf("join requests %v", s.joins)
	}

	opened = 0
	s.preview.Peers = s.preview.Peers[2:4]
	h.p.askLink("t.me/addlist/Works")
	wait("existing folder", func() bool { return opened == 7 })
	if len(s.joins) != 2 {
		t.Fatal("opening an imported folder sent another join")
	}
}
