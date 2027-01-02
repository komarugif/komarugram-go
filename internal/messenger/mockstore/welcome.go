// SPDX-License-Identifier: Unlicense OR MIT

package mockstore

import (
	"context"
	"slices"
	"time"

	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/sendfiles"
)

func (s *Store) WelcomeRevision(chat int64) uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	if m := s.managed[chat]; m != nil {
		return m.welcomeRev
	}
	return 0
}

func (s *Store) WelcomeMessages(ctx context.Context, chat int64) (model.WelcomeList, error) {
	m, err := s.ChannelManage(ctx, chat)
	if err != nil || !m.Can(model.AdminWelcome) {
		return model.WelcomeList{}, model.ErrChatInaccessible
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return model.WelcomeList{Messages: slices.Clone(s.managed[chat].welcome), Limit: m.Limits.WelcomeMax}, nil
}

func (s *Store) SendWelcome(ctx context.Context, chat int64, out model.OutgoingMessage) error {
	if err := out.Validate(); err != nil {
		return err
	}
	list, err := s.WelcomeMessages(ctx, chat)
	if err != nil {
		return err
	}
	path, documents := out.Path, !out.AsMedia
	if out.Files != nil {
		if len(out.Files.Paths) != 1 {
			return model.ErrEphemeralUnsupported
		}
		path, documents = out.Files.Paths[0], out.Files.Documents
	}
	preview := videoPreviews(ctx, model.OutgoingMessage{FFmpeg: out.FFmpeg, Files: &model.OutgoingFiles{Paths: []string{path}, Documents: documents}})[path]
	defer s.tellChanged()
	s.mu.Lock()
	defer s.mu.Unlock()
	state := s.managed[chat]
	if len(state.welcome) >= list.Limit {
		return model.ErrEditForbidden
	}
	state.nextWelcome++
	m := model.Message{WelcomeID: state.nextWelcome, Key: model.MessageKey{AccountID: "demo", ChatID: chat}, Text: out.Text, Entities: out.Entities, Outgoing: true, SenderID: s.me.ID, Date: time.Now(), ContentRevision: 1}
	if out.Item != nil {
		m.Kind, m.Media = out.Item.Media.Kind, out.Item.Media.Media
	}
	if path != "" {
		f, err := sendfiles.Inspect(path)
		if err != nil {
			return err
		}
		if err := s.fillFile(&m, sentMediaID(chat, -model.MessageID(m.WelcomeID), out), f, sendfiles.Way{Documents: documents}, preview); err != nil {
			return err
		}
	}
	state.welcome = append(state.welcome, m)
	state.welcomeRev++
	return nil
}

func (s *Store) EditWelcome(ctx context.Context, chat int64, id int, text string, entities []model.Entity) error {
	defer s.tellChanged()
	s.mu.Lock()
	defer s.mu.Unlock()
	state := s.managed[chat]
	if state == nil || !state.Can(model.AdminWelcome) {
		return model.ErrChatInaccessible
	}
	for i := range state.welcome {
		m := &state.welcome[i]
		if m.WelcomeID == id {
			m.Text, m.Entities = text, entities
			m.ContentRevision++
			state.welcomeRev++
			return nil
		}
	}
	return model.ErrEphemeralGone
}

func (s *Store) DeleteWelcome(ctx context.Context, chat int64, ids []int, all bool) error {
	defer s.tellChanged()
	s.mu.Lock()
	defer s.mu.Unlock()
	state := s.managed[chat]
	if state == nil || !state.Can(model.AdminWelcome) {
		return model.ErrChatInaccessible
	}
	state.welcome = slices.DeleteFunc(state.welcome, func(m model.Message) bool { return all || slices.Contains(ids, m.WelcomeID) })
	state.welcomeRev++
	return nil
}
