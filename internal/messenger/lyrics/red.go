// SPDX-License-Identifier: Unlicense OR MIT

package lyrics

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"komarugram/internal/traffic"
)

const UserAgent = "komarugram-go/0.1 (https://github.com/komarugif/komarugram-go; komarugif@gmail.com)"

var ErrMissing = errors.New("no lyrics")
var ErrOffline = errors.New("lyrics network unavailable")
var ErrLimited = errors.New("lyrics requests rate limited")

type Track struct {
	MediaID, Title, Artist string
	Duration               time.Duration
}
type Recording struct {
	ISRC, Title, Artist, Album string
	Duration                   float64
}

var validISRC = regexp.MustCompile(`^[A-Z]{2}[A-Z0-9]{3}[0-9]{7}$`)

func (r Recording) URL() string {
	if !validISRC.MatchString(r.ISRC) {
		return ""
	}
	return "https://lrc.red/s/" + r.ISRC
}

type Client struct {
	base  string
	http  *http.Client
	mu    sync.Mutex
	retry time.Time
}

var Red = &Client{base: "https://lrc.red", http: &http.Client{Timeout: 12 * time.Second}}

func (c *Client) get(ctx context.Context, path string, limit int64) ([]byte, error) {
	c.mu.Lock()
	wait := time.Now().Before(c.retry)
	c.mu.Unlock()
	if wait {
		return nil, ErrLimited
	}
	req, err := http.NewRequestWithContext(ctx, "GET", c.base+path, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", UserAgent)
	res, err := traffic.Do(c.http, req, traffic.Resources)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		var netErr net.Error
		if errors.As(err, &netErr) {
			return nil, ErrOffline
		}
		return nil, err
	}
	defer res.Body.Close()
	switch res.StatusCode {
	case 200:
	case 404, 204:
		return nil, ErrMissing
	case 429:
		until := time.Now().Add(time.Minute)
		raw := res.Header.Get("Retry-After")
		if n, e := strconv.ParseUint(raw, 10, 31); e == nil {
			until = time.Now().Add(time.Duration(n) * time.Second)
		} else if date, e := http.ParseTime(raw); e == nil {
			until = date
		}
		c.mu.Lock()
		if until.After(c.retry) {
			c.retry = until
		}
		c.mu.Unlock()
		return nil, ErrLimited
	default:
		return nil, fmt.Errorf("lrc.red: HTTP %d", res.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if int64(len(b)) > limit {
		return nil, errors.New("lyrics response too large")
	}
	return b, err
}

func normalize(s string) string {
	return strings.Join(strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsNumber(r) }), " ")
}
func (c *Client) Search(ctx context.Context, t Track) ([]Recording, bool, error) {
	if strings.TrimSpace(t.Title) == "" {
		return nil, false, ErrMissing
	}
	b, err := c.get(ctx, "/search.json?"+url.Values{"q": {strings.TrimSpace(t.Artist + " " + t.Title)}}.Encode(), 512<<10)
	if err != nil {
		return nil, false, err
	}
	var page struct{ Hits []Recording }
	if err = json.Unmarshal(b, &page); err != nil {
		return nil, false, err
	}
	var hits []Recording
	seen := map[string]bool{}
	title, artist := normalize(t.Title), normalize(t.Artist)
	exact := func(r Recording) bool {
		return title == normalize(r.Title) && artist != "" && artist == normalize(r.Artist) && t.Duration > 0 && r.Duration > 0 && math.Abs(r.Duration-t.Duration.Seconds()) <= 3
	}
	for _, r := range page.Hits {
		if !validISRC.MatchString(r.ISRC) || seen[r.ISRC] || r.Title == "" {
			continue
		}
		seen[r.ISRC] = true
		hits = append(hits, r)
	}
	if len(hits) == 0 {
		return nil, false, ErrMissing
	}
	sort.SliceStable(hits, func(i, j int) bool {
		if exact(hits[i]) != exact(hits[j]) {
			return exact(hits[i])
		}
		return math.Abs(hits[i].Duration-t.Duration.Seconds()) < math.Abs(hits[j].Duration-t.Duration.Seconds())
	})
	return hits, exact(hits[0]) && (len(hits) == 1 || !exact(hits[1])), nil
}

func (c *Client) Text(ctx context.Context, r Recording) (string, error) {
	if r.URL() == "" {
		return "", ErrMissing
	}
	path := "/s/" + r.ISRC
	b, err := c.get(ctx, path+".json", 256<<10)
	if err != nil {
		return "", err
	}
	var meta struct{ Files struct{ LRC, TTML string } }
	if err = json.Unmarshal(b, &meta); err != nil {
		return "", err
	}
	if meta.Files.LRC != "" {
		b, err = c.get(ctx, path+".lrc", MaxText)
		if parsed := Parse(string(b)); err == nil && parsed.Timed && parsed.hasText() {
			return string(b), nil
		}
		if err != nil && !errors.Is(err, ErrMissing) {
			return "", err
		}
	}
	if meta.Files.TTML != "" {
		b, err = c.get(ctx, path+".ttml", 512<<10)
		if err != nil {
			return "", err
		}
		// Untimed TTML keeps the text of each paragraph, including nested spans.
		dec := xml.NewDecoder(strings.NewReader(string(b)))
		var out strings.Builder
		depth := 0
		for {
			tok, e := dec.Token()
			if e == io.EOF {
				break
			}
			if e != nil {
				return "", e
			}
			switch x := tok.(type) {
			case xml.StartElement:
				if depth > 0 || x.Name.Local == "p" {
					depth++
					if x.Name.Local == "br" {
						out.WriteByte('\n')
					}
				}
			case xml.EndElement:
				if depth > 0 {
					depth--
					if depth == 0 {
						out.WriteByte('\n')
					}
				}
			case xml.CharData:
				if depth > 0 {
					out.Write(x)
				}
			}
			if out.Len() > MaxText {
				return "", errors.New("lyrics text too large")
			}
		}
		if text := strings.TrimSpace(out.String()); text != "" {
			return text, nil
		}
	}
	return "", ErrMissing
}
