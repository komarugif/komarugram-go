// SPDX-License-Identifier: Unlicense OR MIT

// Package favicons keeps the icons of sites: fetched from the site itself
// once, saved as PNG beside the settings and shown from there. The settings
// list the sites the client opens in the browser of its Mini Apps, and the
// icons make that list readable at a glance.
package favicons

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"image"
	"image/color"
	_ "image/gif"
	_ "image/jpeg"
	"image/png"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"golang.org/x/image/bmp"

	"github.com/srwiley/oksvg"

	"komarugram/internal/crash"
	"komarugram/internal/traffic"
)

const (
	fetchTimeout = 15 * time.Second
	// maxBody is how much of an icon or of a page is read: an icon is
	// small, and a page is only scanned for the link to its icon.
	maxBody = 1 << 20
)

// Icon is a site's favicon: a picture of the site's own pixels, or the
// site's vector — kept as it came and drawn at the size asked, for a
// rasterised vector is never as sharp as the vector drawn.
type Icon struct {
	// Pixels is the icon's picture; nil for a vector one.
	Pixels image.Image
	// Vector is the icon's SVG as the site sent it; nil for a picture.
	Vector []byte
}

// Store holds the icons by the host of their site. It is safe for
// concurrent use: every window reads it from its own goroutine. A dir of
// "" keeps what a fetch found in memory only.
type Store struct {
	dir    string
	client *http.Client

	mu       sync.Mutex
	icons    map[string]*Icon
	known    map[string]bool // hosts already looked for, icon or none
	fetching map[string]bool
	subs     map[int]func()
	next     int
}

// New returns a store that saves the icons in dir.
func New(dir string) *Store {
	return &Store{
		dir:      dir,
		client:   &http.Client{Timeout: fetchTimeout},
		icons:    map[string]*Icon{},
		known:    map[string]bool{},
		fetching: map[string]bool{},
		subs:     map[int]func(){},
	}
}

// Icon returns the site's icon, and whether the answer is final: an icon,
// or that the site has none that could be read. The first look for one
// fetches it on a goroutine of its own, once; Subscribe tells when the
// answer is in.
func (s *Store) Icon(host string) (icon *Icon, known bool) {
	if s == nil || host == "" {
		return nil, false
	}
	host = strings.ToLower(host)
	s.mu.Lock()
	if icon, ok := s.icons[host]; ok {
		s.mu.Unlock()
		return icon, true
	}
	if s.known[host] || s.fetching[host] {
		s.mu.Unlock()
		return nil, s.known[host]
	}
	s.mu.Unlock()
	if icon = s.read(host); icon != nil {
		s.mu.Lock()
		if s.icons[host] == nil {
			s.icons[host] = icon
		}
		s.known[host] = true
		s.mu.Unlock()
		return icon, true
	}
	s.mu.Lock()
	if s.fetching[host] {
		s.mu.Unlock()
		return nil, false
	}
	s.fetching[host] = true
	s.mu.Unlock()
	go s.fetch(host)
	return nil, false
}

// Forget drops what is kept of the host's icon, as the site leaves the list
// it was fetched for.
func (s *Store) Forget(host string) {
	if s == nil || host == "" {
		return
	}
	host = strings.ToLower(host)
	s.mu.Lock()
	delete(s.icons, host)
	delete(s.known, host)
	s.mu.Unlock()
	if s.dir != "" {
		_ = os.Remove(filepath.Join(s.dir, fileKey(host)+".png"))
		_ = os.Remove(filepath.Join(s.dir, fileKey(host)+".svg"))
	}
}

// Subscribe has f called, from any goroutine, when an icon arrives; cancel
// stops it.
func (s *Store) Subscribe(f func()) (cancel func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	id := s.next
	s.next++
	s.subs[id] = f
	return func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		delete(s.subs, id)
	}
}

func (s *Store) changed() {
	s.mu.Lock()
	subs := make([]func(), 0, len(s.subs))
	for _, f := range s.subs {
		subs = append(subs, f)
	}
	s.mu.Unlock()
	for _, f := range subs {
		f()
	}
}

// fetch looks for the site's icon and keeps what it finds. One host is
// fetched at most once: the answer, an icon or none, is remembered — a
// panic while decoding what the site sent counts as none, and is
// remembered too.
func (s *Store) fetch(host string) {
	icon := func() (icon *Icon) {
		defer crash.Recover("favicon of "+host, nil)
		return s.download(host)
	}()
	s.mu.Lock()
	delete(s.fetching, host)
	s.known[host] = true
	if icon != nil {
		s.icons[host] = icon
	}
	s.mu.Unlock()
	if icon != nil {
		s.save(host, icon)
	}
	s.changed()
}

