// SPDX-License-Identifier: Unlicense OR MIT

package wallet

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"time"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/model"
)

// TestnetWallet connects the Money window to a locally held testnet wallet.
// One operation at a time owns the engine. Readers get a copy of the last
// snapshot and can keep drawing while the engine waits for Toncenter.
type TestnetWallet struct {
	engine   *Engine
	journal  *testnetJournal
	secret   *testnetSecret
	address  string
	recordID string
	ctx      context.Context
	cancel   context.CancelFunc
	work     sync.WaitGroup

	mu         sync.Mutex
	closed     bool
	changed    func()
	account    model.WalletAccount
	activity   []model.WalletTransaction
	nfts       []model.WalletCollectible
	transfer   model.WalletTransferState
	estimating bool
	quote      testnetQuote
}

type testnetQuote struct {
	intent TestnetTransfer
	total  uint64
}

var (
	_ model.WalletSection       = (*TestnetWallet)(nil)
	_ model.WalletTestnetSender = (*TestnetWallet)(nil)
)

// OpenTestnetWallet consumes a decrypted custody tar from the handoff. Only
// the descriptor and secret are read. The secret stays in memory and only the
// transaction journal is written to journalDir.
func OpenTestnetWallet(ctx context.Context, custody io.Reader, journalDir string) (*TestnetWallet, error) {
	kept, d, secret, err := readTestnetCustody(custody)
	if err != nil {
		return nil, err
	}
	w, err := openTestnetWallet(ctx, kept, d, secret, journalDir, TestnetToncenterProvider{})
	if err != nil {
		clear(secret.phrase)
	}
	return w, err
}

func openTestnetWallet(ctx context.Context, kept []byte, d descriptor, secret *testnetSecret, journalDir string, provider Provider) (*TestnetWallet, error) {
	address, signingKey, err := RecoveryIdentity(ctx, secret.phrase, true)
	if err != nil {
		return nil, err
	}
	friendly, _ := model.WalletAddressForms(address)
	expected, _ := model.WalletAddressForms(d.Address)
	var publicKey []byte
	if friendly != expected || json.Unmarshal(d.PublicKey, &publicKey) != nil || !bytes.Equal(signingKey, publicKey) {
		return nil, errors.New("wallet: custody secret does not match the testnet descriptor")
	}
	journal, err := openTestnetJournal(filepath.Join(journalDir, "wallet-"+friendly+".sqlite"))
	if err != nil {
		return nil, err
	}
	engine, err := NewEngine(ctx, Host{Provider: provider, Secrets: secret, Journal: journal})
	if err != nil {
		journal.db.Close()
		return nil, err
	}
	if engine.module.ExportedFunction("shim_client_send") == nil || engine.module.ExportedFunction("shim_client_resolve_pending") == nil {
		engine.Close(context.Background())
		journal.db.Close()
		return nil, errors.New("wallet: set KOMARUGRAM_WALLET_WASM to a send-capable engine build")
	}
	if engine.module.ExportedFunction(testnetPreviewExport) == nil {
		engine.Close(context.Background())
		journal.db.Close()
		return nil, errors.New("wallet: the testnet engine needs the fee preview export; rebuild it as described in GRAM_WALLET_TESTNET.md")
	}
	if err := engine.OpenClient(ctx, kept); err != nil {
		engine.Close(context.Background())
		journal.db.Close()
		return nil, err
	}
	lifetime, cancel := context.WithCancel(context.Background())
	return &TestnetWallet{
		engine: engine, journal: journal, secret: secret, address: d.Address, recordID: d.RecordID, ctx: lifetime, cancel: cancel,
		account: model.WalletAccount{Address: d.Address},
	}, nil
}

