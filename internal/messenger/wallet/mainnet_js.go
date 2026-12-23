// SPDX-License-Identifier: Unlicense OR MIT

package wallet

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
)

// read has Telegram alone answer in a browser: the page's security policy
// lets it connect nowhere else, and WebK asks nowhere else.
func (p MainnetReadProvider) read(ctx context.Context, req Request) ([]byte, error) {
	if p.Telegram == nil {
		return nil, &HostError{Kind: Offline, Diagnostic: "wallet: Toncenter is offline"}
	}
	body, err := p.Telegram.Perform(ctx, req)
	if err != nil {
		return nil, err
	}
	return toncenterAnswer(req, body)
}

// toncenterAnswer reads a failure of Toncenter's out of Telegram's answer,
// which has the text of it in place of the body, and no status. That no
// transaction is pending is such a failure too, and the engine reads only a
// list as that; both are as WebK has them (engineHost.ts, performToncenterRequest).
func toncenterAnswer(req Request, body []byte) ([]byte, error) {
	if !bytes.HasPrefix(body, []byte("{")) || !bytes.Contains(body, []byte(`"error"`)) {
		return body, nil
	}
	var failure struct {
		Error any `json:"error"`
	}
	if json.Unmarshal(body, &failure) != nil {
		return body, nil
	}
	reason, ok := failure.Error.(string)
	if !ok {
		return body, nil
	}
	if reason == "emulated traces not found" && strings.HasPrefix(req.URL, mainnetToncenter+"/api/v3/pendingTransactions") {
		return []byte(`{"transactions":[]}`), nil
	}
	return nil, &HostError{Kind: Other, Diagnostic: "wallet: Toncenter refused the request"}
}
