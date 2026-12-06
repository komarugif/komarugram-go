// SPDX-License-Identifier: Unlicense OR MIT

package mockstore

import (
	"context"
	"net/url"
	"time"

	"komarugram/internal/messenger/model"
)

// DemoURLAuthDomain is the site the demo's OAuth login is for: the bundled
// Mini App asks for it with an oauth_request, as a site's login widget or a
// Mini App would, and Telegram answers with what the user is to confirm.
const DemoURLAuthDomain = "fragment.com"

// RequestURLAuth implements model.URLAuthStore: the demo answers as Telegram
// would for its site, with what the login asks of the user.
func (s *Store) RequestURLAuth(ctx context.Context, token, origin string) (model.URLAuth, error) {
	select {
	case <-ctx.Done():
		return model.URLAuth{}, ctx.Err()
	case <-time.After(300 * time.Millisecond): // As long as a round trip.
	}
	return model.URLAuth{Request: &model.URLAuthRequest{
		Domain:      DemoURLAuthDomain,
		BotName:     "Fragment",
		Bot:         0,
		WriteAccess: true,
		Browser:     "KomaruGram",
		Platform:    "the demo",
		IP:          "127.0.0.1",
		Region:      "localhost",
	}}, nil
}

// AcceptURLAuth implements model.URLAuthStore: the demo's login succeeds and
// comes back to the page that asked, with a fragment it can read.
func (s *Store) AcceptURLAuth(ctx context.Context, token string, allowWrite, sharePhone bool, matchCode string) (model.URLAuth, error) {
	select {
	case <-ctx.Done():
		return model.URLAuth{}, ctx.Err()
	case <-time.After(300 * time.Millisecond): // As long as a round trip.
	}
	s.mu.Lock()
	demo := s.miniApp
	s.mu.Unlock()
	if demo == nil {
		return model.URLAuth{}, nil
	}
	return model.URLAuth{URL: demo.URL + "#logged-in=" + url.QueryEscape("Fragment")}, nil
}

// DeclineURLAuth implements model.URLAuthStore.
func (s *Store) DeclineURLAuth(context.Context, string) error { return nil }
