// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"slices"
	"strings"

	"github.com/gotd/td/telegram/uploader"
	"github.com/gotd/td/tg"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/sendfiles"
)

type privateCommand struct {
	bot     int64
	command string
}

// Group commands are scoped to that group. A bot can have a different
// command list in a direct chat.
func (s *Store) rememberCommands(chat int64, bots []tg.BotInfo) {
	var list []privateCommand
	for _, b := range bots {
		id := b.UserID
		if chat > 0 {
			id = chat
		}
		for _, cmd := range b.Commands {
			if cmd.Ephemeral {
				list = append(list, privateCommand{id, cmd.Command})
			}
		}
	}
	c := s.history
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.ephemeral.commands == nil {
		c.ephemeral.commands = make(map[int64][]privateCommand)
	}
	c.ephemeral.commands[chat] = list
}

// membersChanged follows a change of a basic group's members. A bot that
// joined brings commands the list kept does not have: until it is read
// again, which of the commands are private is not known.
func (s *Store) membersChanged(chat int64) {
	s.bumpManagement(chat)
	c := s.history
	c.mu.Lock()
	_, known := c.ephemeral.commands[chat]
	delete(c.ephemeral.commands, chat)
	ctx := c.ctx
	c.mu.Unlock()
	if !known {
		return // Read when the chat is opened.
	}
	go func() {
		defer crash.Recover("bot commands", nil)
		_ = s.RefreshSendPermissions(ctx, chat)
	}()
}

func (s *Store) updateCommands(u *tg.UpdateBotCommands) {
	chat := peerID(u.Peer)
	c := s.history
	c.mu.Lock()
	list, known := c.ephemeral.commands[chat]
	if known || chat > 0 {
		if c.ephemeral.commands == nil {
			c.ephemeral.commands = make(map[int64][]privateCommand)
		}
		list = slices.DeleteFunc(list, func(cmd privateCommand) bool { return cmd.bot == u.BotID })
		for _, cmd := range u.Commands {
			if cmd.Ephemeral {
				list = append(list, privateCommand{u.BotID, cmd.Command})
			}
		}
		c.ephemeral.commands[chat] = list
	}
	c.mu.Unlock()
	if chat > 0 {
		b := &s.bots
		b.mu.Lock()
		if info, ok := b.info[chat]; ok {
			info.Commands = nil
			for _, cmd := range u.Commands {
				info.Commands = append(info.Commands, model.BotCommand{Command: cmd.Command, Description: cmd.Description, Ephemeral: cmd.Ephemeral})
			}
			b.info[chat] = info
		}
		b.mu.Unlock()
	}
}

// A command with unknown visibility must never fall back to a public send.
func (c *conversation) commandBot(chat int64, command, name string) (int64, bool) {
	p := c.peers[chat]
	// A record kept by an older build does not tell a supergroup by
	// Megagroup: any channel but a broadcast may have bots with commands.
	group := p.Kind == "chat" || p.Kind == "channel" && !p.Rights.Broadcast && !p.Rights.Monoforum
	if command == "" || !p.Rights.Bot && !group {
		return 0, true
	}
	list, known := c.ephemeral.commands[chat]
	for _, cmd := range list {
		if !strings.EqualFold(command, cmd.command) {
			continue
		}
		bot := c.peers[cmd.bot]
		if bot.ID == 0 || name != "" && bot.Username == "" {
			return 0, false
		}
		if name == "" || strings.EqualFold(name, bot.Username) {
			return cmd.bot, true
		}
	}
	return 0, known
}

func (s *Store) PrivateCommand(chat int64, text string) (private, known bool) {
	cmd, name := model.ParseBotCommand(text)
	if cmd == "" {
		return false, true
	}
	c := s.history
	c.mu.Lock()
	defer c.mu.Unlock()
	real, _ := c.threadChat(chat)
	id, known := c.commandBot(real, cmd, name)
	return id != 0, known
}

func (s *Store) loadCommands(ctx context.Context, chat int64) error {
	if chat < 0 {
		return s.RefreshSendPermissions(ctx, chat)
	}
	ctx, api, p, _, done, err := s.peerOperation(ctx, chat)
	if err != nil {
		return err
	}
	defer done()
	full, err := api.UsersGetFullUser(ctx, p.inputUser())
	if err != nil {
		return err
	}
	s.rememberCommands(chat, []tg.BotInfo{full.FullUser.BotInfo})
	return nil
}

