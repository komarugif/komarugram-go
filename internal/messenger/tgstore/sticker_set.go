// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"komarugram/internal/messenger/model"

	"github.com/gotd/td/tg"
)

func inputStickerSet(ref model.StickerSetRef) (tg.InputStickerSetClass, error) {
	switch ref.Type {
	case "id":
		return &tg.InputStickerSetID{ID: ref.ID, AccessHash: ref.AccessHash}, nil
	case "short_name":
		return &tg.InputStickerSetShortName{ShortName: ref.ShortName}, nil
	case "dice":
		return &tg.InputStickerSetDice{Emoticon: ref.Emoticon}, nil
	case "premium_gifts":
		return &tg.InputStickerSetPremiumGifts{}, nil
	case "emoji_default_statuses":
		return &tg.InputStickerSetEmojiDefaultStatuses{}, nil
	case "emoji_default_topic_icons":
		return &tg.InputStickerSetEmojiDefaultTopicIcons{}, nil
	case "emoji_channel_default_statuses":
		return &tg.InputStickerSetEmojiChannelDefaultStatuses{}, nil
	default:
		return nil, errors.New("sticker set reference unavailable")
	}
}

// stickerSetKey is where a set of ref is cached, or "" for a set that is
// not, such as a dice.
func stickerSetKey(ref model.StickerSetRef) string {
	switch ref.Type {
	case "id":
		return fmt.Sprintf("stickerset/id/%d", ref.ID)
	case "short_name":
		return "stickerset/name/" + strings.ToLower(ref.ShortName)
	}
	return ""
}

// CachedStickerSet is the set of ref as StickerSet last returned it. The
// locations of its media were saved with it.
func (s *Store) CachedStickerSet(ctx context.Context, ref model.StickerSetRef) (model.StickerSet, bool) {
	cache, key := s.Cache(), stickerSetKey(ref)
	if cache == nil || key == "" {
		return model.StickerSet{}, false
	}
	var set model.StickerSet
	ok, err := cache.Get(ctx, key, &set)
	return set, ok && err == nil
}

// cacheStickerSet saves set as fetched by ref, and by its ID.
func (s *Store) cacheStickerSet(ctx context.Context, ref model.StickerSetRef, set model.StickerSet) {
	cache := s.Cache()
	if cache == nil {
		return
	}
	keys := []string{stickerSetKey(ref), stickerSetKey(set.Ref)}
	if set.Ref.ShortName != "" && ref.Type != "short_name" {
		keys = append(keys, stickerSetKey(model.StickerSetRef{Type: "short_name", ShortName: set.Ref.ShortName}))
	}
	for _, key := range keys {
		if key != "" {
			_ = cache.Put(ctx, key, set)
		}
	}
}

func (s *Store) StickerSet(ctx context.Context, ref model.StickerSetRef) (model.StickerSet, error) {
	input, err := inputStickerSet(ref)
	if err != nil {
		return model.StickerSet{}, err
	}
	s.history.mu.Lock()
	api := s.history.api
	s.history.mu.Unlock()
	if api == nil {
		return model.StickerSet{}, errors.New("sticker set unavailable offline")
	}
	raw, err := api.MessagesGetStickerSet(ctx, &tg.MessagesGetStickerSetRequest{Stickerset: input})
	if err != nil {
		return model.StickerSet{}, err
	}
	pack, ok := raw.(*tg.MessagesStickerSet)
	if !ok {
		return model.StickerSet{}, errors.New("sticker set unavailable")
	}
	_, installed := pack.Set.GetInstalledDate()
	author := model.StickerSetCreatorID(pack.Set.ID)
	if pack.Set.Creator {
		author = s.Me().ID
	}
	set := model.StickerSet{
		Ref:       model.StickerSetRef{Type: "id", ID: pack.Set.ID, AccessHash: pack.Set.AccessHash, ShortName: pack.Set.ShortName},
		Title:     pack.Set.Title,
		AuthorID:  author,
		Count:     pack.Set.Count,
		Items:     s.pickerItems(ctx, pack.Documents),
		Installed: installed && !pack.Set.Archived,
		Emoji:     pack.Set.Emojis,
		Masks:     pack.Set.Masks,
	}
	s.cacheStickerSet(ctx, ref, set)
	return set, nil
}

