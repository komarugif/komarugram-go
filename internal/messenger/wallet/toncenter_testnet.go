// SPDX-License-Identifier: Unlicense OR MIT

package wallet

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strings"
	"sync"
	"time"
)

// TestnetToncenterProvider connects a standalone test wallet directly
// to Toncenter's public testnet. Its zero value is ready to use.
type TestnetToncenterProvider struct{}

var testnetToncenterHTTP = &http.Client{
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

var testnetToncenterRate struct {
	sync.Mutex
	next time.Time
}

func waitTestnetToncenter(ctx context.Context) error {
	// Requests without an API key share the public one-request-per-second limit.
	const interval = 1100 * time.Millisecond
	for ctx.Err() == nil {
		testnetToncenterRate.Lock()
		now := time.Now()
		wait := testnetToncenterRate.next.Sub(now)
		if wait <= 0 {
			testnetToncenterRate.next = now.Add(interval)
			testnetToncenterRate.Unlock()
			return nil
		}
		testnetToncenterRate.Unlock()
		timer := time.NewTimer(wait)
		select {
		case <-timer.C:
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		}
	}
	return ctx.Err()
}

func (TestnetToncenterProvider) Perform(ctx context.Context, req Request) ([]byte, error) {
	return performPublicToncenter(ctx, req, "testnet.toncenter.com")
}

func performPublicToncenter(ctx context.Context, req Request, host string) ([]byte, error) {
	u, err := url.ParseRequestURI(req.URL)
	if err != nil || u.Scheme != "https" || u.Host != host || u.User != nil ||
		!strings.HasPrefix(u.Path, "/api/") || u.Path != u.EscapedPath() || path.Clean(u.Path) != u.Path ||
		strings.Contains(req.URL, "#") || (!req.Post && len(req.Body) != 0) {
		return nil, &HostError{Kind: PolicyViolation, Diagnostic: "wallet: invalid Toncenter testnet request"}
	}
	timeout := req.Timeout
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	method := http.MethodGet
	if req.Post {
		method = http.MethodPost
	}
	request, err := http.NewRequestWithContext(ctx, method, u.String(), bytes.NewReader(req.Body))
	if err != nil {
		return nil, &HostError{Kind: PolicyViolation, Diagnostic: "wallet: invalid Toncenter testnet request"}
	}
	if req.Post {
		request.Header.Set("Content-Type", "application/json")
	}
	var response *http.Response
	for attempt := 0; ; attempt++ {
		if err := waitTestnetToncenter(ctx); err != nil {
			return nil, testnetHTTPError(ctx)
		}
		response, err = testnetToncenterHTTP.Do(request)
		if err != nil {
			return nil, testnetHTTPError(ctx)
		}
		if response.StatusCode != http.StatusTooManyRequests {
			break
		}
		response.Body.Close()
		// A GET can be repeated after the next interval. A submission must
		// be reconciled by the journal if the provider's result is ambiguous.
		if req.Post || attempt != 0 {
			return nil, &HostError{Kind: Other, Diagnostic: "wallet: Toncenter testnet rate limit"}
		}
	}
	defer response.Body.Close()
	const maxBody = (4 << 20) - 4 // The WASM scratch buffer holds a length prefix.
	body, err := io.ReadAll(io.LimitReader(response.Body, maxBody+1))
	if err != nil {
		return nil, testnetHTTPError(ctx)
	}
	if len(body) > maxBody {
		return nil, &HostError{Kind: ResponseTooLarge, Diagnostic: "wallet: Toncenter testnet response too large"}
	}
	// Pass Toncenter's structured client errors through. Server and proxy
	// errors leave submission ambiguous and must stay transport failures.
	if response.StatusCode/100 == 2 || response.StatusCode/100 == 4 && json.Valid(body) {
		return body, nil
	}
	return nil, &HostError{Kind: Other, Diagnostic: fmt.Sprintf("wallet: Toncenter testnet HTTP %d", response.StatusCode)}
}

func testnetHTTPError(ctx context.Context) *HostError {
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return &HostError{Kind: TimeoutKind, Diagnostic: "wallet: Toncenter testnet request timed out"}
	case errors.Is(ctx.Err(), context.Canceled):
		return &HostError{Kind: Cancelled, Diagnostic: "wallet: Toncenter testnet request cancelled"}
	default:
		return &HostError{Kind: ConnectionLost, Diagnostic: "wallet: Toncenter testnet connection failed"}
	}
}
