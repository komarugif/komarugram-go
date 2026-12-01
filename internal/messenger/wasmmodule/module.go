// SPDX-License-Identifier: Unlicense OR MIT

// Package wasmmodule fetches the WebAssembly modules the client does not
// carry in its binary: the decoders whose license asks for their sources beside
// them, or leaves them for a distribution to leave out — FFmpeg's H.264
// decoder (LGPL), fdk-aac (patents) — and the wallet engine, which not every
// account is offered and so is loaded only when the wallet is opened. Each
// lives in a repository of its own
// with its sources, and is fetched the first time it is needed, from the
// commit this version was tested with, checked against its SHA-256 and
// kept in the cache directory as it came. A variable of the environment
// names a build of the user's instead: a path, or an http(s) URL. A module
// may come zstd-compressed (`zstd --ultra -22`, from the file, so that the
// frame tells its size): it is unpacked as it is loaded.
package wasmmodule

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"komarugram/pkg/unpack"
)

// Module is one fetched module.
type Module struct {
	// Name names its cache files, as avcdec.
	Name string
	// Env is the variable that names a build of the user's.
	Env string
	// URL is where the tested build is, at a pinned commit; SHA256 is its
	// checksum.
	URL, SHA256 string
}

// maxModule bounds a download.
const maxModule = 64 << 20

// fetch serializes fetches, which the windows may start at once. fetched
// holds the URLs of the user's modules downloaded by this process, which
// are not checked and so are fetched again on the next start.
var (
	fetch   sync.Mutex
	fetched = map[string]string{}
)

// Load returns the module: the build the environment names, or the tested
// one, from the cache or downloaded.
func (m Module) Load(ctx context.Context) ([]byte, error) {
	module, err := m.load(ctx, os.Getenv(m.Env))
	if err != nil {
		return nil, err
	}
	return unpacked(m.Name, module)
}

// zstdMagic starts a zstd frame; a WebAssembly module starts with "\0asm".
var zstdMagic = []byte{0x28, 0xb5, 0x2f, 0xfd}

// unpacked is module unpacked when it came zstd-compressed.
func unpacked(name string, module []byte) ([]byte, error) {
	if !bytes.HasPrefix(module, zstdMagic) {
		return module, nil
	}
	module, err := unpack.Zstd(module)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	return module, nil
}

// load returns the module named by source, m.Env's value, or the tested
// one when it is empty.
func (m Module) load(ctx context.Context, source string) ([]byte, error) {
	custom := source != ""
	if !custom {
		source = m.URL
	}
	if custom && !strings.HasPrefix(source, "https://") && !strings.HasPrefix(source, "http://") {
		module, err := os.ReadFile(source)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", m.Env, err)
		}
		return module, nil
	}
	cache, err := os.UserCacheDir()
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(cache, "komarugram-go")
	fetch.Lock()
	defer fetch.Unlock()
	if custom {
		if path, ok := fetched[source]; ok {
			return os.ReadFile(path)
		}
		sum := sha256.Sum256([]byte(source))
		path := filepath.Join(dir, m.Name+"-custom-"+hex.EncodeToString(sum[:8])+".wasm")
		module, err := m.download(ctx, source, "", path)
		if err == nil {
			fetched[source] = path
		}
		return module, err
	}
	path := filepath.Join(dir, m.Name+"-"+m.SHA256[:16]+m.ext())
	if module, err := os.ReadFile(path); err == nil && sha256Hex(module) == m.SHA256 {
		return module, nil
	}
	module, err := m.download(ctx, source, m.SHA256, path)
	if err == nil {
		m.forgetOthers(dir, path)
	}
	return module, err
}

// ext is the extension of the tested build's file, as .wasm.zst.
func (m Module) ext() string {
	name := m.URL[strings.LastIndex(m.URL, "/")+1:]
	if i := strings.Index(name, "."); i >= 0 {
		return name[i:]
	}
	return ".wasm"
}

