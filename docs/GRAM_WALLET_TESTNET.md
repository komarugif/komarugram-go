# Gram Wallet testnet handoff

## Checking mainnet transfers on Telegram

The messenger ships with the send-and-preview module. Use a funded Telegram
Wallet with an exportable backup. A first transfer can deploy the contract of
a funded, uninitialized wallet. Open **Send Grams** in Money and enter a TON
address, or open **Send Grams** from the attachment menu of an eligible
private chat to use the recipient address supplied by Telegram.

The quote shows the amount, estimated network fee and total before
confirmation. If the server's gasless terms cover the transfer, the quote
shows Telegram's sponsorship and the estimated ordinary fee when available.
Telegram selects the delivery form from the pair signed for one sequence number
and validity window. Money displays the remaining quota from Telegram.
Telegram may ask for the account's cloud password to authorize
backup access. KomaruGram checks the recovery phrase against the current
wallet and holds it in memory for signing. It commits the signed message to
the account journal and submits it through `wallet.sendTransfer`. Chat
transfers appear in the conversation. If the submission receipt is missing,
subsequent attempts wait for the journal to resolve.

The same flow runs on the demo chat with Anna Smirnova, with a simulated
wallet and no network calls. The profile only displays a balance published
in `userFull.wallet_card`. Opening that card from the balance is deferred.
Android opens `ProfileWalletCardDialog` anchored to the balance, with
actions to open one's own Money section or send to the other user.
Telegram Desktop invokes `Wallet::ShowCardView` from its balance pill.

## Status on 2026-12-02

- The test wallet was generated with the host's cryptographic random source
  and reopened from its saved descriptor and protected secret. Its public
  TON testnet address is `0QAZdKY_vHVXU7dTkyq4N9ebkEmK-jHj_fKnIX7c2tyZ2aLW`.
- The incoming **1 testnet GRAM** was verified on-chain. Its transaction
  hash is `054a0d221803abb992dbace28f901939c6860e9829ed9d2ba51981ea6ee098cf`.
- The return address supplied by the operator was
  `UQCjKA_1b3NgJQpDCASZHpAy78a652hHunqJy_Kjx6JQvyLJ`. Its equivalent
  with the TON testnet flag is
  `0QCjKA_1b3NgJQpDCASZHpAy78a652hHunqJy_Kjx6JQv5lD`.
  The operator sent **0.5 GRAM** through the Windows Money window. The
  journal's confirmation matches source transaction
  `7aeae5efe91ea9ae19dc2f252180e46ecdf1ef80f02295b5530400afeae8d185`.
  The transfer deployed the wallet and debited **0.000542946 GRAM** in
  fees in addition to the sent amount.
- Messenger's standalone testnet Money window can sign, journal, submit
  and reconcile transfers. The published v0.0.2 WASM pin predates the
  send and fee estimate exports, so build a local module as described below.

## Send from Money

Start the messenger with `-wallet-testnet` and an existing private directory
for its SQLite journal. Supply the decrypted custody tar on standard input.
An example for a shell with binary pipes follows. The journal path and the
environment variable from the build steps must be set before launching.

```bash
set -o pipefail
gpg --batch --pinentry-mode loopback --no-symkey-cache \
  --passphrase-file "$wallet_passphrase_file" --decrypt "$wallet_backup" |
  messenger -wallet-testnet "$wallet_journal_dir"
```

The window opens the descriptor from the archive and verifies it against the
recovery phrase in memory. In **Send Grams**, enter the testnet address and
the exact amount to deliver, then review the address, estimated network fee,
and estimated total debit. The estimate uses Toncenter emulation without
accessing the signing key. It uses the wallet's full debit, including the
outbound forwarding fee. Confirm after a successful estimate. The first
transfer from an uninitialized wallet also deploys its contract.

Use the same journal directory when reopening the window so it can resolve
any pending send. The window checks the status on-chain and offers a link
to the source wallet transaction when found. Progress appears in the
Transfers list. A provider acknowledgment and an on-chain wallet transaction
are separate results.

## Fix the network access first

Create or update a Codex Cloud environment with outbound HTTPS access to
`testnet.toncenter.com` in its environment network policy. Keep the GitHub
and package manager access needed to build the two repositories. Browser
website permissions under Cloud Computer did not change outbound access in
the current shell.

