// SPDX-License-Identifier: Unlicense OR MIT

package widget

import (
	_ "embed"
	"fmt"
	"strconv"
	"strings"

	"komarugram/pkg/unpack"
)

// Telegram's bundles of widget-sandbox v0.6.5 (packages/desktop/WidgetJS),
// as they are, zstd-compressed by bundles/update.go: the DOM a widget sees
// (over linkedom and parse5, with TelegramWidget), and the allowlists and
// the CSS sanitizer (css-tree) that check what it makes, each beside the
// bytecode Telegram compiled it to. © Telegram, no license stated
// (docs/THIRD_PARTY_LICENSES.md).
var (
	//go:embed bundles/sandbox-bundle.js.zst
	sandboxSourceZst []byte
	//go:embed bundles/sandbox-bundle.qbc.zst
	sandboxBytecodeZst []byte
	//go:embed bundles/validator-bundle.js.zst
	validatorSourceZst []byte
	//go:embed bundles/validator-bundle.qbc.zst
	validatorBytecodeZst []byte
)

// The release of widget-sandbox this glue is of, and the versions it
// shares with the bundles: one of another protocol, profile or SDK is
// refused before anything of it runs.
const (
	sandboxVersion  = "0.6.5"
	protocolVersion = 1
	sdkVersion      = 1
)

// bundles are the scripts unpacked, for a Runtime's life.
type bundles struct {
	sandboxSource, sandboxBytecode, validatorSource, validatorBytecode []byte
}

func unpackBundles() (*bundles, error) {
	var b bundles
	for _, x := range []struct {
		zst []byte
		out *[]byte
	}{{sandboxSourceZst, &b.sandboxSource}, {sandboxBytecodeZst, &b.sandboxBytecode}, {validatorSourceZst, &b.validatorSource}, {validatorBytecodeZst, &b.validatorBytecode}} {
		data, err := unpack.Zstd(x.zst)
		if err != nil {
			return nil, fmt.Errorf("widget: a bundle: %w", err)
		}
		*x.out = data
	}
	return &b, nil
}

// bundleStamp is the line widget-sandbox's build writes first in every
// bundle: /* widget-sandbox version=… protocol=… profile=… sdk=… */.
type bundleStamp struct {
	version                string
	protocol, profile, sdk int
}

func (s bundleStamp) describe() string {
	return fmt.Sprintf("widget-sandbox %s (protocol %d, profile %d, sdk %d)", s.version, s.protocol, s.profile, s.sdk)
}

var glueStamp = bundleStamp{sandboxVersion, protocolVersion, profileVersion, sdkVersion}

// parseStamp reads the stamp on a bundle's first line: the prefix, then
// key=value pairs one space apart, unknown keys ignored, the version not
// empty and the three numbers of 1 to 6 ASCII digits.
func parseStamp(source []byte) (bundleStamp, bool) {
	const prefix, suffix = "/* widget-sandbox ", " */"
	line, _, _ := strings.Cut(string(source[:min(len(source), 4096)]), "\n")
	if len(line) < len(prefix)+len(suffix) || !strings.HasPrefix(line, prefix) || !strings.HasSuffix(line, suffix) {
		return bundleStamp{}, false
	}
	fields := map[string]string{}
	for _, pair := range strings.Split(line[len(prefix):len(line)-len(suffix)], " ") {
		k, v, ok := strings.Cut(pair, "=")
		if !ok || k == "" {
			return bundleStamp{}, false
		}
		fields[k] = v
	}
	number := func(k string) (int, bool) {
		v := fields[k]
		if v == "" || len(v) > 6 || strings.Trim(v, "0123456789") != "" {
			return 0, false
		}
		n, err := strconv.Atoi(v)
		return n, err == nil
	}
	p, ok1 := number("protocol")
	pr, ok2 := number("profile")
	sdk, ok3 := number("sdk")
	if fields["version"] == "" || !ok1 || !ok2 || !ok3 {
		return bundleStamp{}, false
	}
	return bundleStamp{fields["version"], p, pr, sdk}, true
}

// stampRefusal is why this glue refuses a bundle (bundle-mismatch), or "".
func stampRefusal(source []byte, name string) string {
	const fix = "the bundles and the glue must come from one release"
	s, ok := parseStamp(source)
	if !ok {
		return name + " has no version stamp, this glue is " + glueStamp.describe() + ": " + fix
	}
	if s.protocol == glueStamp.protocol && s.profile == glueStamp.profile && s.sdk == glueStamp.sdk {
		return ""
	}
	return name + " is " + s.describe() + ", this glue is " + glueStamp.describe() + ": " + fix
}

// refusal is the first of the bundles this glue refuses.
func (b *bundles) refusal() string {
	if why := stampRefusal(b.sandboxSource, "sandbox-bundle.js"); why != "" {
		return why
	}
	return stampRefusal(b.validatorSource, "validator-bundle.js")
}
