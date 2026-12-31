// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"bytes"
	"context"
	"image/jpeg"

	"github.com/gotd/td/telegram/uploader"
	"github.com/gotd/td/tg"

	"komarugram/internal/messenger/chattheme"
	"komarugram/internal/messenger/model"
)

func channelStyle(ch *tg.Channel) (out model.ChannelStyle) {
	read := func(c tg.PeerColorClass) model.ChannelColor {
		if a := colorOf(c); a != nil {
			return model.ChannelColor{Index: a.Index, Pattern: a.Pattern}
		}
		return model.ChannelColor{Index: -1}
	}
	out.Reply, out.Profile = read(ch.Color), read(ch.ProfileColor)
	switch s := ch.EmojiStatus.(type) {
	case *tg.EmojiStatus:
		out.Status = s.DocumentID
	case *tg.EmojiStatusCollectible:
		out.Status, out.Gift = s.DocumentID, s.Title
	}
	return out
}

func palette(raw tg.HelpPeerColorsClass, current int, profile, group bool) []model.ColorOption {
	var out []model.ColorOption
	list, ok := raw.(*tg.HelpPeerColors)
	if !ok {
		return out
	}
	for _, opt := range list.Colors {
		if opt.Hidden && opt.ColorID != current {
			continue
		}
		c := model.PeerColor{Index: opt.ColorID, Colors: colorSet(opt.Colors), DarkColors: colorSet(opt.DarkColors)}
		if profile {
			c.Colors, c.DarkColors = profileBackground(opt.Colors), profileBackground(opt.DarkColors)
		}
		level := opt.ChannelMinLevel
		if group {
			level = opt.GroupMinLevel
		}
		out = append(out, model.ColorOption{Color: c, Level: level})
	}
	return out
}

func (s *Store) ChannelPalette(ctx context.Context, id int64) (out model.ChannelPalette, err error) {
	m, ok := s.managePeer(id).management()
	if !ok || !m.CanEditLook() {
		return out, model.ErrChatInaccessible
	}
	ctx, api, p, _, done, err := s.peerOperation(ctx, id)
	if err != nil {
		return out, err
	}
	defer done()
	full, err := api.ChannelsGetFullChannel(ctx, &tg.InputChannel{ChannelID: p.ID, AccessHash: p.Hash})
	if err != nil {
		return out, err
	}
	s.rememberPeers(full.Users, full.Chats)
	var current model.ChannelStyle
	for _, raw := range full.Chats {
		if ch, ok := raw.(*tg.Channel); ok && ch.ID == p.ID {
			current = channelStyle(ch)
		}
	}
	if !m.Group() {
		names, err := api.HelpGetPeerColors(ctx, 0)
		if err != nil {
			return out, err
		}
		out.Reply = palette(names, current.Reply.Index, false, false)
	}
	profiles, err := api.HelpGetPeerProfileColors(ctx, 0)
	if err != nil {
		return out, err
	}
	out.Profile = palette(profiles, current.Profile.Index, true, m.Group())
	backgrounds, err := api.AccountGetDefaultBackgroundEmojis(ctx, 0)
	if err != nil {
		return out, err
	}
	if ids, ok := backgrounds.(*tg.EmojiList); ok {
		out.Backgrounds = ids.DocumentID
	}
	statuses, err := api.AccountGetChannelDefaultEmojiStatuses(ctx, 0)
	if err != nil {
		return out, err
	}
	if list, ok := statuses.(*tg.AccountEmojiStatuses); ok {
		for _, item := range list.Statuses {
			if st, ok := item.(*tg.EmojiStatus); ok {
				out.Statuses = append(out.Statuses, st.DocumentID)
			}
		}
	}
	restricted, err := api.AccountGetChannelRestrictedStatusEmojis(ctx, 0)
	if err != nil {
		return out, err
	}
	if ids, ok := restricted.(*tg.EmojiList); ok {
		out.Restricted = ids.DocumentID
	}
	return out, nil
}

func colorRequest(ch tg.InputChannelClass, c model.ChannelColor, profile bool) *tg.ChannelsUpdateColorRequest {
	r := &tg.ChannelsUpdateColorRequest{Channel: ch, ForProfile: profile}
	if c.Index >= 0 {
		r.SetColor(c.Index)
	}
	r.SetBackgroundEmojiID(c.Pattern)
	return r
}

