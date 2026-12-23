// SPDX-License-Identifier: Unlicense OR MIT

package wallet

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"

	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/wasmmodule"
)

type chatReadFixture func(context.Context, Request) ([]byte, error)

func (fn chatReadFixture) Perform(ctx context.Context, req Request) ([]byte, error) {
	return fn(ctx, req)
}

func TestEngineChatTransferUsesTelegramSubmission(t *testing.T) {
	if testing.Short() {
		t.Skip("needs the send-capable wallet engine module")
	}
	t.Setenv(wasmmodule.GramWallet.Env, "")
	t.Run("ordinary", func(t *testing.T) { checkTelegramTransfer(t, false) })
	t.Run("gasless", func(t *testing.T) { checkTelegramTransfer(t, true) })
}

func checkTelegramTransfer(t *testing.T, gasless bool) {
	t.Helper()
	ctx := t.Context()
	journal := &mapJournal{values: map[string]JournalRecord{}}
	secrets := &mapSecrets{values: map[string][]byte{"chat-wallet": []byte(recoveryVector)}}
	source, destination := "", ""
	const amount = 150_000_000
	tightBalance := false
	provider := chatReadFixture(func(_ context.Context, req Request) ([]byte, error) {
		switch {
		case !req.Post && strings.Contains(req.URL, "getAddressInformation"):
			if tightBalance {
				return []byte(`{"ok":true,"result":{"balance":"150000000","state":"uninitialized","sync_utime":1730000000}}`), nil
			}
			return []byte(`{"ok":true,"result":{"balance":"1000000000","state":"uninitialized","sync_utime":1730000000}}`), nil
		case !req.Post && strings.Contains(req.URL, "/api/v3/walletStates"):
			return []byte(`{"wallets":[{"address":"x","balance":"1000000000","is_wallet":true,"seqno":0,"status":"uninit","wallet_id":0,"last_transaction_hash":"","last_transaction_lt":"0","code_hash":""}]}`), nil
		case !req.Post && strings.Contains(req.URL, "/api/v3/"):
			return []byte(`{"transactions":[]}`), nil
		case req.Post && req.URL == mainnetEmulate:
			_, from := model.WalletAddressForms(source)
			_, to := model.WalletAddressForms(destination)
			before, after := "1000000000", "849457054"
			if tightBalance {
				before, after = "150000000", "0"
			}
			return json.Marshal(map[string]any{
				"mc_block_seqno": 17,
				"trace":          map[string]string{"tx_hash": "root"},
				"transactions": map[string]any{"root": map[string]any{
					"account": from, "total_fees": "494056",
					"account_state_before": map[string]string{"balance": before},
					"account_state_after":  map[string]string{"balance": after},
					"out_msgs":             []any{map[string]string{"destination": to, "value": "150000000"}},
					"description": map[string]any{"aborted": false, "compute_ph": map[string]any{"success": true, "exit_code": 0},
						"action": map[string]any{"success": true, "result_code": 0}},
				}},
			})
		default:
			t.Fatalf("unexpected request to the read-only provider: %s", req.URL)
			return nil, nil
		}
	})
	engine, err := NewEngine(ctx, Host{Provider: provider, Journal: journal, Secrets: secrets})
	if err != nil {
		t.Fatal(err)
	}
	defer engine.Close(context.Background())
	if !engine.SupportsChatTransfers() || !engine.SupportsGaslessTransfers() {
		t.Fatal("the pinned wallet engine must support both transfer modes and fee previews")
	}
	address, signing, err := engine.recoveryIdentity(ctx, []byte(recoveryVector), false)
	if err != nil {
		t.Fatal(err)
	}
	source = model.WalletMainnetAddress(address)
	destination = model.WalletMainnetAddress("0:" + strings.Repeat("12", 32))
	key := make([]int, len(signing))
	for i, b := range signing {
		key[i] = int(b)
	}
	kept, err := json.Marshal(map[string]any{"address": source, "recordId": "chat-wallet", "network": "mainnet",
		"publicKey": key, "secretRef": map[string]string{"value": "chat-wallet"}})
	if err != nil {
		t.Fatal(err)
	}
	secrets.values["chat-wallet"] = []byte(recoveryVector)
	if err := engine.OpenClient(ctx, kept); err != nil {
		t.Fatal(err)
	}
	before := len(secrets.reads)
	total, err := engine.EstimateChatTransfer(ctx, destination, amount, gasless)
	if err != nil || total != 150542946 || len(secrets.reads) != before || len(journal.values) != 0 {
		t.Fatalf("unexpected unsigned estimate: debit %d, error %v", total, err)
	}
	if gasless {
		tightBalance = true
		if _, err := engine.EstimateChatTransfer(ctx, destination, amount, false); !errors.Is(err, model.ErrWalletInsufficientFunds) {
			t.Fatalf("the ordinary transfer must require a fee reserve, got %v", err)
		}
		total, err := engine.EstimateChatTransfer(ctx, destination, amount, true)
		if err != nil || total != amount || len(secrets.reads) != before || len(journal.values) != 0 {
			t.Fatalf("sponsored transfer estimate without a fee reserve: debit %d, error %v", total, err)
		}
	}
	calls := 0
	cut := &mapJournal{}
	result, err := engine.SendChatTransfer(ctx, "chat-send", destination, amount, gasless, func(_ context.Context, signed, relayed []byte) error {
		calls++
		cut.values = maps.Clone(journal.values)
		magic := []byte{0xb5, 0xee, 0x9c, 0x72}
		entry, found, err := journal.Load("chat-wallet", "outgoing-transfer")
		if !bytes.HasPrefix(signed, magic) || err != nil || !found ||
			!bytes.Contains(entry.Payload, []byte(base64.StdEncoding.EncodeToString(signed))) {
			t.Fatal("Telegram callback must receive a signed BOC after the durable write")
		}
		if gasless && (!bytes.HasPrefix(relayed, magic) || bytes.Equal(signed, relayed)) {
			t.Fatal("Telegram must receive a distinct relayer BOC with the ordinary BOC")
		}
		if !gasless && len(relayed) != 0 {
			t.Fatal("an ordinary transfer included a relayer BOC")
		}
		return nil
	})
	if err != nil || result.Phase != "submitted" || calls != 1 || len(secrets.reads) == before {
		t.Fatalf("chat submission: %+v, callbacks %d, error %v", result, calls, err)
	}

	// The client ended while Telegram had the transfer and had not answered:
	// the next one finds it in the journal, open, and signs no other.
	reads := len(secrets.reads)
	next, err := NewEngine(ctx, Host{Provider: provider, Journal: cut, Secrets: secrets})
	if err != nil {
		t.Fatal(err)
	}
	defer next.Close(context.Background())
	if err := next.OpenClient(ctx, kept); err != nil {
		t.Fatal(err)
	}
	status, err := next.ResolveChatTransfer(ctx)
	if err != nil || status.OperationID != "chat-send" || len(secrets.reads) != reads || calls != 1 ||
		slices.Contains([]string{"", "idle", "confirmed", "expired", "replaced", "sequenceNumberConsumed", "failed", "cancelled"}, status.Phase) {
		t.Fatalf("an interrupted transfer came back as %+v, error %v", status, err)
	}
}
