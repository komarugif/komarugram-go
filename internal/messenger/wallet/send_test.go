// SPDX-License-Identifier: Unlicense OR MIT

package wallet

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"komarugram/internal/messenger/model"
)

type testnetSendFixture struct {
	fixtureProvider
	t           *testing.T
	journal     Journal
	submissions int
	chainHash   string
	previewFrom string
	previewTo   string
}

func (p *testnetSendFixture) Perform(ctx context.Context, req Request) ([]byte, error) {
	if !strings.HasPrefix(req.URL, "https://testnet.toncenter.com/api/") {
		p.t.Fatalf("send escaped the testnet provider")
	}
	if strings.Contains(req.URL, "/api/v3/transactionsByMessage") {
		return json.Marshal(map[string]any{"transactions": []any{
			map[string]string{"hash": p.chainHash, "lt": "9001"},
		}})
	}
	if strings.Contains(req.URL, "getAddressInformation") {
		return []byte(`{"ok":true,"result":{"balance":"1000000000","state":"uninitialized","sync_utime":1730000000}}`), nil
	}
	if req.URL == testnetEmulateURL {
		return json.Marshal(map[string]any{
			"mc_block_seqno": 17,
			"trace":          map[string]string{"tx_hash": "root"},
			"transactions": map[string]any{"root": map[string]any{
				"account":              p.previewFrom,
				"total_fees":           "494056",
				"account_state_before": map[string]string{"balance": "1000000000"},
				"account_state_after":  map[string]string{"balance": "876457054"},
				"out_msgs":             []any{map[string]string{"destination": p.previewTo, "value": "123000000", "fwd_fee": "48890"}},
				"description": map[string]any{
					"aborted":    false,
					"compute_ph": map[string]any{"success": true, "exit_code": 0},
					"action":     map[string]any{"success": true, "result_code": 0},
				},
			}},
		})
	}
	if !req.Post {
		return p.fixtureProvider.Perform(ctx, req)
	}
	var rpc struct {
		Method string `json:"method"`
		Params struct {
			BOC string `json:"boc"`
		} `json:"params"`
	}
	if err := json.Unmarshal(req.Body, &rpc); err != nil {
		p.t.Fatal("invalid provider request")
	}
	switch rpc.Method {
	case "runGetMethod":
		return []byte(`{"ok":true,"result":{"stack":[["num","0x0"]]}}`), nil
	case "sendBoc":
		p.submissions++
		if _, found, err := p.journal.Load("send-fixture", "outgoing-transfer"); err != nil || !found {
			p.t.Fatal("the engine tried to submit before writing the send journal")
		}
		boc, err := base64.StdEncoding.DecodeString(rpc.Params.BOC)
		if err != nil || len(boc) < 70 || !bytes.HasPrefix(boc, []byte{0xb5, 0xee, 0x9c, 0x72}) {
			p.t.Fatal("provider did not receive a signed TON BOC")
		}
		return []byte(`{"ok":true,"result":{"@type":"ok"}}`), nil
	default:
		p.t.Fatalf("unexpected provider method %q", rpc.Method)
		return nil, nil
	}
}

