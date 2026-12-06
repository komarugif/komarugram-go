// SPDX-License-Identifier: Unlicense OR MIT

package favicons

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"golang.org/x/image/bmp"
)

// plainPNG is a w×h PNG of one color.
func plainPNG(w, h int, c color.NRGBA) []byte {
	im := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			im.SetNRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, im); err != nil {
		panic(err)
	}
	return buf.Bytes()
}

// ico wraps payload in an ICO of one w×h entry.
func ico(w, h int, payload []byte) []byte {
	out := make([]byte, 22+len(payload))
	binary.LittleEndian.PutUint16(out[2:4], 1) // one entry
	binary.LittleEndian.PutUint16(out[4:6], 1) // of icons
	entry := out[6:22]
	entry[0], entry[1] = byte(w), byte(h)
	binary.LittleEndian.PutUint32(entry[8:12], uint32(len(payload)))
	binary.LittleEndian.PutUint32(entry[12:16], 22)
	copy(out[22:], payload)
	return out
}

// icoDIB is the BMP of an ICO entry: a DIB without the file's header, the
// AND mask under the picture doubling the DIB's height.
func icoDIB(w, h int, c color.NRGBA) []byte {
	im := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			im.SetNRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := bmp.Encode(&buf, im); err != nil {
		panic(err)
	}
	dib := buf.Bytes()[14:]
	// The picture's rows, then the mask's: the decoder reads both, and the
	// mask is what the crop takes away.
	binary.LittleEndian.PutUint32(dib[8:12], uint32(2*h))
	maskRow := (w + 31) / 32 * 4
	return append(dib, make([]byte, maskRow*h)...)
}

// icoDIB24 is the BMP of an ICO entry with no alpha of its own: 24 bits a
// pixel, its cutout in the AND mask alone, as old favicons are.
func icoDIB24(w, h int, c color.NRGBA, cutout func(x, y int) bool) []byte {
	dib := make([]byte, 40)
	binary.LittleEndian.PutUint32(dib[0:4], 40)
	binary.LittleEndian.PutUint32(dib[4:8], uint32(w))
	binary.LittleEndian.PutUint32(dib[8:12], uint32(2*h))
	binary.LittleEndian.PutUint16(dib[12:14], 1)
	binary.LittleEndian.PutUint16(dib[14:16], 24)
	row := (w*3 + 3) / 4 * 4
	var pixels, mask []byte
	maskRow := (w + 31) / 32 * 4
	for y := h - 1; y >= 0; y-- {
		line := make([]byte, row)
		for x := 0; x < w; x++ {
			line[x*3], line[x*3+1], line[x*3+2] = c.B, c.G, c.R
		}
		pixels = append(pixels, line...)
		line = make([]byte, maskRow)
		for x := 0; x < w; x++ {
			if cutout(x, y) {
				line[x/8] |= 1 << (7 - uint(x%8))
			}
		}
		mask = append(mask, line...)
	}
	return append(append(dib, pixels...), mask...)
}

func size(im image.Image) (int, int) {
	b := im.Bounds()
	return b.Dx(), b.Dy()
}

// An icon is read in any of the formats sites keep them in, and of ICO's
// entries the largest is taken.
func TestDecodeIcon(t *testing.T) {
	small := plainPNG(16, 16, color.NRGBA{R: 1, G: 2, B: 3, A: 255})
	large := plainPNG(32, 32, color.NRGBA{R: 4, G: 5, B: 6, A: 255})
	if im := decodeIcon(small); im == nil {
		t.Fatal("a PNG did not decode")
	}
	if w, h := size(decodeIcon(ico(32, 32, large))); w != 32 || h != 32 {
		t.Fatalf("an ICO's PNG entry: %d×%d", w, h)
	}
	both := icoWithEntries(t, entryOf(16, 16, small), entryOf(32, 32, large))
	if w, h := size(decodeIcon(both)); w != 32 || h != 32 {
		t.Fatalf("the larger entry: %d×%d", w, h)
	}
	// Two entries of BMP, as github.com keeps them.
	bmps := icoWithEntries(t, entryOf(16, 16, icoDIB(16, 16, color.NRGBA{R: 7, A: 255})), entryOf(32, 32, icoDIB(32, 32, color.NRGBA{R: 7, A: 255})))
	if w, h := size(decodeIcon(bmps)); w != 32 || h != 32 {
		t.Fatalf("two BMP entries: %d×%d", w, h)
	}
	// A picture with no alpha of its own takes its cutout from the AND
	// mask, as Chromium's decoder does: the mask's half-transparent comes
	// out transparent, the rest opaque.
	masked := decodeIcon(ico(16, 16, icoDIB24(16, 16, color.NRGBA{R: 255, A: 255}, func(x, y int) bool { return x < 8 })))
	if masked == nil {
		t.Fatal("a masked DIB did not decode")
	}
	if w, h := size(masked); w != 16 || h != 16 {
		t.Fatalf("masked %d×%d", w, h)
	}
	if _, _, _, a := masked.At(1, 1).RGBA(); a != 0 {
		t.Fatalf("the cutout is opaque: %v", masked.At(1, 1))
	}
	if r, _, _, a := masked.At(14, 1).RGBA(); r == 0 || a != 0xffff {
		t.Fatalf("the picture did not come through: %v", masked.At(14, 1))
	}
	if im := decodeDIB(icoDIB(16, 16, color.NRGBA{R: 7, G: 8, B: 9, A: 255}), 16); im == nil {
		t.Fatal("a DIB did not decode")
	} else if w, h := size(im); w != 16 || h != 16 {
		t.Fatalf("the AND mask was not cropped: %d×%d", w, h)
	}
	for _, garbage := range [][]byte{nil, []byte("not an icon"), {0, 0, 1, 0, 1, 0}} {
		if im := decodeIcon(garbage); im != nil {
			t.Fatalf("decoded %q", garbage)
		}
	}
}

