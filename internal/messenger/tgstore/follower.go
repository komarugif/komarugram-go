// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"errors"
	"io"

	"komarugram/internal/messenger/model"
)

// Follower is what a window is given of a store that follows another client
// (Store.Follow): what reads the account, and nothing that changes it. The
// interface offers what its store implements, so what is not here is not
// offered: a method that writes, sends, or tells Telegram anything has no
// place among these, and neither has one that asks Telegram.
type Follower struct{ s *Store }

// Follower returns what a window is given of s.
func (s *Store) Follower() *Follower { return &Follower{s} }

var (
	_ model.Store                 = (*Follower)(nil)
	_ model.ConversationStore     = (*Follower)(nil)
	_ model.ChatWatcher           = (*Follower)(nil)
	_ model.HistoryReleaser       = (*Follower)(nil)
	_ model.HistoryWindow         = (*Follower)(nil)
	_ model.CachedHistory         = (*Follower)(nil)
	_ model.MessageLookup         = (*Follower)(nil)
	_ model.MessageRevealer       = (*Follower)(nil)
	_ model.UnreadOpener          = (*Follower)(nil)
	_ model.HistoryEnds           = (*Follower)(nil)
	_ model.PinnedSource          = (*Follower)(nil)
	_ model.PhotoGallery          = (*Follower)(nil)
	_ model.GIFGallery            = (*Follower)(nil)
	_ model.RoundGallery          = (*Follower)(nil)
	_ model.AudioGallery          = (*Follower)(nil)
	_ model.MediaActivitySource   = (*Follower)(nil)
	_ model.AutoRevision          = (*Follower)(nil)
	_ model.ChatSearcher          = (*Follower)(nil)
	_ model.RightsSource          = (*Follower)(nil)
	_ model.SendPermissionsSource = (*Follower)(nil)
	_ model.MessageLinker         = (*Follower)(nil)
	_ model.PeerColorSource       = (*Follower)(nil)
	_ model.PeerBadgesSource      = (*Follower)(nil)
	_ model.UsernameSource        = (*Follower)(nil)
	_ model.ContactSource         = (*Follower)(nil)
	_ model.BlockedSource         = (*Follower)(nil)
	_ model.ChatDetailer          = (*Follower)(nil)
	_ model.PeerProfileSource     = (*Follower)(nil)
)

// errFollows is what only the client that has the account can do.
var errFollows = errors.New("tgstore: another client has the account")

func (f *Follower) Me() model.Profile           { return f.s.Me() }
func (f *Follower) Folders() []model.Folder     { return f.s.Folders() }
func (f *Follower) Chats() []model.Chat         { return f.s.Chats() }
func (f *Follower) FolderDialogs() []model.Chat { return f.s.FolderDialogs() }

func (f *Follower) OpenChat(chat int64)                   { f.s.OpenChat(chat) }
func (f *Follower) OpenUnread(chat int64)                 { f.s.OpenUnread(chat) }
func (f *Follower) WatchChat(viewer any, chat int64)      { f.s.WatchChat(viewer, chat) }
func (f *Follower) ReleaseHistories()                     { f.s.ReleaseHistories() }
func (f *Follower) History(chat int64) model.History      { return f.s.History(chat) }
func (f *Follower) LoadOlder(chat int64)                  { f.s.LoadOlder(chat) }
func (f *Follower) LoadNewer(chat int64)                  { f.s.LoadNewer(chat) }
func (f *Follower) Reveal(chat int64, id model.MessageID) { f.s.Reveal(chat, id) }
func (f *Follower) RevealFirst(chat int64) bool           { return f.s.RevealFirst(chat) }
func (f *Follower) RevealLast(chat int64) bool            { return f.s.RevealLast(chat) }
func (f *Follower) LoadAround(chat int64, id model.MessageID) bool {
	return f.s.LoadAround(chat, id)
}
func (f *Follower) HistorySince(chat int64, revision uint64) (model.History, bool) {
	return f.s.HistorySince(chat, revision)
}
func (f *Follower) CachedFrom(chat int64, from model.MessageID, limit int) []model.Message {
	return f.s.CachedFrom(chat, from, limit)
}
func (f *Follower) CachedLookup(chat int64, id model.MessageID) (model.Message, model.LookupState, bool) {
	return f.s.CachedLookup(chat, id)
}
func (f *Follower) LookupMessage(chat int64, id model.MessageID) (model.Message, model.LookupState) {
	return f.s.LookupMessage(chat, id)
}

// Viewport and SaveView keep where the window is in a chat while it follows:
// the other client has its own.
func (f *Follower) Viewport(chat int64) (model.Viewport, bool) { return f.s.Viewport(chat) }
func (f *Follower) SaveView(v model.Viewport, ls []model.MessageLayout) {
	f.s.SaveView(v, ls)
}
func (f *Follower) Layouts(chat int64, env model.RenderEnvironment) []model.MessageLayout {
	return f.s.Layouts(chat, env)
}

