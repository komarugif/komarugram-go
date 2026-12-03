// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/tg"
	"komarugram/internal/messenger/model"
)

func TestChatWalletUsesBoundRecipientAndTelegramRPC(t *testing.T) {
	s := testStore(t)
	user := &tg.InputUser{UserID: 8, AccessHash: 10}
	address := func(digit string) string { return model.WalletMainnetAddress("0:" + strings.Repeat(digit, 64)) }
	recipient, own := address("1"), address("2")
	signed := []byte{0xb5, 0xee, 0x9c, 0x72, 0x00}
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
			if *req.UserID.(*tg.InputUser) != *user || req.RandomID != 84 || !bytes.Equal(req.DataNormal, signed) || len(req.DataGasless) != 0 {
				t.Fatal("invalid wallet.sendTransfer request")
			}
			return &tg.Updates{Updates: []tg.UpdateClass{&tg.UpdateSentWalletTransaction{MsgHash: strings.Repeat("c", 64)}}}, nil
		default:
			t.Fatalf("unexpected RPC %T", in)
			return nil, nil
		}
	})
	target, _, err := s.walletChatTarget(t.Context(), api, peerRecord{ID: user.UserID, Hash: user.AccessHash, Kind: "user"})
	if err != nil || target.Recipient != recipient || target.Sender != own || calls != 0 {
		t.Fatalf("unexpected transfer target: %+v, %v", target, err)
	}
	if err := s.submitChatWalletTransfer(context.Background(), api, user, 84, signed); err != nil || calls != 1 {
		t.Fatalf("Telegram submission: %v, %d calls", err, calls)
	}
}