```bash
curl -sS --max-time 15 -o /dev/null \
  -w 'proxy CONNECT=%{http_connect}, origin=%{http_code}, TLS=%{time_appconnect}\n' \
  https://testnet.toncenter.com/api/v2/getMasterchainInfo
```

In the original instance the proxy returned `CONNECT=403`, the origin status
was `000`, and TLS had not started. The effective Restricted allowlist did
not include the testnet host. In the new instance, confirm the request
reaches Toncenter before running the balance check.

## Rebuild and verify the wallet module

The bundled module builds from [gram-wallet-wasm][wasm] at
`82f3a994d1809f99596c33345a7a35eb4beb927b`. Apply the local patch for fee
previews and paired transfers and build the module with the pinned Rust
toolchain. The uncompressed module's SHA-256 is
`c75a508e438c27c6b7960b6fc2ab531e8b2ce6145d222771faa475df5935da12`.

```bash
cd /workspace/gram-wallet-wasm
git apply /workspace/komarugram-go/internal/messenger/wallet/gram-wallet-testnet-fees.patch
rustup target add wasm32-wasip1
cargo build --locked --release --target wasm32-wasip1

cd /workspace/komarugram-go
zstd --ultra -22 -f /workspace/gram-wallet-wasm/target/wasm32-wasip1/release/gram_wallet_wasm.wasm \
  -o internal/messenger/wasmmodule/gram_wallet_wasm.wasm.zst
go test -mod=readonly -count=1 -v \
  -run '^TestEngine(ChatTransferUsesTelegramSubmission|SignsAndResolvesTestnetSend)$' \
  ./internal/messenger/wallet
```

The tests use fixture wallets and never spend the funded test wallet.
They verify that the provider receives a signed
BOC after the journal write and that reopening the engine resolves the
same transfer from chain evidence without a second signature or submission.

## Carry the funded wallet over privately

The public address identifies the wallet. Continuing with that wallet
requires the private custody files from the original instance. Its private
directory was `/workspace/.gram-testnet.37Wyhd`. The AES-256-encrypted
archive `/workspace/gram-testnet-custody.tar.gpg` was verified by decrypting
it and comparing its contents with the source files. It contains the
descriptor, protected secret data, and the standalone runner for this
wallet. The random decryption passphrase was kept separately in the
original private directory. Preserve both before discarding the original
instance, and transfer them separately via private storage. Keep the archive,
passphrase, extracted files and any later journal out of Git and chat.

In the new environment, restore the archive into an owner-only directory.
The following assumes the encrypted archive and its passphrase file have
already been transferred privately and that the repositories are at the
paths above. Set `wallet_backup` and `wallet_passphrase_file` to the two
private file paths before running it.

```bash
umask 077
wallet_dir=$(mktemp -d /workspace/.gram-testnet.XXXXXX)
wallet_gnupg=$(mktemp -d)
gpg --homedir "$wallet_gnupg" --batch --pinentry-mode loopback \
  --passphrase-file "$wallet_passphrase_file" --decrypt "$wallet_backup" |
  tar -x -C "$wallet_dir" --no-same-owner
python3 - "$wallet_dir" <<'PY'
import json
import sys
from pathlib import Path

wallet_dir = Path(sys.argv[1])
test = "/workspace/komarugram-go/internal/messenger/wallet/operator_test.go"
(wallet_dir / "overlay.json").write_text(
    json.dumps({"Replace": {test: str(wallet_dir / "operator_test.go")}})
)
PY
bash "$wallet_dir/run.sh" balance
```

Check the reported balance and fee before setting the exact return amount.
Once the return amount has been agreed, the runner accepts
`bash "$wallet_dir/run.sh" send "$recipient" "$nanograms"`, where the
recipient is the testnet address above and the amount is an integer in
nanograms. Keep the same wallet directory for submission and reconciliation
so they share the durable journal. If the runner reports an unknown outcome
or already has a send record, run
`bash "$wallet_dir/run.sh" resolve` before considering another submission.
A provider acknowledgment is distinct from an on-chain confirmation.

[wasm]: https://github.com/komarugif/gram-wallet-wasm/tree/feat/testnet-send
