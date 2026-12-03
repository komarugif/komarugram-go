// SPDX-License-Identifier: Unlicense OR MIT

package wallet

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"

	"komarugram/internal/messenger/wasmmodule"
)

const (
	mainnetToncenter = "https://toncenter.com"
	mainnetRPC       = mainnetToncenter + "/api/v2/jsonRPC"
	mainnetEmulate   = mainnetToncenter + "/api/emulate/v1/emulateTrace"
)

// ChatTransferModuleConfigured identifies the opt-in module that contains the
// signing, journal resolution and fee-preview exports for development builds.
func ChatTransferModuleConfigured() bool {
	return os.Getenv(wasmmodule.GramWallet.Env) != ""
}

func (e *Engine) SupportsChatTransfers() bool {
	return e.module.ExportedFunction(testnetPreviewExport) != nil &&
		e.module.ExportedFunction("shim_client_send") != nil &&
		e.module.ExportedFunction("shim_client_resolve_pending") != nil
}

func (e *Engine) EstimateChatTransfer(ctx context.Context, address string, amount uint64) (uint64, error) {
	if e.network != "mainnet" {
		return 0, errors.New("wallet: open a mainnet wallet before estimating a chat transfer")
	}
	return e.estimateTransfer(ctx, TransferRequest{Destination: address, Nanograms: amount}, mainnetToncenter)
}

func (e *Engine) ResolveChatTransfer(ctx context.Context) (SendStatus, error) {
	var result SendStatus
	if e.network != "mainnet" {
		return result, errors.New("wallet: open a mainnet wallet before resolving a chat transfer")
	}
	err := e.callJSON(ctx, "shim_client_resolve_pending", nil, &result)
	return result, err
}

// SendChatTransfer lets the engine sign and durably journal an ordinary
// external message. Telegram alone publishes it and produces the chat update.
func (e *Engine) SendChatTransfer(ctx context.Context, operationID, address string, amount uint64, submit func(context.Context, []byte) error) (SendResult, error) {
	if e.network != "mainnet" || submit == nil {
		return SendResult{}, errors.New("wallet: a chat transfer needs a mainnet Telegram submission callback")
	}
	provider := e.host.Provider
	e.host.Provider = telegramTransferProvider{Provider: provider, submit: submit}
	defer func() { e.host.Provider = provider }()
	return e.sendTransfer(ctx, TransferRequest{OperationID: operationID, Destination: address, Nanograms: amount})
}

type telegramTransferProvider struct {
	Provider
	submit func(context.Context, []byte) error
}

func (p telegramTransferProvider) Perform(ctx context.Context, req Request) ([]byte, error) {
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
		boc, err := base64.StdEncoding.Strict().DecodeString(rpc.Params.BOC)
		if err != nil || len(boc) == 0 || len(boc) > 16<<10 {
			return nil, invalid
		}
		if err := p.submit(ctx, boc); err != nil {
			return nil, &HostError{Kind: ConnectionLost, Diagnostic: "wallet: no usable Telegram transfer receipt"}
		}
		return []byte(`{"ok":true,"result":{"@type":"ok"}}`), nil
	}
	return nil, invalid
}

// MainnetReadProvider uses Telegram for public wallet reads when available.
// Direct Toncenter HTTPS is a fallback. Only reads and unsigned emulation
// are permitted on either route.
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
