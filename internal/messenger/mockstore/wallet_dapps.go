// SPDX-License-Identifier: Unlicense OR MIT

package mockstore

import (
	"context"
	"errors"
	"time"

	"komarugram/internal/messenger/model"
)

// WalletDapps implements model.WalletDappStore: the demo's wallet is
// connected to Fragment, as the demo's pages ask to.
func (s *Store) WalletDapps() []model.WalletDapp {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.walletDappDisconnected {
		return nil
	}
	return []model.WalletDapp{{
		SessionID: 1, Dapp: "Fragment", Domain: DemoWalletConnectDomain,
		Date: int(time.Now().Add(-time.Hour).Unix()),
	}}
}

// The demo shows the connected dApps list with no incoming requests.
func (*Store) WalletDappRequests() []model.WalletDappRequest { return nil }

var errDemoDappRequest = errors.New("the demo has no dApp requests")

func (*Store) WalletDappOpen(context.Context, model.WalletDappRequest, []byte) (model.WalletDappAsk, error) {
	return model.WalletDappAsk{}, errDemoDappRequest
}

func (*Store) WalletDappConfirm(context.Context, model.WalletDappAsk, []byte) error {
	return errDemoDappRequest
}

func (*Store) WalletDappDecline(context.Context, model.WalletDappAsk) error {
	return errDemoDappRequest
}

func (*Store) WalletDappAbandon(model.WalletDappAsk) {}

// WalletDisconnectDapp implements model.WalletDappStore: the demo's dApp is
// disconnected after the event's own while.
func (s *Store) WalletDisconnectDapp(ctx context.Context, sessionID int64, password []byte) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(300 * time.Millisecond): // As long as the close.
	}
	if len(password) > 0 && string(password) != "demo" {
		return errors.New("the demo's password is \"demo\"")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.walletDappDisconnected = true
	return nil
}