func readTestnetCustody(r io.Reader) (kept []byte, d descriptor, secret *testnetSecret, err error) {
	const maxArchive = 1 << 20
	archive := tar.NewReader(io.LimitReader(r, maxArchive))
	var secrets map[string][]byte
	invalid := errors.New("wallet: invalid testnet custody archive")
	defer func() {
		if secret != nil {
			delete(secrets, secret.ref)
		}
		for _, data := range secrets {
			clear(data)
		}
	}()
	for {
		h, err := archive.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, d, nil, invalid
		}
		switch h.Name {
		case "descriptor.json", "secrets.json":
			if h.Typeflag != tar.TypeReg || h.Size > 16<<10 {
				return nil, d, nil, invalid
			}
			if h.Name == "descriptor.json" {
				if kept != nil {
					return nil, d, nil, invalid
				}
				kept, err = io.ReadAll(archive)
				if err != nil || json.Unmarshal(kept, &d) != nil {
					return nil, d, nil, invalid
				}
			} else if secrets != nil || json.NewDecoder(archive).Decode(&secrets) != nil || len(secrets) != 1 {
				return nil, d, nil, invalid
			}
		}
	}
	phrase := secrets[d.SecretRef.Value]
	words := len(bytes.Fields(phrase))
	if d.Network != "testnet" || model.WalletTestnetAddress(d.Address) != d.Address || d.Address == "" ||
		d.RecordID == "" || d.SecretRef.Value == "" || len(d.PublicKey) == 0 ||
		(words != 12 && words != 24) {
		return nil, d, nil, invalid
	}
	return kept, d, &testnetSecret{ref: d.SecretRef.Value, phrase: phrase}, nil
}

type testnetSecret struct {
	ref    string
	phrase []byte
	// Only the engine operation started by the confirmation may read the phrase.
	signing bool
}

func (s *testnetSecret) Read(reason Reason, _ string, ref string) ([]byte, error) {
	if !s.signing || reason != ReasonSignTransfer || ref != s.ref {
		return nil, ErrNoSecret
	}
	return s.phrase, nil
}

func (*testnetSecret) Store(string, []byte, bool) error { return ErrNoSecret }
func (*testnetSecret) Delete(string) error              { return ErrNoSecret }

func (w *TestnetWallet) SetChanged(changed func()) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.changed = changed
}

func (w *TestnetWallet) Close() {
	w.mu.Lock()
	if w.closed {
		w.mu.Unlock()
		return
	}
	w.closed = true
	w.changed = nil
	w.mu.Unlock()
	w.cancel()
	w.work.Wait()
	w.engine.Close(context.Background())
	w.journal.db.Close()
	clear(w.secret.phrase)
}

func (w *TestnetWallet) WalletAccount() model.WalletAccount {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.account
}

func (w *TestnetWallet) WalletTransactions() []model.WalletTransaction {
	w.mu.Lock()
	defer w.mu.Unlock()
	return slices.Clone(w.activity)
}

func (w *TestnetWallet) WalletCollectibles() []model.WalletCollectible {
	w.mu.Lock()
	defer w.mu.Unlock()
	return slices.Clone(w.nfts)
}

func (w *TestnetWallet) WalletAddresses() []model.WalletAddress { return nil }
func (w *TestnetWallet) WalletRefresh()                         { w.start(nil, true) }
func (w *TestnetWallet) WalletCheckTransfer()                   { w.start(nil, false) }

func (w *TestnetWallet) WalletTransfer() model.WalletTransferState {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.transfer
}

func (w *TestnetWallet) testnetDestination(recipient string) string {
	destination := model.WalletTestnetAddress(recipient)
	_, raw := model.WalletAddressForms(destination)
	_, self := model.WalletAddressForms(w.address)
	if raw == self {
		return ""
	}
	return destination
}

