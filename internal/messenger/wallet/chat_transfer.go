// SPDX-License-Identifier: Unlicense OR MIT

package wallet

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
)

const (
	mainnetToncenter = "https://toncenter.com"
	mainnetRPC       = mainnetToncenter + "/api/v2/jsonRPC"
	mainnetEmulate   = mainnetToncenter + "/api/emulate/v1/emulateTrace"
)

func (e *Engine) SupportsChatTransfers() bool {
	return e.module.ExportedFunction(testnetPreviewExport) != nil &&
		e.module.ExportedFunction("shim_client_send") != nil &&
		e.module.ExportedFunction("shim_client_resolve_pending") != nil
}

func (e *Engine) SupportsGaslessTransfers() bool {
	return e.module.ExportedFunction("shim_client_prepare_transfer") != nil &&
		e.module.ExportedFunction("shim_client_send_boc") != nil
}

func (e *Engine) EstimateChatTransfer(ctx context.Context, address string, amount uint64, gasless bool) (uint64, error) {
	if e.network != "mainnet" {
		return 0, errors.New("wallet: open a mainnet wallet before estimating a chat transfer")
	}
	return e.estimateTransfer(ctx, TransferRequest{Destination: address, Nanograms: amount}, mainnetToncenter, gasless)
}

func (e *Engine) ResolveChatTransfer(ctx context.Context) (SendStatus, error) {
	var result SendStatus
	if e.network != "mainnet" {
		return result, errors.New("wallet: open a mainnet wallet before resolving a chat transfer")
	}
	err := e.callJSON(ctx, "shim_client_resolve_pending", nil, &result)
	return result, err
}

// SendChatTransfer journals the ordinary message before handing it to Telegram.
// The optional relayed form covers the same sequence number and validity window.
func (e *Engine) SendChatTransfer(ctx context.Context, operationID, address string, amount uint64, gasless bool, submit func(context.Context, []byte, []byte) error) (SendResult, error) {
	if e.network != "mainnet" || submit == nil {
		return SendResult{}, errors.New("wallet: a chat transfer needs a mainnet Telegram submission callback")
	}
	transfer := TransferRequest{OperationID: operationID, Destination: address, Nanograms: amount}
	if gasless {
		return e.sendGaslessTransfer(ctx, transfer, submit)
	}
	provider := e.host.Provider
	e.host.Provider = &telegramTransferProvider{Provider: provider, submit: submit}
	defer func() { e.host.Provider = provider }()
	return e.sendTransfer(ctx, transfer)
}

func (e *Engine) sendGaslessTransfer(ctx context.Context, transfer TransferRequest, submit func(context.Context, []byte, []byte) error) (SendResult, error) {
	var result SendResult
	if !e.SupportsGaslessTransfers() || transfer.OperationID == "" {
		return result, errors.New("wallet: cannot prepare a gasless transfer")
	}
	input, err := e.transferRequest(transfer)
	if err != nil {
		return result, err
	}
	var pair struct {
		OperationID string `json:"operationId"`
		ExternalBOC string `json:"externalBoc"`
		InternalBOC string `json:"internalBoc"`
		Seqno       uint32 `json:"seqno"`
		ValidUntil  uint64 `json:"validUntil"`
	}
	if err := e.callJSON(ctx, "shim_client_prepare_transfer", input, &pair); err != nil {
		return result, err
	}
	gasless := transferBOC(pair.InternalBOC)
	if pair.OperationID != transfer.OperationID || pair.ValidUntil == 0 ||
		gasless == nil || transferBOC(pair.ExternalBOC) == nil {
		return result, errors.New("wallet: invalid prepared message pair")
	}
	input, err = json.Marshal(struct {
		OperationID string `json:"operationId"`
		SignedBOC   string `json:"signedBoc"`
		Seqno       uint32 `json:"seqno"`
		ValidUntil  uint64 `json:"validUntil"`
	}{pair.OperationID, pair.ExternalBOC, pair.Seqno, pair.ValidUntil})
	if err != nil {
		return result, err
	}
	provider := e.host.Provider
	e.host.Provider = &telegramTransferProvider{Provider: provider, submit: submit, normal: pair.ExternalBOC, gasless: gasless}
	defer func() { e.host.Provider = provider }()
	err = e.callJSON(ctx, "shim_client_send_boc", input, &result)
	return result, err
}

type telegramTransferProvider struct {
	Provider
	submit  func(context.Context, []byte, []byte) error
	normal  string
	gasless []byte
}

func (p *telegramTransferProvider) Perform(ctx context.Context, req Request) ([]byte, error) {
	if !req.Post {
		return p.Provider.Perform(ctx, req)
	}
	var rpc struct {
		Method string
		Params struct{ BOC, Method string }
	}
	invalid := &HostError{Kind: PolicyViolation, Diagnostic: "wallet: unexpected chat transfer provider request"}
	if req.URL != mainnetRPC || json.Unmarshal(req.Body, &rpc) != nil {
		return nil, invalid
	}
	switch rpc.Method {
	case "runGetMethod":
		if rpc.Params.Method == "seqno" {
			return p.Provider.Perform(ctx, req)
		}
	case "sendBoc":
		boc := transferBOC(rpc.Params.BOC)
		if boc == nil || (p.normal != "" && p.normal != rpc.Params.BOC) {
			return nil, invalid
		}
		if err := p.submit(ctx, boc, p.gasless); err != nil {
			return nil, &HostError{Kind: ConnectionLost, Diagnostic: "wallet: no usable Telegram transfer receipt"}
		}
		return []byte(`{"ok":true,"result":{"@type":"ok"}}`), nil
	}
	return nil, invalid
}

func transferBOC(encoded string) []byte {
	const maxLength = 16 << 10
	if len(encoded) > base64.StdEncoding.EncodedLen(maxLength) {
		return nil
	}
	boc, err := base64.StdEncoding.Strict().DecodeString(encoded)
	if err != nil || len(boc) == 0 || len(boc) > maxLength {
		return nil
	}
	return boc
}

// MainnetReadProvider uses Telegram for public wallet reads when available,
// and answers from the direct Toncenter HTTPS when it does not. The fallback
// is a deliberate decision of the maintainer's (GRAM_WALLET.md, §2.2): the
// official clients carry every request through MTProto, and a direct request
// ties the machine's address to the wallet's — when that becomes
// unacceptable, the fallback goes and the Telegram route answers alone.
// Only reads and unsigned emulation are permitted on either route.
type MainnetReadProvider struct{ Telegram Provider }

func (p MainnetReadProvider) Perform(ctx context.Context, req Request) ([]byte, error) {
	if req.Post {
		var body struct {
			Method          string
			IgnoreSignature bool `json:"ignore_chksig"`
		}
		if json.Unmarshal(req.Body, &body) != nil ||
			!(req.URL == mainnetRPC && body.Method == "runGetMethod" ||
				req.URL == mainnetEmulate && body.IgnoreSignature) {
			return nil, &HostError{Kind: PolicyViolation, Diagnostic: "wallet: mainnet provider is read-only"}
		}
	}
	if p.Telegram != nil {
		if result, err := p.Telegram.Perform(ctx, req); err == nil {
			return result, nil
		}
	}
	return performPublicToncenter(ctx, req, "toncenter.com")
}
