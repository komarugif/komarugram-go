// SPDX-License-Identifier: Unlicense OR MIT

package wallet

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
	"github.com/tetratelabs/wazero/imports/wasi_snapshot_preview1"

	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/wasmmodule"
	"komarugram/pkg/sandbox"
)

// Engine is the wallet engine module running in the project's sandbox:
// one instance per account, with that account's host. The engine's
// operations are blocking, and its host callbacks are called within
// them; start them on a goroutine of their own and show what they
// answer when it arrives.
type Engine struct {
	runtime     *sandbox.Runtime
	module      api.Module
	host        Host
	scratchSize int
	network     string
	address     string
}

var errScratchTooLarge = errors.New("wallet: response exceeds the engine's scratch buffer")

// NewEngine loads the wallet engine module under limits and hands the
// engine the host's implementations. The module is fetched the first
// time it is needed, as the decoders are.
func NewEngine(ctx context.Context, host Host) (*Engine, error) {
	return newEngine(ctx, host, wasmmodule.GramWallet)
}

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

// Close tears the engine's sandbox down.
func (e *Engine) Close(ctx context.Context) error {
	return e.runtime.Close(ctx)
}

// call runs one exported engine function and answers its status: 0 is
// success, 1 an error (with a diagnostic in the scratch buffer), 2 the
// module not initialized.
func (e *Engine) call(ctx context.Context, name string, args ...uint64) (int, error) {
	fn := e.module.ExportedFunction(name)
	if fn == nil {
		return 0, fmt.Errorf("wallet: missing engine export %s", name)
	}
	results, err := fn.Call(ctx, args...)
	if err != nil {
		return 0, fmt.Errorf("wallet: %s: %w", name, err)
	}
	if len(results) != 1 {
		return 0, fmt.Errorf("wallet: unexpected engine result from %s", name)
	}
	return int(uint32(results[0])), nil
}

// callJSON runs one exported engine function that answers JSON in the
// scratch buffer.
func (e *Engine) callJSON(ctx context.Context, name string, input []byte, into any) error {
	var args []uint64
	if input != nil {
		ptr, length, err := e.writeInput(input)
		if err != nil {
			return err
		}
		args = []uint64{ptr, length}
	}
	code, err := e.call(ctx, name, args...)
	if err != nil {
		return err
	}
	if code != 0 {
		return fmt.Errorf("wallet: %s: %s", name, e.diagnostic())
	}
	if into == nil {
		return nil
	}
	return json.Unmarshal(e.result(), into)
}

// writeInput writes bytes into the module's input buffer and answers
// where they are.
func (e *Engine) writeInput(input []byte) (uint64, uint64, error) {
	results, err := e.module.ExportedFunction("shim_alloc").Call(context.Background(), uint64(len(input)))
	if err != nil || len(results) == 0 || results[0] == 0 {
		return 0, 0, fmt.Errorf("wallet: alloc: %w", err)
	}
	ptr := uint32(results[0])
	if !e.module.Memory().Write(ptr, input) {
		return 0, 0, errors.New("wallet: alloc: out of memory")
	}
	return results[0], uint64(len(input)), nil
}

// writeScratch writes the host's answer into the module's scratch
// buffer: [u32 length][bytes].
func (e *Engine) writeScratch(data []byte) error {
	if len(data) > e.scratchSize-4 {
		return errScratchTooLarge
	}
	ptr, err := e.scratch()
	if err != nil {
		return err
	}
	header := make([]byte, 4, 4+len(data))
	binary.LittleEndian.PutUint32(header, uint32(len(data)))
	if !e.module.Memory().Write(ptr, append(header, data...)) {
		return errors.New("wallet: scratch write out of memory")
	}
	return nil
}

// scratch answers the scratch buffer's address.
func (e *Engine) scratch() (uint32, error) {
	results, err := e.module.ExportedFunction("shim_scratch_ptr").Call(context.Background())
	if err != nil || len(results) == 0 {
		return 0, fmt.Errorf("wallet: scratch: %w", err)
	}
	return uint32(results[0]), nil
}