// sendEphemeral intercepts the request before staging attachments or
// persisting the outbox. Even a stale private reply must stay private.
func (s *Store) sendEphemeral(ctx context.Context, shown int64, msg model.OutgoingMessage) (bool, error) {
	cmd, name := model.ParseBotCommand(msg.Text)
	if msg.ReplyTo >= 0 && cmd == "" {
		if msg.Private {
			return true, model.ErrEphemeralGone
		}
		return false, nil
	}
	c := s.history
	c.mu.Lock()
	chat, top := c.threadChat(shown)
	if c.isTopic(shown) && top == model.GeneralTopic {
		top = 0
	}
	var bot int64
	var reply tg.InputReplyToClass
	if msg.ReplyTo < 0 {
		e := c.ephemeralRow(chat, msg.ReplyTo)
		if e == nil || !e.message.Ephemeral.CanReply {
			c.mu.Unlock()
			return true, model.ErrEphemeralGone
		}
		bot = e.message.SenderID
		reply = &tg.InputReplyToEphemeralMessage{ID: e.id}
	} else {
		var known bool
		bot, known = c.commandBot(chat, cmd, name)
		if !known {
			c.mu.Unlock()
			if err := s.loadCommands(ctx, chat); err != nil {
				return true, model.ErrEphemeralUnknown
			}
			c.mu.Lock()
			bot, known = c.commandBot(chat, cmd, name)
			if !known {
				c.mu.Unlock()
				return true, model.ErrEphemeralUnknown
			}
		}
		if bot == 0 {
			c.mu.Unlock()
			if msg.Private {
				return true, model.ErrEphemeralUnknown
			}
			return false, nil
		}
		if msg.ReplyTo > 0 {
			r := &tg.InputReplyToMessage{ReplyToMsgID: int(msg.ReplyTo)}
			if top > 0 {
				r.SetTopMsgID(top)
			}
			reply = r
		} else if top > 0 {
			reply = &tg.InputReplyToMessage{ReplyToMsgID: top}
		}
	}
	receiver := c.peers[bot]
	c.mu.Unlock()
	if receiver.ID == 0 || receiver.Kind != "user" {
		return true, model.ErrEphemeralGone
	}
	if err := msg.Validate(); err != nil {
		return true, err
	}
	if !msg.Schedule.IsZero() || msg.InlineChoice() != nil || msg.Story != nil || len(msg.Tasks) > 0 ||
		msg.Files != nil && (len(msg.Files.Paths) != 1 || msg.Files.TTL(0) != 0) {
		return true, model.ErrEphemeralUnsupported
	}
	if err := s.checkSend(shown, msg); err != nil {
		return true, err
	}
	ctx, api, p, _, done, err := s.peerWork(ctx, chat)
	if err != nil {
		return true, err
	}
	defer done()
	media, err := s.ephemeralMedia(ctx, api, shown, msg)
	if err != nil {
		return true, err
	}
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	updates, err := api.EphemeralSendMessage(ctx, &tg.EphemeralSendMessageRequest{
		Peer: p.input(), ReceiverID: receiver.inputUser(), ReplyTo: reply, RandomID: msg.RandomID,
		Message: msg.Text, Entities: inputEntities(msg.Entities), Media: media,
	})
	if err != nil {
		return true, err
	}
	return true, s.Handle(ctx, updates)
}

// Both private replies and welcome templates accept a single attachment.
func (s *Store) ephemeralMedia(ctx context.Context, api *tg.Client, shown int64, msg model.OutgoingMessage) (tg.InputMediaClass, error) {
	var err error
	var media tg.InputMediaClass
	if f := msg.Files; f != nil {
		file, _, err := inspectOutgoing(ctx, f.Paths[0], msg.FFmpeg, f.Documents)
		if err != nil {
			return nil, err
		}
		if f.IsAnimated(0) {
			file = file.AsAnimation()
		}
		way := sendfiles.Way{Documents: f.Documents, HighQuality: f.HighQuality, SilentAsVideo: f.SilentAsVideo}
		media, err = s.uploadMedia(ctx, api, file, way, msg.FFmpeg, uploader.NewUploader(api), nil)
		if err != nil {
			return nil, err
		}
		if f.IsSpoiler(0) {
			hideUnderSpoiler(media)
		}
	} else {
		media, err = s.outgoingMedia(ctx, api, shown, msg, nil)
		if err != nil {
			return nil, err
		}
	}
	return media, nil
}
