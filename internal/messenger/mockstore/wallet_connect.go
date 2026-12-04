// SPDX-License-Identifier: Unlicense OR MIT

package mockstore

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"time"

	"komarugram/internal/messenger/model"
)

// The demo's TON Connect: a dApp a page of the Mini Apps browser asks to
// connect the wallet to, answered as Telegram would, so the confirmation
// window can be seen without an account's wallet. The demo's connect does
// nothing: the answer the user gives is not sent anywhere.

// DemoWalletConnectDomain is the dApp the demo's pages ask to connect.
const DemoWalletConnectDomain = "fragment.com"

// WalletConnectSession implements model.WalletConnectStore: the demo
// answers with the dApp its links name, as the server's manifest would.
func (s *Store) WalletConnectSession(ctx context.Context, link model.WalletConnectLink) (model.WalletConnectPrompt, error) {
	select {
	case <-ctx.Done():
		return model.WalletConnectPrompt{}, ctx.Err()
	case <-time.After(300 * time.Millisecond): // As long as the manifest's fetch.
	}
	domain := link.ManifestURL
	if parsed, err := url.Parse(link.ManifestURL); err == nil && parsed.Host != "" {
		domain = strings.ToLower(parsed.Host)
	}
	dapp := strings.TrimSuffix(strings.TrimSuffix(domain, "."), ".com")
	if dapp == "" {
		dapp = domain
	}
	return model.WalletConnectPrompt{
		Dapp:    strings.ToUpper(dapp[:1]) + dapp[1:],
		Domain:  domain,
		Address: demoWallet.Address,
		Proof:   link.ProofPayload != "",
		// The demo keeps every session key.
		KeepAvailable: true,
		State:         link,
	}, nil
}

// WalletConnectDecline implements model.WalletConnectStore: the demo's
// session closes at once, as nothing is sent anywhere.
func (s *Store) WalletConnectDecline(context.Context, model.WalletConnectPrompt) error {
	return nil
}

// WalletConnectAnswer implements model.WalletConnectStore: the demo's
// connect needs no password — nothing is sent — and refuses a wallet the
// demo does not have. The demo keeps every session key: its requests are
// opened without one.
func (s *Store) WalletConnectAnswer(ctx context.Context, prompt model.WalletConnectPrompt, password []byte, keepKey bool) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(300 * time.Millisecond): // As long as the phrase's export.
	}
	if len(password) == 0 {
		return nil
	}
	if string(password) != "demo" {
		return errors.New("the demo's password is \"demo\"")
	}
	return nil
}
