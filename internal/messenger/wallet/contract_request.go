// SPDX-License-Identifier: Unlicense OR MIT

package wallet

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strconv"
	"strings"

	"komarugram/internal/messenger/model"
)

// ContractMessage is a transfer to a contract, with the body Telegram made
// for it.
type ContractMessage struct {
	Destination string
	Nanograms   uint64
	// Body is a BOC, empty for none.
	Body []byte
}

// ContractRequest is messages as EstimateTonConnectSend and
// SendTonConnectRequest take a dApp's.
func ContractRequest(operationID string, messages []ContractMessage) ([]byte, error) {
	if operationID == "" || len(messages) == 0 {
		return nil, errors.New("wallet: a contract's transfer needs an operation ID and a message")
	}
	out := make([]any, len(messages))
	for i, m := range messages {
		destination := model.WalletMainnetDestination(m.Destination)
		if destination == "" || m.Nanograms == 0 {
			return nil, errors.New("wallet: a contract's transfer needs a mainnet address and a positive amount")
		}
		body := map[string]string{"kind": "empty"}
		if len(m.Body) > 0 {
			if !bytes.HasPrefix(m.Body, []byte{0xb5, 0xee, 0x9c, 0x72}) {
				return nil, errors.New("wallet: the body of a contract's transfer is no BOC")
			}
			body = map[string]string{"kind": "rawPayload", "boc": base64.StdEncoding.EncodeToString(m.Body)}
		}
		out[i] = map[string]any{
			"destination": destination,
			"amount":      map[string]string{"kind": "exact", "nanograms": strconv.FormatUint(m.Nanograms, 10)},
			"body":        body,
			// The money comes back from a contract that refuses it, but to an
			// address that says it must not, as Telegram Desktop takes it: a
			// friendly one starts with E or U by that, a raw one says nothing.
			"bounce": strings.Contains(m.Destination, ":") || strings.HasPrefix(destination, "E"),
		}
	}
	return json.Marshal(map[string]any{
		"operationId": operationID,
		"intent":      map[string]any{"expiration": map[string]string{"kind": "engineDefault"}, "messages": out},
	})
}
