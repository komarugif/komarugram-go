// SPDX-License-Identifier: Unlicense OR MIT

package model

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// WalletGramParts formats an exact nanogram value as whole GRAM and fraction.
func WalletGramParts(nano uint64) (whole, fraction string) {
	const gram = 1_000_000_000
	digits := strings.TrimRight(fmt.Sprintf("%09d", nano%gram), "0")
	if digits == "" {
		digits = "00"
	}
	return strconv.FormatUint(nano/gram, 10), "." + digits
}

// WalletPhase is what one part of the Money section is doing: the
// skeleton shows while it loads, the data when it is ready, and the
// failure when the provider did not answer.
type WalletPhase uint8

const (
	// WalletIdle: nothing was asked for yet.
	WalletIdle WalletPhase = iota
	// WalletLoading: the first load is in flight.
	WalletLoading
	// WalletReady: the data is shown.
	WalletReady
	// WalletFailed: the last request failed.
	WalletFailed
)

// WalletStatus is the state of the wallet contract on chain.
type WalletStatus string

const (
	WalletActive      WalletStatus = "active"
	WalletFrozen      WalletStatus = "frozen"
	WalletUninit      WalletStatus = "uninit"
	WalletNonexistent WalletStatus = "nonexist"
	WalletUnknown     WalletStatus = "unknown"
)

// WalletAccount is the Money section as a whole: what the home screen
// shows, and the phases of the parts that load on their own.
type WalletAccount struct {
	// Address is the user-friendly non-bounceable TON address.
	Address string
	// Balance is the account balance in nanograms, as Toncenter answers
	// it: a decimal string.
	Balance string
	// Status is the contract state: undeployed wallets are uninit.
	Status WalletStatus
	// BackupEnabled is whether the cloud backup of the key is on; the
	// Keys & Backup screen tells the rest.
	BackupEnabled bool
	// BackupAvailable is whether the account may turn the backup on.
	BackupAvailable bool
	// RecoveryAvailable requires an exportable encrypted backup. The
	// revision changes when the wallet identity or connection changes.
	RecoveryAvailable bool
	RecoveryRevision  uint64
	// FreeTransfers is the remaining quota when GaslessKnown is true.
	FreeTransfers  int
	GaslessKnown   bool
	GaslessResetAt time.Time
	// Staking is what the wallet has in Gram staking, nil where there is
	// none of it or Telegram did not say. It is not a part of Balance.
	Staking *WalletStaking
	// Provisioning and Unavailable describe the server's wallet, independent
	// of the on-chain contract's status.
	Provisioning bool
	Unavailable  bool
	// Account, Activity and Collectibles are the parts that load
	// separately; a failed one does not fail the others.
	Account, Activity, Collectibles WalletPhase
	MoreActivity, MoreCollectibles  bool
}

// WalletPeer is who a transaction was with: a Telegram user the wallet
// knows the address of, a bare address with its domain, or an onramp
// provider.
type WalletPeer struct {
	// UserID is the Telegram user, 0 when the peer is only an address.
	UserID int64
	// Name is the display name returned with the transaction, including
	// peers that do not appear in the chat list.
	Name string
	// Address is the peer's TON address.
	Address string
	// Domain is the peer's .ton or .t.me domain, empty when unknown.
	Domain string
	// Onramp names the onramp provider, empty for a plain transfer.
	Onramp string
}

// WalletTransaction is one row of the activity list.
type WalletTransaction struct {
	// ID is the engine's stable row identifier.
	ID string
	// TxHash is the on-chain hash in lowercase hex, empty when unknown.
	TxHash string
	// Incoming is whether the transfer moved funds into the wallet.
	Incoming bool
	// Gasless is whether Telegram sponsored the fee.
	Gasless bool
	// Failed is whether the transfer bounced.
	Failed bool
	// Amount is the transfer's amount in nanograms, a decimal string
	// without a sign: Incoming tells the direction.
	Amount string
	// Fee is the total transaction fee in nanograms, repeated on every
	// row of a multi-row transaction.
	Fee string
	// Date is the on-chain time of the transaction.
	Date time.Time
	// Comment is the plain-text comment, empty when there is none or
	// it is encrypted.
	Comment string
	// CommentEncrypted is whether the comment is encrypted; the
	// decryption of it comes with the signing key work.
	CommentEncrypted bool
	// Peer is the other side of the transfer.
	Peer WalletPeer
	// KeyChange is whether the row is a signing-key rotation, not a
	// transfer.
	KeyChange bool
	// Staking is what the row did with the staking pool, which is its
	// other side then, and Peer is empty.
	Staking WalletStakingAction
	// Collectible is the NFT the row moved, when it moved one.
	Collectible *WalletCollectible
}