func TestEngineSignsAndResolvesTestnetSend(t *testing.T) {
	if testing.Short() {
		t.Skip("needs the wallet engine module")
	}
	if _, err := os.Stat(os.Getenv("KOMARUGRAM_WALLET_WASM")); err != nil {
		t.Skip("set KOMARUGRAM_WALLET_WASM to a module build with send exports")
	}
	ctx := t.Context()
	secrets := &mapSecrets{values: map[string][]byte{}}
	journalPath := filepath.Join(t.TempDir(), "wallet.sqlite")
	openJournal := func() *testnetJournal {
		t.Helper()
		journal, err := openTestnetJournal(journalPath)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = journal.db.Close() })
		return journal
	}
	journal := openJournal()
	provider := &testnetSendFixture{t: t, journal: journal, chainHash: base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{9}, 32))}
	host := Host{Provider: provider, Secrets: secrets, Journal: journal}
	openEngine := func(host Host) *Engine {
		t.Helper()
		e, err := NewEngine(ctx, host)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = e.Close(context.Background()) })
		return e
	}
	first := openEngine(host)
	if first.module.ExportedFunction("shim_client_send") == nil {
		t.Skip("this wallet engine module predates send support")
	}
	kept, _, err := first.CreateWallet(ctx, "send-fixture")
	if err != nil {
		t.Fatal(err)
	}
	// A second independent sandbox with the same record ID must receive
	// fresh entropy. Then reopen the first wallet in that sandbox.
	otherHost := host
	otherHost.Secrets = &mapSecrets{values: map[string][]byte{}}
	otherEngine := openEngine(otherHost)
	other, _, err := otherEngine.CreateWallet(ctx, "send-fixture")
	if err != nil {
		t.Fatal(err)
	}
	var source, recipient descriptor
	if json.Unmarshal(kept, &source) != nil || json.Unmarshal(other, &recipient) != nil ||
		source.Address == recipient.Address {
		t.Fatal("fresh wallet generation reused the signing identity")
	}
	next := openEngine(host)
	if err := next.OpenClient(ctx, kept); err != nil {
		t.Fatal(err)
	}
	if err := next.Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	account, _, _, err := next.Section(ctx)
	if err != nil || account.Status != model.WalletUninit || account.Balance != "1000000000" {
		t.Fatalf("funded wallet without deployed contract: %+v, %v", account, err)
	}
	readsBeforeSend := len(secrets.reads)
	t.Run("fee estimate", func(t *testing.T) {
		if next.module.ExportedFunction(testnetPreviewExport) == nil {
			t.Skip("the module predates fee estimates")
		}
		_, provider.previewFrom = model.WalletAddressForms(source.Address)
		_, provider.previewTo = model.WalletAddressForms(recipient.Address)
		intent := TestnetTransfer{Destination: recipient.Address, Nanograms: 123000000}
		debit, err := next.EstimateTestnet(t.Context(), intent)
		if err != nil || debit != 123542946 {
			t.Fatalf("expected full debit including outbound forwarding, got %d, %v", debit, err)
		}
		intent.Nanograms = 1000000001
		if _, err := next.EstimateTestnet(t.Context(), intent); !errors.Is(err, model.ErrWalletInsufficientFunds) {
			t.Fatalf("insufficient funds came back as %v", err)
		}
		_, recorded, err := journal.Load("send-fixture", "outgoing-transfer")
		if err != nil || recorded || len(secrets.reads) != readsBeforeSend || provider.submissions != 0 {
			t.Fatal("estimation touched the signing or submission path")
		}
	})
	sent, err := next.SendTestnet(ctx, TestnetTransfer{
		OperationID: "testnet-send-fixture", Destination: recipient.Address, Nanograms: 123000000,
	})
	if err != nil {
		t.Fatal(err)
	}
	if sent.Phase != "submitted" || sent.OperationID != "testnet-send-fixture" || sent.MessageHash == "" || provider.submissions != 1 {
		t.Fatalf("unexpected submission result: %+v", sent)
	}
	reads := len(secrets.reads)
	if !slices.Contains(secrets.reads[readsBeforeSend:], ReasonSignTransfer) {
		t.Fatalf("the send did not use the protected signing key: reasons %v", secrets.reads[readsBeforeSend:])
	}
	if err := journal.db.Close(); err != nil {
		t.Fatal(err)
	}
	reopenedJournal := openJournal()
	provider.journal, host.Journal = reopenedJournal, reopenedJournal
	reopened := openEngine(host)
	if err := reopened.OpenClient(ctx, kept); err != nil {
		t.Fatal(err)
	}
	status, err := reopened.ResolveTestnetSend(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if status.Phase != "confirmed" || status.Resolution == nil || status.Resolution.TransactionHash != provider.chainHash {
		t.Fatalf("unexpected chain resolution: %+v", status)
	}
	destination, amount := reopenedJournal.transferDetails("send-fixture", status.OperationID)
	if destination != recipient.Address || amount != 123000000 {
		t.Fatal("the reopened journal did not recover the transfer's recipient and amount")
	}
	if provider.submissions != 1 || len(secrets.reads) != reads {
		t.Fatal("reconciliation submitted or signed another transfer")
	}
}
