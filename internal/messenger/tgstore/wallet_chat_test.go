// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/tg"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/wasmmodule"
)

func TestChatWalletUsesBoundRecipientAndTelegramRPC(t *testing.T) {
	t.Setenv(wasmmodule.GramWallet.Env, "")
	s := testStore(t)
	user := &tg.InputUser{UserID: 8, AccessHash: 10}
	address := func(digit string) string { return model.WalletMainnetAddress("0:" + strings.Repeat(digit, 64)) }
	recipient, own := address("1"), address("2")
	signed := []byte{0xb5, 0xee, 0x9c, 0x72, 0x00}
	relayed := []byte{0xb5, 0xee, 0x9c, 0x72, 0x01}
	calls := 0
	api := composerAPI(func(in bin.Encoder) (bin.Encoder, error) {
		switch req := in.(type) {
		case *tg.UsersGetFullUserRequest:
			full := tg.UserFull{ID: user.UserID}
			full.SetWalletCard(tg.WalletCard{Address: address("3"), Balance: 900_000_000})
			return &tg.UsersUserFull{FullUser: full}, nil
		case *tg.WalletGetUserAddressesRequest:
			if len(req.ID) != 1 || *req.ID[0].(*tg.InputUser) != *user || !req.Force {
				t.Fatal("recipient lookup was not bound to the peer")
			}
			bound := tg.WalletUserAddress{Address: recipient}
			bound.SetUserID(user.UserID)
			return &tg.WalletUserAddresses{Addresses: []tg.WalletUserAddress{bound}}, nil
		case *tg.WalletGetStateRequest:
			return &tg.WalletState{Address: own, Balance: 1_000_000_000, PublicKey: make([]byte, 32),
				BackupEnabled: true, CanExportPhrase: true}, nil
		case *tg.WalletSendTransferRequest:
			calls++
			chatUser, isChatUser := req.UserID.(*tg.InputUser)
			_, isAddressOnly := req.UserID.(*tg.InputUserEmpty)
			if (req.RandomID == 84 && (!isChatUser || *chatUser != *user)) ||
				(req.RandomID >= 85 && !isAddressOnly) || !bytes.Equal(req.DataNormal, signed) {
				t.Fatal("invalid wallet.sendTransfer request")
			}
			data, paired := req.GetDataGasless()
			if req.RandomID == 84 && paired || req.RandomID >= 85 && (!paired || !bytes.Equal(data, relayed)) {
				t.Fatal("wallet.sendTransfer did not carry the reviewed delivery forms")
			}
			return &tg.Updates{Updates: []tg.UpdateClass{&tg.UpdateSentWalletTransaction{
				MsgHash: strings.Repeat("c", 64), Gasless: req.RandomID == 85,
			}}}, nil
		default:
			t.Fatalf("unexpected RPC %T", in)
			return nil, nil
		}
	})
	s.history.api = api
	s.history.peers[user.UserID] = peerRecord{ID: user.UserID, Hash: user.AccessHash, Kind: "user"}
	s.money.api, s.money.session = api, t.Context()
	if !s.WalletChatAvailable(user.UserID) {
		t.Fatal("a private chat must offer transfers with the default module")
	}
	target, _, err := s.walletChatTarget(t.Context(), api, peerRecord{ID: user.UserID, Hash: user.AccessHash, Kind: "user"})
	if err != nil || target.Recipient != recipient || target.Sender != own || calls != 0 {
		t.Fatalf("unexpected transfer target: %+v, %v", target, err)
	}
	if sponsored, err := s.submitChatWalletTransfer(context.Background(), api, user, 84, signed, nil); err != nil || sponsored || calls != 1 {
		t.Fatalf("Telegram submission: %v, %d calls", err, calls)
	}
	target, _, err = s.walletTransferTarget(t.Context(), api, peerRecord{}, recipient)
	if err != nil || target.Recipient != recipient || target.Sender != own || target.ChatID != 0 {
		t.Fatalf("unexpected address target: %+v, %v", target, err)
	}
	if _, _, err := s.walletTransferTarget(t.Context(), api, peerRecord{}, own); !errors.Is(err, model.ErrWalletAddressRecipient) {
		t.Fatalf("accepted own address as destination: %v", err)
	}
	quote, err := s.WalletQuoteAddressTransfer(t.Context(), recipient, 1)
	if !errors.Is(err, model.ErrWalletMinimumTransfer) || quote.Target.Minimum == 0 || calls != 1 {
		t.Fatalf("address quote below the minimum: %+v, %v, %d sends", quote, err, calls)
	}
	if sponsored, err := s.submitChatWalletTransfer(t.Context(), api, &tg.InputUserEmpty{}, 85, signed, relayed); err != nil || !sponsored || calls != 2 {
		t.Fatalf("Telegram gasless address submission: sponsored %t, %v, %d calls", sponsored, err, calls)
	}
	if sponsored, err := s.submitChatWalletTransfer(t.Context(), api, &tg.InputUserEmpty{}, 86, signed, relayed); err != nil || sponsored || calls != 3 {
		t.Fatalf("Telegram ordinary fallback: sponsored %t, %v, %d calls", sponsored, err, calls)
	}
}