// WalletTransactionHash normalizes a TON transaction hash from a provider.
// The wallet TL layer may use hex, standard base64, or URL-safe base64.
func WalletTransactionHash(value string) string {
	const hashSize = 32
	switch len(value) {
	case hashSize * 2:
		if _, err := hex.DecodeString(value); err == nil {
			return strings.ToLower(value)
		}
	case base64.StdEncoding.EncodedLen(hashSize), base64.RawStdEncoding.EncodedLen(hashSize):
		for _, encoding := range []*base64.Encoding{
			base64.StdEncoding.Strict(), base64.RawStdEncoding.Strict(),
			base64.URLEncoding.Strict(), base64.RawURLEncoding.Strict(),
		} {
			if decoded, err := encoding.DecodeString(value); err == nil && len(decoded) == hashSize {
				return hex.EncodeToString(decoded)
			}
		}
	}
	return ""
}

// WalletCollectibleKind is what one collectible is. The store says it
// from what the provider tells; WalletCollectibleUnknown leaves the UI
// to guess, and the UI does.
type WalletCollectibleKind uint8

const (
	WalletCollectibleUnknown WalletCollectibleKind = iota
	WalletCollectibleGift
	WalletCollectibleUsername
	WalletCollectibleNumber
	WalletCollectibleNft
)

// WalletCollectible is one NFT the wallet owns: a username, a number or
// a gift moved on chain.
type WalletCollectible struct {
	// Address is the NFT item's TON address.
	Address string
	// CollectionAddress is the collection's address, empty when the
	// item is in none.
	CollectionAddress string
	// Index is the item's index in its collection.
	Index string
	// Name is the item's name, empty when it has none.
	Name string
	// Description is the item's description, empty when it has none.
	Description string
	// Kind is what the item is, when the store knows: the provider
	// names usernames, numbers and gifts; Unknown leaves the UI its
	// guess.
	Kind WalletCollectibleKind
	// Image is the item's picture in the sizes the UI shows, from the
	// provider; nil when it has none.
	Image *MessageMedia
}

// WalletAddress is a Telegram user whose TON address the wallet knows:
// what the Send screen offers, and what transfers to a person use.
type WalletAddress struct {
	// UserID is the Telegram user.
	UserID int64
	// Address is their TON address.
	Address string
}

// WalletSection is a Store with the Money section of the account, as the
// UI reads it. It is read-only: the section's send and backup flows are
// their own work, behind their own decisions.
type WalletSection interface {
	// WalletAccount returns the section as it stands; the phases tell
	// what is still loading. The implementation notifies the window
	// through the store's own redraws.
	WalletAccount() WalletAccount
	// WalletTransactions returns the activity, the newest first.
	WalletTransactions() []WalletTransaction
	// WalletCollectibles returns the collectibles the wallet owns.
	WalletCollectibles() []WalletCollectible
	// WalletAddresses returns the Telegram users the wallet can send to.
	WalletAddresses() []WalletAddress
	// WalletRefresh asks for the section again, for the failure that
	// wants another try; the account's redraws tell what came of it.
	WalletRefresh()
}

// WalletDemoSender applies a simulated transfer to the demo's in-memory wallet.
// The recipient must be one of the addresses supplied by WalletAddresses.
type WalletDemoSender interface {
	WalletSendDemo(recipient WalletAddress, nanograms uint64) bool
}

type WalletTransferPhase uint8

const (
	WalletTransferIdle WalletTransferPhase = iota
	WalletTransferSending
	WalletTransferSubmitted
	WalletTransferUnknown
	WalletTransferConfirmed
	WalletTransferExpired
	WalletTransferReplaced
	WalletTransferFailed
	WalletTransferSponsored
)

type WalletTransferState struct {
	Phase      WalletTransferPhase
	Busy       bool
	CheckAfter time.Time
	TxHash     string
	Recipient  string
	Nanograms  uint64
}

func (s WalletTransferState) NeedsCheck() bool {
	return s.Phase == WalletTransferSubmitted || s.Phase == WalletTransferUnknown
}

// WalletFeeEstimate is the sending wallet's estimated debit and its fee,
// both in nanograms.
type WalletFeeEstimate struct {
	Fee, Total uint64
	Err        error
}