func (s *Store) SetChannelStyle(ctx context.Context, id int64, k model.StylePart, b model.ChannelStyle, required int) error {
	m, ok := s.managePeer(id).management()
	if !ok || !m.CanEditLook() {
		return model.ErrChatInaccessible
	}
	ctx, api, p, _, done, err := s.peerOperation(ctx, id)
	if err != nil {
		return err
	}
	defer done()
	if m.Group() {
		if k == model.ReplyStyle {
			return model.ErrChatInaccessible
		}
		if k == model.StatusStyle && b.Status != 0 {
			required = s.boostConfig().group.EmojiStatus
		}
	}
	if required > 0 {
		if err = requireChannelLevel(ctx, api, p, required); err != nil {
			return err
		}
	}
	ch := &tg.InputChannel{ChannelID: p.ID, AccessHash: p.Hash}
	var updates tg.UpdatesClass
	switch k {
	case model.ReplyStyle:
		updates, err = api.ChannelsUpdateColor(ctx, colorRequest(ch, b.Reply, false))
	case model.ProfileStyle:
		updates, err = api.ChannelsUpdateColor(ctx, colorRequest(ch, b.Profile, true))
	case model.StatusStyle:
		var status tg.EmojiStatusClass = &tg.EmojiStatusEmpty{}
		if b.Status != 0 {
			status = &tg.EmojiStatus{DocumentID: b.Status}
		}
		updates, err = api.ChannelsUpdateEmojiStatus(ctx, &tg.ChannelsUpdateEmojiStatusRequest{Channel: ch, EmojiStatus: status})
	default:
		return model.ErrChatInaccessible
	}
	return s.channelChanged(ctx, id, updates, err)
}

func paperSettings(w *model.ChatWallpaper) tg.WallPaperSettings {
	v := tg.WallPaperSettings{Motion: w.Motion, Blur: w.Blur, Intensity: w.Intensity, Rotation: w.Rotation}
	for i, set := range []func(int){v.SetBackgroundColor, v.SetSecondBackgroundColor, v.SetThirdBackgroundColor, v.SetFourthBackgroundColor} {
		if i < len(w.Colors) {
			set(int(w.Colors[i]))
		}
	}
	return v
}

func (s *Store) SetChannelWallpaper(ctx context.Context, id int64, b model.WallpaperChoice) error {
	m, ok := s.managePeer(id).management()
	if !ok || !m.CanEditLook() {
		return model.ErrChatInaccessible
	}
	ctx, api, p, _, done, err := s.peerOperation(ctx, id)
	if err != nil {
		return err
	}
	defer done()
	r := &tg.MessagesSetChatWallPaperRequest{Peer: p.input()}
	limits := s.manageLimits()
	if m.Group() {
		limits.SetGroupAppearance(s.boostConfig().group)
	}
	if b.Theme != "" || b.Paper != nil || len(b.File) > 0 {
		level := limits.CustomWallpaper
		if b.Theme != "" {
			level = limits.Wallpaper
		}
		if err = requireChannelLevel(ctx, api, p, level); err != nil {
			return err
		}
	}
	switch {
	case b.Theme != "":
		r.SetWallpaper(&tg.InputWallPaperNoFile{})
		r.SetSettings(tg.WallPaperSettings{Emoticon: b.Theme})
	case b.Paper != nil:
		w := b.Paper
		if w.AccessHash != 0 {
			r.SetWallpaper(&tg.InputWallPaper{ID: w.ID, AccessHash: w.AccessHash})
		} else {
			r.SetWallpaper(&tg.InputWallPaperNoFile{ID: w.ID})
		}
		r.SetSettings(paperSettings(w))
	case len(b.File) > 0:
		img, e := chattheme.Decode(b.File)
		if e != nil {
			return e
		}
		var buf bytes.Buffer
		if e = jpeg.Encode(&buf, img, &jpeg.Options{Quality: 90}); e != nil {
			return e
		}
		file, e := uploader.NewUploader(api).FromBytes(ctx, "wallpaper.jpg", buf.Bytes())
		if e != nil {
			return e
		}
		raw, e := api.AccountUploadWallPaper(ctx, &tg.AccountUploadWallPaperRequest{ForChat: true, File: file, MimeType: "image/jpeg"})
		if e != nil {
			return e
		}
		w, ok := raw.(*tg.WallPaper)
		if !ok {
			return model.ErrChatInaccessible
		}
		r.SetWallpaper(&tg.InputWallPaper{ID: w.ID, AccessHash: w.AccessHash})
		r.SetSettings(w.Settings)
	}
	updates, err := api.MessagesSetChatWallPaper(ctx, r)
	if err = s.channelChanged(ctx, id, updates, err); err != nil {
		return err
	}
	s.invalidateChatTheme(id)
	return nil
}
