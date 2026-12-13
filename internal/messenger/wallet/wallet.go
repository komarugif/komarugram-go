// SPDX-License-Identifier: Unlicense OR MIT

// Package wallet binds the wallet engine module to the client: it runs
// the WebAssembly build of Telegram's wallet-engine (komarugif/
// gram-wallet-wasm, fetched by wasmmodule) in the project's sandbox and
// implements the module's host imports — the provider requests, the
// protected secrets and the durable journal — over what the client
// supplies. The Money section reads the result through model.
// WalletSection; the engine's own types never leave this package.
package wallet

import (
	"context"
	"errors"
	"time"
)

// Request is one provider request the engine makes: a complete HTTPS
// request to Toncenter, which the provider carries however the client
// reaches the provider — through MTProto's toncenter proxy, in the
// client.
type Request struct {
	// Post is whether the request is a POST; Toncenter's reads are GETs.
	Post bool
	// URL is the complete request URL, https://toncenter.com/api/… for
	// the standard configuration.
	URL string
	// Body is the request body; GETs carry none.
	Body []byte
	// Timeout is the end-to-end deadline the engine asked for.
	Timeout time.Duration
}

// HostErrorKind classifies a provider failure the way the module's ABI
// expects it: the codes are the ABI's contract (see gram-wallet-wasm's
// README), not Go error handling. NotFoundSecret names the first of the
// protected-secret codes, which the secret store answers with.
type HostErrorKind int

const (
	Offline HostErrorKind = iota + 1
	TimeoutKind
	ConnectionLost
	PolicyViolation
	ResponseTooLarge
	Cancelled
	Other
)

// NotFoundSecret is the ABI code of a missing secret.
const NotFoundSecret = HostErrorKind(1)

// HostError is a classified provider failure.
type HostError struct {
	Kind       HostErrorKind
	Diagnostic string
}

func (e *HostError) Error() string { return e.Diagnostic }

// Provider carries the engine's provider requests to Toncenter and
// answers with the response body. Perform must respect the request's
// timeout and return the body; a *HostError reports a classified
// failure, and the engine turns it into its own error taxonomy.
type Provider interface {
	Perform(ctx context.Context, request Request) ([]byte, error)
}

// SecretStore is the client's protected storage: the wallet's mnemonic,
// under the account's seal. Read is asked for after the user authorized
// the access the reason names; the prompt is the text to authenticate
// with. The store must not log the bytes.
type SecretStore interface {
	// Read returns the secret stored under ref, after the authorization
	// the reason and prompt describe. NotFound reports a missing secret;
	// everything else the caller reports as a classified failure.
	Read(reason Reason, prompt, ref string) ([]byte, error)
	// Store puts secret under ref; when requirePresence is set, later
	// reads must ask for the user again.
	Store(ref string, secret []byte, requirePresence bool) error
	// Delete removes the secret under ref.
	Delete(ref string) error
}

// Reason is why the engine asks for the wallet's secret, as the module's
// ABI carries it: what the authentication prompt explains, and what a
// policy may allow or refuse.
type Reason int

const (
	ReasonCreateWallet Reason = iota
	ReasonSignTransfer
	ReasonSignTonConnectProof
	ReasonPrepareKeyRotation
	ReasonEncryptComment
	ReasonDecryptComment
	ReasonRevealRecoveryPhrase
	ReasonDeriveTonConnectSessionKey
	ReasonSignTonConnectData
)

// ErrNoSecret is what Read answers for a reference that has no secret.
var ErrNoSecret = errors.New("wallet: no secret under the reference")

// JournalRecord is one opaque versioned journal value the engine owns:
// the payload is the engine's own state, preserved byte for byte.
type JournalRecord struct {
	Version uint64
	Payload []byte
}

// JournalMutation is the engine's atomic compare-and-swap: the slot
// changes only when its version is the expected one, absent when the
// expected version is nil.
type JournalMutation struct {
	RecordID        string
	Slot            string
	ExpectedVersion *uint64
	Replacement     JournalRecord
}

// JournalResult is what a compare-and-swap answers: whether the
// replacement was stored, and the slot's record as it stands now, when
// there is one.
type JournalResult struct {
	Applied bool
	Current *JournalRecord
}

// Journal is the client's durable journal: the engine's transaction
// states, in the account's own database.
type Journal interface {
	// Load answers the slot's record, or false when there is none.
	Load(recordID, slot string) (JournalRecord, bool, error)
	// CompareExchange replaces the slot's record when its version is the
	// expected one, answering the slot as it stands now.
	CompareExchange(JournalMutation) (JournalResult, error)
}

// Host is everything the engine asks of the client. All of it is called
// from inside the engine's blocking operations, on the goroutine that
// started them: implementations may block, but they must not call back
// into the engine.
type Host struct {
	Provider Provider
	Secrets  SecretStore
	Journal  Journal
}
