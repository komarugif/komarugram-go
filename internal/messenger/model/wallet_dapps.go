// SPDX-License-Identifier: Unlicense OR MIT

package model

import (
	"context"
	"errors"
)

// A dApp the wallet is connected to over TON Connect keeps asking: its
// requests — sendTransaction, signData, disconnect — arrive on Telegram's
// server, the wallet claims one, decodes it with the session key and
// answers it (tgstore serves them, the engine's request direction does
// the crypto). The session key is kept in the account's encrypted
// database when the user chose to keep it at the connect: with it a
// request is opened without the account's password, and the signature a
// request asks for keeps its own password, as every transfer does.

// ErrWalletDappKeyNeeded is what a dApp's ask answers with when the
// session key was not kept and the account's password is the only way to
// serve it.
var ErrWalletDappKeyNeeded = errors.New("wallet: the account's password is needed")

// WalletDapp is one dApp the wallet is connected to.
type WalletDapp struct {
	// SessionID is the server's id of the connection.
	SessionID int64
	// Dapp is the dApp's name, the manifest's own, falling back to its
	// host; Domain is that host.
	Dapp, Domain string
	// Date is when the dApp connected, Unix seconds.
	Date int
}

// WalletDappRequest is one request of a connected dApp waiting for the
// user's answer.
type WalletDappRequest struct {
	SessionID int64
	MsgID     int
	// Topic is the method the dApp named: sendTransaction, signData or
	// disconnect.
	Topic string
	// Dapp and Domain name the dApp the request came of.
	Dapp, Domain string
	// Expires is when the request is no longer answerable, Unix seconds.
	Expires int
}

// WalletDappMessage is one message of the transfer a dApp asked.
type WalletDappMessage struct {
	// Destination is the address, the user-friendly form.
	Destination string
	// Amount is the exact value, nanograms.
	Amount uint64
	// Comment is the transfer's text, when the dApp sent one.
	Comment string
}

// The kinds of a decoded dApp request.
const (
	// WalletDappSend is a sendTransaction: the messages, their total and
	// the full debit the confirm is to name.
	WalletDappSend = "sendTransaction"
	// WalletDappSign is a signData: the text the dApp asks to sign.
	WalletDappSign = "signData"
	// WalletDappClose is a disconnect the dApp asked.
	WalletDappClose = "disconnect"
	// WalletDappUnsupported is a request the wallet does not serve, with
	// the error it is answered with.
	WalletDappUnsupported = "unsupported"
)

// WalletDappAsk is one decoded request the user is to answer: what the
// dApp wants of the wallet. Confirm of a send or a sign asks for the
// account's password — the signature is the wallet's own — the rest is
// answered without one.
type WalletDappAsk struct {
	Request WalletDappRequest
	// Kind is one of WalletDappSend, WalletDappSign, WalletDappClose,
	// WalletDappUnsupported.
	Kind string
	// Messages and ValidUntil name a send, Estimate the full debit of it,
	// fees included.
	Messages   []WalletDappMessage
	ValidUntil int64
	Estimate   uint64
	// Text is what a signData asks to sign, shown to the user verbatim.
	Text string
	// ErrorCode and ErrorText are what an unsupported request is answered
	// with, shown to the user.
	ErrorCode, ErrorText string
	// Password is whether Confirm of this ask needs the account's
	// password: a kept session key opens and answers without one, the
	// signature of a send or a sign always needs it.
	Password bool
	// State is the ask's state the store keeps until it is answered:
	// opaque to the UI.
	State any
}

// WalletDappStore serves the connected dApps and their requests.
type WalletDappStore interface {
	// WalletDapps answers the dApps the wallet is connected to.
	WalletDapps() []WalletDapp
	// WalletDisconnectDapp ends the connection with the dApp. The dApp is
	// told so; a session key not kept asks for the account's password
	// (ErrWalletDappKeyNeeded).
	WalletDisconnectDapp(ctx context.Context, sessionID int64, password []byte) error
	// WalletDappRequests answers the requests waiting for the user, the
	// oldest first.
	WalletDappRequests() []WalletDappRequest
	// WalletDappOpen decodes one request for the user to answer. A session
	// key not kept asks for the account's password
	// (ErrWalletDappKeyNeeded); the password stays held for the ask's
	// answer, and goes with it.
	WalletDappOpen(ctx context.Context, request WalletDappRequest, password []byte) (WalletDappAsk, error)
	// WalletDappConfirm answers the ask as asked: signs and sends what the
	// dApp asked, and tells the dApp it is done. The password is asked
	// when the ask says it is (WalletDappAsk.Password).
	WalletDappConfirm(ctx context.Context, ask WalletDappAsk, password []byte) error
	// WalletDappDecline refuses the ask: the dApp is answered with its own
	// refusal, and the ask is done.
	WalletDappDecline(ctx context.Context, ask WalletDappAsk) error
	// WalletDappAbandon drops the ask without answering it: the request
	// stays, what the ask held — the phrase above all — does not.
	WalletDappAbandon(ask WalletDappAsk)
}
