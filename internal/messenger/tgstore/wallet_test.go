// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"errors"
	"math"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"

	"komarugram/internal/messenger/model"
)

const (
	walletTestRaw      = "0:b4c1b2ede12aa76f4a44353944258bcc8f99e9c7c474711a152c78b43218e296"
	walletTestBounce   = "EQC0wbLt4Sqnb0pENTlEJYvMj5npx8R0cRoVLHi0MhjilkPX"
	walletTestFriendly = "UQC0wbLt4Sqnb0pENTlEJYvMj5npx8R0cRoVLHi0Mhjilh4S"
)

func TestWalletAddress(t *testing.T) {
	for _, input := range []string{walletTestRaw, walletTestBounce, walletTestFriendly} {
		friendly, raw := model.WalletAddressForms(input)
		if friendly != walletTestFriendly || raw != walletTestRaw {
			t.Fatalf("walletAddress(%q) = %q, %q", input, friendly, raw)
		}
	}
	if friendly, _ := model.WalletAddressForms(walletTestFriendly[:47] + "A"); friendly != "" {
		t.Fatal("address with a bad checksum was accepted")
	}
}

func TestWalletReadPagesAndRetry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := New(nil)
		defer s.Close()
		initial := tg.WalletTransaction{
			ID: "first", Amount: math.MinInt64, Incoming: true, CommentEncrypted: true,
			Peer: &tg.WalletTransactionPeerUser{UserID: 42},
		}
		initial.SetComment("encrypted data")
		initial.SetTxHash("__________________________________________8")
		nft := tg.WalletNftItem{Address: walletTestBounce, Name: "Item"}
		nft.SetCollectionAddress("0:80d78a35f955a14b679faa887ff4cd5bfc0f43b4a4eea2a7e6927f3701b273c2")
		failOlder := true
		resetAt := time.Now().Add(time.Hour)
		api := composerAPI(func(in bin.Encoder) (bin.Encoder, error) {
			switch req := in.(type) {
			case *tg.WalletGetStateRequest:
				return &tg.WalletState{Address: walletTestBounce, Balance: 233, CanEnableBackup: true}, nil
			case *tg.UsersGetFullUserRequest:
				return &tg.UsersUserFull{}, nil
			case *tg.WalletGetGaslessInfoRequest:
				return &tg.UpdateShort{Update: &tg.UpdateWalletGaslessInfo{Available: true, Left: 4,
					ResetAt: int(resetAt.Unix()), MinAmount: 100_000_000, RelayerAddress: walletTestBounce}}, nil
			case *tg.WalletGetTransactionsRequest:
				switch req.Offset {
				case "":
					return &tg.WalletTransactions{
						NextOffset: "older", Transactions: []tg.WalletTransaction{initial},
						Users: []tg.UserClass{&tg.User{ID: 42, FirstName: "Ada"}},
					}, nil
				case "older":
					if failOlder {
						return nil, errors.New("page temporarily unavailable")
					}
					older := tg.WalletTransaction{ID: "older", Peer: &tg.WalletTransactionPeerUnsupported{}}
					older.SetTxHash("not-a-hash")
					return &tg.WalletTransactions{NextOffset: "older", Transactions: []tg.WalletTransaction{initial, older}}, nil
				}
			case *tg.WalletGetNftsRequest:
				if req.Offset == "" {
					return &tg.WalletNftItems{NextOffset: "more-nfts", Items: []tg.WalletNftItem{nft}}, nil
				}
				if req.Offset == "more-nfts" {
					duplicate := nft
					duplicate.Address = walletTestRaw
					return &tg.WalletNftItems{Items: []tg.WalletNftItem{duplicate}}, nil
				}
			}
			t.Errorf("unexpected wallet request: %T", in)
			return nil, errors.New("unexpected request")
		})
		s.connectWallet(t.Context(), api)
		synctest.Wait()
		if s.WalletAccount().Account != model.WalletIdle {
			t.Fatal("wallet loaded before the user opened Money")
		}
		s.WalletRefresh()
		synctest.Wait()
		account := s.WalletAccount()
		if account.Account != model.WalletReady || account.Address != walletTestFriendly || account.Balance != "233" ||
			!account.BackupAvailable || !account.MoreActivity || !account.MoreCollectibles ||
			!account.GaslessKnown || account.FreeTransfers != 4 || !account.GaslessResetAt.Equal(resetAt) {
			t.Fatalf("wallet after opening: %+v", account)
		}
		terms, err := readWalletGaslessInfo(t.Context(), api)
		if err != nil {
			t.Fatal(err)
		}
		target := model.WalletChatTarget{Sender: walletTestFriendly, Recipient: model.WalletMainnetAddress("0:" + strings.Repeat("12", 32))}
		config := model.WalletConfig{MinimumTransfer: 10_000_000, GaslessMinimum: 200_000_000}
		if terms.eligible(time.Now(), config, target, 199_999_999) || !terms.eligible(time.Now(), config, target, 200_000_000) ||
			terms.eligible(resetAt, config, target, 200_000_000) {
			t.Fatalf("gasless terms did not enforce the minimum and reset: %+v", terms)
		}
		rows := s.WalletTransactions()
		if len(rows) != 1 || rows[0].Incoming || rows[0].Amount != "9223372036854775808" ||
			rows[0].TxHash != "ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff" ||
			rows[0].Peer.Name != "Ada" || !rows[0].CommentEncrypted || rows[0].Comment != "" {
			t.Fatalf("transaction mapping: %+v", rows)
		}
		s.WalletMoreActivity()
		synctest.Wait()
		if account := s.WalletAccount(); account.Activity != model.WalletFailed ||
			!account.MoreActivity || account.Collectibles != model.WalletReady || len(s.WalletTransactions()) != 1 {
			t.Fatalf("failed page affected the first page or NFTs: %+v", account)
		}
		failOlder = false
		s.WalletMoreActivity()
		s.WalletMoreCollectibles()
		synctest.Wait()
		rows = s.WalletTransactions()
		items := s.WalletCollectibles()
		if account := s.WalletAccount(); account.MoreActivity || account.MoreCollectibles ||
			len(rows) != 2 || rows[1].ID != "older" || rows[1].TxHash != "" || len(items) != 1 || items[0].Kind != model.WalletCollectibleUsername {
			t.Fatalf("result after paging: account=%+v transactions=%+v NFTs=%+v", account, rows, items)
		}
		if err := s.Handle(t.Context(), &tg.UpdateShort{Update: &tg.UpdateWalletGaslessInfo{Available: true,
			ResetAt: int(resetAt.Unix()), MinAmount: 100_000_000, RelayerAddress: walletTestBounce}}); err != nil {
			t.Fatal(err)
		}
		if account := s.WalletAccount(); !account.GaslessKnown || account.FreeTransfers != 0 {
			t.Fatalf("the updated quota should be exhausted: %+v", account)
		}
		time.Sleep(time.Until(resetAt))
		if s.WalletAccount().GaslessKnown {
			t.Fatal("the expired quota should stop being used")
		}
	})
}

