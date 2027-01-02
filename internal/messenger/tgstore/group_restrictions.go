// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"time"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/tg"

	"komarugram/internal/messenger/model"
)

func groupRestrictions(r tg.ChatBannedRights) model.GroupRestrictions {
	r.SetFlags()
	return model.GroupRestrictions{Flags: model.Restriction(r.Flags), Until: r.UntilDate}
}

func telegramRestrictions(r model.GroupRestrictions) tg.ChatBannedRights {
	has := func(bit model.Restriction) bool { return r.Flags&bit != 0 }
	return tg.ChatBannedRights{
		Flags:             bin.Fields(r.Flags),
		UntilDate:         r.Until,
		ViewMessages:      has(model.RestrictView),
		SendMessages:      has(model.RestrictMessages),
		SendMedia:         has(model.RestrictMedia),
		SendStickers:      has(model.RestrictStickers),
		SendGifs:          has(model.RestrictGIFs),
		SendGames:         has(model.RestrictGames),
		SendInline:        has(model.RestrictInline),
		EmbedLinks:        has(model.RestrictLinks),
		SendPolls:         has(model.RestrictPolls),
		ChangeInfo:        has(model.RestrictInfo),
		InviteUsers:       has(model.RestrictInvite),
		PinMessages:       has(model.RestrictPin),
		ManageTopics:      has(model.RestrictTopics),
		SendPhotos:        has(model.RestrictPhotos),
		SendVideos:        has(model.RestrictVideos),
		SendRoundvideos:   has(model.RestrictRoundVideos),
		SendAudios:        has(model.RestrictMusic),
		SendVoices:        has(model.RestrictVoice),
		SendDocs:          has(model.RestrictFiles),
		SendPlain:         has(model.RestrictText),
		EditRank:          has(model.RestrictRank),
		SendReactions:     has(model.RestrictReactions),
		ManageLinkedPeers: has(model.RestrictLinked),
	}
}

// A successful write can return no update with the new defaults.
func (c *conversation) rememberGroupDefaults(id int64, r model.GroupRestrictions) {
	c.mu.Lock()
	defer c.mu.Unlock()
	p := c.peers[id]
	p.Rights.GroupDefaults, p.Rights.GroupDefaultsUntil = r.Flags, r.Until
	p.Rights.Default = bannedKinds(telegramRestrictions(r))
	p.Rights.setChangeInfo(r.Flags&model.RestrictInfo != 0)
	c.setPeer(id, p)
}

func (s *Store) SetMemberRestrictions(ctx context.Context, id int64, a model.ChannelPerson, next model.GroupRestrictions) error {
	m, ok := s.managePeer(id).management()
	peer := s.managePeer(a.Chat.ID)
	if !ok || m.Kind != model.Supergroup || !m.CanRestrict(a) || a.Admin || peer.ID == 0 || peer.Rights.Self || a.Chat.ID == s.Me().ID || next.Flags&model.RestrictView != 0 {
		return model.ErrChatInaccessible
	}
	r, ok := m.MergePermissions(a.Restrictions, next, true)
	if !ok || r.Until != 0 && r.Until != a.Restrictions.Until && !model.ValidRestrictionDate(time.Now(), time.Unix(int64(r.Until), 0)) {
		return model.ErrChatInaccessible
	}
	ctx, api, p, _, done, err := s.peerOperation(ctx, id)
	if err != nil {
		return err
	}
	defer done()
	updates, err := api.ChannelsEditBanned(ctx, &tg.ChannelsEditBannedRequest{
		Channel:     &tg.InputChannel{ChannelID: p.ID, AccessHash: p.Hash},
		Participant: peer.input(), BannedRights: telegramRestrictions(r),
	})
	return s.channelChanged(ctx, id, updates, err)
}
