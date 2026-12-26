// SPDX-License-Identifier: Unlicense OR MIT

// Command script-fonts makes the catalog of the fonts that the client
// fetches in a browser for the scripts its own fonts lack:
//
//	go run ./cmd/script-fonts
//
// writes internal/messenger/scriptfonts/index.json. It downloads every font
// (about 35 MB) from Noto's repositories at the commits given, which the
// catalog pins, and writes down its size, its hash and the characters it is
// asked for. The fonts themselves are not kept. To move to newer versions,
// run it with newer commits.
package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"

	"gioui.org/font/gofont"
	"gioui.org/font/opentype"
	"github.com/go-text/typesetting/font"
	"github.com/go-text/typesetting/harfbuzz"
	"github.com/go-text/typesetting/language"

	"komarugram/internal/messenger/scriptfonts"
)

// The commits of Noto's repositories the catalog is made from.
const (
	notoCommit = "fbe71b8489db71939ab646f91dd3fb6e8d9cdc82"
	cjkCommit  = "f8d157532fbfaeda587e826d4cd5b21a49186f7c"
	unicodeVer = "17.0.0"
)

// maxSize bounds a download.
const maxSize = 32 << 20

// names are the fonts of notofonts.github.io, in the catalog's order.
var names = strings.Fields(`
	NotoSans
	NotoSansArabic NotoSansHebrew NotoSansSyriac NotoSansThaana NotoSansNKo
	NotoSansArmenian NotoSansGeorgian NotoSansEthiopic
	NotoSansDevanagari NotoSansBengali NotoSansGurmukhi NotoSansGujarati
	NotoSansOriya NotoSansTamil NotoSansTelugu NotoSansKannada
	NotoSansMalayalam NotoSansSinhala
	NotoSansThai NotoSansLao NotoSansKhmer NotoSansMyanmar NotoSerifTibetan
	NotoSansMongolian
	NotoSansCherokee NotoSansCanadianAboriginal NotoSansTifinagh
	NotoSansAdlam NotoSansVai NotoSansBamum
	NotoSansOlChiki NotoSansMeeteiMayek NotoSansLepcha NotoSansLimbu
	NotoSansSylotiNagri NotoSansSaurashtra NotoSansChakma
	NotoSansHanifiRohingya NotoSansLisu NotoSansYi
	NotoSansJavanese NotoSansBalinese NotoSansSundanese NotoSansBuginese
	NotoSansBatak NotoSansRejang NotoSansTagalog NotoSansCham
	NotoSansTaiLe NotoSansNewTaiLue NotoSansTaiTham NotoSansTaiViet
	NotoSansKayahLi
	NotoSansCoptic NotoSansGothic NotoSansRunic NotoSansOgham
	NotoSansOldItalic NotoSansGlagolitic NotoSansPhoenician
	NotoSansCuneiform NotoSansEgyptianHieroglyphs
	NotoSansSymbols NotoSansSymbols2 NotoSansMath NotoMusic
`)

// cjk are the fonts of noto-cjk, each with one language's shapes of the
// characters of all, and the characters of that language alone.
var cjk = []struct{ region, lang string }{
	{"SC", "zh-Hans"}, {"TC", "zh-Hant"}, {"JP", "ja"}, {"KR", "ko"},
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "script-fonts:", err)
		os.Exit(1)
	}
}

