// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"net/url"
	"strings"

	"github.com/gotd/td/tg"
	"komarugram/internal/messenger/model"
)

// PreviewLink is only called on explicit consent to this URL. Unlike
// InstantView this never caches the page or remembers any returned peers.
func (s *Store) PreviewLink(ctx context.Context, target string) (*model.WebPreview, error) {
	u, err := url.Parse(target)
	if err != nil || len(target) > 2048 || u.Hostname() == "" || u.User != nil || (u.Scheme != "https" && u.Scheme != "http") || strings.ContainsAny(target, " \t\r\n") {
		return nil, errUnknownPeer
	}
	s.ghost.mu.Lock()
	blocked := s.ghost.silent
	s.ghost.mu.Unlock()
	c := s.history
	c.mu.Lock()
	api := c.api
	c.mu.Unlock()
	if blocked || api == nil {
		return nil, errNotConnected
	}
	result, err := api.MessagesGetWebPagePreview(ctx, &tg.MessagesGetWebPagePreviewRequest{Message: target})
	if err != nil {
		return nil, err
	}
	if media, ok := result.Media.(*tg.MessageMediaWebPage); ok {
		if page, ok := media.Webpage.(*tg.WebPage); ok {
			return &model.WebPreview{URL: target, DisplayURL: u.Hostname(), Site: page.SiteName, Title: page.Title, Description: page.Description}, nil
		}
	}
	return nil, errMessageGone
}
