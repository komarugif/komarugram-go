// SPDX-License-Identifier: Unlicense OR MIT

package traffic

import (
	"context"
	"io"
	"net/http"
)

type accountKey struct{}

// WithAccount attributes a direct download to its requesting account.
func WithAccount(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, accountKey{}, id)
}

// Do meters only the messenger's direct downloads. Wrapping the transport
// per call includes bodies read on redirects without touching proxy tunnels,
// browsers, loopback control requests or the process-wide HTTP defaults.
func Do(client *http.Client, req *http.Request, kind Category) (*http.Response, error) {
	return App.do(client, req, kind)
}

func (m *Meter) do(client *http.Client, req *http.Request, kind Category) (*http.Response, error) {
	c := *client
	base := c.Transport
	if base == nil {
		base = http.DefaultTransport
	}
	id, _ := req.Context().Value(accountKey{}).(string)
	if id == "" {
		id = Shared
	}
	c.Transport = downloadTransport{base, m, kind, id}
	return c.Do(req)
}

type downloadTransport struct {
	base  http.RoundTripper
	meter *Meter
	kind  Category
	id    string
}

func (t downloadTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := t.base.RoundTrip(req)
	if err == nil && resp.Body != nil && resp.Body != http.NoBody {
		resp.Body = &downloadBody{resp.Body, t.meter, t.kind, t.id}
	}
	return resp, err
}

type downloadBody struct {
	io.ReadCloser
	meter *Meter
	kind  Category
	id    string
}

func (b *downloadBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if n > 0 {
		var delta Counts
		delta[b.kind].Received = int64(n)
		b.meter.Add(b.id, delta)
	}
	return n, err
}