// download reads the site's icon: the one its page names first, for
// favicon.ico is a convention kept loosely — fragment.com serves
// Telegram's plane there and its own icon where the page says it is; the
// convention is the fallback for the pages that name none.
func (s *Store) download(host string) *Icon {
	for _, link := range s.iconLinks(host) {
		if icon := s.get(link); icon != nil {
			return icon
		}
	}
	return s.get("https://" + host + "/favicon.ico")
}

// linkTag, iconRel, touchRel and hrefArg read the page's own word of where
// its icon is: a link tag whose rel names an icon. The attribute may come
// in either order, and the quotes may be missing.
var (
	linkTag  = regexp.MustCompile(`(?is)<link\b[^>]*>`)
	iconRel  = regexp.MustCompile(`(?is)\brel\s*=\s*["']?(?:shortcut\s+)?icon\b`)
	touchRel = regexp.MustCompile(`(?is)\brel\s*=\s*["']?apple-touch-icon\b`)
	hrefArg  = regexp.MustCompile(`(?is)\bhref\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s>]+))`)
)

// iconLinks tells the addresses the page names as its icon, resolved
// against the page: its own icon first, then the one for Apple's touch
// screen, which is still the site's own where the page names no other.
// Nothing is named that is not https.
func (s *Store) iconLinks(host string) []string {
	body, _ := s.getBytes("https://" + host + "/")
	if body == nil {
		return nil
	}
	var icons, touch []string
	add := func(list *[]string, tag []byte) {
		m := hrefArg.FindSubmatch(tag)
		if m == nil {
			return
		}
		href := m[1]
		if href == nil {
			href = m[2]
		}
		if href == nil {
			href = m[3]
		}
		address, err := url.Parse("https://" + host + "/")
		if err != nil {
			return
		}
		ref, err := url.Parse(string(href))
		if err != nil || ref.Scheme != "" && ref.Scheme != "https" {
			return
		}
		if u := address.ResolveReference(ref); u.Scheme == "https" && u.Hostname() != "" {
			*list = append(*list, u.String())
		}
	}
	for _, tag := range linkTag.FindAll(body, -1) {
		switch {
		case iconRel.Match(tag):
			add(&icons, tag)
		case touchRel.Match(tag):
			add(&touch, tag)
		}
	}
	return append(icons, touch...)
}

// get reads address and makes an icon of what it answers, or returns nil:
// a page is not an icon, which is the caller's word to sort out.
func (s *Store) get(address string) *Icon {
	body, contentType := s.getBytes(address)
	if body == nil {
		return nil
	}
	if strings.Contains(contentType, "svg") || looksLikeSVG(body) {
		return vector(body)
	}
	if im := decodeIcon(body); im != nil {
		return &Icon{Pixels: im}
	}
	return nil
}

// vector is body as a vector icon, nil when the renderer cannot parse it:
// a picture the client cannot draw is no icon, and the next one the page
// names is the one to take. currentColor the renderer does not know —
// flathub.org draws its icon in it — is no reason to refuse: the drawing
// replaces the keyword with the color of what the icon is drawn on, so
// the vector is tried that way, the same way the drawing will parse it.
func vector(body []byte) *Icon {
	if _, err := oksvg.ReadIconStream(bytes.NewReader(body)); err != nil {
		if _, err := oksvg.ReadIconStream(bytes.NewReader(ReplaceCurrentColor(body, color.NRGBA{}))); err != nil {
			return nil
		}
	}
	return &Icon{Vector: body}
}

// currentColor is the CSS keyword the renderer does not take.
var currentColor = regexp.MustCompile(`(?i)currentColor`)

// ReplaceCurrentColor puts c where the SVG says currentColor — the color
// of whatever the icon is drawn on, which the SVG cannot know. The
// keyword's place is taken in the text, for the parser to read; the
// original is kept by whoever keeps the SVG, and drawn again in another
// color when the theme changes.
func ReplaceCurrentColor(body []byte, c color.NRGBA) []byte {
	hex := []byte(fmt.Sprintf("#%02x%02x%02x", c.R, c.G, c.B))
	return currentColor.ReplaceAll(body, hex)
}