type entry struct {
	w, h    int
	payload []byte
}

func entryOf(w, h int, payload []byte) entry { return entry{w: w, h: h, payload: payload} }

// icoWithEntries builds an ICO of the given entries, for picking between
// them.
func icoWithEntries(t *testing.T, entries ...entry) []byte {
	t.Helper()
	var out []byte
	out = append(out, 0, 0, 1, 0, byte(len(entries)), 0)
	offset := 6 + 16*len(entries)
	for _, e := range entries {
		entryBytes := make([]byte, 16)
		entryBytes[0], entryBytes[1] = byte(e.w), byte(e.h)
		binary.LittleEndian.PutUint32(entryBytes[8:12], uint32(len(e.payload)))
		binary.LittleEndian.PutUint32(entryBytes[12:16], uint32(offset))
		out = append(out, entryBytes...)
		offset += len(e.payload)
	}
	for _, e := range entries {
		out = append(out, e.payload...)
	}
	return out
}

// The store reads the icon the page names, before favicon.ico — which a
// site may keep loosely, as fragment.com does, serving Telegram's plane
// there and its own gem where the page says — and the page's own icon
// before the one for Apple's touch screen. A vector icon is kept as it
// came, a picture as a PNG, and both are served from the disk after; a
// page that names no icon falls back to favicon.ico, and what was kept of
// an untrusted site goes away.
func TestStoreFetchesAndKeeps(t *testing.T) {
	mark := []byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 32 32"><rect width="32" height="32" fill="#f00"/></svg>`)
	// A vector drawn in currentColor, as flathub.org's is: taken, with the
	// original kept, for the drawing to give the keyword the theme's
	// color.
	theme := []byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 32 32"><rect width="32" height="32" fill="currentColor"/></svg>`)
	// A vector nothing can parse.
	beyond := []byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 32 32"><rect width="32" height="32"/></sv`)
	plane := ico(16, 16, plainPNG(16, 16, color.NRGBA{B: 255, A: 255}))
	touch := plainPNG(64, 64, color.NRGBA{G: 255, A: 255})
	gem := plainPNG(32, 32, color.NRGBA{R: 255, A: 255})
	// The fallback of a page that names no icon is an ICO of BMP, the
	// shape github.com keeps its favicon in.
	fallback := icoWithEntries(t, entryOf(16, 16, icoDIB(16, 16, color.NRGBA{R: 255, A: 255})), entryOf(32, 32, icoDIB(32, 32, color.NRGBA{R: 255, A: 255})))
	// The icon the page names comes after the touch-screen one, and
	// favicon.ico is not the page's word: all of them answer, and which is
	// kept says whose word won.
	declared := true
	// What /mark.svg serves: the painted vector, the theme-drawn one, or
	// nothing parsable.
	svgServed := mark
	var fetched []string
	var mu sync.Mutex
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		fetched = append(fetched, r.URL.Path)
		mu.Unlock()
		switch r.URL.Path {
		case "/":
			if !declared {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			_, _ = w.Write([]byte(`<html><head><link rel="apple-touch-icon" href="/touch.png"><link rel="icon" href="/mark.svg"><link rel="icon" href="/mark.png"></head></html>`))
		case "/touch.png":
			_, _ = w.Write(touch)
		case "/mark.svg":
			w.Header().Set("Content-Type", "image/svg+xml")
			_, _ = w.Write(svgServed)
		case "/mark.png":
			_, _ = w.Write(gem)
		case "/favicon.ico":
			if declared {
				_, _ = w.Write(plane)
				return
			}
			_, _ = w.Write(fallback)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	host := srv.Listener.Addr().String()

	dir := t.TempDir()
	s := New(dir)
	s.client = srv.Client()
	done := make(chan struct{}, 1)
	s.Subscribe(func() {
		select {
		case done <- struct{}{}:
		default:
		}
	})
	s.Icon(host)
	waitIcon(t, done, s, host)
	waitFile(t, filepath.Join(dir, fileKey(host)+".svg"))
	mu.Lock()
	paths := append([]string(nil), fetched...)
	mu.Unlock()
	// The page's own icon, not the touch-screen one and not favicon.ico.
	if len(paths) != 2 || paths[0] != "/" || paths[1] != "/mark.svg" {
		t.Fatalf("fetched %v", paths)
	}
	icon, _ := s.Icon(host)
	if icon == nil || icon.Vector == nil || !bytes.Equal(icon.Vector, mark) {
		t.Fatal("the page's own vector was not kept as it came")
	}

	// The vector is kept on the disk and read from there, with no fetch.
	fresh := New(dir)
	if kept, known := fresh.Icon(host); !known || kept == nil || kept.Vector == nil || !bytes.Equal(kept.Vector, mark) {
		t.Fatal("the saved vector was not found on the disk")
	}

	// A vector drawn in currentColor is taken as it is, the original
	// kept for the drawing to paint in the theme's color.
	svgServed = theme
	themed := t.TempDir()
	colorful := New(themed)
	colorful.client = srv.Client()
	colorfulDone := make(chan struct{}, 1)
	colorful.Subscribe(func() {
		select {
		case colorfulDone <- struct{}{}:
		default:
		}
	})
	colorful.Icon(host)
	waitIcon(t, colorfulDone, colorful, host)
	if icon, _ := colorful.Icon(host); icon == nil || icon.Vector == nil || !bytes.Equal(icon.Vector, theme) {
		t.Fatal("the currentColor vector was not kept as it came")
	}
	reloaded := New(themed)
	if icon, _ := reloaded.Icon(host); icon == nil || icon.Vector == nil || !bytes.Equal(icon.Vector, theme) {
		t.Fatal("the currentColor vector was not kept on the disk as it came")
	}

	// A vector nothing can parse is not kept: the next icon the page
	// names is the one taken, its PNG. A stale one on the disk, kept by
	// an older version, is not served either, and the fetch replaces it.
	svgServed = beyond
	mu.Lock()
	fetched = nil
	mu.Unlock()
	stale := t.TempDir()
	if err := os.WriteFile(filepath.Join(stale, fileKey(host)+".svg"), beyond, 0o600); err != nil {
		t.Fatal(err)
	}
	later := New(stale)
	later.client = srv.Client()
	laterDone := make(chan struct{}, 1)
	later.Subscribe(func() {
		select {
		case laterDone <- struct{}{}:
		default:
		}
	})
	later.Icon(host)
	waitIcon(t, laterDone, later, host)
	waitFile(t, filepath.Join(stale, fileKey(host)+".png"))
	mu.Lock()
	paths = append([]string(nil), fetched...)
	mu.Unlock()
	if len(paths) != 3 || paths[0] != "/" || paths[1] != "/mark.svg" || paths[2] != "/mark.png" {
		t.Fatalf("fetched %v", paths)
	}
	if icon, _ := later.Icon(host); icon == nil || icon.Pixels == nil {
		t.Fatal("the page's PNG was not kept")
	}
	if _, err := os.Stat(filepath.Join(stale, fileKey(host)+".svg")); !os.IsNotExist(err) {
		t.Fatal("the stale vector survived the fetch")
	}

	// A page that names no icon falls back to favicon.ico, however it is
	// encoded.
	declared = false
	other := New(t.TempDir())
	other.client = srv.Client()
	otherDone := make(chan struct{}, 1)
	other.Subscribe(func() {
		select {
		case otherDone <- struct{}{}:
		default:
		}
	})
	other.Icon(host)
	waitIcon(t, otherDone, other, host)
	waitFile(t, filepath.Join(other.dir, fileKey(host)+".png"))
	if icon, _ := other.Icon(host); icon == nil || icon.Pixels == nil {
		t.Fatal("the favicon.ico fallback was not fetched")
	} else if w, h := size(icon.Pixels); w != 32 || h != 32 {
		t.Fatalf("the fallback kept %d×%d", w, h)
	}

	// What was kept of an untrusted site goes away, in either format.
	other.Forget(host)
	if im, known := other.Icon(host); known && im != nil {
		t.Fatal("the icon survived Forget")
	}
	if _, err := os.Stat(filepath.Join(other.dir, fileKey(host)+".png")); !os.IsNotExist(err) {
		t.Fatal("the PNG survived Forget")
	}
	if _, err := os.Stat(filepath.Join(other.dir, fileKey(host)+".svg")); !os.IsNotExist(err) {
		t.Fatal("the SVG survived Forget")
	}
}

func waitIcon(t *testing.T, done chan struct{}, s *Store, host string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		select {
		case <-done:
		case <-time.After(10 * time.Millisecond):
		}
		if icon, known := s.Icon(host); known && icon != nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for the icon")
		}
	}
}