func run() error {
	out := flag.String("o", filepath.FromSlash("internal/messenger/scriptfonts/index.json"), "the catalog written")
	noto := flag.String("noto", notoCommit, "the commit of notofonts/notofonts.github.io")
	cjkAt := flag.String("cjk", cjkCommit, "the commit of notofonts/noto-cjk")
	flag.Parse()

	emoji, err := emojiPresentation()
	if err != nil {
		return err
	}
	var own []font.Cmap
	for _, f := range gofont.Collection() {
		own = append(own, f.Face.Face().Cmap)
	}
	// asked reports whether a font is asked for r: not for what the
	// client's fonts have, what the shaper gives no font, what is drawn as
	// an emoji, which the emoji packs do, or a private character.
	asked := func(r rune) bool {
		if emoji[r] || unicode.In(r, unicode.Cc, unicode.Cf, unicode.Co, unicode.Cs, unicode.Zl, unicode.Zp, unicode.Zs) || harfbuzz.IsDefaultIgnorable(r) {
			return false
		}
		for _, c := range own {
			if _, ok := c.Lookup(r); ok {
				return false
			}
		}
		return true
	}

	var index scriptfonts.Index
	add := func(id, lang, url string) error {
		data, err := get(url)
		if err != nil {
			return err
		}
		face, err := opentype.Parse(data)
		if err != nil {
			return fmt.Errorf("%s: %w", url, err)
		}
		sum := sha256.Sum256(data)
		f := scriptfonts.Font{ID: id, Family: string(face.Font().Typeface), Lang: lang, URL: url, Size: int64(len(data)), SHA256: hex.EncodeToString(sum[:])}
		cmap := face.Face().Cmap
		for r := rune(0); r <= unicode.MaxRune; r++ {
			if _, ok := cmap.Lookup(r); !ok || !asked(r) {
				continue
			}
			if lang == "" && cjkForm(r) || lettersOf(index.Fonts, r) {
				continue
			}
			if n := len(f.Runes); n > 0 && f.Runes[n-1][1] == r-1 {
				f.Runes[n-1][1] = r
			} else {
				f.Runes = append(f.Runes, [2]rune{r, r})
			}
		}
		if len(f.Runes) == 0 {
			return fmt.Errorf("%s has nothing the client lacks", id)
		}
		index.Fonts = append(index.Fonts, f)
		fmt.Printf("%-32s %8d  %s\n", f.Family, f.Size, f.SHA256)
		return nil
	}
	for _, name := range names {
		url := fmt.Sprintf("https://raw.githubusercontent.com/notofonts/notofonts.github.io/%s/fonts/%s/unhinted/ttf/%s-Regular.ttf", *noto, name, name)
		if err := add(name, "", url); err != nil {
			return err
		}
	}
	for _, c := range cjk {
		name := "NotoSans" + c.region
		url := fmt.Sprintf("https://raw.githubusercontent.com/notofonts/noto-cjk/%s/Sans/SubsetOTF/%s/%s-Regular.otf", *cjkAt, c.region, name)
		if err := add(name, c.lang, url); err != nil {
			return err
		}
	}
	data, err := json.MarshalIndent(index, "", "\t")
	if err != nil {
		return err
	}
	return os.WriteFile(*out, append(data, '\n'), 0o644)
}

// lettersOf reports whether r is of a script that one of the fonts before is
// for. NotoSansMath has the letters of Arabic too, apart from one another as
// formulas have them, and the CJK fonts the Latin ones: here, the script's
// own font would not be asked for. What scripts share, as punctuation, may
// be of any font.
func lettersOf(before []scriptfonts.Font, r rune) bool {
	switch language.LookupScript(r) {
	case language.Common, language.Inherited, language.Unknown:
		return false
	}
	for _, f := range before {
		if f.Lang == "" && f.Runes.Contains(r) {
			return true
		}
	}
	return false
}

// cjkForm reports whether r is of the punctuation and the wide forms of
// Chinese, Japanese and Korean, which fonts of their neighbours, Yi and
// Mongolian, have some of.
func cjkForm(r rune) bool {
	return r >= 0x3000 && r <= 0x303F || r >= 0xFE10 && r <= 0xFE4F || r >= 0xFF00 && r <= 0xFFEF
}

// emojiPresentation returns the characters drawn as emoji on their own.
func emojiPresentation() (map[rune]bool, error) {
	data, err := get("https://www.unicode.org/Public/" + unicodeVer + "/ucd/emoji/emoji-data.txt")
	if err != nil {
		return nil, err
	}
	out := map[rune]bool{}
	for line := range strings.Lines(string(data)) {
		line, _, _ = strings.Cut(line, "#")
		codes, property, ok := strings.Cut(line, ";")
		if !ok || strings.TrimSpace(property) != "Emoji_Presentation" {
			continue
		}
		from, to, ranged := strings.Cut(strings.TrimSpace(codes), "..")
		if !ranged {
			to = from
		}
		first, err := strconv.ParseInt(from, 16, 32)
		if err != nil {
			return nil, err
		}
		last, err := strconv.ParseInt(to, 16, 32)
		if err != nil {
			return nil, err
		}
		for r := first; r <= last; r++ {
			out[rune(r)] = true
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("no emoji in Unicode's list")
	}
	return out, nil
}

func get(url string) ([]byte, error) {
	resp, err := http.Get(url)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: %s", url, resp.Status)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxSize+1))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", url, err)
	}
	if len(data) > maxSize {
		return nil, fmt.Errorf("%s is over %d MB", url, maxSize>>20)
	}
	return data, nil
}
