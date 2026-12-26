// SPDX-License-Identifier: Unlicense OR MIT

package mockstore

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"time"

	"komarugram/internal/messenger/model"
)

// InvokeWebAppMethod implements model.WebAppStore with the methods Mini Apps
// call: CloudStorage's, kept until the demo ends, and the contact shared.
func (s *Store) InvokeWebAppMethod(ctx context.Context, _ int64, method, params string) (string, error) {
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case <-time.After(150 * time.Millisecond): // As long as a round trip.
	}
	var p struct {
		Key, Value string
		Keys       []string
	}
	if json.Unmarshal([]byte(params), &p) != nil {
		return "", model.WebAppError("DATA_JSON_INVALID")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var result any = true
	switch method {
	case "saveStorageValue":
		if s.appStorage == nil {
			s.appStorage = map[string]string{}
		}
		s.appStorage[p.Key] = p.Value
	case "getStorageValues":
		values := map[string]string{}
		for _, key := range p.Keys {
			values[key] = s.appStorage[key]
		}
		result = values
	case "deleteStorageValues":
		for _, key := range p.Keys {
			delete(s.appStorage, key)
		}
	case "getStorageKeys":
		result = append([]string{}, slices.Sorted(maps.Keys(s.appStorage))...)
	case "getRequestedContact":
		result = "contact=%7B%22phone_number%22%3A%2279001234567%22%2C%22first_name%22%3A%22Demo%22%2C%22user_id%22%3A42%7D&auth_date=1&hash=demo"
	default:
		return "", model.WebAppError("METHOD_INVALID")
	}
	b, err := json.Marshal(result)
	return string(b), err
}

// BotMayWrite and LetBotWrite implement model.WebAppStore.
func (s *Store) BotMayWrite(context.Context, int64) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.botWrites, nil
}

func (s *Store) LetBotWrite(context.Context, int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.botWrites = true
	return nil
}

// SharePhone implements model.WebAppStore: nothing is sent in the demo.
func (s *Store) SharePhone(context.Context, int64) error { return nil }

// BotInMenu implements model.WebAppStore: the demo's bots are.
func (s *Store) BotInMenu(context.Context, int64) (bool, error) { return true, nil }
