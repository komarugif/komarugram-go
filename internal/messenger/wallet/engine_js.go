// SPDX-License-Identifier: Unlicense OR MIT

package wallet

import (
	"context"
	"errors"

	"komarugram/internal/messenger/wasmmodule"
)

// Never grant decoder workers access to account secrets or signing keys.
func newEngine(context.Context, Host, wasmmodule.Module) (*Engine, error) {
	return nil, errors.New("wallet: engine unavailable in the browser")
}
