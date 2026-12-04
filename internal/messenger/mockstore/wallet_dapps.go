// SPDX-License-Identifier: Unlicense OR MIT

package mockstore

import (
	"context"
	"errors"
	"time"

	"komarugram/internal/messenger/model"
)

// The demo's connected dApps: the request direction of TON Connect as the
// demo serves it, so the confirmation window and the dApps list can be
// seen without an account's wallet. Nothing the demo answers is sent
// anywhere; the demo's password is "demo".

// demoDapps is the demo's state of the connected dApps: the zero value is
// the demo's start, Fragment connected with one transfer waiting.
type demoDapps struct {
	disconnected bool
	answered     bool
}

// demoDappNanograms is the transfer the demo's dApp asks: a gram to the
// demo wallet's own address.
const demoDappNanograms = 1_000_000_000

// WalletDapps implements model.WalletDappStore: the demo's wallet is
// connected to Fragment, as the demo's pages ask to.
func (s *Store) WalletDapps() []model.WalletDapp {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.walletDapps.disconnected {
		return nil
	}
	return []model.WalletDapp{{
		SessionID: 1, Dapp: "Fragment", Domain: DemoWalletConnectDomain,
		Date: int(time.Now().Add(-time.Hour).Unix()),
	}}
}

// WalletDappRequests implements model.WalletDappStore: one transfer the
// demo's dApp asks of the wallet, waiting for the user's answer.
func (s *Store) WalletDappRequests() []model.WalletDappRequest {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.walletDapsWaiting() {
		return []model.WalletDappRequest{{
			SessionID: 1, MsgID: 77, Topic: model.WalletDappSend,
			Dapp: "Fragment", Domain: DemoWalletConnectDomain,
			Expires: int(time.Now().Add(5 * time.Minute).Unix()),
		}}
	}
	return nil
}

func (s *Store) walletDapsWaiting() bool {
	return !s.walletDapps.disconnected && !s.walletDapps.answered
}

// demoDappAsk is the demo's one request, decoded.
func demoDappAsk() model.WalletDappAsk {
	return model.WalletDappAsk{
		Request: model.WalletDappRequest{
			SessionID: 1, MsgID: 77, Topic: model.WalletDappSend,
			Dapp: "Fragment", Domain: DemoWalletConnectDomain,
			Expires: int(time.Now().Add(5 * time.Minute).Unix()),
		},
		Kind: model.WalletDappSend,
		Messages: []model.WalletDappMessage{{
			Destination: demoWallet.Address, Amount: demoDappNanograms,
			Comment: "The demo's dApp asks this of the wallet",
		}},
		ValidUntil: time.Now().Add(time.Minute).Unix(),
		Estimate:   demoDappNanograms + 11_000_000,
		// The signature is the wallet's own: its password is the demo's.
		Password: true,
	}
}

// WalletDappOpen implements model.WalletDappStore: the demo decodes its
// request at once — its session key is kept, as the demo's connect does.
func (s *Store) WalletDappOpen(ctx context.Context, request model.WalletDappRequest, password []byte) (model.WalletDappAsk, error) {
	select {
	case <-ctx.Done():
		return model.WalletDappAsk{}, ctx.Err()
	case <-time.After(300 * time.Millisecond): // As long as the decode.
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.walletDapsWaiting() {
		return model.WalletDappAsk{}, errors.New("the demo's request is gone")
	}
	return demoDappAsk(), nil
}

// WalletDappConfirm implements model.WalletDappStore: the demo signs and
// sends nothing; it answers after the send's own while.
func (s *Store) WalletDappConfirm(ctx context.Context, ask model.WalletDappAsk, password []byte) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(700 * time.Millisecond): // As long as the send.
	}
	if len(password) > 0 && string(password) != "demo" {
		return errors.New("the demo's password is \"demo\"")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.walletDapps.answered = true
	return nil
}

// WalletDappDecline implements model.WalletDappStore: the demo's request is
// refused at once, as nothing is sent anywhere.
func (s *Store) WalletDappDecline(context.Context, model.WalletDappAsk) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.walletDapps.answered = true
	return nil
}

// WalletDappAbandon implements model.WalletDappStore: the demo's ask held
// nothing.
func (*Store) WalletDappAbandon(model.WalletDappAsk) {}

// WalletDisconnectDapp implements model.WalletDappStore: the demo's dApp is
// disconnected after the event's own while, its requests with it.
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
	s.walletDapps.disconnected = true
	return nil
}
