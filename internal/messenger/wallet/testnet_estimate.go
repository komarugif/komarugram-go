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

const (
	testnetPreviewExport = "shim_client_preview_send"
	testnetEmulateURL    = "https://testnet.toncenter.com/api/emulate/v1/emulateTrace"
	testnetGetMethodRPC  = "https://testnet.toncenter.com/api/v2/jsonRPC"
)

// EstimateTestnet emulates the exact transfer before asking for a signature.
// It returns the wallet's full debit, including any outbound forwarding fee.
func (e *Engine) EstimateTestnet(ctx context.Context, transfer TestnetTransfer) (uint64, error) {
	if e.network != "testnet" {
		return 0, errors.New("wallet: open a testnet wallet before estimating fees")
	}
	return e.estimateTransfer(ctx, transfer, "https://testnet.toncenter.com", false)
}

func (e *Engine) estimateTransfer(ctx context.Context, transfer TransferRequest, origin string, gasless bool) (uint64, error) {
	input, err := e.transferRequest(transfer)
	if err != nil {
		return 0, err
	}
	provider := e.host.Provider
	preview := &transferPreviewProvider{Provider: provider, source: e.address, transfer: transfer,
		emulateURL: origin + "/api/emulate/v1/emulateTrace", rpcURL: origin + "/api/v2/jsonRPC"}
	e.host.Provider = preview
	defer func() { e.host.Provider = provider }()
	var status string
	err = e.callJSON(ctx, testnetPreviewExport, input, &status)
	if gasless && status == "insufficientFees" {
		// The ordinary preview may need a fee reserve the relayer can supply.
		return max(preview.debit, transfer.Nanograms), nil
	}
	if status == "insufficientFunds" || status == "insufficientFees" || preview.noFunds {
		return 0, model.ErrWalletInsufficientFunds
	}
	if err != nil {
		return 0, err
	}
	if status != "ready" || preview.debit == 0 {
		return 0, errors.New("wallet: emulator did not return the full debit for the reviewed transfer")
	}
	return preview.debit, nil
}

type transferPreviewProvider struct {
	Provider
	emulateURL, rpcURL string
	source             string
	transfer           TransferRequest
	debit              uint64
	noFunds            bool
}

func (p *transferPreviewProvider) Perform(ctx context.Context, request Request) ([]byte, error) {
	if request.Post {
		// During an estimate the only POSTs are the seqno getter and emulation.
		var body struct {
			IgnoreSignature bool `json:"ignore_chksig"`
			Method          string
			Params          struct{ Method string }
		}
		if json.Unmarshal(request.Body, &body) != nil ||
			!(request.URL == p.emulateURL && body.IgnoreSignature ||
				request.URL == p.rpcURL && body.Method == "runGetMethod" && body.Params.Method == "seqno") {
			return nil, &HostError{Kind: PolicyViolation, Diagnostic: "wallet: unexpected fee estimate request"}
		}
	}
	answer, err := p.Provider.Perform(ctx, request)
	if err == nil && request.Post && request.URL == p.emulateURL {
		p.readDebit(answer)
	}
	return answer, err
}

func (p *transferPreviewProvider) readDebit(body []byte) {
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
	if len(tx.Out) != 1 {
		return
	}
	_, recipient := model.WalletAddressForms(strings.TrimSpace(p.transfer.Destination))
	_, destination := model.WalletAddressForms(tx.Out[0].Destination)
	amount, amountErr := strconv.ParseUint(tx.Out[0].Value, 10, 64)
	before, beforeErr := strconv.ParseUint(tx.Before.Balance, 10, 64)
	after, afterErr := strconv.ParseUint(tx.After.Balance, 10, 64)
	if recipient != "" && destination == recipient && amountErr == nil && amount == p.transfer.Nanograms &&
		beforeErr == nil && afterErr == nil && before >= after && before-after >= amount {
		// The account-state delta includes the full outgoing message fee.
		// The root transaction's total_fees alone omits the fee still in flight.
		p.debit = before - after
	}
}