func (w *TestnetWallet) WalletEstimateTestnet(recipient string, nanograms uint64) <-chan model.WalletFeeEstimate {
	destination := w.testnetDestination(recipient)
	if destination == "" || nanograms == 0 {
		return nil
	}
	intent := TestnetTransfer{Destination: destination, Nanograms: nanograms}
	w.mu.Lock()
	if w.closed || w.transfer.Busy || w.estimating || w.transfer.NeedsCheck() ||
		w.account.Account != model.WalletReady {
		w.mu.Unlock()
		return nil
	}
	w.estimating = true
	w.quote = testnetQuote{}
	w.work.Add(1)
	w.mu.Unlock()

	reply := make(chan model.WalletFeeEstimate, 1)
	go func() {
		defer w.work.Done()
		outcome := model.WalletFeeEstimate{Err: errors.New("wallet: fee estimate interrupted")}
		defer func() {
			w.mu.Lock()
			w.estimating = false
			if outcome.Err == nil {
				w.quote = testnetQuote{intent: intent, total: outcome.Total}
			}
			changed := w.changed
			w.mu.Unlock()
			reply <- outcome
			if changed != nil {
				changed()
			}
		}()
		defer crash.Recover("testnet fee estimate", nil)
		ctx, cancel := context.WithTimeout(w.ctx, 45*time.Second)
		defer cancel()
		total, err := w.engine.EstimateTestnet(ctx, intent)
		outcome = model.WalletFeeEstimate{Err: err}
		if err == nil {
			outcome.Total, outcome.Fee = total, total-nanograms
		}
	}()
	return reply
}

func (w *TestnetWallet) WalletSendTestnet(recipient string, nanograms uint64) bool {
	destination := w.testnetDestination(recipient)
	if destination == "" || nanograms == 0 {
		return false
	}
	return w.start(&TestnetTransfer{OperationID: rand.Text(), Destination: destination, Nanograms: nanograms}, false)
}

func (w *TestnetWallet) start(send *TestnetTransfer, refresh bool) bool {
	w.mu.Lock()
	if w.closed || w.transfer.Busy || w.estimating {
		w.mu.Unlock()
		return false
	}
	previous := w.transfer
	if send != nil {
		balance, _ := strconv.ParseUint(w.account.Balance, 10, 64)
		if previous.NeedsCheck() || w.account.Account != model.WalletReady || send.Nanograms >= balance ||
			(w.account.Status != model.WalletActive && w.account.Status != model.WalletUninit) ||
			w.quote.intent.Destination != send.Destination || w.quote.intent.Nanograms != send.Nanograms ||
			w.quote.total > balance {
			w.mu.Unlock()
			return false
		}
		w.transfer = model.WalletTransferState{
			Phase: model.WalletTransferSending, Recipient: send.Destination, Nanograms: send.Nanograms,
		}
	}
	w.quote = testnetQuote{}
	w.transfer.Busy = true
	current := w.transfer
	w.work.Add(1)
	w.mu.Unlock()

	go func() {
		defer w.work.Done()
		defer crash.Recover("testnet wallet", func(*crash.Panic) {
			current.Phase, current.Busy = model.WalletTransferUnknown, false
			w.finish(current)
		})
		ctx, cancel := context.WithTimeout(w.ctx, 90*time.Second)
		defer cancel()

		var next model.WalletTransferState
		if send != nil {
			next = w.send(ctx, *send)
		} else {
			var operation string
			next, operation = w.resolve(ctx)
			if operation == "" {
				if next.Phase == model.WalletTransferUnknown && previous.NeedsCheck() ||
					next.Phase == model.WalletTransferIdle && previous.Phase == model.WalletTransferFailed {
					next = previous
				}
			}
		}
		if refresh || next.Phase == model.WalletTransferConfirmed && next != previous {
			w.refresh(ctx)
		}
		w.finish(next)
	}()
	return true
}

func (w *TestnetWallet) send(ctx context.Context, transfer TestnetTransfer) model.WalletTransferState {
	attempt := model.WalletTransferState{Recipient: transfer.Destination, Nanograms: transfer.Nanograms}
	result, err := func() (TestnetSendResult, error) {
		w.secret.signing = true
		defer func() { w.secret.signing = false }()
		return w.engine.SendTestnet(ctx, transfer)
	}()
	if err == nil && result.Phase == "submitted" {
		attempt.Phase = model.WalletTransferSubmitted
		return attempt
	}
	if err == nil && result.Phase == "submissionUnknown" {
		attempt.Phase = model.WalletTransferUnknown
		return attempt
	}
	// A send can fail after committing the journal. Resolve it before the UI
	// allows a different confirmation, including after a lost HTTP response.
	next, operation := w.resolve(ctx)
	if !next.NeedsCheck() && operation != transfer.OperationID {
		attempt.Phase = model.WalletTransferFailed
		return attempt
	}
	if operation == "" || operation == transfer.OperationID {
		next.Recipient, next.Nanograms = attempt.Recipient, attempt.Nanograms
	}
	return next
}

