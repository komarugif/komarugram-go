// SPDX-License-Identifier: Unlicense OR MIT

// Package wasmmodule fetches the WebAssembly modules the client does not
// carry in its binary: the decoders whose license asks for their sources beside
// them, or leaves them for a distribution to leave out — FFmpeg's H.264
// decoder (LGPL), fdk-aac (patents), the Gram Wallet engine, and fastText's
// language identification (its model under CC BY-SA). Each lives
// with its sources in its own repository and is fetched on first use from the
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

	"komarugram/internal/traffic"
	"komarugram/internal/webrelay"
	"komarugram/pkg/unpack"
)

// Module describes a downloadable WebAssembly build.
type Module struct {
	// Name names its cache files, as avcdec.
	Name string
	// Env is the variable that names a build of the user's.
	Env string
	// URL is where the tested build is, at a pinned commit; SHA256 is its
	// checksum.
	URL, SHA256 string
}

// MaxModule bounds a download in both the client and the web relay.
const MaxModule = 64 << 20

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
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, webrelay.Address(url), nil)
	if err != nil {
		return nil, err
	}
	resp, err := traffic.Do(http.DefaultClient, req, traffic.Resources)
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
	if n := resp.ContentLength; n > 0 && n <= MaxModule {
		body.Grow(int(n) + bytes.MinRead)
	}
	_, err = body.ReadFrom(io.LimitReader(resp.Body, MaxModule+1))
	module := body.Bytes()
	if err != nil {
		return nil, fmt.Errorf("download %s: %w", m.Name, err)
	}
	if len(module) > MaxModule {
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

// LangID is fastText's language identification with its model lid.176.ftz
// inside, from fasttext-wasm, which tells the language of a post or a
// message (pkg/langid). The model is under CC BY-SA, and the module is
// fetched, not carried; KOMARUGRAM_LANGID names another build, or another
// detector with its exports.
var LangID = Module{
	Name:   "langid",
	Env:    "KOMARUGRAM_LANGID",
	URL:    "https://raw.githubusercontent.com/komarugif/fasttext-wasm/41d9833b960135a2853b599bb3160f4e3937544a/langid.wasm.zst",
	SHA256: "d1fae5ff89e7edf9a41bb380a424a0a64e80d8a24b26c658af012ce5bc50bcbd",
}

// GramWallet is Telegram's wallet engine behind the gram-wallet-wasm bridge.
// KOMARUGRAM_WALLET_WASM can override the pinned build for development.
var GramWallet = Module{
	Name:   "gramwallet",
	Env:    "KOMARUGRAM_WALLET_WASM",
	URL:    "https://raw.githubusercontent.com/komarugif/gram-wallet-wasm/66ad8cbc3ae009afbcdcce683c947585c4f74238/dist/gram_wallet_wasm.wasm.zst",
	SHA256: "5fb5b56e10c55edaf59bd890887c18713b4e57fa74cde082c877f8ddd04ef02d",
}

// TinyASR recognizes speech on the device (pkg/asr): Telegram's tinyasr,
// Apache-2.0, as its own repository builds it for browsers, without threads or
// relaxed SIMD, which wazero lacks. The models are not in it: the user
// downloads them (internal/messenger/speech). KOMARUGRAM_ASR names another
// build.
var TinyASR = Module{
	Name:   "tinyasr",
	Env:    "KOMARUGRAM_ASR",
	URL:    "https://raw.githubusercontent.com/dkaraush/tinyasr/82df8aaa266baacd80f54f80459028dd24e55b31/web/tinyasr.wasm",
	SHA256: "feaf674f85b66ff80243397f3c10f103d5eef92ffae277490601ea45af2eb0e7",
}

// TinyTranslate translates text on the device (pkg/mt): tinytranslate, Apache-2.0, as
// its own repository builds it for browsers, without threads or relaxed SIMD. The
// models are not in it: the user downloads them (internal/messenger/translation).
// KOMARUGRAM_MT names another build.
var TinyTranslate = Module{
	Name:   "tinytranslate",
	Env:    "KOMARUGRAM_MT",
	URL:    "https://raw.githubusercontent.com/dkaraush/tinytranslate/7a5531ca12c0712394664dd7dc9f94d888c9a6c5/web/tinytranslate.wasm",
	SHA256: "5a2e29b465efa84a70d56aac423413a29eae94b0792b2686c248ba5b80af645b",
}
