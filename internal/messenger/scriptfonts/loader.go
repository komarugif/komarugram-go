// SPDX-License-Identifier: Unlicense OR MIT

package scriptfonts

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	giofont "gioui.org/font"

	"komarugram/internal/crash"
	"komarugram/internal/traffic"
	"komarugram/internal/webrelay"
)

const (
	// Every set of fonts given to the themes lays all text out again, so
	// fonts come in sets: one that is here waits settle for others from the
	// disk, patience for those still downloaded, and a set comes no sooner
	// than spacing after another.
	settle   = 100 * time.Millisecond
	patience = 1500 * time.Millisecond
	spacing  = 2 * time.Second

	// After a download that failed the next is tried in retryFirst, then in
	// twice as long each time, up to retryMax.
	retryFirst = 15 * time.Second
	retryMax   = 30 * time.Minute

	// maxDownloads is how many fonts are downloaded at once.
	maxDownloads = 3

	// remembered is how long, in days, a font no text needed is still
	// loaded with the client.
	remembered = 7
)

// state is where a font is.
type state uint8

const (
	idle    state = iota
	wanted        // a text needs it
	loading       // being read or downloaded
	ready         // here, not yet given to the themes
	applied       // the themes have it
	refused       // not what the catalog says: not asked for again
)

// Loader finds out which fonts the text needs, and gets them.
type Loader struct {
	fonts []Font
	dir   string
	// changed is told of new fonts for the themes, off the frame.
	changed func()
	client  *http.Client

	mu sync.Mutex
	// covered tells the characters that need no font of the catalog.
	covered func(rune) bool
	// seen are the characters looked at, those of the first plane a bit
	// each.
	seen      [1 << 10]uint64
	seenAbove map[rune]struct{}
	preferred []int
	states    []state
	faces     []giofont.FontFace
	// absent are the fonts looked for on the disk and not found.
	absent []bool
	// order are the fonts in the order they were needed, and used the last
	// day each was, in days since 1970.
	order   []int
	used    []int
	running bool
	kick    chan struct{}
	retryAt time.Time
	retries int
	now     func() time.Time
}

// New returns a loader of the fonts, which keeps them in dir. changed is
// called, from a goroutine of the loader's, when Faces has more.
func New(fonts []Font, dir string, changed func()) *Loader {
	return &Loader{
		fonts: fonts, dir: dir, changed: changed,
		client:    &http.Client{Timeout: 10 * time.Minute},
		covered:   func(rune) bool { return false },
		seenAbove: map[rune]struct{}{},
		states:    make([]state, len(fonts)),
		faces:     make([]giofont.FontFace, len(fonts)),
		absent:    make([]bool, len(fonts)),
		used:      make([]int, len(fonts)),
		kick:      make(chan struct{}, 1),
		now:       time.Now,
	}
}

// Configure tells the loader which characters the fonts of the client have,
// and the user's languages, the first before the others: they choose
// between the shapes of the Han characters.
func (l *Loader) Configure(covered func(rune) bool, languages []string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.covered, l.preferred = covered, preferred(l.fonts, languages)
	clear(l.seen[:])
	clear(l.seenAbove)
}

// Note looks at the first character of text, the rest being what follows
// it, and asks for the font of its script if no other has it. It is called
// for every character laid out, from the windows' frames.
func (l *Loader) Note(text []rune) {
	if len(text) == 0 || text[0] < 0x80 || text[0] > 0x10FFFF {
		return
	}
	r := text[0]
	l.mu.Lock()
	defer l.mu.Unlock()
	if r < 0x10000 {
		word, bit := &l.seen[r>>6], uint64(1)<<(r&63)
		if *word&bit != 0 {
			return
		}
		*word |= bit
	} else {
		if _, ok := l.seenAbove[r]; ok {
			return
		}
		l.seenAbove[r] = struct{}{}
	}
	if l.covered(r) {
		return
	}
	usable := func(i int) bool { return l.states[i] != refused }
	held := func(i int) bool { return l.states[i] != idle && l.states[i] != refused }
	i := pick(l.fonts, l.preferred, r, text, usable, held)
	if i < 0 {
		return
	}
	if !slices.Contains(l.order, i) {
		l.order = append(l.order, i)
	}
	if today := l.today(); l.used[i] != today {
		l.used[i] = today
		l.wake()
	}
	if l.states[i] == idle {
		l.states[i] = wanted
		l.wake()
	}
}