func (w *TestnetWallet) resolve(ctx context.Context) (state model.WalletTransferState, operation string) {
	status, err := w.engine.ResolveTestnetSend(ctx)
	if err != nil {
		return model.WalletTransferState{Phase: model.WalletTransferUnknown}, ""
	}
	switch status.Phase {
	case "idle":
		state.Phase = model.WalletTransferIdle
	case "submitted":
		state.Phase = model.WalletTransferSubmitted
	case "confirmed":
		state.Phase = model.WalletTransferConfirmed
		if status.Resolution != nil {
			state.TxHash = model.WalletTransactionHash(status.Resolution.TransactionHash)
		}
	case "expired":
		state.Phase = model.WalletTransferExpired
	case "replaced", "sequenceNumberConsumed", "superseded":
		state.Phase = model.WalletTransferReplaced
	case "failed", "cancelled":
		state.Phase = model.WalletTransferFailed
	default:
		state.Phase = model.WalletTransferUnknown
	}
	if status.OperationID != "" && state.Phase != model.WalletTransferIdle {
		state.Recipient, state.Nanograms = w.journal.transferDetails(w.recordID, status.OperationID)
	}
	return state, status.OperationID
}

func (w *TestnetWallet) refresh(ctx context.Context) {
	refreshErr := w.engine.Refresh(ctx)
	account, activity, nfts, err := w.engine.Section(ctx)
	if refreshErr == nil && err == nil {
		w.checkIncomingCredits(ctx, activity)
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if refreshErr != nil || err != nil {
		w.account.Account, w.account.Activity, w.account.Collectibles = model.WalletFailed, model.WalletFailed, model.WalletFailed
		return
	}
	w.account, w.activity, w.nfts = account, activity, nfts
}

// TON can credit an incoming message even when it skips contract execution
// and sets aborted. The engine classifies these rows by the abort flag; use
// the indexed credit and bounce phases to disambiguate them for the window.
func (w *TestnetWallet) checkIncomingCredits(ctx context.Context, activity []model.WalletTransaction) {
	failed := map[string]int{}
	for i, tx := range activity {
		if tx.Incoming && tx.Failed && tx.TxHash != "" {
			failed[tx.TxHash] = i
		}
	}
	if len(failed) == 0 {
		return
	}
	query := url.Values{"account": {w.address}, "limit": {"50"}}
	body, err := w.engine.host.Provider.Perform(ctx, Request{
		URL: "https://testnet.toncenter.com/api/v3/transactions?" + query.Encode(),
	})
	if err != nil {
		return
	}
	var result struct {
		Transactions []struct {
			Hash  string
			InMsg struct {
				Bounced *bool
			} `json:"in_msg"`
			Description struct {
				Bounce *struct{}
				Credit struct {
					Value string `json:"credit"`
				} `json:"credit_ph"`
			}
		}
	}
	if json.Unmarshal(body, &result) != nil {
		return
	}
	for _, row := range result.Transactions {
		i, found := failed[model.WalletTransactionHash(row.Hash)]
		if found && row.InMsg.Bounced != nil && !*row.InMsg.Bounced && row.Description.Bounce == nil &&
			row.Description.Credit.Value == activity[i].Amount {
			activity[i].Failed = false
		}
	}
}

func (w *TestnetWallet) finish(next model.WalletTransferState) {
	next.Busy = false
	if next.NeedsCheck() {
		next.CheckAfter = time.Now().Add(8 * time.Second)
	}
	w.mu.Lock()
	w.transfer = next
	changed := w.changed
	w.mu.Unlock()
	if changed != nil {
		changed()
	}
}
