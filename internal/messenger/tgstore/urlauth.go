// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"

	"github.com/gotd/td/tg"

	"komarugram/internal/messenger/model"
)

// webAPI returns the account's client, or errNotConnected.
func (s *Store) webAPI() (*tg.Client, error) {
	c := s.history
	c.mu.Lock()
	api := c.api
	c.mu.Unlock()
	if api == nil {
		return nil, errNotConnected
	}
	return api, nil
}

// urlAuth turns Telegram's answer to messages.requestUrlAuth into the
// model's, which for urlAuthResultRequest is what the user is to confirm.
func urlAuth(result tg.URLAuthResultClass) (model.URLAuth, error) {
	switch r := result.(type) {
	case *tg.URLAuthResultRequest:
		auth := model.URLAuth{Request: &model.URLAuthRequest{
			Domain:          r.Domain,
			IsApp:           r.IsApp,
			VerifiedAppName: r.VerifiedAppName,
			WriteAccess:     r.RequestWriteAccess,
			PhoneNumber:     r.RequestPhoneNumber,
			MatchCodesFirst: r.MatchCodesFirst,
			MatchCodes:      r.MatchCodes,
			Browser:         r.Browser,
			Platform:        r.Platform,
			IP:              r.IP,
			Region:          r.Region,
		}}
		if user, ok := r.Bot.(*tg.User); ok {
			auth.Request.Bot = user.ID
			auth.Request.BotName = user.FirstName
		}
		return auth, nil
	case *tg.URLAuthResultAccepted:
		return model.URLAuth{URL: r.URL}, nil
	default:
		return model.URLAuth{Default: true}, nil
	}
}

// requestURLAuth is messages.requestUrlAuth for a login link, which a site's
// login widget gives. origin is the page the widget is embedded in, which
// Telegram binds the login to; it is empty for a link the user opened.
func (s *Store) requestURLAuth(ctx context.Context, url, origin string) (model.URLAuth, error) {
	api, err := s.webAPI()
	if err != nil {
		return model.URLAuth{}, err
	}
	r := &tg.MessagesRequestURLAuthRequest{}
	r.SetURL(url)
	if origin != "" {
		r.SetInAppOrigin(origin)
	}
	result, err := api.MessagesRequestURLAuth(ctx, r)
	if err != nil {
		return model.URLAuth{}, err
	}
	return urlAuth(result)
}

// RequestURLAuth implements model.URLAuthStore.
func (s *Store) RequestURLAuth(ctx context.Context, url, origin string) (model.URLAuth, error) {
	return s.requestURLAuth(ctx, url, origin)
}

// AcceptURLAuth implements model.URLAuthStore with messages.acceptUrlAuth:
// the user confirmed the login, and the bot may write and the site see the
// phone number where they allowed it.
func (s *Store) AcceptURLAuth(ctx context.Context, url string, allowWrite, sharePhone bool, matchCode string) (model.URLAuth, error) {
	api, err := s.webAPI()
	if err != nil {
		return model.URLAuth{}, err
	}
	r := &tg.MessagesAcceptURLAuthRequest{}
	r.SetURL(url)
	if allowWrite {
		r.SetWriteAllowed(true)
	}
	if sharePhone {
		r.SetSharePhoneNumber(true)
	}
	if matchCode != "" {
		r.SetMatchCode(matchCode)
	}
	result, err := api.MessagesAcceptURLAuth(ctx, r)
	if err != nil {
		return model.URLAuth{}, err
	}
	return urlAuth(result)
}

// DeclineURLAuth implements model.URLAuthStore with messages.declineUrlAuth.
func (s *Store) DeclineURLAuth(ctx context.Context, url string) error {
	api, err := s.webAPI()
	if err != nil {
		return err
	}
	_, err = api.MessagesDeclineURLAuth(ctx, url)
	return err
}