var ErrWalletInsufficientFunds = errors.New("wallet balance cannot cover the amount and fees")

// WalletTestnetSender estimates and starts a testnet transfer and checks its
// durable status. The operations return without waiting on I/O.
type WalletTestnetSender interface {
	WalletTransfer() WalletTransferState
	WalletEstimateTestnet(recipient string, nanograms uint64) <-chan WalletFeeEstimate
	WalletSendTestnet(recipient string, nanograms uint64) bool
	WalletCheckTransfer()
}

type WalletChatTarget struct {
	// ChatID is zero for a transfer to an explicit address.
	ChatID            int64
	Sender, Recipient string
	Balance, Minimum  uint64
}

type WalletChatQuote struct {
	Target             WalletChatTarget
	Amount, Fee, Total uint64
	ID                 string
	Gasless            bool
	FallbackFee        uint64
}

var (
	ErrWalletChatUnavailable  = errors.New("wallet is unavailable in this chat")
	ErrWalletChatRecipient    = errors.New("the recipient has no accessible Telegram Wallet address")
	ErrWalletChatBackup       = errors.New("the sender has no recoverable wallet backup")
	ErrWalletChatPending      = errors.New("a prior wallet transfer is awaiting resolution")
	ErrWalletChatQuote        = errors.New("the wallet transfer quote has expired")
	ErrWalletNotKept          = errors.New("nothing to keep the record of a transfer in")
	ErrWalletAddressRecipient = errors.New("invalid or own wallet destination address")
	ErrWalletMinimumTransfer  = errors.New("transfer amount is below the wallet minimum")
	ErrWalletGaslessChanged   = errors.New("Telegram's sponsored transfer terms have changed")
)

// WalletChatSender quotes and sends a wallet transfer to the
// current Telegram peer. The caller clears the optional cloud password.
type WalletChatSender interface {
	WalletChatAvailable(chat int64) bool
	WalletChatRecipient(context.Context, int64) (WalletChatTarget, error)
	WalletQuoteChatTransfer(context.Context, int64, uint64) (WalletChatQuote, error)
	WalletSendChatTransfer(context.Context, WalletChatQuote, []byte) (WalletTransferPhase, error)
}

// WalletAddressSender quotes and sends a transfer from Money.
type WalletAddressSender interface {
	WalletAddressAvailable() bool
	WalletQuoteAddressTransfer(context.Context, string, uint64) (WalletChatQuote, error)
	WalletSendAddressTransfer(context.Context, WalletChatQuote, []byte) (WalletTransferPhase, error)
}

// WalletPagination is a wallet whose lists can fetch another page.
type WalletPagination interface {
	WalletMoreActivity()
	WalletMoreCollectibles()
}

var (
	ErrWalletPhraseUnavailable     = errors.New("wallet recovery phrase unavailable")
	ErrWalletPhrasePassword        = errors.New("wallet recovery needs the Telegram password")
	ErrWalletPhrasePasswordInvalid = errors.New("invalid Telegram password")
)

// WalletPhraseStage is the failed step of recovery.
type WalletPhraseStage string

const (
	WalletPhraseExport  WalletPhraseStage = "export"
	WalletPhraseHolders WalletPhraseStage = "holders"
	WalletPhraseFetch   WalletPhraseStage = "fetch"
	WalletPhraseDecrypt WalletPhraseStage = "decrypt"
	WalletPhraseCombine WalletPhraseStage = "combine"
	WalletPhraseVerify  WalletPhraseStage = "verify"
)

// WalletPhraseFailure carries only diagnostic metadata. Detail is an error
// class or a fixed code. It must not include request or response data.
type WalletPhraseFailure struct {
	Stage   WalletPhraseStage
	DC      int
	Bytes   int
	Detail  string
	Holders []WalletPhraseHolderResult
}

func (e *WalletPhraseFailure) Error() string { return "wallet recovery: " + string(e.Stage) }

// WalletPhraseHolderResult reports the outcome for one holder. An empty
// stage means the part passed authentication and was usable.
type WalletPhraseHolderResult struct {
	DC     int
	Bytes  int
	Stage  WalletPhraseStage
	Detail string
}

// WalletRecovery reads the current wallet's recovery phrase after the user
// requests it. A nil password starts the request without an SRP proof.
// The caller owns and clears the password and the returned phrase.
type WalletRecovery interface {
	WalletRecoveryPhrase(ctx context.Context, revision uint64, password []byte) ([]byte, error)
}
