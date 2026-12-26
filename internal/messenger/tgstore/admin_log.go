// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"time"

	"github.com/gotd/td/tg"

	"komarugram/internal/messenger/historycache"
	"komarugram/internal/messenger/model"
)

func (s *Store) AdminLogAvailable(chat int64) bool {
	c := s.history
	c.mu.Lock()
	p := c.peers[chat]
	c.mu.Unlock()
	return p.Kind == "channel" && p.Rights.Admin && !p.Rights.Left && !p.Rights.Monoforum
}

func (s *Store) AdminRevision(chat int64) uint64 {
	s.journal.mu.Lock()
	defer s.journal.mu.Unlock()
	return s.journal.adminChanges[chat]
}
func (s *Store) adminChanged(chat int64) {
	s.journal.mu.Lock()
	if s.journal.adminChanges == nil {
		s.journal.adminChanges = map[int64]uint64{}
	}
	s.journal.adminChanges[chat]++
	s.journal.mu.Unlock()
}

func adminFilter(kinds []model.AdminKind) tg.ChannelAdminLogEventsFilter {
	has := func(k model.AdminKind) bool { return slices.Contains(kinds, k) }
	return tg.ChannelAdminLogEventsFilter{
		Delete: has(model.AdminDelete), Edit: has(model.AdminEdit), Pinned: has(model.AdminPin),
		Join: has(model.AdminJoin), Invite: has(model.AdminJoin), Leave: has(model.AdminLeave),
		Ban: has(model.AdminBan), Unban: has(model.AdminBan), Kick: has(model.AdminBan), Unkick: has(model.AdminBan),
		Promote: has(model.AdminPromote), Demote: has(model.AdminPromote), EditRank: has(model.AdminPromote),
		Info: has(model.AdminSettings), Settings: has(model.AdminSettings), SubExtend: has(model.AdminSettings),
		Invites: has(model.AdminInvite), GroupCall: has(model.AdminCall), Forums: has(model.AdminTopic),
	}
}

func (s *Store) AdminLog(ctx context.Context, q model.AdminQuery) ([]model.AdminEvent, error) {
	return s.adminPage(ctx, q, model.JournalPageSize)
}

func (s *Store) adminPage(ctx context.Context, q model.AdminQuery, limit int) ([]model.AdminEvent, error) {
	if !s.AdminLogAvailable(q.ChatID) {
		return nil, errors.New("admin log unavailable")
	}
	cache := s.Cache()
	keep := s.journal.on.Load() && cache != nil
	if q.Disk {
		if !keep {
			return nil, nil
		}
		return cache.AdminLog(ctx, q)
	}
	ctx, api, peer, _, done, err := s.peerOperation(ctx, q.ChatID)
	if err != nil {
		return nil, err
	}
	defer done()
	req := &tg.ChannelsGetAdminLogRequest{Channel: &tg.InputChannel{ChannelID: peer.ID, AccessHash: peer.Hash}, MaxID: q.MaxID, MinID: q.MinID, Limit: limit}
	if len(q.Kinds) != 0 {
		req.SetEventsFilter(adminFilter(q.Kinds))
	}
	res, err := api.ChannelsGetAdminLog(ctx, req)
	if err != nil {
		return nil, err
	}
	s.rememberPeers(res.Users, res.Chats)
	if !s.AdminLogAvailable(q.ChatID) {
		return nil, errors.New("lost access to admin log")
	}
	s.history.mu.Lock()
	names, _ := s.history.peerNames()
	s.history.mu.Unlock()
	var out []model.AdminEvent
	for _, raw := range res.Events {
		e := model.AdminEvent{ID: raw.ID, ChatID: q.ChatID, At: time.Unix(int64(raw.Date), 0), ActorID: raw.UserID, Actor: names[raw.UserID]}
		if e.Actor == "" {
			e.Actor = peer.Name
		}
		before, after := adminAction(&e, raw.Action, names)
		for i, part := range []tg.MessageClass{before, after} {
			// An unpinned message comes empty, with nothing but its id.
			if _, empty := part.(*tg.MessageEmpty); empty || part == nil {
				continue
			}
			m, err := s.detachedMessage(ctx, peer, part, keep && s.journal.on.Load())
			if err != nil {
				return nil, err
			}
			if m.Key.MessageID == 0 {
				continue
			}
			m.AdminEventID = e.ID
			if i == 0 {
				e.Before = &m
			} else {
				e.After = &m
			}
		}
		out = append(out, e)
	}
	if cache != nil && limit > 1 {
		completeAdminAlbums(ctx, cache, out)
	}
	if keep && s.journal.on.Load() {
		_ = s.unkept("save admin log", ifRoom(cache.SaveAdminLog(ctx, out)))
	}
	return out, nil
}

