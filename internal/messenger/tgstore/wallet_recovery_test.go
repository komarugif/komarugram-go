// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"errors"
	"strings"
	"testing"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"

	"komarugram/internal/diagnostics"
	"komarugram/internal/messenger/model"
)

func TestWalletRecoveryRequestsPassword(t *testing.T) {
	for _, response := range []string{"PASSWORD_MISSING", "PASSWORD_TOO_FRESH_60", "SESSION_TOO_FRESH_60"} {
		api := composerAPI(func(in bin.Encoder) (bin.Encoder, error) {
			req, ok := in.(*tg.WalletExportSecretPhraseRequest)
			if !ok {
				t.Fatalf("unexpected recovery request: %T", in)
			}
			if _, supplied := req.GetPassword(); supplied {
				t.Fatal("the first request supplied a password proof")
			}
			return nil, tgerr.New(400, response)
		})
		if _, err := walletExportPhrase(t.Context(), api, nil); !errors.Is(err, model.ErrWalletPhrasePassword) {
			t.Fatalf("export error for %s = %v", response, err)
		}
	}
}

func TestWalletRecoveryRejectsDuplicateHolders(t *testing.T) {
	_, err := walletReadPhraseParts(t.Context(), &tg.WalletSecretPhraseParts{Token: "fixture", DCs: []int{2, 2}}, func(int) *tg.Client {
		t.Fatal("requested a share from an invalid holder list")
		return nil
	}, walletRecoveryTrace{})
	if err == nil {
		t.Fatal("accepted duplicate holders")
	}
}

func TestWalletRecoveryFetchesAllHoldersBeforeOpening(t *testing.T) {
	record := diagnostics.Enable()
	t.Cleanup(record.Close)
	const token = "test-token-to-omit"
	called := make(chan int, 3)
	parts := &tg.WalletSecretPhraseParts{Token: token, DCs: []int{1, 2, 3}}
	_, err := walletReadPhraseParts(t.Context(), parts, func(dc int) *tg.Client {
		return composerAPI(func(in bin.Encoder) (bin.Encoder, error) {
			request, ok := in.(*tg.WalletFetchEncryptedSecretPhrasePartRequest)
			if !ok || request.Token != token || len(request.PublicKey) != 32 {
				t.Error("holder did not receive an export token and temporary key")
				return nil, errors.New("invalid request")
			}
			called <- dc
			return &tg.WalletEncryptedSecretPhrasePart{Data: []byte("truncated envelope")}, nil
		})
	}, walletRecoveryTrace{recorder: record})
	if len(called) != len(parts.DCs) {
		t.Fatal("the first unusable part blocked the remaining holder requests")
	}
	var failure *model.WalletPhraseFailure
	if !errors.As(err, &failure) || failure.Stage != model.WalletPhraseDecrypt ||
		failure.DC != 1 || failure.Bytes != len("truncated envelope") || failure.Detail != "ENVELOPE_SIZE" {
		t.Fatalf("holder failure = %+v", failure)
	}
	if len(failure.Holders) != len(parts.DCs) {
		t.Fatal("the dialog did not receive all holder outcomes")
	}
	for i, holder := range failure.Holders {
		if holder.DC != parts.DCs[i] || holder.Detail != "ENVELOPE_SIZE" {
			t.Fatalf("holder %d result = %+v", i, holder)
		}
	}
	if events := record.Snapshot().Events; len(events) != 6 {
		t.Fatal("the profiler did not record each holder's reply and authentication result")
	} else {
		for _, event := range events {
			if (event.Name != "wallet.recovery.fetch" && event.Name != "wallet.recovery.decrypt.holder_failed") ||
				strings.Contains(event.Detail, token) || strings.Contains(event.Detail, "truncated envelope") {
				t.Fatal("invalid recovery diagnostic")
			}
		}
	}
}