func (l *Loader) today() int { return int(l.now().Unix() / (24 * 60 * 60)) }

// wake starts the goroutine that gets the fonts, or has it look again. The
// lock is held.
func (l *Loader) wake() {
	if !l.running {
		l.running = true
		go l.run()
		return
	}
	select {
	case l.kick <- struct{}{}:
	default:
	}
}

// Retry tries the downloads that failed at once: the network is back.
func (l *Loader) Retry() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.retryAt, l.retries = time.Time{}, 0
	if l.running {
		l.wake()
	}
}

// drawn are the fonts the themes have: those of one script, in the order of
// the catalog, and those of the Han characters, from the one that draws a
// character first to the last, the languages of the user before the others,
// these as they were needed. The lock is held.
func (l *Loader) drawn() (scripts, han []int) {
	for i, s := range l.states {
		if s == applied && l.fonts[i].Lang == "" {
			scripts = append(scripts, i)
		}
	}
	for _, i := range slices.Concat(l.preferred, l.order) {
		if l.states[i] == applied && l.fonts[i].Lang != "" && !slices.Contains(han, i) {
			han = append(han, i)
		}
	}
	return scripts, han
}

// Key tells one set of fonts from another, the same in every run for the
// same set; "" for none.
func (l *Loader) Key() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	scripts, han := l.drawn()
	var ids []string
	for _, i := range slices.Concat(scripts, han) {
		ids = append(ids, l.fonts[i].SHA256)
	}
	return strings.Join(ids, ",")
}

// Faces are the fonts for the themes, each for the characters of its own.
func (l *Loader) Faces() []giofont.FontFace {
	l.mu.Lock()
	defer l.mu.Unlock()
	scripts, han := l.drawn()
	var out []giofont.FontFace
	add := func(i int, runes Runes) {
		f := limit(l.faces[i], runes)
		// A name of its own: the shaper tells faces apart by their family
		// and style, and the user's font may be of the same.
		f.Font.Typeface = giofont.Typeface("Script " + l.fonts[i].ID)
		out = append(out, f)
	}
	for _, i := range scripts {
		add(i, l.fonts[i].Runes)
	}
	for n, i := range han {
		runes := l.fonts[i].Runes
		for _, before := range han[:n] {
			runes = runes.Without(l.fonts[before].Runes)
		}
		add(i, runes)
	}
	return out
}

// result is what came of getting a font.
type result struct {
	i    int
	face giofont.FontFace
	err  error
	// fetched is set when the network answered.
	fetched bool
}

var (
	// errRefused is the error of a font there is no use asking for again.
	errRefused = errors.New("refused")
	// errLater is that of one not on the disk, while downloads wait.
	errLater = errors.New("later")
)

// run gets the fonts wanted, for as long as the client runs.
func (l *Loader) run() {
	defer crash.Recover("script fonts", func(*crash.Panic) {
		l.mu.Lock()
		defer l.mu.Unlock()
		// The fonts under way are not tried again: one of them may be what
		// panicked. The next text that needs another starts anew.
		for i, s := range l.states {
			if s == loading || s == wanted || s == ready {
				l.states[i] = refused
			}
		}
		l.running = false
	})
	results := make(chan result, len(l.fonts))
	var (
		pending         int
		first, lastTime time.Time
		saved           string
	)
	for {
		start, waiting, count := l.take(maxDownloads - pending)
		for _, i := range start {
			pending++
			go l.get(i, results)
		}
		if count == 0 {
			first = time.Time{}
		} else if first.IsZero() {
			first = l.now()
		}

		var until time.Time
		if count > 0 {
			until = first.Add(settle)
			if pending > 0 {
				until = first.Add(patience)
			}
			if next := lastTime.Add(spacing); next.After(until) {
				until = next
			}
			if !l.now().Before(until) {
				l.apply()
				lastTime = l.now()
				l.changed()
				continue
			}
		} else if waiting {
			until = l.retryTime()
		}
		saved = l.remember(saved)

		var alarm <-chan time.Time
		var timer *time.Timer
		if !until.IsZero() {
			timer = time.NewTimer(max(time.Millisecond, until.Sub(l.now())))
			alarm = timer.C
		}
		select {
		case r := <-results:
			pending--
			l.settled(r)
		case <-alarm:
		case <-l.kick:
		}
		if timer != nil {
			timer.Stop()
		}
	}
}