// adminAction returns the messages to convert outside the chat's history.
// The action name is an internal key, never a phrase from a language pack.
func adminAction(e *model.AdminEvent, action tg.ChannelAdminLogEventActionClass, names map[int64]string) (before, after tg.MessageClass) {
	target := func(part tg.ChannelParticipantClass) string {
		switch p := part.(type) {
		case interface{ GetUserID() int64 }:
			return names[p.GetUserID()]
		case interface{ GetPeer() tg.PeerClass }:
			return names[peerID(p.GetPeer())]
		}
		return ""
	}
	switch a := action.(type) {
	case *tg.ChannelAdminLogEventActionEditMessage:
		e.Kind, e.Action = model.AdminEdit, "edit"
		return a.PrevMessage, a.NewMessage
	case *tg.ChannelAdminLogEventActionDeleteMessage:
		e.Kind, e.Action = model.AdminDelete, "delete"
		return a.Message, nil
	case *tg.ChannelAdminLogEventActionStopPoll:
		e.Kind, e.Action = model.AdminSettings, "poll"
	case *tg.ChannelAdminLogEventActionUpdatePinned:
		e.Kind, e.Action = model.AdminPin, "pin"
		return nil, a.Message
	case *tg.ChannelAdminLogEventActionSendMessage:
		e.Kind, e.Action = model.AdminSend, "send"
		return nil, a.Message
	case *tg.ChannelAdminLogEventActionParticipantJoin, *tg.ChannelAdminLogEventActionParticipantJoinByInvite, *tg.ChannelAdminLogEventActionParticipantJoinByRequest:
		e.Kind, e.Action = model.AdminJoin, "join"
	case *tg.ChannelAdminLogEventActionParticipantInvite:
		e.Kind, e.Action, e.Target = model.AdminJoin, "add", target(a.Participant)
	case *tg.ChannelAdminLogEventActionParticipantLeave:
		e.Kind, e.Action = model.AdminLeave, "leave"
	case *tg.ChannelAdminLogEventActionParticipantToggleBan:
		e.Kind, e.Action, e.Target = model.AdminBan, "ban", target(a.NewParticipant)
	case *tg.ChannelAdminLogEventActionParticipantToggleAdmin:
		e.Kind, e.Action, e.Target = model.AdminPromote, "promote", target(a.NewParticipant)
	case *tg.ChannelAdminLogEventActionParticipantEditRank:
		e.Kind, e.Action, e.Target, e.Old, e.New = model.AdminPromote, "promote", names[a.UserID], a.PrevRank, a.NewRank
	case *tg.ChannelAdminLogEventActionChangeTitle:
		e.Kind, e.Action, e.Old, e.New = model.AdminSettings, "title", a.PrevValue, a.NewValue
	case *tg.ChannelAdminLogEventActionChangeAbout:
		e.Kind, e.Action, e.Old, e.New = model.AdminSettings, "settings", a.PrevValue, a.NewValue
	case *tg.ChannelAdminLogEventActionChangeUsername:
		e.Kind, e.Action, e.Old, e.New = model.AdminSettings, "settings", a.PrevValue, a.NewValue
	case *tg.ChannelAdminLogEventActionExportedInviteDelete, *tg.ChannelAdminLogEventActionExportedInviteRevoke, *tg.ChannelAdminLogEventActionExportedInviteEdit:
		e.Kind, e.Action = model.AdminInvite, "invite"
	case *tg.ChannelAdminLogEventActionStartGroupCall, *tg.ChannelAdminLogEventActionDiscardGroupCall, *tg.ChannelAdminLogEventActionParticipantMute, *tg.ChannelAdminLogEventActionParticipantUnmute, *tg.ChannelAdminLogEventActionToggleGroupCallSetting, *tg.ChannelAdminLogEventActionParticipantVolume:
		e.Kind, e.Action = model.AdminCall, "call"
	case *tg.ChannelAdminLogEventActionCreateTopic, *tg.ChannelAdminLogEventActionEditTopic, *tg.ChannelAdminLogEventActionDeleteTopic, *tg.ChannelAdminLogEventActionPinTopic:
		e.Kind, e.Action = model.AdminTopic, "topic"
	case *tg.ChannelAdminLogEventActionChangePhoto,
		*tg.ChannelAdminLogEventActionToggleInvites,
		*tg.ChannelAdminLogEventActionToggleSignatures,
		*tg.ChannelAdminLogEventActionChangeStickerSet,
		*tg.ChannelAdminLogEventActionTogglePreHistoryHidden,
		*tg.ChannelAdminLogEventActionDefaultBannedRights,
		*tg.ChannelAdminLogEventActionChangeLinkedChat,
		*tg.ChannelAdminLogEventActionChangeLocation,
		*tg.ChannelAdminLogEventActionToggleSlowMode,
		*tg.ChannelAdminLogEventActionChangeHistoryTTL,
		*tg.ChannelAdminLogEventActionToggleNoForwards,
		*tg.ChannelAdminLogEventActionChangeAvailableReactions,
		*tg.ChannelAdminLogEventActionChangeUsernames,
		*tg.ChannelAdminLogEventActionToggleForum,
		*tg.ChannelAdminLogEventActionToggleAntiSpam,
		*tg.ChannelAdminLogEventActionChangePeerColor,
		*tg.ChannelAdminLogEventActionChangeProfilePeerColor,
		*tg.ChannelAdminLogEventActionChangeWallpaper,
		*tg.ChannelAdminLogEventActionChangeEmojiStatus,
		*tg.ChannelAdminLogEventActionChangeEmojiStickerSet,
		*tg.ChannelAdminLogEventActionToggleSignatureProfiles,
		*tg.ChannelAdminLogEventActionParticipantSubExtend,
		*tg.ChannelAdminLogEventActionToggleAutotranslation:
		e.Kind, e.Action = model.AdminSettings, "settings"
	}
	return nil, nil
}

