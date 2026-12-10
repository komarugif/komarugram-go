// SPDX-License-Identifier: Unlicense OR MIT

package mockstore

import (
	"context"

	"komarugram/internal/messenger/model"
)

func (s *Store) PrivacyCapabilities() model.PrivacyCapabilities {
	return model.PrivacyCapabilities{Premium: true, MaxMessageStars: 10_000}
}

func (s *Store) ReadPrivacySummary(ctx context.Context, key model.PrivacyKey) (model.PrivacyRule, error) {
	settings, err := s.ReadPrivacy(ctx, key)
	return settings.Rule, err
}

func (s *Store) ReadPrivacy(ctx context.Context, key model.PrivacyKey) (model.PrivacySettings, error) {
	if err := ctx.Err(); err != nil {
		return model.PrivacySettings{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if settings, ok := s.privacy[key]; ok {
		return settings, nil
	}
	audience := model.PrivacyEveryone
	switch key {
	case model.PrivacyPhone:
		audience = model.PrivacyNobody
	case model.PrivacyLastSeen, model.PrivacyPhoto, model.PrivacyCalls, model.PrivacyP2P:
		audience = model.PrivacyContacts
	}
	return model.PrivacySettings{Rule: model.PrivacyRule{Audience: audience}, Discovery: model.PrivacyContacts}, nil
}

func (s *Store) SavePrivacy(ctx context.Context, key model.PrivacyKey, _, after model.PrivacySettings) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.privacy == nil {
		s.privacy = make(map[model.PrivacyKey]model.PrivacySettings)
	}
	s.privacy[key] = after
	return nil
}

func (s *Store) PrivacyContacts(ctx context.Context) ([]model.Chat, error) {
	return nil, ctx.Err()
}