func (s *Store) SetStickerSetInstalled(ctx context.Context, ref model.StickerSetRef, installed bool) error {
	input, err := inputStickerSet(ref)
	if err != nil {
		return err
	}
	s.history.mu.Lock()
	api := s.history.api
	s.history.mu.Unlock()
	if api == nil {
		return errors.New("sticker set unavailable offline")
	}
	if installed {
		_, err = api.MessagesInstallStickerSet(ctx, &tg.MessagesInstallStickerSetRequest{Stickerset: input})
	} else {
		var removed bool
		removed, err = api.MessagesUninstallStickerSet(ctx, input)
		if err == nil && !removed {
			err = errors.New("sticker set was not removed")
		}
	}
	if err == nil {
		s.picker.expire(model.PickerStickers, model.PickerEmoji)
		if set, ok := s.CachedStickerSet(ctx, ref); ok {
			set.Installed = installed
			s.cacheStickerSet(ctx, ref, set)
		}
	}
	return err
}

// StickerSetOrder implements model.StickerSetRestorer, by the picker's
// catalogue.
func (s *Store) StickerSetOrder(ctx context.Context, emoji bool) []int64 {
	tab := stickerTab(emoji)
	s.picker.mu.Lock()
	page, ok := s.picker.pages[tab]
	s.picker.mu.Unlock()
	if cache := s.Cache(); !ok && cache != nil {
		var saved pickerSaved
		if found, err := cache.Get(ctx, pickerKey(tab), &saved); err == nil && found {
			page = saved.Page
		}
	}
	var order []int64
	for _, pack := range page.Packs {
		order = append(order, pack.ID)
	}
	return order
}

// RestoreStickerSet implements model.StickerSetRestorer: Telegram puts a set
// added first, so they are ordered anew.
func (s *Store) RestoreStickerSet(ctx context.Context, ref model.StickerSetRef, emoji bool, order []int64) error {
	if err := s.SetStickerSetInstalled(ctx, ref, true); err != nil {
		return err
	}
	if !slices.Contains(order, ref.ID) || order[0] == ref.ID {
		return nil
	}
	s.history.mu.Lock()
	api := s.history.api
	s.history.mu.Unlock()
	if api == nil {
		return errNotConnected
	}
	_, err := api.MessagesReorderStickerSets(ctx, &tg.MessagesReorderStickerSetsRequest{Emojis: emoji, Order: order})
	s.picker.expire(stickerTab(emoji))
	return err
}

// StickerSetAuthor finds the creator: known, by a message of theirs the
// cache has, or as the lookup bot tells (userFromLookupBot), which is
// asked the ID inline. It never sends a message, to the creator or the bot.
func (s *Store) StickerSetAuthor(ctx context.Context, id int64) (model.Chat, error) {
	if id <= 0 {
		return model.Chat{}, errors.New("sticker creator unavailable")
	}
	s.history.mu.Lock()
	peer := s.history.peers[id]
	api := s.history.api
	s.history.mu.Unlock()
	if peer.Kind == "user" && (peer.Hash != 0 || peer.Rights.Self) && !peer.Rights.Muted {
		return s.chatFor(id, nil), nil
	}
	if api == nil {
		return model.Chat{}, errors.New("sticker creator unavailable offline")
	}
	// Telegram gives a user it knows only by id for a message of theirs,
	// as it gives a group's member brought as a min user: one the cache
	// has of them in a group or a channel.
	if key, ok, err := s.senderMessage(ctx, id); err == nil && ok {
		if chat, err := s.SenderChat(ctx, model.Message{Key: key, SenderID: id}); err == nil {
			return chat, nil
		}
	}
	if chat, ok := s.userFromLookupBot(ctx, api, id); ok {
		return chat, nil
	}
	users, err := api.UsersGetUsers(ctx, []tg.InputUserClass{&tg.InputUser{UserID: id}})
	if err != nil {
		return model.Chat{}, err
	}
	for _, raw := range users {
		if user, ok := raw.(*tg.User); ok && user.ID == id && !user.Deleted && !user.Min && (user.AccessHash != 0 || user.Self) {
			s.rememberPeers([]tg.UserClass{user}, nil)
			return s.chatFor(id, nil), nil
		}
	}
	return model.Chat{}, errors.New("sticker creator unavailable")
}

// senderMessage is a message the cache has of sender in a group or a
// channel, none without a cache.
func (s *Store) senderMessage(ctx context.Context, sender int64) (model.MessageKey, bool, error) {
	if s.history.cache == nil {
		return model.MessageKey{}, false, nil
	}
	return s.history.cache.SenderMessage(ctx, sender)
}
