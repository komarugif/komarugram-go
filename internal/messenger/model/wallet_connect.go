// SPDX-License-Identifier: Unlicense OR MIT

package model

import "context"

// A page of the Mini Apps browser connects the wallet through TON Connect:
// the link the page opens names the dApp, and the client serves the
// connect (internal/messenger/miniapps catches the link, tgstore runs it).

// WalletConnectLink is a dApp's connect ask, parsed off the link the page
// opened: what the dApp is, and what it asks of the wallet.
type WalletConnectLink struct {
	// DappClientID is the dApp's client id: 64 lowercase hex characters.
	DappClientID string
	// ManifestURL is where the dApp's tonconnect-manifest.json is: an
	// https URL, whose host the server's manifest must repeat.
	ManifestURL string
	// ProofPayload is the ownership-proof challenge the dApp asked for;
	// empty is no proof asked.
	ProofPayload string
	// TraceID is the dApp's own trace of the connect; empty is none.
	TraceID string
}

// WalletConnectPrompt is what the user is asked to confirm: the dApp the
// server's manifest names, the wallet it would see, and whether the dApp
// asks the wallet to prove itself.
type WalletConnectPrompt struct {
	// Dapp is the dApp's name, the manifest's own, falling back to its
	// host; Domain is that host.
	Dapp, Domain string
	// Address is the wallet's own address, the user-friendly form.
	Address string
	// Proof is whether the dApp asks for a proof of ownership.
	Proof bool
	// KeepAvailable is whether the session key can be kept: the account's
	// database is encrypted at rest. A plaintext one carries no secrets.
	KeepAvailable bool
	// State is the connect's state the store keeps between the session and
	// the answer: opaque to the UI, which only shows the prompt.
	State any
}

// WalletConnectStore serves the connect a page of the Mini Apps browser
// asks for.
type WalletConnectStore interface {
	// WalletConnectSession starts the dApp's connect on Telegram's server,
	// which fetches the dApp's manifest, and answers the prompt the user
	// is to confirm.
	WalletConnectSession(ctx context.Context, link WalletConnectLink) (WalletConnectPrompt, error)
	// WalletConnectDecline closes the session behind a prompt the user
	// refused or never answered: the dApp is not left waiting for a
	// wallet that is gone. The session of a connect that succeeded is
	// not closed — it is the connection.
	WalletConnectDecline(ctx context.Context, prompt WalletConnectPrompt) error
	// WalletConnectAnswer completes the prompt's connect with the
	// account's password, which unlocks the wallet's phrase. An empty
	// password answers nothing: the refusal is WalletConnectDecline.
	// KeepKey stores the session key in the account's encrypted database,
	// when the prompt says it can be kept: the dApp's requests are then
	// opened without a password.
	WalletConnectAnswer(ctx context.Context, prompt WalletConnectPrompt, password []byte, keepKey bool) error
}