// result reads what the module last wrote into the scratch buffer.
func (e *Engine) result() []byte {
	ptr, err := e.scratch()
	if err != nil {
		return nil
	}
	header, ok := e.module.Memory().Read(ptr, 4)
	if !ok {
		return nil
	}
	length := binary.LittleEndian.Uint32(header)
	if uint64(length) > uint64(e.scratchSize-4) {
		return nil
	}
	body, _ := e.module.Memory().Read(ptr+4, length)
	// wazero's Read answers a view into the module's memory, not a copy:
	// the answer has to be taken out of it before the buffer is wiped, or
	// the wipe takes the answer with it.
	answer := make([]byte, len(body))
	copy(answer, body)
	// The buffer has carried the host's answers — a secret among them —
	// and what the module answered with; now that the answer is read,
	// neither is to sit in it until the next call overwrites them.
	_ = e.module.Memory().Write(ptr, make([]byte, e.scratchSize))
	return answer
}

// diagnostic reads the module's last error message.
func (e *Engine) diagnostic() string {
	return string(e.result())
}

func (e *Engine) string(ptr, length uint32) string {
	body, _ := e.module.Memory().Read(ptr, length)
	return string(body)
}

// ---------------------------------------------------------------------------
// The host imports
// ---------------------------------------------------------------------------

func (e *Engine) onHTTP(ctx context.Context, mod api.Module, stack []uint64) {
	post, urlPtr, urlLen, bodyPtr, bodyLen := uint32(stack[0]), uint32(stack[1]), uint32(stack[2]), uint32(stack[3]), uint32(stack[4])
	var body []byte
	if bodyLen > 0 {
		body, _ = mod.Memory().Read(bodyPtr, bodyLen)
	}
	answer, err := e.host.Provider.Perform(ctx, Request{
		Post:    post != 0,
		URL:     e.string(urlPtr, urlLen),
		Body:    body,
		Timeout: time.Duration(uint32(stack[5])) * time.Millisecond,
	})
	var kind HostErrorKind
	var diagnostic string
	switch failure := err.(type) {
	case nil:
		if writeErr := e.writeScratch(answer); writeErr != nil {
			kind, diagnostic = Other, writeErr.Error()
			if errors.Is(writeErr, errScratchTooLarge) {
				kind = ResponseTooLarge
			}
		}
	case *HostError:
		kind, diagnostic = failure.Kind, failure.Diagnostic
	default:
		kind, diagnostic = Other, err.Error()
	}
	if kind != 0 {
		_ = e.writeScratch([]byte(diagnostic))
		stack[0] = uint64(kind)
		return
	}
	stack[0] = 0
}

func (e *Engine) onSecretRead(ctx context.Context, mod api.Module, stack []uint64) {
	reason, promptPtr, promptLen, refPtr, refLen := Reason(uint32(stack[0])), uint32(stack[1]), uint32(stack[2]), uint32(stack[3]), uint32(stack[4])
	secret, err := e.host.Secrets.Read(reason, e.string(promptPtr, promptLen), e.string(refPtr, refLen))
	if err != nil {
		stack[0] = uint64(secretErrorKind(err))
		_ = e.writeScratch([]byte(err.Error()))
		return
	}
	if err := e.writeScratch(secret); err != nil {
		stack[0] = 6 // Other, in the ABI's protected-secret code space.
		_ = e.writeScratch([]byte(err.Error()))
		return
	}
	stack[0] = 0
}

func (e *Engine) onSecretStore(ctx context.Context, mod api.Module, stack []uint64) {
	refPtr, refLen, dataPtr, dataLen, presence := uint32(stack[0]), uint32(stack[1]), uint32(stack[2]), uint32(stack[3]), stack[4]
	data, _ := mod.Memory().Read(dataPtr, dataLen)
	if err := e.host.Secrets.Store(e.string(refPtr, refLen), data, presence != 0); err != nil {
		stack[0] = uint64(secretErrorKind(err))
		_ = e.writeScratch([]byte(err.Error()))
		return
	}
	stack[0] = 0
}