func (s *Store) refreshAdminReference(ctx context.Context, m model.Message) error {
	events, err := s.adminPage(ctx, model.AdminQuery{ChatID: m.Key.ChatID, MaxID: m.AdminEventID + 1}, 1)
	if err != nil {
		return err
	}
	if len(events) != 1 || events[0].ID != m.AdminEventID {
		return errors.New("admin log event expired")
	}
	object, found := model.MediaObject(m.Media.ID), false
	for _, msg := range []*model.Message{events[0].Before, events[0].After} {
		if msg != nil {
			// A link's preview, a gift's or an article's are media too.
			msg.EachMedia(func(key string, _ model.MediaKind) { found = found || model.MediaObject(key) == object })
		}
	}
	if found {
		return nil
	}
	return errors.New("media no longer available from the admin log")
}

// The log can return just the changed part of an album. Use neighbours
// already on this device for unchanged parts. Never fetch the deleted
// message or add the log's copy to a conversation.
func completeAdminAlbums(ctx context.Context, cache *historycache.Cache, events []model.AdminEvent) {
	for _, e := range events {
		if e.Kind != model.AdminEdit || e.Before == nil || e.After == nil || e.Before.GroupedID == 0 {
			continue
		}
		group := e.Before.GroupedID
		parts, err := cache.Around(ctx, e.ChatID, int(e.Before.Key.MessageID), 24)
		if err != nil {
			continue
		}
		for _, m := range []*model.Message{e.Before, e.After} {
			album := []model.Message{*m}
			for _, part := range parts {
				if part.GroupedID == group && part.Key != m.Key && part.Media != nil {
					album = append(album, part)
				}
			}
			if len(album) > 1 {
				slices.SortFunc(album, func(a, b model.Message) int { return cmp.Compare(a.Key.MessageID, b.Key.MessageID) })
				m.Attachments = album
			}
		}
	}
}