// forgetOthers removes the module's tested builds kept before the one at
// keep: those of an older version of the client, which nothing loads
// again. The user's own builds stay.
func (m Module) forgetOthers(dir, keep string) {
	kept, _ := filepath.Glob(filepath.Join(dir, m.Name+"-*"))
	for _, path := range kept {
		rest := strings.TrimPrefix(filepath.Base(path), m.Name+"-")
		hash, _, _ := strings.Cut(rest, ".")
		if path != keep && len(hash) == 16 && strings.Trim(hash, "0123456789abcdef") == "" {
			os.Remove(path)
		}
	}
}

// download fetches url, checks it against want unless want is empty, and
// keeps it at path.
func (m Module) download(ctx context.Context, url, want, path string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("download %s: %w", m.Name, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("download %s: %s", m.Name, resp.Status)
	}
	// Read into a buffer of the size the server tells, not one doubled as
	// it fills.
	var body bytes.Buffer
	if n := resp.ContentLength; n > 0 && n <= maxModule {
		body.Grow(int(n) + bytes.MinRead)
	}
	_, err = body.ReadFrom(io.LimitReader(resp.Body, maxModule+1))
	module := body.Bytes()
	if err != nil {
		return nil, fmt.Errorf("download %s: %w", m.Name, err)
	}
	if len(module) > maxModule {
		return nil, fmt.Errorf("download %s: too large", m.Name)
	}
	if want != "" && sha256Hex(module) != want {
		return nil, fmt.Errorf("download %s: checksum mismatch", m.Name)
	}
	// A failure to keep it only means fetching it again next time.
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err == nil {
		tmp := path + ".tmp"
		if os.WriteFile(tmp, module, 0o600) == nil && os.Rename(tmp, path) != nil {
			os.Remove(tmp)
		}
	}
	return module, nil
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// AVCDec is FFmpeg's H.264 and MPEG-4 Part 2 decoders, LGPL, from
// libavcodec-wasm, for GIFs and animated avatars without an FFmpeg.
// KOMARUGRAM_AVCDEC names a build of the user's instead, as the LGPL lets
// them.
var AVCDec = Module{
	Name:   "avcdec",
	Env:    "KOMARUGRAM_AVCDEC",
	URL:    "https://raw.githubusercontent.com/komarugif/libavcodec-wasm/288da0d4785c2b2c7b33673b1260494a4aacd8c5/avcdec.wasm.zst",
	SHA256: "c538daceaf64b59ea08c4fa36016b15745bb56d42bde83ad8943bd1ad76eada2",
}

// AACDec is the decoder of fdk-aac, from fdk-aac-wasm, for voice messages
// and music in M4A. Its license grants no patent rights on AAC: it is
// fetched, not carried, so that a distribution can leave it out, and
// KOMARUGRAM_AACDEC names another build, or another decoder with its
// exports.
var AACDec = Module{
	Name:   "aacdec",
	Env:    "KOMARUGRAM_AACDEC",
	URL:    "https://raw.githubusercontent.com/komarugif/fdk-aac-wasm/1a5f63b8a2782161bd9b4c2fcb6bb2a600463415/aacdec.wasm.zst",
	SHA256: "508c2f14030fa74206d74ab6927f36b9edf3194d2b00c264c049885bbb9d9ffe",
}

// GramWallet is Telegram's wallet engine, from gram-wallet-wasm, behind a
// C-ABI bridge for the Money (Gram Wallet) integration: the engine's host
// callbacks (provider HTTP, protected secrets, journal) are synchronous
// imports and its operations are blocking exports. It is fetched, not
// carried, because the wallet is not offered to every account; nothing loads
// it until the wallet engine is started. KOMARUGRAM_WALLET_WASM names a build
// of the user's instead.
var GramWallet = Module{
	Name:   "gramwallet",
	Env:    "KOMARUGRAM_WALLET_WASM",
	URL:    "https://raw.githubusercontent.com/komarugif/gram-wallet-wasm/91ff92ca67c7d318d3c558e3e5b26a68f88434ec/dist/gram_wallet_wasm.wasm.zst",
	SHA256: "f3ddab4722ff56da6b35f8ab41f862da7d7838a700af5bf58f40737659d4a386",
}
