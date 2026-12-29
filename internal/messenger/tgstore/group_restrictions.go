// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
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