// getBytes reads at most maxBody of what address answers, with its
// Content-Type; nil on any failure: an icon is a decoration, not worth
// telling anyone about.
func (s *Store) getBytes(address string) (body []byte, contentType string) {
	ctx, cancel := context.WithTimeout(context.Background(), fetchTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, ""
	}
	resp, err := traffic.Do(s.client, req, traffic.Resources)
	if err != nil {
		return nil, ""
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, ""
	}
	body, err = io.ReadAll(io.LimitReader(resp.Body, maxBody))
	if err != nil {
		return nil, ""
	}
	return body, resp.Header.Get("Content-Type")
}

// looksLikeSVG says whether body is an SVG, for the sites that answer with
// the wrong Content-Type: a byte-order mark, an XML declaration and
// whitespace may come before the tag, and the tag is the first thing
// after them.
func looksLikeSVG(body []byte) bool {
	if len(body) > 512 {
		body = body[:512]
	}
	body = bytes.TrimLeft(body, "\xef\xbb\xbf \t\r\n")
	if bytes.HasPrefix(body, []byte("<?xml")) {
		if end := bytes.Index(body, []byte("?>")); end >= 0 {
			body = bytes.TrimLeft(body[end+2:], " \t\r\n")
		}
	}
	// The tag's name is svg, not svg-something.
	for _, tag := range [][]byte{[]byte("<svg"), []byte("<SVG")} {
		if bytes.HasPrefix(body, tag) {
			rest := body[len(tag):]
			return len(rest) == 0 || !isNameByte(rest[0])
		}
	}
	return false
}

// isNameByte says whether b may continue an XML name, as of a tag called
// svg-something rather than the svg itself.
func isNameByte(b byte) bool {
	return b == '-' || b == '_' || b == '.' || b == ':' ||
		b >= '0' && b <= '9' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z'
}

// pngMagic and the ICO directory are what decodeIcon tells formats by.
var pngMagic = []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, 0x0a}

// decodeIcon reads an icon in any of the formats sites keep them in: PNG,
// GIF or JPEG, or ICO, whose entries are PNG or BMP pictures. Of ICO's
// entries the largest is taken, as an icon is drawn small and the largest
// scales down the best.
func decodeIcon(body []byte) image.Image {
	if len(body) == 0 {
		return nil
	}
	if im, _, err := image.Decode(bytes.NewReader(body)); err == nil {
		return im
	}
	return decodeICO(body)
}

// decodeICO reads the ICO container: a header of 6 bytes — nothing
// reserved, one for an icon, then how many entries — and a directory of 16
// bytes an entry, each naming a PNG or BMP picture, the BMP one without
// the file's 14-byte header and with the AND mask under the picture
// doubling the DIB's height. What the directory does not spell out —
// width and height of the picture, 0 meaning 256 — is what the mask is
// cropped by.
func decodeICO(body []byte) image.Image {
	if len(body) < 6 || body[0] != 0 || body[1] != 0 || body[2] != 1 || body[3] != 0 {
		return nil
	}
	count := int(binary.LittleEndian.Uint16(body[4:6]))
	var best image.Image
	for i := 0; i < count; i++ {
		if 6+i*16+16 > len(body) {
			break
		}
		entry := body[6+i*16 : 6+i*16+16]
		size := int(binary.LittleEndian.Uint32(entry[8:12]))
		offset := int(binary.LittleEndian.Uint32(entry[12:16]))
		if size <= 0 || offset < 0 || offset+size > len(body) {
			continue
		}
		payload := body[offset : offset+size]
		var im image.Image
		if bytes.HasPrefix(payload, pngMagic) {
			im, _, _ = image.Decode(bytes.NewReader(payload))
		} else {
			im = decodeDIB(payload, entryHeight(entry))
		}
		if best == nil || area(im) > area(best) {
			best = im
		}
	}
	return best
}

// entryHeight is the height the directory spells out for the entry, 0
// meaning 256.
func entryHeight(entry []byte) int {
	if entry[1] == 0 {
		return 256
	}
	return int(entry[1])
}

// decodeDIB reads the BMP picture of an ICO entry, the DIB the directory
// points at, by making the file header the ICO left out around it. The
// DIB's height counts the AND mask under the picture, which is not there
// to decode as rows: the height is what the directory says the picture is.
func decodeDIB(payload []byte, height int) image.Image {
	if len(payload) < 40 || height <= 0 {
		return nil
	}
	dib := int(binary.LittleEndian.Uint32(payload[:4]))
	if dib < 40 || dib > len(payload) {
		return nil
	}
	file := make([]byte, 14+len(payload))
	file[0], file[1] = 'B', 'M'
	binary.LittleEndian.PutUint32(file[2:6], uint32(len(file)))
	binary.LittleEndian.PutUint32(file[10:14], uint32(14+dib))
	copy(file[14:], payload)
	binary.LittleEndian.PutUint32(file[14+8:14+12], uint32(height))
	im, err := bmp.Decode(bytes.NewReader(file))
	if err != nil {
		return nil
	}
	return cutOut(im, payload, dib, height)
}