func TestWalletPushSupersedesReadAndReconnectRefreshes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := New(nil)
		defer s.Close()
		oldReply := make(chan struct{})
		api := composerAPI(func(in bin.Encoder) (bin.Encoder, error) {
			if _, ok := in.(*tg.WalletGetStateRequest); ok {
				<-oldReply
				return &tg.WalletState{Address: walletTestRaw, Balance: 1}, nil
			}
			t.Errorf("unexpected request for a wallet that doesn't exist: %T", in)
			return nil, errors.New("unexpected request")
		})
		s.connectWallet(t.Context(), api)
		s.WalletRefresh()
		synctest.Wait()
		err := s.Handle(t.Context(), &tg.UpdateShort{Update: &tg.UpdateWalletState{
			State: &tg.WalletStateEmpty{Creating: true},
		}})
		close(oldReply)
		if err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		if account := s.WalletAccount(); account.Account != model.WalletReady || !account.Provisioning || account.Address != "" {
			t.Fatalf("older reply overwrote the pushed state: %+v", account)
		}
		s.Disconnect()
		reconnected := composerAPI(func(in bin.Encoder) (bin.Encoder, error) {
			if _, ok := in.(*tg.WalletGetStateRequest); !ok {
				t.Errorf("unexpected request for an unavailable wallet: %T", in)
			}
			return nil, tgerr.New(400, "WALLET_UNAVAILABLE")
		})
		s.connectWallet(t.Context(), reconnected)
		synctest.Wait()
		if account := s.WalletAccount(); account.Account != model.WalletReady || !account.Unavailable || account.Provisioning {
			t.Fatalf("unavailable state after reconnect: %+v", account)
		}
	})
}
