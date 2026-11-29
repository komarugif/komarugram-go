// SPDX-License-Identifier: Unlicense OR MIT

// Package widget runs Telegram's HTML widgets without drawing them: step 2
// of docs/HTML_WIDGETS.md. A bot sends a page of HTML and JavaScript that
// lives in a message's bubble; this package is the host's side of
// widget-sandbox v0.6.5, the framework every Telegram client runs it with,
// written in Go as the fifth copy of its glue beside the TypeScript, Swift,
// Kotlin and C++ ones, and held to their shared fixtures.
//
// Each widget's script and Telegram's DOM shim run in an instance of
// pkg/quickjs of its own (Engine), and what they make goes through
// Telegram's validator, in a second instance of its own (Validator), before
// anything else reads it. What may leave the bubble (a link, a copy, a
// request to the bot, the wallet) is decided here in Go, by the SDK's policy,
// on the taps the host itself delivered; who gets a press, the widget or the
// bubble, by the gesture policy (GestureArbiter). Nothing a module says is
// trusted.
//
// Host answers the script's layout queries with a Layout: canned values, as
// widget-sandbox's own harness does (CannedLayout), or a Renderer, which is
// given what the validator passed and lays the widget out (pkg/litehtml's
// Layout, Telegram's twidget). Drawing it is the client's.
package widget

import (
	"context"
	"errors"
	"time"

	"komarugram/pkg/quickjs"
	"komarugram/pkg/sandbox"
)

// Runtime makes engines and validators: the engine compiled once for each,
// under one memory budget, with Telegram's bundles unpacked.
type Runtime struct {
	widgets, validators *quickjs.Runtime
	limits              quickjs.Limits
	budget              *sandbox.Budget
	bundles             *bundles
}

// ValidatorLimits bound the validator of a widget. It reads what the widget
// sends as a stranger's, under counted caps of its own (10,000 ops a batch,
// 2000 nodes), and gets more room than the widget: Telegram's clients give
// it a heap of 256 MB and no deadline.
var ValidatorLimits = quickjs.Limits{
	Limits: sandbox.Limits{Memory: 64 << 20, Slow: 5 * time.Second},
	Heap:   32 << 20,
	Stack:  1 << 20,
	Call:   2 * time.Second,
}

// NewRuntime compiles the engines. Widgets get quickjs.DefaultLimits,
// Telegram's: a heap of 8 MB.
func NewRuntime(ctx context.Context) (*Runtime, error) {
	b, err := unpackBundles()
	if err != nil {
		return nil, err
	}
	budget := sandbox.NewBudget(sandbox.DefaultBudget)
	limits, vlimits := quickjs.DefaultLimits, ValidatorLimits
	limits.Budget, vlimits.Budget = budget, budget
	widgets, err := quickjs.NewRuntime(ctx, limits)
	if err != nil {
		return nil, err
	}
	validators, err := quickjs.NewRuntime(ctx, vlimits)
	if err != nil {
		widgets.Close(ctx)
		return nil, err
	}
	return &Runtime{widgets: widgets, validators: validators, limits: limits, budget: budget, bundles: b}, nil
}

// Close lets every engine and validator of the runtime go.
func (rt *Runtime) Close(ctx context.Context) error {
	return errors.Join(rt.widgets.Close(ctx), rt.validators.Close(ctx))
}

// Memory is what the instances of the runtime hold in all, in bytes.
func (rt *Runtime) Memory() uint64 { return rt.budget.Used() }