func (e *Engine) onSecretDelete(ctx context.Context, mod api.Module, stack []uint64) {
	refPtr, refLen := uint32(stack[0]), uint32(stack[1])
	if err := e.host.Secrets.Delete(e.string(refPtr, refLen)); err != nil {
		stack[0] = uint64(secretErrorKind(err))
		_ = e.writeScratch([]byte(err.Error()))
		return
	}
	stack[0] = 0
}

// secretErrorKind maps what a SecretStore answers onto the ABI's
// protected-secret error codes.
func secretErrorKind(err error) HostErrorKind {
	if errors.Is(err, ErrNoSecret) {
		return NotFoundSecret
	}
	// The client's authentication and cancellation answer as their own
	// kinds; everything else the engine sees as an unavailable store.
	// The subclassification grows with the security work.
	return Other
}

// The Rust ABI encodes Vec<u8> as a JSON array, whereas encoding/json
// writes []byte as a base64 string.
type journalWireRecord struct {
	Version uint64   `json:"version"`
	Payload []uint16 `json:"payload"`
}

func journalRecordToWire(record JournalRecord) journalWireRecord {
	payload := make([]uint16, len(record.Payload))
	for i, b := range record.Payload {
		payload[i] = uint16(b)
	}
	return journalWireRecord{Version: record.Version, Payload: payload}
}

func (e *Engine) onJournalLoad(ctx context.Context, mod api.Module, stack []uint64) {
	recordIDPtr, recordIDLen, slotPtr, slotLen := uint32(stack[0]), uint32(stack[1]), uint32(stack[2]), uint32(stack[3])
	record, ok, err := e.host.Journal.Load(e.string(recordIDPtr, recordIDLen), e.string(slotPtr, slotLen))
	switch {
	case err != nil:
		stack[0] = 2 // Unavailable, in the ABI's journal code space.
		_ = e.writeScratch([]byte("wallet journal load failed"))
		return
	case !ok:
		stack[0] = 1 // absent
		return
	}
	body, err := json.Marshal(journalRecordToWire(record))
	if err == nil {
		err = e.writeScratch(body)
	}
	if err != nil {
		stack[0] = 2
		_ = e.writeScratch([]byte("wallet journal record exceeds the ABI buffer"))
		return
	}
	stack[0] = 0
}

func (e *Engine) onJournalCompareExchange(ctx context.Context, mod api.Module, stack []uint64) {
	mutationPtr, mutationLen := uint32(stack[0]), uint32(stack[1])
	var mutation struct {
		Key struct {
			RecordID string `json:"recordId"`
			Slot     string `json:"slot"`
		} `json:"key"`
		ExpectedVersion *uint64 `json:"expectedVersion"`
		Replacement     struct {
			Version uint64 `json:"version"`
			Payload []byte `json:"payload"`
		} `json:"replacement"`
	}
	if err := json.Unmarshal([]byte(e.string(mutationPtr, mutationLen)), &mutation); err != nil {
		stack[0] = 3 // CorruptData.
		_ = e.writeScratch([]byte("wallet journal mutation has invalid JSON"))
		return
	}
	result, err := e.host.Journal.CompareExchange(JournalMutation{
		RecordID:        mutation.Key.RecordID,
		Slot:            mutation.Key.Slot,
		ExpectedVersion: mutation.ExpectedVersion,
		Replacement:     JournalRecord{Version: mutation.Replacement.Version, Payload: mutation.Replacement.Payload},
	})
	if err != nil {
		stack[0] = 2
		_ = e.writeScratch([]byte("wallet journal update failed"))
		return
	}
	answer := map[string]any{"applied": result.Applied, "current": nil}
	if result.Current != nil {
		answer["current"] = journalRecordToWire(*result.Current)
	}
	body, err := json.Marshal(answer)
	if err == nil {
		err = e.writeScratch(body)
	}
	if err != nil {
		stack[0] = 2
		_ = e.writeScratch([]byte("wallet journal result exceeds the ABI buffer"))
		return
	}
	stack[0] = 0
}

// ---------------------------------------------------------------------------
// The engine's operations
// ---------------------------------------------------------------------------

