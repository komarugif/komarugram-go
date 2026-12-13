// SPDX-License-Identifier: Unlicense OR MIT

package wallet

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"

	"komarugram/internal/messenger/model"
)

// TransferRequest describes one exact-value transfer, with network fees
// paid by the sender. Keep OperationID for reconciliation after submission.
type TransferRequest struct {
	OperationID string
	Destination string
	Nanograms   uint64
}

type TestnetTransfer = TransferRequest

// SendResult reports the engine's outcome. "submitted" means the
// provider accepted the message.
type SendResult struct {
	OperationID string `json:"operationId"`
	MessageHash string `json:"messageHash"`
	Phase       string `json:"phase"`
}

type TestnetSendResult = SendResult

type SendStatus struct {
	OperationID string `json:"operationId"`
	Phase       string `json:"phase"`
	Resolution  *struct {
		TransactionHash string `json:"transactionHash"`
		PendingReason   string `json:"pendingReason"`
	} `json:"resolution"`
}

type TestnetSendStatus = SendStatus

// SendTestnet signs and submits a transfer using the open testnet client.
// The engine uses the host's protected secrets and durable journal. It
// reconciles earlier submissions before signing and never forces a retry.
// Call this only after the user has reviewed and approved the transfer.
func (e *Engine) SendTestnet(ctx context.Context, transfer TestnetTransfer) (TestnetSendResult, error) {
	if e.network != "testnet" {
		return TestnetSendResult{}, errors.New("wallet: open a testnet wallet before sending")
	}
	return e.sendTransfer(ctx, transfer)
}

func (e *Engine) sendTransfer(ctx context.Context, transfer TransferRequest) (SendResult, error) {
	var result SendResult
	if strings.TrimSpace(transfer.OperationID) == "" {
		return result, errors.New("wallet: a transfer needs an operation ID")
	}
	input, err := e.transferRequest(transfer)
	if err != nil {
		return result, err
	}
	err = e.callJSON(ctx, "shim_client_send", input, &result)
	return result, err
}

// Estimate and send use the same intent and exact decimal amount.
func (e *Engine) transferRequest(transfer TransferRequest) ([]byte, error) {
	destination := model.WalletTestnetAddress(transfer.Destination)
	if e.network == "mainnet" {
		destination = model.WalletMainnetDestination(transfer.Destination)
	}
	if destination == "" || transfer.Nanograms == 0 {
		return nil, errors.New("wallet: a transfer needs an address on its network and a positive amount")
	}
	request := map[string]any{"intent": map[string]any{
		"expiration": map[string]string{"kind": "engineDefault"},
		"messages": []any{map[string]any{
			"destination": destination,
			"amount":      map[string]string{"kind": "exact", "nanograms": strconv.FormatUint(transfer.Nanograms, 10)},
			"body":        map[string]string{"kind": "empty"},
		}},
	}}
	if transfer.OperationID != "" {
		request["operationId"] = transfer.OperationID
	}
	return json.Marshal(request)
}

// ResolveTestnetSend checks the persisted send's outcome without signing
// or submitting a new transfer.
func (e *Engine) ResolveTestnetSend(ctx context.Context) (TestnetSendStatus, error) {
	var status TestnetSendStatus
	if e.network != "testnet" {
		return status, errors.New("wallet: open a testnet wallet before resolving a send")
	}
	err := e.callJSON(ctx, "shim_client_resolve_pending", nil, &status)
	return status, err
}