// take marks up to n of the fonts wanted as loading and returns them,
// whether others wait for the next try, and how many are ready.
func (l *Loader) take(n int) (start []int, waiting bool, count int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	later := l.now().Before(l.retryAt)
	for i, s := range l.states {
		switch s {
		case ready:
			count++
		case wanted:
			if len(start) >= n {
				continue
			}
			// While downloads wait, only what was not looked for on the
			// disk is.
			if later && l.absent[i] {
				waiting = true
				continue
			}
			l.states[i] = loading
			start = append(start, i)
		}
	}
	return start, waiting, count
}

func (l *Loader) retryTime() time.Time {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.retryAt
}

// apply gives the fonts that are ready to the themes.
func (l *Loader) apply() {
	l.mu.Lock()
	defer l.mu.Unlock()
	for i, s := range l.states {
		if s == ready {
			l.states[i] = applied
		}
	}
}

// settled takes what came of a font.
func (l *Loader) settled(r result) {
	l.mu.Lock()
	defer l.mu.Unlock()
	name := l.fonts[r.i].Family
	switch {
	case r.err == nil:
		l.states[r.i], l.faces[r.i] = ready, r.face
		if r.fetched {
			l.retries, l.retryAt = 0, time.Time{}
		}
	case errors.Is(r.err, errLater):
		l.states[r.i] = wanted
		l.absent[r.i] = true
	case errors.Is(r.err, errRefused):
		log.Printf("font %s: %v", name, r.err)
		l.states[r.i] = refused
		// The characters it was for may have another font.
		clear(l.seen[:])
		clear(l.seenAbove)
	default:
		l.states[r.i] = wanted
		l.absent[r.i] = true
		if l.now().Before(l.retryAt) {
			// Another download failed with it.
			return
		}
		delay := retryMax
		if l.retries < 7 {
			delay = min(retryMax, retryFirst<<l.retries)
		}
		l.retries++
		l.retryAt = l.now().Add(delay)
		log.Printf("font %s: %v; again in %v", name, r.err, delay)
	}
}

func (l *Loader) get(i int, results chan<- result) {
	defer crash.Recover("script font", func(*crash.Panic) { results <- result{i: i, err: errRefused} })
	face, err := l.fromDisk(i)
	if err == nil {
		results <- result{i: i, face: face}
		return
	}
	if l.now().Before(l.retryTime()) {
		results <- result{i: i, err: errLater}
		return
	}
	face, err = l.download(i)
	results <- result{i: i, face: face, err: err, fetched: err == nil}
}

// magics start a font's file: TrueType's, and OpenType's with CFF outlines.
var magics = []string{"\x00\x01\x00\x00", "OTTO"}

// path is the font's file: another version of it is another file.
func (l *Loader) path(i int) string {
	f := l.fonts[i]
	return filepath.Join(l.dir, f.ID+"-"+f.SHA256[:16]+filepath.Ext(f.URL))
}

// fromDisk reads a font kept before. Its hash was checked before it was
// written, whole or not at all.
func (l *Loader) fromDisk(i int) (giofont.FontFace, error) {
	path := l.path(i)
	info, err := os.Stat(path)
	if err != nil {
		return giofont.FontFace{}, err
	}
	if info.Size() != l.fonts[i].Size {
		return giofont.FontFace{}, errors.New("of another size")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return giofont.FontFace{}, err
	}
	return parse(data)
}

