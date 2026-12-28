// SPDX-License-Identifier: Unlicense OR MIT

package settingrules

import (
	"context"
	"errors"
	"net"
	"strconv"
	"time"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/proxy"
)

// ProxyTitle is how a proxy is called in the list.
func ProxyTitle(p proxy.Proxy, l localization.Catalog) string {
	if p == proxy.Telegram() {
		return l.T("proxy.websocket")
	}
	return p.String()
}

// ProxyKind is the name of the protocol of a proxy.
func ProxyKind(p proxy.Proxy, l localization.Catalog) string {
	return l.T("proxy.kind_" + string(p.Kind))
}

// ProxyErrorText says in words what is wrong with a link.
func ProxyErrorText(err error, l localization.Catalog) string {
	switch {
	case errors.Is(err, proxy.ErrUnknown), errors.Is(err, proxy.ErrEmpty):
		return l.T("proxy.err_unknown")
	case errors.Is(err, proxy.ErrBadPort):
		return l.T("proxy.err_port")
	case errors.Is(err, proxy.ErrNoSecret):
		return l.T("proxy.err_secret_missing")
	case errors.Is(err, proxy.ErrBadSecret):
		return l.T("proxy.err_secret")
	case errors.Is(err, proxy.ErrNoPassword):
		return l.T("proxy.err_password")
	case errors.Is(err, proxy.ErrNoAddress), errors.Is(err, proxy.ErrBadHost):
		return l.T("proxy.err_address")
	}
	return l.T("proxy.err_unknown")
}

// ProxySlow is a time past which a proxy is told of as slow.
const ProxySlow = 700 * time.Millisecond

// ProxyFailText says in words why a proxy did not answer.
func ProxyFailText(err error, l localization.Catalog) string {
	switch proxy.Why(err) {
	case proxy.FailTimeout:
		return l.T("proxy.fail_timeout")
	case proxy.FailAuth:
		return l.T("proxy.fail_auth")
	case proxy.FailRefused:
		return l.T("proxy.fail_refused")
	}
	return l.T("proxy.fail_other")
}

// ProxyTime is how long a proxy took to answer, in words.
func ProxyTime(took time.Duration, l localization.Catalog) string {
	return strconv.Itoa(int(took.Round(time.Millisecond)/time.Millisecond)) + " " + l.T("proxy.ms")
}

// ProxyLookup tells whether a name resolves: for links that cannot be read by
// their look, which names are an address and which a user (proxy.ParseLookup).
func ProxyLookup(host string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()
	_, err := net.DefaultResolver.LookupHost(ctx, host)
	return err == nil
}
