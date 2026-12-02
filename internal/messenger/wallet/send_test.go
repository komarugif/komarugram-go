// SPDX-License-Identifier: Unlicense OR MIT

package wallet

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"
)

type testnetSendFixture struct {
	fixtureProvider
	t           *testing.T
	journal     *mapJournal
	submissions int
	chainHash   string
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
		if len(p.journal.values) != 1 {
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
	journal := &mapJournal{values: map[string]JournalRecord{}}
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
	readsBeforeSend := len(secrets.reads)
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
	if provider.submissions != 1 || len(secrets.reads) != reads {
		t.Fatal("reconciliation submitted or signed another transfer")
	}
}