// waitFile waits for path to be there, the store's own way of telling that
// its answer is on the disk, where another store reads it from.
func waitFile(t *testing.T, path string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, err := os.Stat(path); err == nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", path)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// An SVG is told by what it starts with, whatever the server says it is:
// a byte-order mark, an XML declaration and whitespace may come first.
func TestLooksLikeSVG(t *testing.T) {
	svg := []byte(`<svg xmlns="http://www.w3.org/2000/svg"></svg>`)
	for _, body := range [][]byte{
		svg,
		[]byte("\n\t " + string(svg)),
		[]byte("<?xml version=\"1.0\"?>\n" + string(svg)),
		[]byte("\xef\xbb\xbf" + string(svg)),
	} {
		if !looksLikeSVG(body) {
			t.Errorf("not an SVG: %q", body)
		}
	}
	for _, body := range [][]byte{
		nil,
		[]byte("<html><svg>"),
		[]byte("\x89PNG\r\n\x1a\n"),
		[]byte("<svg-ish>"),
	} {
		if looksLikeSVG(body) {
			t.Errorf("an SVG: %q", body)
		}
	}
}

// A vector is taken while the renderer can draw it: currentColor, which
// flathub.org draws its icon in, is beyond oksvg on its own, but the
// drawing replaces the keyword with the theme's color, so such a vector
// is taken with the original kept — and a vector nothing can parse is
// not, for the next icon the page names is the one to take.
func TestVectorTaken(t *testing.T) {
	paint := []byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 32 32"><rect width="32" height="32" fill="#f00"/></svg>`)
	if icon := vector(paint); icon == nil || icon.Vector == nil || !bytes.Equal(icon.Vector, paint) {
		t.Fatal("a vector the renderer takes was rejected")
	}
	theme := []byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 32 32"><rect width="32" height="32" fill="currentColor"/></svg>`)
	if icon := vector(theme); icon == nil || !bytes.Equal(icon.Vector, theme) {
		t.Fatal("a vector drawn in currentColor was rejected, or its original was not kept")
	}
	for _, beyond := range [][]byte{
		[]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 32 32"><rect width="32" height="32" fill="#f00"/></sv`), // truncated
		[]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 32 32"><rect width="32" height="32" fill="nonsense-lkasjdlkajs"/></svg>`),
	} {
		if icon := vector(beyond); icon != nil {
			t.Fatalf("a vector beyond the renderer was taken: %s", beyond)
		}
	}
}

// The currentColor keyword gives way to the color asked, wherever the SVG
// says it: in an attribute, in the page's own style, in either case.
func TestReplaceCurrentColor(t *testing.T) {
	dark := color.NRGBA{R: 0x11, G: 0x22, B: 0x33, A: 0xff}
	out := ReplaceCurrentColor([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16"><style>path { fill: currentColor; }</style><path d="M0 0h16v16H0z" fill="currentColor" stroke="CURRENTCOLOR"/></svg>`), dark)
	if bytes.Contains(out, []byte("currentColor")) || bytes.Contains(out, []byte("CURRENTCOLOR")) {
		t.Fatalf("the keyword stayed: %s", out)
	}
	for _, want := range [][]byte{[]byte(`fill="#112233"`), []byte(`stroke="#112233"`), []byte(`fill: #112233;`)} {
		if !bytes.Contains(out, want) {
			t.Fatalf("no %q in %s", want, out)
		}
	}
	// The SVG's own colors are not touched.
	own := []byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16"><path d="M0 0h16v16H0z" fill="#f00"/></svg>`)
	if got := ReplaceCurrentColor(own, dark); !bytes.Equal(got, own) {
		t.Fatalf("changed what it should not: %s", got)
	}
}
