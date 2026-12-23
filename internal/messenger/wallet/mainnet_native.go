// SPDX-License-Identifier: Unlicense OR MIT

//go:build !js

package wallet

import "context"

func (p MainnetReadProvider) read(ctx context.Context, req Request) ([]byte, error) {
	if p.Telegram != nil {
		if result, err := p.Telegram.Perform(ctx, req); err == nil {
			return result, nil
		}
	}
	return performPublicToncenter(ctx, req, "toncenter.com")
}
