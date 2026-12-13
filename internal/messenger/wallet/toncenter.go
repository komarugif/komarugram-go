// SPDX-License-Identifier: Unlicense OR MIT

package wallet

import (
	"context"
	"errors"
	"net/url"
	"path"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"
)

// ToncenterProvider carries engine requests through MTProto. API must already
// route Toncenter requests to the account's Toncenter DC.
type ToncenterProvider struct {
	API *tg.Client
}

var _ Provider = ToncenterProvider{}

func (p ToncenterProvider) Perform(ctx context.Context, req Request) ([]byte, error) {
	u, err := url.ParseRequestURI(req.URL)
	if err != nil || u.Scheme != "https" || !strings.EqualFold(u.Host, "toncenter.com") ||
		u.User != nil || u.Fragment != "" || !strings.HasPrefix(u.Path, "/api/") ||
		u.Path != u.EscapedPath() || path.Clean(u.Path) != u.Path || strings.Contains(req.URL, "#") {
		return nil, &HostError{Kind: PolicyViolation, Diagnostic: "wallet: invalid Toncenter URL"}
	}
	if (!req.Post && len(req.Body) != 0) || !utf8.Valid(req.Body) {
		return nil, &HostError{Kind: PolicyViolation, Diagnostic: "wallet: invalid Toncenter request body"}
	}
	if p.API == nil {
		return nil, &HostError{Kind: Offline, Diagnostic: "wallet: Toncenter is offline"}
	}
	timeout := req.Timeout
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	answer, err := p.API.ToncenterPerformAPIRequest(ctx, &tg.ToncenterPerformAPIRequestRequest{
		Post: req.Post, Endpoint: u.Path, Query: u.RawQuery, Payload: string(req.Body),
	})
	switch {
	case err == nil:
		return []byte(answer.Response.Data), nil
	case errors.Is(ctx.Err(), context.DeadlineExceeded), errors.Is(err, context.DeadlineExceeded):
		return nil, &HostError{Kind: TimeoutKind, Diagnostic: "wallet: Toncenter request timed out"}
	case errors.Is(ctx.Err(), context.Canceled), errors.Is(err, context.Canceled):
		return nil, &HostError{Kind: Cancelled, Diagnostic: "wallet: Toncenter request cancelled"}
	default:
		// Avoid echoing provider URLs or payloads into diagnostics.
		diagnostic := "wallet: Toncenter request failed"
		if rpc, ok := tgerr.As(err); ok {
			diagnostic += ": " + rpc.Type
		}
		return nil, &HostError{Kind: Other, Diagnostic: diagnostic}
	}
}