// descriptor is the wallet as the engine names it: what the client keeps
// in its own storage once a wallet exists.
type descriptor struct {
	RecordID  string          `json:"recordId"`
	Address   string          `json:"address"`
	PublicKey json.RawMessage `json:"publicKey"`
	Network   string          `json:"network"`
	SecretRef struct {
		Value string `json:"value"`
	} `json:"secretRef"`
}

// CreateWallet generates a wallet in the engine's testnet — the network
// parameter comes with the module's next version — and answers the
// descriptor to keep and the recovery phrase to show once.
func (e *Engine) CreateWallet(ctx context.Context, recordID string) (kept []byte, phrase string, err error) {
	if err := e.initLifecycle(ctx); err != nil {
		return nil, "", err
	}
	ptr, length, err := e.writeInput([]byte(recordID))
	if err != nil {
		return nil, "", err
	}
	code, err := e.call(ctx, "shim_create_wallet", ptr, length)
	if err != nil {
		return nil, "", err
	}
	if code != 0 {
		return nil, "", fmt.Errorf("wallet: create: %s", e.diagnostic())
	}
	var created struct {
		Descriptor descriptor `json:"descriptor"`
		Phrase     struct {
			Phrase string `json:"phrase"`
		} `json:"recoveryPhrase"`
	}
	if err := json.Unmarshal(e.result(), &created); err != nil {
		return nil, "", err
	}
	kept, err = json.Marshal(created.Descriptor)
	return kept, created.Phrase.Phrase, err
}

func (e *Engine) initLifecycle(ctx context.Context) error {
	return e.callJSON(ctx, "shim_lifecycle_new", nil, nil)
}

// Refresh asks the provider for the account and the activity, through
// the host's provider.
func (e *Engine) Refresh(ctx context.Context) error {
	return e.callJSON(ctx, "shim_client_refresh", nil, nil)
}

// snapshot is the engine's WalletSnapshot as it crosses the ABI.
type snapshot struct {
	Revision uint64 `json:"revision"`
	RecordID string `json:"recordId"`
	Address  string `json:"address"`
	Account  *struct {
		BalanceNanograms string `json:"balanceNanograms"`
		Status           string `json:"status"`
		SyncUtime        uint64 `json:"syncUtime"`
	} `json:"account"`
	AccountResource phase `json:"accountResource"`
	Activity        struct {
		Items    []activityItem `json:"items"`
		Resource phase          `json:"resource"`
	} `json:"activity"`
	Nfts struct {
		Items    []nftItem `json:"items"`
		Resource phase     `json:"resource"`
	} `json:"nfts"`
}

// phase is one resource's load state.
type phase struct {
	Phase string `json:"phase"`
}

// activityItem is one row of the engine's activity list.
type activityItem struct {
	ID                      string          `json:"id"`
	TransactionHash         string          `json:"transactionHash"`
	Timestamp               uint64          `json:"timestamp"`
	Direction               string          `json:"direction"`
	AmountNanograms         string          `json:"amountNanograms"`
	TransactionFeeNanograms string          `json:"transactionFeeNanograms"`
	Status                  string          `json:"status"`
	Comment                 *string         `json:"comment"`
	EncryptedComment        json.RawMessage `json:"encryptedComment"`
	Counterparty            *string         `json:"counterparty"`
}

// nftItem is one collectible the engine knows.
type nftItem struct {
	Address           string  `json:"address"`
	CollectionAddress *string `json:"collectionAddress"`
	Index             string  `json:"index"`
	Name              *string `json:"name"`
	Description       *string `json:"description"`
}

