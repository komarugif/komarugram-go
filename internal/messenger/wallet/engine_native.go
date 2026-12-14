// SPDX-License-Identifier: Unlicense OR MIT

//go:build !js

package wallet

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"time"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
	"github.com/tetratelabs/wazero/imports/wasi_snapshot_preview1"

	"komarugram/internal/messenger/wasmmodule"
	"komarugram/pkg/sandbox"
)

func newEngine(ctx context.Context, host Host, source wasmmodule.Module) (*Engine, error) {
	if host.Provider == nil || host.Secrets == nil || host.Journal == nil {
		return nil, errors.New("wallet: the host must provide the provider, the secrets and the journal")
	}
	module, err := source.Load(ctx)
	if err != nil {
		return nil, fmt.Errorf("wallet: engine module: %w", err)
	}
	rt, err := sandbox.NewRuntime(ctx, sandbox.Limits{
		Memory: 128 << 20,
		// The engine's operations wait on the provider, which is the
		// client's own MTProto request: the sandbox's slow-operation
		// limit must cover it, and the caller may not use the engine on
		// the frame goroutine anyway.
		Slow: 2 * time.Minute,
	})
	if err != nil {
		return nil, err
	}
	if _, err := wasi_snapshot_preview1.Instantiate(ctx, rt.Wazero()); err != nil {
		_ = rt.Close(ctx)
		return nil, fmt.Errorf("wallet: wasi: %w", err)
	}
	compiled, err := rt.CompileModule(ctx, module)
	if err != nil {
		_ = rt.Close(ctx)
		return nil, fmt.Errorf("wallet: compile: %w", err)
	}
	e := &Engine{runtime: rt, host: host}
	i32s := func(n int) []api.ValueType {
		types := make([]api.ValueType, n)
		for i := range types {
			types[i] = api.ValueTypeI32
		}
		return types
	}
	_, err = rt.Wazero().NewHostModuleBuilder("host").
		NewFunctionBuilder().WithGoModuleFunction(api.GoModuleFunc(e.onHTTP), i32s(6), i32s(1)).Export("host_statusless_http").
		NewFunctionBuilder().WithGoModuleFunction(api.GoModuleFunc(e.onSecretRead), i32s(5), i32s(1)).Export("host_secret_read").
		NewFunctionBuilder().WithGoModuleFunction(api.GoModuleFunc(e.onSecretStore), i32s(5), i32s(1)).Export("host_secret_store").
		NewFunctionBuilder().WithGoModuleFunction(api.GoModuleFunc(e.onSecretDelete), i32s(2), i32s(1)).Export("host_secret_delete").
		NewFunctionBuilder().WithGoModuleFunction(api.GoModuleFunc(e.onJournalLoad), i32s(4), i32s(1)).Export("host_journal_load").
		NewFunctionBuilder().WithGoModuleFunction(api.GoModuleFunc(e.onJournalCompareExchange), i32s(2), i32s(1)).Export("host_journal_compare_exchange").
		Instantiate(ctx)
	if err != nil {
		_ = rt.Close(ctx)
		return nil, fmt.Errorf("wallet: host module: %w", err)
	}
	// Wazero's default random source is deterministic. Wallet generation
	// and signing must use the operating system's cryptographic randomness.
	moduleConfig := wazero.NewModuleConfig().WithName("wallet-engine").WithRandSource(rand.Reader)
	e.module, err = rt.Instantiate(ctx, compiled, moduleConfig)
	if err != nil {
		_ = rt.Close(ctx)
		return nil, fmt.Errorf("wallet: instantiate: %w", err)
	}
	e.scratchSize, err = e.call(ctx, "shim_scratch_len")
	if err != nil {
		_ = rt.Close(ctx)
		return nil, err
	}
	if e.scratchSize < 4 {
		_ = rt.Close(ctx)
		return nil, errors.New("wallet: invalid engine scratch buffer size")
	}
	if err := e.callJSON(ctx, "shim_init", nil, nil); err != nil {
		_ = rt.Close(ctx)
		return nil, err
	}
	return e, nil
}
