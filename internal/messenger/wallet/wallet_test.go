// SPDX-License-Identifier: Unlicense OR MIT

package wallet

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"

	"komarugram/internal/messenger/model"
)

// The engine against the same fixtures the module's bridge was verified
// with: Toncenter v2 answers from a map, protected secrets in a map, the
// journal in a map. What this test proves is the client side of the
// bridge: the host imports wired to the interfaces, and the engine's
// snapshot mapped into the model the Money section reads.

// fixtureProvider answers the provider's requests from canned bodies.
type fixtureProvider struct {
	calls []string
}

func (p *fixtureProvider) Perform(ctx context.Context, request Request) ([]byte, error) {
	p.calls = append(p.calls, request.URL)
	switch {
	case strings.Contains(request.URL, "getAddressInformation"):
		return []byte(`{"ok":true,"result":{"balance":"1000000000","state":"active","sync_utime":1730000000}}`), nil
	case strings.Contains(request.URL, "getTransactions"):
		return []byte(`{"ok":true,"result":[]}`), nil
	}
	return nil, &HostError{Kind: Other, Diagnostic: "unexpected provider request: " + request.URL}
}

// mapSecrets is the protected storage: a map, and nothing else.
type mapSecrets struct {
	values map[string][]byte
	reads  []Reason
}

func (s *mapSecrets) Read(reason Reason, prompt, ref string) ([]byte, error) {
	s.reads = append(s.reads, reason)
	value, ok := s.values[ref]
	if !ok {
		return nil, ErrNoSecret
	}
	return value, nil
}

func (s *mapSecrets) Store(ref string, secret []byte, requirePresence bool) error {
	s.values[ref] = append([]byte(nil), secret...)
	return nil
}

func (s *mapSecrets) Delete(ref string) error {
	delete(s.values, ref)
	return nil
}

// mapJournal is the durable journal: a map, and nothing else.
type mapJournal struct {
	values map[string]JournalRecord
}

func (j *mapJournal) Load(recordID, slot string) (JournalRecord, bool, error) {
	record, ok := j.values[recordID+"/"+slot]
	return record, ok, nil
}

func (j *mapJournal) CompareExchange(mutation JournalMutation) (JournalResult, error) {
	key := mutation.RecordID + "/" + mutation.Slot
	current, ok := j.values[key]
	switch {
	case !ok && mutation.ExpectedVersion == nil:
		j.values[key] = mutation.Replacement
		return JournalResult{Applied: true, Current: &mutation.Replacement}, nil
	case ok && mutation.ExpectedVersion != nil && current.Version == *mutation.ExpectedVersion:
		j.values[key] = mutation.Replacement
		return JournalResult{Applied: true, Current: &mutation.Replacement}, nil
	case ok:
		return JournalResult{Applied: false, Current: &current}, nil
	}
	return JournalResult{Applied: false}, nil
}

// TestEngineCreatesRefreshesAndMaps runs the whole bridge against the
// module build the environment names (KOMARUGRAM_WALLET_WASM), the same
// build the client fetches: the wallet is created, the mnemonic lands in
// the secret store, the refresh crosses the provider interface, and the
// section reads the engine's snapshot in the model's own types.
func TestEngineCreatesRefreshesAndMaps(t *testing.T) {
	needEngine(t)
	provider := &fixtureProvider{}
	secrets := &mapSecrets{values: map[string][]byte{}}
	host := Host{Provider: provider, Secrets: secrets, Journal: &mapJournal{values: map[string]JournalRecord{}}}

	ctx := context.Background()
	engine, err := NewEngine(ctx, host)
	if err != nil {
		t.Fatal(err)
	}
	defer engine.Close(ctx)

	kept, phrase, err := engine.CreateWallet(ctx, "test-record")
	if err != nil {
		t.Fatal(err)
	}
	if words := strings.Fields(phrase); len(words) != 12 {
		t.Fatalf("phrase: %q", phrase)
	}
	var descriptor struct {
		Address string `json:"address"`
	}
	if err := json.Unmarshal(kept, &descriptor); err != nil || !strings.HasPrefix(descriptor.Address, "0Q") {
		t.Fatalf("descriptor: %v (%s)", err, kept)
	}
	if len(secrets.values) != 1 {
		t.Fatalf("secrets: %d entries", len(secrets.values))
	}

	if err := engine.OpenClient(ctx, kept); err != nil {
		t.Fatal(err)
	}
	if err := engine.Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	if len(provider.calls) != 2 {
		t.Fatalf("provider requests: %v", provider.calls)
	}
	if err := engine.writeScratch(make([]byte, engine.scratchSize)); !errors.Is(err, errScratchTooLarge) {
		t.Fatalf("oversized host result: %v", err)
	}

	account, _, collectibles, err := engine.Section(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if account.Balance != "1000000000" || account.Status != model.WalletActive ||
		account.Account != model.WalletReady || account.Activity != model.WalletReady {
		t.Fatalf("account: %+v", account)
	}
	if account.Address != descriptor.Address {
		t.Fatalf("address: %s, want %s", account.Address, descriptor.Address)
	}
	if len(collectibles) != 0 {
		t.Fatalf("collectibles: %+v", collectibles)
	}

	if err := engine.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
}

// TestActivityItemMaps checks the activity mapping against rows built
// here, not the module: every kind the model tells apart.
func TestActivityItemMaps(t *testing.T) {
	comment := "за обед"
	item := activityItem{
		ID:                      "t1",
		TransactionHash:         "//////////////////////////////////////////8=",
		Timestamp:               1730000000,
		Direction:               "received",
		AmountNanograms:         "2500000000",
		TransactionFeeNanograms: "0",
		Status:                  "success",
		Comment:                 &comment,
		Counterparty:            strptr("0QC1kS0tiT7d0OqbfYITkDbOmqi0kLHLcOa2MOCjo2oCg-jL"),
	}
	got := modelTransaction(item)
	want := model.WalletTransaction{
		ID:       "t1",
		TxHash:   "ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff",
		Incoming: true,
		Amount:   "2500000000",
		Fee:      "0",
		Date:     time.Unix(1730000000, 0),
		Comment:  "за обед",
		Peer:     model.WalletPeer{Address: "0QC1kS0tiT7d0OqbfYITkDbOmqi0kLHLcOa2MOCjo2oCg-jL"},
	}
	if got != want {
		t.Fatalf("have %+v, want %+v", got, want)
	}

	// An encrypted comment leaves the comment empty and the flag set; a
	// bounced row tells the failure.
	item.Comment = nil
	item.EncryptedComment = json.RawMessage(`{"boc":"te6cck..."}`)
	item.Direction = "sent"
	item.Status = "bounced"
	got = modelTransaction(item)
	if !got.CommentEncrypted || !got.Failed || got.Incoming {
		t.Fatalf("encrypted row: %+v", got)
	}
	if got.Comment != "" {
		t.Fatalf("comment: %q", got.Comment)
	}
}

// needEngine skips a test without the module's build. A browser has no
// environment to name one in, and takes the pinned one from the relay.
func needEngine(t *testing.T) {
	t.Helper()
	if testing.Short() {
		t.Skip("needs the wallet engine module")
	}
	if runtime.GOOS == "js" {
		return
	}
	if _, err := os.Stat(os.Getenv("KOMARUGRAM_WALLET_WASM")); err != nil {
		t.Skip("set KOMARUGRAM_WALLET_WASM to the module build")
	}
}

func strptr(s string) *string { return &s }
