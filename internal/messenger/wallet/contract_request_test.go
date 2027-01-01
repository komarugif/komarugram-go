// SPDX-License-Identifier: Unlicense OR MIT

package wallet

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"

	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/wasmmodule"
)

func TestContractRequestRefuses(t *testing.T) {
	good := ContractMessage{Destination: "0:" + strings.Repeat("12", 32), Nanograms: 5}
	for name, m := range map[string]ContractMessage{
		"no amount":  {Destination: good.Destination},
		"no address": {Destination: "here", Nanograms: 5},
		"testnet":    {Destination: "0QDVFpbPruKp0vUAhGl9TtYsj5T1q9KfEhy84ebLMNCypC2Z", Nanograms: 5},
		"no BOC":     {Destination: good.Destination, Nanograms: 5, Body: []byte("text")},
	} {
		if _, err := ContractRequest("id", []ContractMessage{m}); err == nil {
			t.Errorf("%s: taken", name)
		}
	}
	if _, err := ContractRequest("", []ContractMessage{good}); err == nil {
		t.Error("taken without an operation ID")
	}
}

// The engine prices a transfer to a contract without reading the phrase, and
// signs it with the very body it was given, in the journal before Telegram
// gets it.
func TestEngineSignsContractMessage(t *testing.T) {
	if testing.Short() {
		t.Skip("needs the send-capable wallet engine module")
	}
	t.Setenv(wasmmodule.GramWallet.Env, "")
	ctx := t.Context()
	journal := &mapJournal{values: map[string]JournalRecord{}}
	secrets := &mapSecrets{values: map[string][]byte{"w": []byte(recoveryVector)}}
	source, contract := "", "0:"+strings.Repeat("12", 32)
	const amount = 150_000_000
	provider := chatReadFixture(func(_ context.Context, req Request) ([]byte, error) {
		switch {
		case !req.Post && strings.Contains(req.URL, "getAddressInformation"):
			return []byte(`{"ok":true,"result":{"balance":"1000000000","state":"uninitialized","sync_utime":1730000000}}`), nil
		case !req.Post && strings.Contains(req.URL, "/api/v3/walletStates"):
			return []byte(`{"wallets":[{"address":"x","balance":"1000000000","is_wallet":true,"seqno":0,"status":"uninit","wallet_id":0,"last_transaction_hash":"","last_transaction_lt":"0","code_hash":""}]}`), nil
		case !req.Post:
			return []byte(`{"transactions":[]}`), nil
		case req.URL == mainnetEmulate:
			_, from := model.WalletAddressForms(source)
			return json.Marshal(map[string]any{
				"mc_block_seqno": 17,
				"trace":          map[string]string{"tx_hash": "root"},
				"transactions": map[string]any{"root": map[string]any{
					"account": from, "total_fees": "494056",
					"account_state_before": map[string]string{"balance": "1000000000"},
					"account_state_after":  map[string]string{"balance": "849457054"},
					"out_msgs":             []any{map[string]string{"destination": contract, "value": "150000000"}},
					"description": map[string]any{"aborted": false, "compute_ph": map[string]any{"success": true, "exit_code": 0},
						"action": map[string]any{"success": true, "result_code": 0}},
				}},
			})
		}
		t.Errorf("unexpected request to the read-only provider: %s", req.URL)
		return nil, ErrNoSecret
	})
	engine, err := NewEngine(ctx, Host{Provider: provider, Journal: journal, Secrets: secrets})
	if err != nil {
		t.Fatal(err)
	}
	defer engine.Close(context.Background())
	address, signing, err := engine.recoveryIdentity(ctx, []byte(recoveryVector), false)
	if err != nil {
		t.Fatal(err)
	}
	source = model.WalletMainnetAddress(address)
	secrets.values["w"] = []byte(recoveryVector)
	key := make([]int, len(signing))
	for i, b := range signing {
		key[i] = int(b)
	}
	kept, err := json.Marshal(map[string]any{"address": source, "recordId": "w", "network": "mainnet",
		"publicKey": key, "secretRef": map[string]string{"value": "w"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := engine.OpenClient(ctx, kept); err != nil {
		t.Fatal(err)
	}
	// A BOC of one cell of 16 bytes, which are found in what is signed.
	mark := []byte("KomaruGramMarket")
	body := append([]byte{0xb5, 0xee, 0x9c, 0x72, 0x01, 0x01, 0x01, 0x01, 0x00, 0x12, 0x00, 0x00, 0x20}, mark...)
	request, err := ContractRequest("gift:1", []ContractMessage{{Destination: contract, Nanograms: amount, Body: body}})
	if err != nil {
		t.Fatal(err)
	}
	before := len(secrets.reads)
	total, err := engine.EstimateTonConnectSend(ctx, request)
	if err != nil || total != 150542946 || len(secrets.reads) != before || len(journal.values) != 0 {
		t.Fatalf("the estimate is %d, %v, after %d reads of the phrase", total, err, len(secrets.reads)-before)
	}
	var sent []byte
	result, _, err := engine.SendTonConnectRequest(ctx, request, func(_ context.Context, signed []byte) error {
		entry, found, err := journal.Load("w", "outgoing-transfer")
		if err != nil || !found || !bytes.Contains(entry.Payload, []byte(base64.StdEncoding.EncodeToString(signed))) {
			t.Error("the transfer is not in the journal before Telegram gets it")
		}
		sent = bytes.Clone(signed)
		return nil
	})
	if err != nil || result.Phase != "submitted" || result.OperationID != "gift:1" {
		t.Fatalf("%+v, %v", result, err)
	}
	if !bytes.Contains(sent, mark) {
		t.Error("the body signed is not the one given")
	}
}
