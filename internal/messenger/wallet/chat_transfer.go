// SPDX-License-Identifier: Unlicense OR MIT

package wallet

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strconv"

	"komarugram/internal/messenger/model"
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

// EstimateTonConnectSend estimates the full debit of the transfer a
// connected dApp asked: the amount it sends plus the network fees, what the
// wallet's account will be short of once it settles. The emulation's
// outgoing messages must be exactly the dApp's — destinations and amounts —
// or the estimate refuses to name a number.
func (e *Engine) EstimateTonConnectSend(ctx context.Context, sendRequest []byte) (uint64, error) {
	if e.network != "mainnet" {
		return 0, errors.New("wallet: open a mainnet wallet before estimating a dApp's request")
	}
	var raw struct {
		Intent json.RawMessage `json:"intent"`
	}
	if err := json.Unmarshal(sendRequest, &raw); err != nil || len(raw.Intent) == 0 {
		return 0, errors.New("wallet: the dApp's request is not a send")
	}
	var request struct {
		Intent struct {
			Messages []struct {
				Destination string `json:"destination"`
				Amount      struct {
					Nanograms string `json:"nanograms"`
				} `json:"amount"`
			} `json:"messages"`
		} `json:"intent"`
	}
	if err := json.Unmarshal(sendRequest, &request); err != nil || len(request.Intent.Messages) == 0 {
		return 0, errors.New("wallet: the dApp's request is not a send")
	}
	messages := make([]tonConnectPreviewMessage, len(request.Intent.Messages))
	for i, message := range request.Intent.Messages {
		amount, err := strconv.ParseUint(message.Amount.Nanograms, 10, 64)
		if err != nil || amount == 0 {
			return 0, errors.New("wallet: the dApp's request has no amount to estimate")
		}
		_, destination := model.WalletAddressForms(message.Destination)
		if destination == "" {
			return 0, errors.New("wallet: the dApp's request names no destination")
		}
		messages[i] = tonConnectPreviewMessage{destination: destination, nanograms: amount}
	}
	input, err := json.Marshal(struct {
		Intent json.RawMessage `json:"intent"`
	}{raw.Intent})
	if err != nil {
		return 0, err
	}
	provider := e.host.Provider
	preview := &tonConnectPreviewProvider{Provider: provider, source: e.address, messages: messages,
		emulateURL: mainnetEmulate, rpcURL: mainnetRPC}
	e.host.Provider = preview
	defer func() { e.host.Provider = provider }()
	var status string
	err = e.callJSON(ctx, testnetPreviewExport, input, &status)
	if status == "insufficientFunds" || status == "insufficientFees" || preview.noFunds {
		return 0, model.ErrWalletInsufficientFunds
	}
	if err != nil {
		return 0, err
	}
	if status != "ready" || preview.debit == 0 {
		return 0, errors.New("wallet: the emulator did not answer the dApp's request")
	}
	return preview.debit, nil
}

// tonConnectPreviewMessage is one message of the dApp's request the
// estimate expects the emulation to produce.
type tonConnectPreviewMessage struct {
	destination string
	nanograms   uint64
}

// tonConnectPreviewProvider carries the estimate of one dApp-requested
// transfer: the provider permits the seqno getter and the emulation, and
// reads the wallet's full debit off the emulation's answer once its
// outgoing messages have proved to be exactly the dApp's.
type tonConnectPreviewProvider struct {
	Provider
	emulateURL, rpcURL string
	source             string
	messages           []tonConnectPreviewMessage
	debit              uint64
	noFunds            bool
}

func (p *tonConnectPreviewProvider) Perform(ctx context.Context, request Request) ([]byte, error) {
	if request.Post {
		var body struct {
			IgnoreSignature bool `json:"ignore_chksig"`
			Method          string
			Params          struct{ Method string }
		}
		if json.Unmarshal(request.Body, &body) != nil ||
			!(request.URL == p.emulateURL && body.IgnoreSignature ||
				request.URL == p.rpcURL && body.Method == "runGetMethod" && body.Params.Method == "seqno") {
			return nil, &HostError{Kind: PolicyViolation, Diagnostic: "wallet: unexpected dApp request estimate"}
		}
	}
	answer, err := p.Provider.Perform(ctx, request)
	if err == nil && request.Post && request.URL == p.emulateURL {
		p.readDebit(answer)
	}
	return answer, err
}

func (p *tonConnectPreviewProvider) readDebit(body []byte) {
	var response struct {
		Trace struct {
			Hash string `json:"tx_hash"`
		}
		Transactions map[string]struct {
			Account     string
			Description struct {
				Action struct {
					NoFunds bool `json:"no_funds"`
				}
			}
			Before struct{ Balance string } `json:"account_state_before"`
			After  struct{ Balance string } `json:"account_state_after"`
			Out    []struct {
				Destination string
				Value       string
			} `json:"out_msgs"`
		}
	}
	if json.Unmarshal(body, &response) != nil || response.Trace.Hash == "" {
		return
	}
	tx, found := response.Transactions[response.Trace.Hash]
	_, source := model.WalletAddressForms(p.source)
	_, sender := model.WalletAddressForms(tx.Account)
	if !found || source == "" || sender != source {
		return
	}
	p.noFunds = tx.Description.Action.NoFunds
	// The messages the emulation produced must be the dApp's, in their
	// order: a batch the user did not see is not priced.
	if len(tx.Out) != len(p.messages) {
		return
	}
	for i, out := range tx.Out {
		_, destination := model.WalletAddressForms(out.Destination)
		value, err := strconv.ParseUint(out.Value, 10, 64)
		if err != nil || destination != p.messages[i].destination || value != p.messages[i].nanograms {
			return
		}
	}
	before, beforeErr := strconv.ParseUint(tx.Before.Balance, 10, 64)
	after, afterErr := strconv.ParseUint(tx.After.Balance, 10, 64)
	// The account-state delta is the full outgoing batch plus every fee in
	// flight; it is the number the wallet's user is asked to accept.
	if beforeErr == nil && afterErr == nil && before >= after {
		p.debit = before - after
	}
}

// SendTonConnectRequest signs, journals and submits the transfer a
// connected dApp asked, exactly as the engine validated it: the signed
// message goes to Telegram through submit, never to the network directly,
// and the signed external message — the BoC the dApp's answer carries —
// comes back with the send's result.
func (e *Engine) SendTonConnectRequest(ctx context.Context, sendRequest []byte, submit func(context.Context, []byte) error) (SendResult, string, error) {
	if e.network != "mainnet" || submit == nil {
		return SendResult{}, "", errors.New("wallet: a dApp's request needs a mainnet Telegram submission callback")
	}
	var submitted string
	provider := e.host.Provider
	e.host.Provider = &telegramTransferProvider{Provider: provider, submit: func(ctx context.Context, boc, _ []byte) error {
		if err := submit(ctx, boc); err != nil {
			return err
		}
		submitted = base64.StdEncoding.EncodeToString(boc)
		return nil
	}}
	defer func() { e.host.Provider = provider }()
	var result SendResult
	err := e.callJSON(ctx, "shim_client_send", sendRequest, &result)
	return result, submitted, err
}