// download fetches a font, checks it and keeps it.
func (l *Loader) download(i int) (giofont.FontFace, error) {
	f := l.fonts[i]
	fail := func(err error) (giofont.FontFace, error) { return giofont.FontFace{}, err }
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, webrelay.Address(f.URL), nil)
	if err != nil {
		return fail(err)
	}
	resp, err := traffic.Do(l.client, req, traffic.Resources)
	if err != nil {
		return fail(err)
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500:
		return fail(errors.New(resp.Status))
	case resp.StatusCode != http.StatusOK:
		// Such as from a server without the relay.
		return fail(fmt.Errorf("%s: %w", resp.Status, errRefused))
	}
	// Hashed as it comes, a piece at a time: in a browser one goroutine at
	// work holds the page.
	data := make([]byte, f.Size)
	sum := sha256.New()
	for n := 0; n < len(data); {
		m, err := io.ReadFull(resp.Body, data[n:min(len(data), n+256<<10)])
		if n += m; err != nil {
			if n < 4 || !slices.Contains(magics, string(data[:4])) {
				// A page of a server's, say, that has no such file.
				return fail(fmt.Errorf("not a font: %w", errRefused))
			}
			return fail(fmt.Errorf("after %d bytes: %w", n, err))
		}
		sum.Write(data[n-m : n])
	}
	if n, _ := resp.Body.Read(make([]byte, 1)); n > 0 || hex.EncodeToString(sum.Sum(nil)) != f.SHA256 {
		return fail(fmt.Errorf("not the font expected: %w", errRefused))
	}
	face, err := parse(data)
	if err != nil {
		return fail(fmt.Errorf("%v: %w", err, errRefused))
	}
	// Not kept, it is downloaded again in the next run.
	if err := writeFile(l.path(i), data); err != nil {
		log.Printf("keep font %s: %v", f.Family, err)
	}
	return face, nil
}

// writeFile writes a file whole or not at all.
func writeFile(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".tmp-")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(data)
	if err == nil {
		err = tmp.Sync()
	}
	if closed := tmp.Close(); err == nil {
		err = closed
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// use is a font in the record of those used.
type use struct {
	ID string `json:"id"`
	// Day is the last day a text needed it, in days since 1970.
	Day int `json:"day"`
}

const recordName = "used.json"

// remember writes down the fonts used, in the order they were needed,
// unless that is what was saved last; it returns what is saved now.
func (l *Loader) remember(saved string) string {
	l.mu.Lock()
	uses := []use{}
	for _, i := range l.order {
		// One not here is not used yet.
		if l.states[i] == applied {
			uses = append(uses, use{l.fonts[i].ID, l.used[i]})
		}
	}
	l.mu.Unlock()
	data, err := json.Marshal(uses)
	if err != nil || len(uses) == 0 || string(data) == saved {
		return saved
	}
	if err := writeFile(filepath.Join(l.dir, recordName), data); err != nil {
		log.Printf("fonts used: %v", err)
	}
	return string(data)
}

// Preload reads the fonts that the text needed in the last days, and are on
// the disk, before the first frame: the history is then laid out once, with
// the heights it had. It fetches nothing.
func (l *Loader) Preload() {
	data, err := os.ReadFile(filepath.Join(l.dir, recordName))
	if err != nil {
		return
	}
	var uses []use
	if json.Unmarshal(data, &uses) != nil {
		return
	}
	for _, u := range uses {
		i := slices.IndexFunc(l.fonts, func(f Font) bool { return f.ID == u.ID })
		if i < 0 || u.Day < l.today()-remembered {
			continue
		}
		face, err := l.fromDisk(i)
		if err != nil {
			continue
		}
		l.hold(i, u.Day, face)
	}
}

// hold keeps a font read by Preload.
func (l *Loader) hold(i, day int, face giofont.FontFace) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.states[i] != idle {
		return
	}
	l.states[i], l.faces[i], l.used[i] = applied, face, day
	l.order = append(l.order, i)
}