// cutOut applies the AND mask under the picture as the picture's
// transparency, as Chromium's BMP-in-ICO decoder does: a set bit names a
// pixel that is not of the picture — the cutout of the icons that carry
// no alpha of their own, which without the mask come out on a background
// of black. The mask's rows are bottom-up, the picture's own.
func cutOut(im image.Image, payload []byte, dib, height int) image.Image {
	width := int(int32(binary.LittleEndian.Uint32(payload[4:8])))
	if width <= 0 {
		return im
	}
	bpp := int(binary.LittleEndian.Uint16(payload[14:16]))
	rows := ((width*bpp + 31) / 32) * 4
	palette := 0
	if bpp <= 8 {
		palette = 4 << bpp
		if used := int(binary.LittleEndian.Uint32(payload[32:36])); used > 0 {
			palette = 4 * min(used, 1<<bpp)
		}
	}
	maskRow := ((width + 31) / 32) * 4
	start := dib + palette + rows*height
	if start+height*maskRow > len(payload) {
		// No mask came: the picture stands as it decoded.
		return im
	}
	out := image.NewNRGBA(image.Rect(0, 0, width, height))
	b := im.Bounds()
	for row := 0; row < height; row++ {
		mask := payload[start+row*maskRow:]
		y := height - 1 - row
		for x := 0; x < width && x < b.Dx() && y < b.Dy(); x++ {
			r, g, bl, a := im.At(b.Min.X+x, b.Min.Y+y).RGBA()
			if mask[x/8]>>(7-uint(x%8))&1 == 1 {
				a = 0
			}
			// At is alpha-premultiplied; NRGBA is not.
			p := color.NRGBA{A: uint8(a >> 8)}
			if a > 0 {
				p.R = uint8(r * 255 / a)
				p.G = uint8(g * 255 / a)
				p.B = uint8(bl * 255 / a)
			}
			out.SetNRGBA(x, y, p)
		}
	}
	return out
}

func area(im image.Image) int {
	if im == nil {
		return 0
	}
	b := im.Bounds()
	return b.Dx() * b.Dy()
}

// save keeps the icon beside the settings: a vector one as it came, a
// picture as what was decoded rather than what the site sent — whatever
// it was, what is kept is one format and one picture.
func (s *Store) save(host string, icon *Icon) {
	if s.dir == "" {
		return
	}
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return
	}
	path := filepath.Join(s.dir, fileKey(host))
	write := func(name string, body []byte) bool {
		if os.WriteFile(name+".tmp", body, 0o600) != nil {
			return false
		}
		_ = os.Rename(name+".tmp", name)
		return true
	}
	if icon.Vector != nil {
		if write(path+".svg", icon.Vector) {
			_ = os.Remove(path + ".png")
		}
		return
	}
	var buf bytes.Buffer
	if png.Encode(&buf, icon.Pixels) != nil {
		return
	}
	if write(path+".png", buf.Bytes()) {
		_ = os.Remove(path + ".svg")
	}
}

// read loads the icon saved for host, if there is one.
func (s *Store) read(host string) *Icon {
	if s.dir == "" {
		return nil
	}
	path := filepath.Join(s.dir, fileKey(host))
	if body, err := os.ReadFile(path + ".svg"); err == nil {
		if icon := vector(body); icon != nil {
			return icon
		}
		// A vector the renderer cannot parse — kept by an older version,
		// or drawn by a renderer that changed — is not an icon to serve:
		// the site is asked again.
	}
	body, err := os.ReadFile(path + ".png")
	if err != nil {
		return nil
	}
	im, err := png.Decode(bytes.NewReader(body))
	if err != nil {
		return nil
	}
	return &Icon{Pixels: im}
}

// fileKey is the host as the name of its icon's file: the host itself
// while it is a plain DNS name, and a hash when it is anything else —
// a name that could not be a file's, such as an address with a port.
func fileKey(host string) string {
	safe := host != "" && host != "." && host != ".."
	for _, r := range host {
		if !(r == '-' || r == '.' || (r >= '0' && r <= '9') || (r >= 'a' && r <= 'z')) {
			safe = false
			break
		}
	}
	if safe {
		return host
	}
	sum := sha256.Sum256([]byte(host))
	return hex.EncodeToString(sum[:8])
}
