// SPDX-License-Identifier: Unlicense OR MIT

package wallet

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
)

// TestnetTransfer describes one exact-value transfer, with network fees
// paid by the sender. Keep OperationID for reconciliation after submission.
type TestnetTransfer struct {
	OperationID string
	Destination string
	Nanograms   uint64
}

// TestnetSendResult reports the engine's outcome. "submitted" means the
// provider accepted the message. Use ResolveTestnetSend for chain evidence.
type TestnetSendResult struct {
	OperationID string `json:"operationId"`
	MessageHash string `json:"messageHash"`
	Phase       string `json:"phase"`
}

type TestnetSendStatus struct {
	OperationID string `json:"operationId"`
	Phase       string `json:"phase"`
	Resolution  *struct {
		TransactionHash string `json:"transactionHash"`
		PendingReason   string `json:"pendingReason"`
	} `json:"resolution"`
}

// SendTestnet signs and submits a transfer using the open testnet client.
// The engine uses the host's protected secrets and durable journal. It
// reconciles earlier submissions before signing and never forces a retry.
// Call this only after the user has reviewed and approved the transfer.
func (e *Engine) SendTestnet(ctx context.Context, transfer TestnetTransfer) (TestnetSendResult, error) {
	var result TestnetSendResult
	if e.network != "testnet" {
		return result, errors.New("wallet: open a testnet wallet before sending")
	}
	if strings.TrimSpace(transfer.OperationID) == "" || transfer.Nanograms == 0 {
		return result, errors.New("wallet: a transfer needs an operation ID and a positive amount")
	}
	address, err := base64.RawURLEncoding.DecodeString(transfer.Destination)
	if err != nil || len(address) != 36 || (address[0] != 0x91 && address[0] != 0xd1) {
		return result, errors.New("wallet: expected a friendly testnet recipient address")
	}
	// The engine validates the address checksum and constructs the wallet
	// message. Amounts cross the ABI as decimal strings, without rounding.
	input, err := json.Marshal(map[string]any{
		"operationId": transfer.OperationID,
		"intent": map[string]any{
			"expiration": map[string]string{"kind": "engineDefault"},
			"messages": []any{map[string]any{
				"destination": transfer.Destination,
				"amount":      map[string]string{"kind": "exact", "nanograms": strconv.FormatUint(transfer.Nanograms, 10)},
				"body":        map[string]string{"kind": "empty"},
			}},
		},
	})
	if err != nil {
		return result, err
	}
	err = e.callJSON(ctx, "shim_client_send", input, &result)
	return result, err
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