// Section reads the engine's snapshot as the Money section does. The
// refresh is what fills it; the phases tell what is still loading.
func (e *Engine) Section(ctx context.Context) (model.WalletAccount, []model.WalletTransaction, []model.WalletCollectible, error) {
	var snap snapshot
	if err := e.callJSON(ctx, "shim_client_snapshot", nil, &snap); err != nil {
		return model.WalletAccount{}, nil, nil, err
	}
	account := model.WalletAccount{
		Address:      snap.Address,
		Account:      phaseOf(snap.AccountResource.Phase),
		Activity:     phaseOf(snap.Activity.Resource.Phase),
		Collectibles: phaseOf(snap.Nfts.Resource.Phase),
		Status:       model.WalletUnknown,
	}
	if snap.Account != nil {
		account.Balance = snap.Account.BalanceNanograms
		switch snap.Account.Status {
		case "active":
			account.Status = model.WalletActive
		case "uninitialized", "uninit":
			account.Status = model.WalletUninit
		case "nonexistent", "nonexist":
			account.Status = model.WalletNonexistent
		case "frozen":
			account.Status = model.WalletFrozen
		}
	}
	transactions := make([]model.WalletTransaction, len(snap.Activity.Items))
	for i, item := range snap.Activity.Items {
		transactions[i] = modelTransaction(item)
	}
	collectibles := make([]model.WalletCollectible, len(snap.Nfts.Items))
	for i, item := range snap.Nfts.Items {
		collectibles[i] = model.WalletCollectible{
			Address:           item.Address,
			CollectionAddress: deref(item.CollectionAddress),
			Index:             item.Index,
			Name:              deref(item.Name),
			Description:       deref(item.Description),
		}
	}
	return account, transactions, collectibles, nil
}

// OpenClient opens the engine's client on a kept descriptor.
func (e *Engine) OpenClient(ctx context.Context, kept []byte) error {
	var config struct {
		RecordID  string          `json:"recordId"`
		Address   string          `json:"address"`
		PublicKey json.RawMessage `json:"publicKey"`
		SecretRef struct {
			Value string `json:"value"`
		} `json:"secretRef"`
		Network             string `json:"network"`
		SendValiditySeconds uint64 `json:"sendValiditySeconds"`
	}
	if err := json.Unmarshal(kept, &config); err != nil {
		return err
	}
	if config.Network != "mainnet" && config.Network != "testnet" {
		return errors.New("wallet: unknown wallet network")
	}
	clientConfig := map[string]any{
		"recordId":            config.RecordID,
		"address":             config.Address,
		"publicKey":           config.PublicKey,
		"localSecretRef":      map[string]string{"value": config.SecretRef.Value},
		"network":             config.Network,
		"sendValiditySeconds": 120,
		"providers": map[string]any{
			"toncenterBaseUrl": "https://" + map[bool]string{true: "", false: "testnet."}[config.Network == "mainnet"] + "toncenter.com",
			"requestTimeoutMs": 10000,
		},
	}
	body, err := json.Marshal(clientConfig)
	if err != nil {
		return err
	}
	if err := e.callJSON(ctx, "shim_client_open", body, nil); err != nil {
		return err
	}
	e.network, e.address = config.Network, config.Address
	return nil
}

// Shutdown stops the engine's client; safe to call more than once.
func (e *Engine) Shutdown(ctx context.Context) error {
	err := e.callJSON(ctx, "shim_client_shutdown", nil, nil)
	if err == nil {
		e.network = ""
	}
	return err
}

func phaseOf(phase string) model.WalletPhase {
	switch phase {
	case "loading":
		return model.WalletLoading
	case "ready":
		return model.WalletReady
	case "failed":
		return model.WalletFailed
	default:
		return model.WalletIdle
	}
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// modelTransaction maps one activity row into what the section shows.
// The engine's encrypted comment is a BOC the engine decrypts with the
// signing key: until that work lands, the row shows the flag.
func modelTransaction(item activityItem) model.WalletTransaction {
	transaction := model.WalletTransaction{
		ID:     item.ID,
		TxHash: model.WalletTransactionHash(item.TransactionHash),
		Date:   time.Unix(int64(item.Timestamp), 0),
		Amount: item.AmountNanograms,
		Fee:    item.TransactionFeeNanograms,
		Peer:   model.WalletPeer{Address: deref(item.Counterparty)},
	}
	if item.Direction == "received" {
		transaction.Incoming = true
	}
	if item.Status == "failed" || item.Status == "bounced" {
		transaction.Failed = true
	}
	if item.Comment != nil {
		transaction.Comment = *item.Comment
	} else if len(item.EncryptedComment) > 0 && string(item.EncryptedComment) != "null" {
		transaction.CommentEncrypted = true
	}
	return transaction
}