func (f *Follower) PinnedMessages(chat int64) []model.MessageID { return f.s.PinnedMessages(chat) }

// HidePinned does nothing: what is hidden is the account's.
func (f *Follower) HidePinned(int64) func() { return nil }

// Media is what the other client keeps. What it does not is refused as what is
// not downloaded on its own, and asked for again as the cache changes
// (AutoRevision); asked for by the user, it is model.ErrElsewhere.
func (f *Follower) Media(ctx context.Context, m model.Message) ([]byte, error) {
	b, err := f.s.Media(ctx, m)
	switch {
	case err == nil || ctx.Err() != nil:
		return b, err
	case model.IsAutomatic(ctx):
		return nil, model.ErrNotAutomatic
	}
	return nil, model.ErrElsewhere
}
func (f *Follower) AutoRevision() uint64 { return f.s.followedMedia.Load() }
func (f *Follower) CachedMedia(ctx context.Context, m model.Message) ([]byte, error) {
	return f.s.CachedMedia(ctx, m)
}
func (f *Follower) MediaStream(ctx context.Context, m model.Message) (io.ReaderAt, int64, func(), error) {
	r, size, done, err := f.s.MediaStream(ctx, m)
	if err != nil && ctx.Err() == nil {
		err = model.ErrElsewhere
	}
	return r, size, done, err
}
func (f *Follower) MediaActivity() *model.MediaActivity          { return f.s.MediaActivity() }
func (f *Follower) Avatar(id int64) (model.Message, bool)        { return f.s.Avatar(id) }
func (f *Follower) PeerColor(peer int64) (model.PeerColor, bool) { return f.s.PeerColor(peer) }
func (f *Follower) CustomEmoji(ctx context.Context, id int64) (model.Message, error) {
	return f.s.CustomEmoji(ctx, id)
}

func (f *Follower) ChatPhotos(ctx context.Context, chat int64, anchor model.MessageID, dir, limit int) (model.GalleryPage, error) {
	return f.s.ChatPhotos(ctx, chat, anchor, dir, limit)
}
func (f *Follower) ChatGIFs(ctx context.Context, chat int64, anchor model.MessageID, dir, limit int) (model.GalleryPage, error) {
	return f.s.ChatGIFs(ctx, chat, anchor, dir, limit)
}
func (f *Follower) ChatRounds(ctx context.Context, chat int64, anchor model.MessageID, dir, limit int) (model.GalleryPage, error) {
	return f.s.ChatRounds(ctx, chat, anchor, dir, limit)
}
func (f *Follower) ChatAudio(ctx context.Context, chat int64, kind model.SharedKind, anchor model.MessageID, dir, limit int) (model.SharedPage, error) {
	return f.s.ChatAudio(ctx, chat, kind, anchor, dir, limit)
}
func (f *Follower) SearchChat(ctx context.Context, chat int64, text, next string, limit int) (model.ChatSearchPage, error) {
	return f.s.SearchChat(ctx, chat, text, next, limit)
}

func (f *Follower) MessageLink(chat int64, id model.MessageID) (link string, public, ok bool) {
	return f.s.MessageLink(chat, id)
}
func (f *Follower) PeerBadges(id int64) (model.Badges, bool)   { return f.s.PeerBadges(id) }
func (f *Follower) Username(chat int64) string                 { return f.s.Username(chat) }
func (f *Follower) IsContact(user int64) bool                  { return f.s.IsContact(user) }
func (f *Follower) Blocked(peer int64) bool                    { return f.s.Blocked(peer) }
func (f *Follower) ChatDetails(chat int64) model.ChatDetails   { return f.s.ChatDetails(chat) }
func (f *Follower) Online(context.Context, int64) (int, error) { return 0, errFollows }
func (f *Follower) PeerProfile(_ context.Context, chat int64) (model.PeerProfile, error) {
	if profile, ok := f.s.CachedPeerProfile(chat); ok {
		return profile, nil
	}
	return model.PeerProfile{}, errFollows
}
func (f *Follower) CachedPeerProfile(chat int64) (model.PeerProfile, bool) {
	return f.s.CachedPeerProfile(chat)
}

// CachedCollectibleBackdrop implements model.PeerProfileSource: it is in the
// cache.
func (f *Follower) CachedCollectibleBackdrop(ctx context.Context, username string) (*model.CollectibleBackdrop, bool) {
	return f.s.CachedCollectibleBackdrop(ctx, username)
}
func (f *Follower) CollectibleUsername(context.Context, string) (model.CollectibleUsername, error) {
	return model.CollectibleUsername{}, errFollows
}

// The account writes nowhere, and a message may be saved at the most.
func (f *Follower) CanSend(int64) bool { return false }
func (f *Follower) MessageRights(chat int64, msgs []model.Message) model.MessageRights {
	return model.MessageRights{Save: f.s.MessageRights(chat, msgs).Save}
}
func (f *Follower) SendPermissions(int64) model.SendPermissions {
	return model.SendPermissions{Unavailable: true}
}
