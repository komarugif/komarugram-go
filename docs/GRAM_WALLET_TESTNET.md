# Gram Wallet testnet handoff

## Status on 2026-12-02

- The test wallet was generated with the host's cryptographic random source
  and reopened from its saved descriptor and protected secret. Its public
  TON testnet address is `0QAZdKY_vHVXU7dTkyq4N9ebkEmK-jHj_fKnIX7c2tyZ2aLW`.
- The operator reported sending **1 testnet GRAM** to that address. The
  incoming amount and transaction hash have yet to be verified on-chain.
- The return address supplied by the operator was
  `UQCjKA_1b3NgJQpDCASZHpAy78a652hHunqJy_Kjx6JQvyLJ`. Its equivalent
  with the TON testnet flag is
  `0QCjKA_1b3NgJQpDCASZHpAy78a652hHunqJy_Kjx6JQv5lD`.
  The address checksum and account identity were checked. No return
  transfer has been submitted, and there is no outgoing journal record.
- The Money section's Send Grams button exercises the demo workflow.
  The standalone testnet host can sign, journal, submit and reconcile a
  transfer. A locally built WASM module and fixture provider verified those
  steps, including reconciliation after reopening the engine. Live testnet
  verification is pending. The published v0.0.2 WASM pin predates the new
  send exports.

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

## Build and verify the send-capable engine

Use the KomaruGram Go checkout of `feat/gram-wallet` and the
`feat/testnet-send` branch of [gram-wallet-wasm][wasm] at
`82f3a994d1809f99596c33345a7a35eb4beb927b`. With the pinned Rust toolchain
available, build the local module. Then source the Go environment described
in [BUILD_CODEX_CLOUD.md](BUILD_CODEX_CLOUD.md).

```bash
cd /workspace/gram-wallet-wasm
rustup target add wasm32-wasip1
cargo build --locked --release --target wasm32-wasip1

cd /workspace/komarugram-go
source /workspace/.komarugram-dev/env.sh
export KOMARUGRAM_WALLET_WASM=/workspace/gram-wallet-wasm/target/wasm32-wasip1/release/gram_wallet_wasm.wasm
go test -mod=readonly -count=1 -v -run '^TestEngineSignsAndResolvesTestnetSend$' \
  ./internal/messenger/wallet
```

Check that the test runs and passes. It uses fixture wallets and never
spends the funded test wallet. It verifies the provider receives a signed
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
