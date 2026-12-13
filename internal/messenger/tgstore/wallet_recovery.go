// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/gotd/td/telegram/auth"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"
	"golang.org/x/sync/errgroup"

	"komarugram/internal/crash"
	"komarugram/internal/diagnostics"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/wallet"
)

var _ model.WalletRecovery = (*Store)(nil)

func (w *walletSection) cancelRecovery() {
	w.account.RecoveryRevision++
	if w.recoveryCancel != nil {
		w.recoveryCancel()
		w.recoveryCancel = nil
	}
}

func (s *Store) WalletRecoveryPhrase(ctx context.Context, revision uint64, password []byte) (_ []byte, err error) {
	home := s.Me().DC
	c := s.history
	w := &s.money
	c.mu.Lock()
	if c.closing || w.api == nil || w.session.Err() != nil || w.recoveryCancel != nil ||
		!w.account.RecoveryAvailable || w.account.RecoveryRevision != revision {
		c.mu.Unlock()
		return nil, model.ErrWalletPhraseUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	stop := context.AfterFunc(w.session, cancel)
	w.recoveryCancel = cancel
	api, pool := w.api, c.pool
	address, key := w.account.Address, w.recoveryKey
	trace := walletRecoveryTrace{recorder: diagnostics.Current(), account: c.account}
	c.wg.Add(1)
	c.mu.Unlock()
	defer func() {
		var failure *model.WalletPhraseFailure
		if errors.As(err, &failure) {
			trace.event(string(failure.Stage)+".failed", failure.DC, failure.Detail, failure.Bytes)
		}
		stop()
		cancel()
		c.mu.Lock()
		if w.account.RecoveryRevision == revision {
			w.recoveryCancel = nil
		}
		c.mu.Unlock()
		c.wg.Done()
	}()

	parts, err := walletExportPhrase(ctx, api, password)
	if err != nil {
		if errors.Is(err, model.ErrWalletPhrasePassword) || errors.Is(err, model.ErrWalletPhrasePasswordInvalid) {
			trace.event("export.password", home, "proof required", 0)
		}
		return nil, err
	}
	if parts != nil {
		trace.event("export", home, "holders", len(parts.DCs))
	}
	phrase, err := walletReadPhraseParts(ctx, parts, func(dc int) *tg.Client {
		// Android uses the normal DC route for holder requests. Reuse
		// the account's main connection when a holder is its home DC.
		if dc == home {
			return api
		}
		if pool == nil {
			return nil
		}
		return pool.Client(ctx, dc)
	}, trace)
	if err != nil {
		return nil, err
	}
	// walletAddress returns a non-bounceable address. A leading 0
	// encodes its testnet flag in that form.
	derived, signing, err := wallet.RecoveryIdentity(ctx, phrase, strings.HasPrefix(address, "0"))
	derived, _ = model.WalletAddressForms(derived)
	if err != nil {
		clear(phrase)
		return nil, walletPhraseFailure(model.WalletPhraseVerify, 0, 0, walletRecoveryCode(err))
	}
	if ctx.Err() != nil || derived != address || !bytes.Equal(signing, key[:]) {
		clear(phrase)
		detail := "IDENTITY_MISMATCH"
		if ctx.Err() != nil {
			detail = diagnostics.ErrorClass(ctx.Err())
		}
		return nil, walletPhraseFailure(model.WalletPhraseVerify, 0, 0, detail)
	}
	trace.event("verify", 0, "ok", 0)
	return phrase, nil
}

func walletPhraseFailure(stage model.WalletPhraseStage, dc, size int, detail string) *model.WalletPhraseFailure {
	return &model.WalletPhraseFailure{Stage: stage, DC: dc, Bytes: size, Detail: detail}
}

func walletRecoveryCode(err error) string {
	var problem wallet.RecoveryProblem
	if errors.As(err, &problem) {
		return string(problem)
	}
	return diagnostics.ErrorClass(err)
}

type walletRecoveryTrace struct {
	recorder *diagnostics.Recorder
	account  string
}

func (t walletRecoveryTrace) event(stage string, dc int, detail string, count int) {
	if t.recorder == nil {
		return
	}
	if dc > 0 {
		detail = fmt.Sprintf("DC %d · %s", dc, detail)
	}
	t.recorder.Event(t.recorder.Scope(t.account), "wallet.recovery."+stage, detail, 0, count)
}

func walletExportPhrase(ctx context.Context, api *tg.Client, password []byte) (*tg.WalletSecretPhraseParts, error) {
	req := &tg.WalletExportSecretPhraseRequest{}
	var parts *tg.WalletSecretPhraseParts
	var err error
	for attempt := 0; attempt < 2; attempt++ {
		if len(password) != 0 {
			settings, e := api.AccountGetPassword(ctx)
			if e != nil {
				return nil, walletPhraseFailure(model.WalletPhraseExport, 0, 0, diagnostics.ErrorClass(e))
			}
			proof, e := auth.PasswordHashFor(password)(ctx, settings)
			if e != nil {
				return nil, walletPhraseFailure(model.WalletPhraseExport, 0, 0, "SRP_PARAMETERS")
			}
			req.SetPassword(proof)
		}
		parts, err = api.WalletExportSecretPhrase(ctx, req)
		if len(password) == 0 || !tgerr.Is(err, "SRP_ID_INVALID") {
			break
		}
	}
	switch {
	case err == nil:
		return parts, nil
	case tgerr.Is(err, "PASSWORD_MISSING") || len(password) == 0 && tgerr.Is(err, "PASSWORD_TOO_FRESH", "SESSION_TOO_FRESH"):
		return nil, model.ErrWalletPhrasePassword
	case tgerr.Is(err, "PASSWORD_HASH_INVALID"):
		return nil, model.ErrWalletPhrasePasswordInvalid
	default:
		return nil, walletPhraseFailure(model.WalletPhraseExport, 0, 0, diagnostics.ErrorClass(err))
	}
}

func walletReadPhraseParts(ctx context.Context, parts *tg.WalletSecretPhraseParts, client func(int) *tg.Client, trace walletRecoveryTrace) ([]byte, error) {
	if parts == nil || parts.Token == "" || len(parts.DCs) == 0 {
		return nil, walletPhraseFailure(model.WalletPhraseHolders, 0, 0, "EMPTY_HOLDER_LIST")
	}
	seen := make(map[int]bool)
	for _, dc := range parts.DCs {
		if dc <= 0 || dc >= 10_000 || seen[dc] {
			return nil, walletPhraseFailure(model.WalletPhraseHolders, dc, 0, "INVALID_HOLDER_LIST")
		}
		seen[dc] = true
	}
	shares, err := wallet.NewRecoveryShares()
	if err != nil {
		return nil, walletPhraseFailure(model.WalletPhraseDecrypt, 0, 0, "LOCAL_KEY")
	}
	defer shares.Clear()
	type holderReply struct {
		data []byte
		err  *model.WalletPhraseFailure
	}
	replies := make([]holderReply, len(parts.DCs))
	var group errgroup.Group
	group.SetLimit(4)
	for i, dc := range parts.DCs {
		group.Go(func() error {
			defer crash.Recover("wallet backup holder", func(p *crash.Panic) {
				replies[i].err = walletPhraseFailure(model.WalletPhraseFetch, dc, 0, "HOLDER_REQUEST")
			})
			api := client(dc)
			if api == nil {
				replies[i].err = walletPhraseFailure(model.WalletPhraseFetch, dc, 0, "HOLDER_CONNECTION")
				return nil
			}
			part, err := api.WalletFetchEncryptedSecretPhrasePart(ctx, &tg.WalletFetchEncryptedSecretPhrasePartRequest{
				Token: parts.Token, PublicKey: shares.PublicKey(),
			})
			if err != nil {
				replies[i].err = walletPhraseFailure(model.WalletPhraseFetch, dc, 0, diagnostics.ErrorClass(err))
				return nil
			}
			if part == nil {
				replies[i].err = walletPhraseFailure(model.WalletPhraseFetch, dc, 0, "EMPTY_HOLDER_REPLY")
				return nil
			}
			replies[i].data = part.Data
			trace.event("fetch", dc, "encrypted bytes", len(part.Data))
			return nil
		})
	}
	_ = group.Wait()
	var failed *model.WalletPhraseFailure
	holders := make([]model.WalletPhraseHolderResult, 0, len(replies))
	for i, reply := range replies {
		dc := parts.DCs[i]
		result := model.WalletPhraseHolderResult{DC: dc, Bytes: len(reply.data), Detail: "OK"}
		failure := reply.err
		if failure == nil {
			if err := shares.Add(reply.data); err != nil {
				failure = walletPhraseFailure(model.WalletPhraseDecrypt, dc, len(reply.data), walletRecoveryCode(err))
			}
		}
		if failure == nil {
			trace.event("decrypt", dc, "OK", result.Bytes)
		} else {
			result.Stage, result.Detail = failure.Stage, failure.Detail
			trace.event(string(failure.Stage)+".holder_failed", dc, result.Detail, result.Bytes)
			if failed == nil {
				failed = failure
			}
		}
		holders = append(holders, result)
	}
	if failed != nil {
		failed.Holders = holders
		return nil, failed
	}
	phrase, err := shares.Phrase()
	if err != nil {
		failure := walletPhraseFailure(model.WalletPhraseCombine, 0, 0, walletRecoveryCode(err))
		failure.Holders = holders
		return nil, failure
	}
	return phrase, nil
}
