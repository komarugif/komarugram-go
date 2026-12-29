// SPDX-License-Identifier: Unlicense

// Package chatmedia owns bounded, visible-only media workers. Decrypted
// originals never need a temporary file: ffmpeg and the external player read a private loopback stream.
package chatmedia

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/stills"
	"komarugram/internal/pagevideo"
	"komarugram/pkg/h264"
	"komarugram/pkg/hwvideo"
	"komarugram/pkg/lottie"
	"komarugram/pkg/mediacodec"
	"komarugram/pkg/mp4"
	"komarugram/pkg/player"
	"komarugram/pkg/resample"
	"komarugram/pkg/video"
	"komarugram/pkg/vp9"

	_ "komarugram/pkg/webp"
)

type Source interface {
	Media(context.Context, model.Message) ([]byte, error)
}
type entry struct {
	mu    sync.Mutex
	frame image.Image
	// textColor: the custom emoji is drawn in the text's color; see
	// TextColored.
	textColor bool
	still     image.Image
	wasm      bool
	ffmpeg    string
	// hardwareGIF plays the GIF with the decoder of the GPU, in the helper
	// (playGIFHardware), before any other: a GIF of the list of saved ones.
	hardwareGIF bool
	// systemGIF plays the GIF with a decoder of the system's, and systemSticker
	// a video sticker; what one fails on plays in the sandbox.
	systemGIF, systemSticker bool
	// sandboxGIF plays the GIF with the H.264 decoder in its sandbox, for
	// want of an FFmpeg.
	sandboxGIF bool
	wake       chan struct{}
	// check is the ticker offer waits for a picture to be taken with, kept
	// rather than made for each picture; only the entry's worker uses it.
	check             *time.Ticker
	clip              *stickerClip
	err               error
	seen              uint64
	animated          bool
	caching           bool
	animate           bool
	played            uint64 // the frame a view last asked e to animate in
	heldAt            uint64 // the frame a view last held e in
	held              bool   // stopped where it is, to play on from there
	cancel            context.CancelFunc
	expired           bool
	preview           image.Image
	downloaded, total int64
	lastProgress      time.Time
	lastVisible       time.Time
	cancelled         bool
	// automatic is set for media nobody asked for (SetAutomatic), and
	// refused once the source would not download them so: they wait for
	// Retry, as cancelled ones do.
	automatic, refused bool
	// fetching is set while its data come from the network, whatever shows
	// meanwhile.
	fetching bool
	// offered is set by OfferLoad; UI thread only.
	offered bool
	// waiting is set once a GIF is ready to play; one with no thumbnail
	// shows nothing until then, and is not loading.
	waiting bool
	// sticker marks a sticker or custom emoji, whose small still is kept
	// beyond the manager's limit.
	sticker bool
	// box is the requested pixel size; it never changes after the entry is
	// created. A larger request replaces the entry.
	box   image.Point
	cover bool
	// clipStart is when the loop played on the UI's clock started, zero
	// while it stands still; clipAt is where in the loop it stopped.
	clipStart time.Time
	clipAt    time.Duration
	// pending is the next picture of an animation a worker plays for a
	// manager on the frame's clock, to show from pendingAt; consumed tells
	// the worker it was taken. worker is set while the worker plays it.
	pending   image.Image
	pendingAt time.Time
	consumed  chan struct{}
	worker    bool
	// taken is the frame that took a picture last (takeWorkerFrame).
	taken uint64
	// every is every how many ticks the worker shows a picture.
	every int64
	// Frame numbers include completed cycles. The last image of a loop is
	// kept separately once a hovered view needs to stop there.
	frameNumber, pendingNumber int64
	loopFrames                 int64
	lottieLoop                 bool
	wantLoopEnd                atomic.Bool
	loopEnd                    image.Image
	// fullRate lets the animation show 60 pictures a second.
	fullRate bool
	// position is where in its loop a GIF's worker is, and seekTo, when
	// seekSet, where it is to go next (SeekGIF).
	position time.Duration
	seekTo   time.Duration
	seekSet  bool
	// page plays a GIF with a <video> of the page, in a browser; frame is
	// then the still under it (page_gif.go).
	page *pagevideo.Clip
}

// resumeAt is where a GIF's worker that starts plays from: where it was
// asked to go, or where it stood, held; ok is false for the start.
func (e *entry) resumeAt() (at time.Duration, ok bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.seekSet {
		e.seekSet = false
		return e.seekTo, true
	}
	return e.position, e.held && e.position > 0
}

// takeSeek is where a GIF's worker is asked to go, once.
func (e *entry) takeSeek() (time.Duration, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if !e.seekSet {
		return 0, false
	}
	e.seekSet = false
	return e.seekTo, true
}

// setPosition is where the GIF's worker is now.
func (e *entry) setPosition(at time.Duration) {
	e.mu.Lock()
	e.position = at
	e.mu.Unlock()
}

type Manager struct {
	private  bool // SetPrivate
	activity *model.MediaActivity
	revision uint64
	// loadingSeen counts the media asked for that were still loading,
	// since LoadingSeen was last called.
	loadingSeen int
	// wasm plays video stickers in the VP9 sandbox, and gifWASM GIFs and
	// animated avatars in the H.264 one, even with an FFmpeg.
	wasm, gifWASM                 bool
	ffmpeg                        string
	retainAnimations              time.Duration
	byteLimit                     int64
	limit, imageSize, videoHeight int
	generation                    uint64
	ctx                           context.Context
	cancel                        context.CancelFunc
	source                        Source
	changed                       func()
	entries                       map[string]*entry // UI thread only
	cancelled                     map[string]bool
	sem                           chan struct{}
	// loops are the slots of small Lottie loops being drawn: apart from sem,
	// which downloads hold too.
	loops chan struct{}
	// drewLoop is what SetRelease gave.
	drewLoop func()
	wg       sync.WaitGroup
	playing  atomic.Bool
	// played is the message the external player plays, and player the
	// player once it is open, for a timestamp to move it; playMu guards
	// both.
	playMu sync.Mutex
	// handed stops serving the file handed to another app last (handOver).
	handed context.CancelFunc
	played model.MessageKey
	player player.Player
	// dropLoops, when set, drops the loops of stickers off screen at the
	// end of the frame, and is told the bytes freed.
	dropLoops func(freed int64)
	lottie    codec[*lottie.Runtime]
	vp9       codec[*vp9.Runtime]
	avc       codec[*h264.Runtime]
	// openSystem starts a decoder of the system's for an MP4 GIF, nil where
	// there are none: Android's codecs. systemFailed are the media, by ID,
	// the log has told it failed on.
	openSystem   func(ctx context.Context, file *mp4.File) (gifVideo, error)
	systemFailed sync.Map
	// sandboxGIFs is set when GIFs play in the H.264 sandbox, one at a
	// time, on hover: when chosen, or when no FFmpeg is found.
	// ffmpegChecked is whether the search was made for the FFmpeg
	// configured.
	sandboxGIFs, ffmpegChecked bool
	// ffmpegGIFs are the GIFs, by media ID, the user chose to play with
	// FFmpeg, out of the sandbox, which cannot play them
	// (PlayGIFWithFFmpeg).
	ffmpegGIFs map[string]bool
	// paused stops every animation where it is; UI thread only.
	paused bool
	// holding stops the media asked for where they are; UI thread only.
	holding bool
	// quiet makes the media asked for start nothing (SetQuiet); UI thread
	// only.
	quiet bool
	// deferring makes the media asked for that have no entry yet start no
	// load, but show as loading (SetDeferring); deferred counts them since
	// Deferred was last called. UI thread only.
	deferring bool
	deferred  int
	// automatic marks the media asked for as asked for by nobody
	// (SetAutomatic); wanted are those the user asked for since, by object.
	// autoRevision is the source's when the media refused were asked for.
	// UI thread only.
	automatic    bool
	wanted       map[string]bool
	autoRevision uint64
	// held keeps the blurred previews of the media deferring held back,
	// by id: they cost no download, and show meanwhile.
	held map[string]image.Image
	// stopped are the GIFs the user paused, and seeks where those not
	// loaded are to start, by media ID; UI thread only.
	stopped map[string]bool
	seeks   map[string]time.Duration
	// Only views that use hover playback have an entry here.
	hoverLoops map[any]hoverLoop
	// uiClips plays decoded loops on the UI's clock: each frame shows the
	// picture of its own time, and the next is scheduled by NextFrame, so
	// that any number of loops wake the window once per picture. Emoji
	// statuses, few, small and often on screen, play so. now is the time of
	// the frame being drawn, next when it is to be drawn again.
	uiClips   bool
	now, next time.Time
	// clocked is set while the view draws on the frame's clock and asks
	// for NextFrame: workers then leave their pictures for the frames due,
	// instead of waking the window for each.
	clocked atomic.Bool
	// rows are the rows of GIFs played by one FFmpeg each (GIFRow), by
	// rowKey, and rowsFailed those that failed, by rowIDs, whose GIFs play
	// one by one; UI thread only.
	rows       map[string]*gifRow
	rowsFailed map[string]bool
	rowFiles   rowFiles
	// hardware decodes the GIFs of the list of saved ones on the GPU, nil
	// when it does not; hardwareGIFs are those GIFs, by media ID, UI thread
	// only (hardware.go).
	hardware       *hwvideo.Client
	hardwareGIFs   map[string]bool
	hardwareFailed sync.Map
}

func New(source Source, changed func()) *Manager {
	ctx, cancel := context.WithCancel(context.Background())
	m := &Manager{ctx: ctx, cancel: cancel, source: source, changed: changed, limit: 24, imageSize: 1024, videoHeight: 384, byteLimit: 96 << 20, entries: map[string]*entry{}, cancelled: map[string]bool{}, sem: make(chan struct{}, 4), loops: make(chan struct{}, 4), rowsFailed: map[string]bool{}}
	if src, ok := source.(model.MediaActivitySource); ok {
		m.activity = src.MediaActivity()
		m.revision = m.activity.Revision()
	}
	if src, ok := source.(model.AutoRevision); ok {
		m.autoRevision = src.AutoRevision()
	}
	m.lottie.open = lottie.NewRuntime
	m.vp9.open = vp9.NewRuntime
	m.avc.open = newAVCRuntime
	if mediacodec.Supported {
		m.openSystem = openSystemVideo
	}
	return m
}

// SetRelease sets what gives memory back to the system a while after it was
// called last, as appwindow's MemoryReleaser does. It is called for each
// small Lottie loop drawn: a chat of many custom emoji leaves hundreds of
// megabytes of garbage of their sandboxes in a moment, which the Go runtime
// returns only gradually. It is called before any media is asked for.
func (m *Manager) SetRelease(release func()) { m.drewLoop = release }

// TextColored tells whether msg's custom emoji is drawn in the color of
// the text around it: its frames are its shape, for the caller to color.
// It is known by the time its first frame is.
func (m *Manager) TextColored(msg model.Message) bool {
	if msg.Media == nil {
		return false
	}
	e := m.entries[msg.Media.ID]
	if e == nil {
		return false
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.textColor
}

func (m *Manager) Frame(msg model.Message, animate bool) (image.Image, error) {
	return m.frame(msg, animate, image.Point{}, false, false, nil)
}

// decodeStep rounds requested sizes up, so that resizing a window by a few
// pixels does not decode a picture again.
const decodeStep = 128

// box returns the size a still image is decoded for: the request rounded up,
// within the manager's limit. No request means the limit itself.
func (m *Manager) box(want image.Point) image.Point {
	if want.X <= 0 || want.Y <= 0 {
		return image.Pt(m.imageSize, m.imageSize)
	}
	up := func(v int) int { return min(m.imageSize, (v+decodeStep-1)/decodeStep*decodeStep) }
	return image.Pt(up(want.X), up(want.Y))
}

// Animated stickers use a small size step. A 56px grid cell becomes 64px,
// without restarting the decoder for every pixel of a window resize. A media
// whose ID ends in "@pixels", as the custom emoji of the badges beside names
// do, is shown in just that size, which does not change with the window: it
// is decoded in exactly it, as a picture drawn at another size is resampled
// and blurred.
func (m *Manager) animationBox(msg model.Message, want image.Point) image.Point {
	const step = 16
	if want.X > 0 && want.Y > 0 && strings.Contains(msg.Media.ID, "@") {
		return want
	}
	maxSide := min(m.imageSize, 512)
	if msg.Media.MIMEType == "application/x-tgsticker" || msg.Media.MIMEType == "application/x-custom-emoji" {
		maxSide = min(maxSide, 256)
	}
	if want.X <= 0 || want.Y <= 0 {
		return image.Pt(maxSide, maxSide)
	}
	up := func(v int) int { return min(maxSide, (v+step-1)/step*step) }
	return image.Pt(up(want.X), up(want.Y))
}

// CheapToPlay reports whether media shown in want pixels plays without
// starting a costly decoder: a Lottie sticker, which the WASM runtime draws
// in the process, or a video sticker whose loop is decoded already.
func (m *Manager) CheapToPlay(msg model.Message, want image.Point, cover bool) bool {
	if m == nil || msg.Media == nil {
		return false
	}
	if msg.Media.MIMEType == "application/x-tgsticker" || msg.Media.MIMEType == "application/x-custom-emoji" {
		return true
	}
	e := m.entries[msg.Media.ID]
	if e == nil {
		return false
	}
	box := m.animationBox(msg, want)
	e.mu.Lock()
	defer e.mu.Unlock()
	// A larger view drops the loop, as frame does.
	return e.clip != nil && box.X <= e.box.X && box.Y <= e.box.Y && (!cover || e.cover)
}

func (m *Manager) frame(msg model.Message, animate bool, want image.Point, cover, fullRate bool, hover *HoverPlayback) (image.Image, error) {
	if msg.Media == nil {
		return nil, nil
	}
	key := msg.Media.ID
	if m.quiet {
		// What has loaded shows as it is; nothing starts, and nothing is
		// counted as seen.
		e := m.entries[key]
		if e == nil {
			return nil, nil
		}
		e.mu.Lock()
		defer e.mu.Unlock()
		if e.frame == nil && e.still != nil {
			return e.still, e.err
		}
		return e.frame, e.err
	}
	if m.deferring && m.entries[key] == nil {
		// Not asked for before: no load starts, and it shows as loading,
		// as a first call does anyway.
		m.deferred++
		m.holdPreview(msg)
		return nil, nil
	}
	box := m.box(want)
	animatedSticker := msg.Media.MIMEType == "application/x-tgsticker" || msg.Media.MIMEType == "application/x-custom-emoji" || msg.Kind == model.MessageSticker && msg.Media.MIMEType == "video/webm"
	if animatedSticker {
		box = m.animationBox(msg, want)
	}
	e := m.entries[key]
	var restart bool
	var grown bool
	if e != nil {
		e.mu.Lock()
		// A smaller decoded image is replaced when the view grows; the old
		// frame stays on screen meanwhile. A GIF too: it is decoded to the
		// size of its view, and the tile of the panel of GIFs, which shares
		// the manager, asked for it first when it was sent from there.
		// One the page plays is of no size.
		grown = e.page == nil && (!e.animated || animatedSticker || msg.Kind == model.MessageGIF) && (box.X > e.box.X || box.Y > e.box.Y || cover && !e.cover)
		restart = e.expired || grown && (e.frame != nil || e.err != nil)
		if grown {
			// Decoded for both views, the smaller and the larger, the one
			// that covers and the one that fits: decoded for the last to
			// ask, two views of it would start it over in turn, for ever.
			// A single photo and an album tile may share a cache entry so.
			box = image.Pt(max(box.X, e.box.X), max(box.Y, e.box.Y))
			cover = cover || e.cover
		}
		e.mu.Unlock()
	}
	if e == nil || restart {
		var previous, preview, still image.Image
		var clip *stickerClip
		var textColor bool
		// position is where a GIF decoded again for a larger view was.
		var position time.Duration
		wasm := m.wasm
		if restart {
			e.cancel()
			e.mu.Lock()
			previous, preview, still = e.frame, e.preview, e.still
			if grown {
				position = e.position
			}
			// A clip kept is played without the emoji asked for again,
			// which alone tells its color.
			textColor = e.textColor
			wasm = wasm || e.wasm
			if !grown {
				clip = e.clip
			} else {
				still = nil
			}
			e.mu.Unlock()
		}
		if e == nil && m.heavyEntries() >= m.limit {
			// The limit bounds what stays cached off screen, not what is
			// on screen: a sticker panel shows more than it keeps. When
			// everything was drawn a frame ago, the cache grows, and
			// EndFrame shrinks it once media leaves the screen.
			m.evict(true)
		}
		// A preview shown while the load was held back stays until the load
		// brings its own, not to blink.
		if preview == nil {
			preview = m.held[key]
		}
		ctx, cancel := context.WithCancel(m.ctx)
		if m.activity != nil {
			ctx = m.activity.DownloadContext(ctx)
		}
		e = &entry{wake: make(chan struct{}, 1), consumed: make(chan struct{}, 1), wasm: wasm, ffmpeg: m.ffmpeg, systemGIF: m.systemGIFs(), systemSticker: m.openSystem != nil && !wasm, hardwareGIF: m.hardwareGIFs[key], sandboxGIF: (m.systemGIFs() || m.SandboxGIFs()) && !m.ffmpegGIFs[key], seen: m.generation, animate: animate, cancel: cancel, cancelled: m.cancelled[key], automatic: m.asksNobody(msg), frame: previous, preview: preview, still: still, clip: clip, textColor: textColor, box: box, cover: cover, sticker: animatedSticker || msg.Kind == model.MessageSticker}
		m.entries[key] = e
		if at, ok := m.seeks[key]; ok {
			delete(m.seeks, key)
			e.seekTo, e.seekSet = at, true
		} else if position > 0 {
			// It plays on from there, not from its start.
			e.seekTo, e.seekSet, e.position = position, true, position
		}
		// The loader takes a copy of its own: captured, msg itself would be
		// moved to the heap on every call, every frame, for each picture.
		loading := msg
		m.wg.Go(func() {
			defer crash.Recover("chatmedia load "+key, func(p *crash.Panic) {
				e.mu.Lock()
				e.err = p
				e.mu.Unlock()
				m.changed()
			})
			m.load(ctx, e, loading)
		})
	}
	// asked is whether the view plays it: one that asked for its still
	// gets the still, whatever another view of it plays.
	hold := m.paused || m.holding || m.stopped[key]
	e.mu.Lock()
	defer e.mu.Unlock()
	// The old frame remains drawable while a larger photo is decoding.
	// Record that here, while holding the lock for the frame being returned:
	// the decoder can finish before status inspects the entry again.
	if msg.Kind == model.MessagePhoto && !e.animated && e.frame != nil && e.err == nil && !e.cancelled && (e.still == nil || grown && !restart) {
		m.loadingSeen++
	}
	worker := m.clocked.Load() && e.worker
	if worker {
		m.takeWorkerFrame(e)
	}
	var finished image.Image
	if hover != nil {
		animate, finished = m.hoverFrame(e, *hover, hold)
		hover.playing = animate && !hold
	}
	asked := animate
	if hold {
		animate = false
		e.heldAt = m.generation
	}
	wasAnimating := e.animate
	// A view of the same media drawn still, before or after one that plays
	// it, does not stop it: stopped for a moment, the animation would start
	// over. EndFrame stops what no view of the frame played.
	if animate {
		e.animate, e.played = true, m.generation
	}
	if e.animate && !wasAnimating {
		select {
		case e.wake <- struct{}{}:
		default:
		}
	}
	e.seen = m.generation
	e.lastVisible = time.Now()
	e.fullRate = e.fullRate || fullRate
	if worker {
		m.scheduleWorkerFrame(e)
	}
	if finished != nil {
		return finished, e.err
	}
	if m.uiClips && e.clip != nil {
		if im := m.clipFrame(e); im != nil {
			return im, e.err
		}
	}
	// A paused animation stays on the frame it reached.
	if !animate && e.still != nil && (!hold || !asked || e.frame == nil) {
		return e.still, e.err
	}
	return e.frame, e.err
}

// SetPaused stops every animation where it is, or lets them play again, as
// Telegram Desktop pauses them while its window is not active. It runs on
// the UI goroutine.
func (m *Manager) SetPaused(paused bool) { m.paused = paused }

// ToggleGIF pauses the GIF of msg where it is, or lets it play on from
// there, as a click on it does. It runs on the UI goroutine.
func (m *Manager) ToggleGIF(msg model.Message) {
	if msg.Media == nil {
		return
	}
	key := msg.Media.ID
	if m.stopped[key] {
		delete(m.stopped, key)
		return
	}
	if m.stopped == nil {
		m.stopped = map[string]bool{}
	}
	m.stopped[key] = true
}

// GIFPaused reports whether the user paused the GIF of msg. It runs on the
// UI goroutine.
func (m *Manager) GIFPaused(msg model.Message) bool {
	return msg.Media != nil && m.stopped[msg.Media.ID]
}

// PlayGIFs lets go of all the pauses of ToggleGIF: a viewer closed leaves none. It
// runs on the UI goroutine.
func (m *Manager) PlayGIFs() { clear(m.stopped) }

// SeekGIF moves the GIF of msg to at, a time in its loop, as a timestamp
// or its bar asks: with play a paused one plays again from there, as for
// a timestamp; without, a paused one stays paused and shows the picture
// at at, as for its bar. It runs on the UI goroutine.
func (m *Manager) SeekGIF(msg model.Message, at time.Duration, play bool) {
	if msg.Media == nil {
		return
	}
	key := msg.Media.ID
	if play {
		delete(m.stopped, key)
	}
	e := m.entries[key]
	if e == nil {
		if m.seeks == nil {
			m.seeks = map[string]time.Duration{}
		}
		m.seeks[key] = at
		return
	}
	e.mu.Lock()
	page := e.page
	if page == nil {
		e.seekTo, e.seekSet = at, true
	}
	e.position = at
	e.mu.Unlock()
	if page != nil {
		page.Seek(at)
		return
	}
	select {
	case e.wake <- struct{}{}:
	default:
	}
}

// GIFPosition is where in its loop the GIF of msg plays, or stands; 0
// before it played. It runs on the UI goroutine.
func (m *Manager) GIFPosition(msg model.Message) time.Duration {
	if msg.Media == nil {
		return 0
	}
	e := m.entries[msg.Media.ID]
	if e == nil {
		return m.seeks[msg.Media.ID]
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.page != nil {
		return e.page.Position()
	}
	return e.position
}

// SetHolding makes the media asked for until SetHolding(false) stand on the
// pictures they reached, as SetPaused does, rather than on their first: a
// view laid under a dialog holds them so, and they play on from there once
// asked to play again. It runs on the UI goroutine.
func (m *Manager) SetHolding(holding bool) { m.holding = holding }

// SetQuiet makes the media asked for until SetQuiet(false) start no load,
// play nothing and stay off the count of LoadingSeen: what has loaded
// shows as it is, and the rest as loading. Rows laid out off screen, only
// to be measured, ask so. It runs on the UI goroutine.
func (m *Manager) SetQuiet(quiet bool) { m.quiet = quiet }

// Quiet tells what SetQuiet set, and Deferring what SetDeferring did, for
// loads that are not the manager's own.
func (m *Manager) Quiet() bool     { return m.quiet }
func (m *Manager) Deferring() bool { return m.deferring }

// SetDeferring makes the media asked for until SetDeferring(false), that
// were not asked for before, start no load: they show as loading, ring
// and all, and start when it is off. Media already on their way go on, and
// those loaded show. The history sets it while it scrolls too fast for
// anything to be read, when what is on screen is off it in a moment. It
// runs on the UI goroutine.
func (m *Manager) SetDeferring(deferring bool) { m.deferring = deferring }

// SetAutomatic makes the media asked for until SetAutomatic(false) those the
// view shows without being asked: the source downloads them only where the
// settings say (model.AutomaticDownload), and one refused shows as cancelled,
// for Retry to download it all the same. It runs on the UI goroutine.
func (m *Manager) SetAutomatic(automatic bool) { m.automatic = automatic }

// asksNobody tells whether msg is asked for by nobody: SetAutomatic is on,
// and the user has not asked for it.
func (m *Manager) asksNobody(msg model.Message) bool {
	return m.automatic && !m.wanted[model.MediaObject(msg.Media.ID)]
}

// Deferred tells how many media asked for since it was last called were
// held back by SetDeferring, and starts counting anew: they are asked for
// again by a frame that follows.
func (m *Manager) Deferred() int {
	n := m.deferred
	m.deferred = 0
	return n
}

// clipFrame is the picture of e's loop at the time of the frame, nil while
// it stands still, and schedules the next. The caller holds e.mu.
func (m *Manager) clipFrame(e *entry) image.Image {
	if !e.animate {
		e.clipStart = time.Time{}
		return nil
	}
	// Loops change on the ticks of the clock every animation shares, so
	// that those on screen change together, in one frame, however often
	// the window draws.
	now := tickFloor(m.now, 2)
	if e.clipStart.IsZero() {
		// A loop that stood still goes on from where it stopped.
		e.clipStart = now.Add(-e.clipAt)
	}
	step := e.clip.frameDuration
	elapsed := now.Sub(e.clipStart)
	if elapsed < 0 {
		// A frame's time without a monotonic reading is of the wall clock,
		// which a time sync can set back: the loop goes on from where it
		// is, not from before its start.
		e.clipStart = now.Add(-e.clipAt)
		elapsed = e.clipAt
	}
	index := pictureAt(elapsed, step)
	e.clipAt = elapsed % (step * time.Duration(len(e.clip.frames)))
	e.frame = e.clip.frames[index%int64(len(e.clip.frames))]
	m.schedule(pictureTick(e.clipStart, index+1, step, 2))
	return e.frame
}

// takeWorkerFrame shows the picture the worker left for this frame, if it
// is due: one in a frame, however far the frame's clock is ahead of the
// worker's. Views of the frame may still read the picture they were given,
// and the worker draws over one that is shown no more. The caller holds e.mu.
func (m *Manager) takeWorkerFrame(e *entry) {
	if e.pending != nil && e.taken != m.generation && !m.now.Before(e.pendingAt) {
		e.frame, e.pending, e.taken = e.pending, nil, m.generation
		e.frameNumber = e.pendingNumber
		select {
		case e.consumed <- struct{}{}:
		default:
		}
	}
}

func (m *Manager) scheduleWorkerFrame(e *entry) {
	if !e.animate {
		return
	}
	if e.pending != nil {
		m.schedule(e.pendingAt)
		return
	}
	// The worker is drawing it: it is due on its next tick at the soonest.
	m.schedule(tickCeil(m.now.Add(time.Nanosecond), max(e.every, 1)))
}

// schedule asks for a frame at t, if none is asked for sooner.
func (m *Manager) schedule(t time.Time) {
	if m.next.IsZero() || t.Before(m.next) {
		m.next = t
	}
}

// Visibility is tied to completed UI frames, not elapsed time. An idle window
// may go minutes without a frame while every image is still on screen.
// A view that begins frames so draws when it is woken: the workers playing
// animations wake it for each picture.
func (m *Manager) BeginFrame() {
	m.clocked.Store(false)
	m.begin(time.Now())
}

// BeginFrameAt begins a frame drawn for now, on the frame's clock: the
// pictures of animations are those of now, and the view asks NextFrame when
// to draw again, instead of being woken for each picture.
func (m *Manager) BeginFrameAt(now time.Time) {
	if now.IsZero() {
		now = time.Now()
	}
	m.clocked.Store(true)
	m.begin(now)
}

func (m *Manager) begin(now time.Time) {
	if m.activity != nil {
		if rev := m.activity.Revision(); rev != m.revision {
			for key, e := range m.entries {
				if m.activity.Cleared(key, m.revision) {
					// With a button to load it, it waits for the user;
					// without one nothing would bring it back.
					if e.offered {
						m.cancelled[key] = true
					}
					m.Forget([]string{key})
				}
			}
			for key := range m.held {
				if m.activity.Cleared(key, m.revision) {
					delete(m.held, key)
				}
			}
			m.revision = rev
		}
	}
	if src, ok := m.source.(model.AutoRevision); ok {
		if rev := src.AutoRevision(); rev != m.autoRevision {
			m.autoRevision = rev
			for key, e := range m.entries {
				e.mu.Lock()
				refused := e.refused
				e.mu.Unlock()
				if refused {
					delete(m.entries, key)
				}
			}
			clear(m.rowsFailed)
		}
	}
	m.generation++
	m.now, m.next = now, time.Time{}
}

// NextFrame is when an animation drawn in the frame shows its next picture,
// zero for never: the window is to draw a frame again then. It runs on the
// UI goroutine, after the frame's media were asked for.
func (m *Manager) NextFrame() time.Time { return m.next }

// ConfigureDecoders runs on the UI goroutine. New workers capture these settings.
// wasm and gifWASM choose the sandboxes for video stickers and for GIFs over
// an FFmpeg, or over the system's decoders where there are any.
func (m *Manager) ConfigureDecoders(wasm, gifWASM bool, ffmpeg string) {
	if m.wasm == wasm && m.gifWASM == gifWASM && m.ffmpeg == ffmpeg {
		return
	}
	m.wasm, m.gifWASM, m.ffmpeg = wasm, gifWASM, ffmpeg
	m.ffmpegChecked = false
	m.Release()
}

// SandboxGIFs reports whether GIFs play in the H.264 sandbox, chosen or for
// want of an FFmpeg. It is several times as costly: a GIF then plays only
// while the pointer is on it. The search for FFmpeg is made once per
// configuration.
func (m *Manager) SandboxGIFs() bool {
	if !m.ffmpegChecked {
		m.sandboxGIFs = m.gifWASM || video.ResolveFFmpeg(m.ffmpeg) == ""
		m.ffmpegChecked = true
	}
	return m.sandboxGIFs
}
func (m *Manager) EndFrame() {
	defer m.trimRows()
	defer m.trimBytes()
	defer m.trimAnimations()
	for target, run := range m.hoverLoops {
		if run.seen != m.generation {
			delete(m.hoverLoops, target)
		}
	}
	// stopping counts decoders off screen that the next frames stop.
	stopping := 0
	for _, e := range m.entries {
		e.mu.Lock()
		if e.played != m.generation {
			e.animate = false
			e.held = e.heldAt == m.generation
		}
		stops := e.caching || e.clip != nil || m.retainAnimations == 0
		retain := m.retainAnimations
		if e.page != nil {
			// Paused by itself; opened again, its file is read again.
			stops, retain = false, max(retain, pageGIFRetained)
		}
		if e.animated && !e.expired && e.seen+1 < m.generation && (stops || time.Since(e.lastVisible) > retain) {
			e.cancel()
			e.expired = true
		}
		if e.animated && !e.expired && e.seen != m.generation && stops {
			stopping++
		}
		e.mu.Unlock()
	}
	if done := m.dropLoops; done != nil {
		m.dropLoops = nil
		var freed int64
		for key, e := range m.entries {
			e.mu.Lock()
			drop := e.sticker && e.clip != nil && e.seen != m.generation
			e.mu.Unlock()
			if drop {
				freed += m.shrink(key)
			}
		}
		if freed > 0 {
			done(freed)
		}
	}
	for m.heavyEntries() > m.limit && m.evict(true) {
	}
	for len(m.entries) > m.limit+lightStickers && m.evict(false) {
	}
	// A view closed, nothing may draw again for a while: the decoders it
	// left would keep running, and their memory, until some input.
	if stopping > 0 {
		m.changed()
	}
}

// DropLoops drops, at the end of the frame, the decoded loops of stickers
// not drawn in it, keeping their stills: a view of stickers closed, and
// shown again it shows their first frames at once. done is told the bytes
// freed, if any.
func (m *Manager) DropLoops(done func(freed int64)) {
	m.dropLoops = done
}

// Forget drops the media of ids, stills included: a view of them is not
// likely to be shown again.
func (m *Manager) Forget(ids []string) {
	for _, id := range ids {
		delete(m.held, id)
		if e := m.entries[id]; e != nil {
			e.cancel()
			delete(m.entries, id)
		}
	}
}

// A sticker whose pixels take at most lightStickerBytes, as a still of a
// grid cell does, is not counted in the manager's limit: scrolling a sticker
// set back shows it at once instead of loading it again. Up to lightStickers
// of them are kept, within the byte limit.
const (
	lightStickerBytes = 128 << 10
	lightStickers     = 256
)

// heavyEntries counts the entries within the manager's limit.
func (m *Manager) heavyEntries() int {
	n := 0
	for _, e := range m.entries {
		e.mu.Lock()
		if !e.light() {
			n++
		}
		e.mu.Unlock()
	}
	return n
}

// light reports whether e is outside the manager's limit. The caller holds
// e.mu.
func (e *entry) light() bool {
	return e.sticker && e.bytes() <= lightStickerBytes
}

// evict drops the entry drawn longest ago, if not in the last two frames;
// heavy leaves light entries alone. A sticker that played keeps its still
// as a light entry, and gives up its loop and current frame: scrolled back
// to, it shows its first frame at once instead of its placeholder.
func (m *Manager) evict(heavy bool) bool {
	var key string
	oldest := m.generation
	for k, e := range m.entries {
		e.mu.Lock()
		seen, light := e.seen, e.light()
		e.mu.Unlock()
		if seen < oldest && !(heavy && light) {
			key, oldest = k, seen
		}
	}
	// Keep both the current and previous frame while a list is being traversed.
	if key == "" || oldest+1 >= m.generation {
		return false
	}
	m.shrink(key)
	return true
}

// shrink stops the entry of key and drops it, or, for a sticker that played,
// drops all but its still, making it light. It returns the bytes freed.
func (m *Manager) shrink(key string) (freed int64) {
	e := m.entries[key]
	e.cancel()
	e.mu.Lock()
	defer e.mu.Unlock()
	before := e.bytes()
	keep := e.sticker && e.still != nil && (e.clip != nil || e.frame != e.still) &&
		imageBytes(e.still)+imageBytes(e.preview) <= lightStickerBytes
	if !keep {
		delete(m.entries, key)
		return before
	}
	// Stopped, it is loaded again when asked for, from its still.
	e.clip, e.frame, e.expired = nil, e.still, true
	return before - e.bytes()
}
func (m *Manager) Retry(msg model.Message) {
	if msg.Media != nil {
		if m.wanted == nil {
			m.wanted = map[string]bool{}
		}
		m.wanted[model.MediaObject(msg.Media.ID)] = true
		delete(m.cancelled, msg.Media.ID)
		if e := m.entries[msg.Media.ID]; e != nil {
			e.cancel()
			delete(m.entries, msg.Media.ID)
		}
	}
}

// FFmpegFound reports whether an FFmpeg is there to play a GIF with: the
// one the settings name, or one on the system.
func (m *Manager) FFmpegFound() bool {
	return video.ResolveFFmpeg(m.ffmpeg) != ""
}

// PlayGIFWithFFmpeg plays the GIF of msg with FFmpeg, out of the sandbox,
// which cannot play it (mp4.ErrUnsupported), as the user chose to: the
// other GIFs stay in the sandbox.
func (m *Manager) PlayGIFWithFFmpeg(msg model.Message) {
	if msg.Media == nil {
		return
	}
	if m.ffmpegGIFs == nil {
		m.ffmpegGIFs = map[string]bool{}
	}
	m.ffmpegGIFs[msg.Media.ID] = true
	m.Retry(msg)
	m.changed()
}

// Retain drops every entry but those of the given media IDs, so that a
// view which knows what it needs next does not wait for older entries to age
// out. It runs on the owning UI goroutine.
func (m *Manager) Retain(ids ...string) {
	for key, e := range m.entries {
		keep := false
		for _, id := range ids {
			keep = keep || key == id
		}
		if !keep {
			e.cancel()
			delete(m.entries, key)
		}
	}
}

// Clear cancels every load and drops every frame, so that a closed view
// holds no pixels. It runs on the owning UI goroutine; the manager stays usable.
func (m *Manager) Clear() {
	clear(m.held)
	clear(m.hoverLoops)
	for key, e := range m.entries {
		e.cancel()
		delete(m.entries, key)
	}
	clear(m.cancelled)
}

// Release is Clear for a hidden window: it drops every frame but remembers
// which downloads the user cancelled, and closes the decoder runtimes once
// their workers have stopped. It runs on the owning UI goroutine; frames are
// loaded again, from the media cache, when they are asked for.
func (m *Manager) Release() {
	clear(m.hoverLoops)
	for key, e := range m.entries {
		e.cancel()
		delete(m.entries, key)
	}
	m.lottie.retire()
	m.vp9.retire()
	m.avc.retire()
}

// SetPrivate has the files of a secret chat overwritten once decoded, for
// a manager of one.
func (m *Manager) SetPrivate() { m.private = true }

// Wipe overwrites the pictures decoded, after a while in which the last
// frames that show them are drawn. It is called on the UI thread, once
// after Close.
func (m *Manager) Wipe(after time.Duration) {
	var pictures []image.Image
	for _, e := range m.entries {
		e.mu.Lock()
		if !e.sticker { // Public, and shared.
			pictures = append(pictures, e.frame, e.still, e.preview)
		}
		e.mu.Unlock()
	}
	for _, h := range m.held {
		pictures = append(pictures, h)
	}
	clear(m.entries)
	clear(m.held)
	time.AfterFunc(after, func() {
		for _, im := range pictures {
			wipePicture(im)
		}
	})
}

func wipePicture(im image.Image) {
	switch im := im.(type) {
	case *image.RGBA:
		clear(im.Pix)
	case *image.NRGBA:
		clear(im.Pix)
	case *image.Gray:
		clear(im.Pix)
	case *image.YCbCr:
		clear(im.Y)
		clear(im.Cb)
		clear(im.Cr)
	}
}

func (m *Manager) Close() {
	m.cancel()
	m.wg.Wait()
	m.closeRowFiles()
	m.lottie.retire()
	m.vp9.retire()
	m.avc.retire()
}
func (m *Manager) load(ctx context.Context, e *entry, msg model.Message) {
	publish := func(im image.Image, err error) {
		m.publish(ctx, e, im, err, 0)
	}
	if e.clip != nil && m.uiClips {
		return // The view plays the loop.
	}
	if e.clip != nil {
		e.mu.Lock()
		e.loopFrames = int64(len(e.clip.frames) + len(e.clip.planes))
		e.mu.Unlock()
		m.playAnimation(ctx, e, m.clipPictures(e, e.clip), e.clip.frameDuration, publish)
		return
	}
	if im := previewImage(msg.Media.Preview); im != nil {
		e.mu.Lock()
		e.preview = im
		e.mu.Unlock()
		m.changed()
	}
	e.mu.Lock()
	cancelled := e.cancelled
	e.mu.Unlock()
	if cancelled {
		return
	}
	select {
	case m.sem <- struct{}{}:
	case <-ctx.Done():
		return
	}
	// Released once, early on the normal paths and by the defer on a panic.
	release := sync.OnceFunc(func() { <-m.sem })
	defer release()
	var err error
	switch msg.Media.MIMEType {
	case "application/x-avatar-video":
		if source, ok := m.source.(interface {
			AvatarVideo(context.Context, string) (model.Message, error)
		}); ok {
			msg, err = source.AvatarVideo(ctx, msg.Media.ID)
		} else {
			err = errors.New("avatar video unavailable")
		}
	case "application/x-custom-emoji":
		if source, ok := m.source.(interface {
			CustomEmoji(context.Context, int64) (model.Message, error)
		}); ok {
			var id int64
			fmt.Sscanf(msg.Media.ID, "emoji/%d", &id)
			msg, err = source.CustomEmoji(ctx, id)
			if err == nil && msg.Media != nil {
				e.mu.Lock()
				e.textColor = msg.Media.TextColor
				e.mu.Unlock()
			}
		} else {
			err = errors.New("custom emoji unavailable")
		}
	}
	if err == nil && msg.Kind == model.MessageGIF {
		e.mu.Lock()
		still := e.still
		e.mu.Unlock()
		if still == nil {
			publish(m.gifThumbnail(ctx, msg), nil)
		}
	}
	var data []byte
	if err == nil {
		ctx := ctx
		if e.automatic {
			ctx = model.AutomaticDownload(ctx)
		}
		if source, ok := m.source.(interface {
			MediaProgress(context.Context, model.Message, func(int64, int64)) ([]byte, error)
		}); ok {
			data, err = source.MediaProgress(ctx, msg, func(done, total int64) {
				e.mu.Lock()
				e.downloaded, e.total, e.fetching = done, total, true
				notify := time.Since(e.lastProgress) > 100*time.Millisecond
				if notify {
					e.lastProgress = time.Now()
				}
				e.mu.Unlock()
				if notify {
					m.changed()
				}
			})
		} else {
			data, err = m.source.Media(ctx, msg)
		}
		e.mu.Lock()
		e.fetching = false
		e.mu.Unlock()
	}
	if errors.Is(err, model.ErrNotAutomatic) {
		release()
		e.mu.Lock()
		e.refused = true
		e.mu.Unlock()
		m.changed()
		return
	}
	if err != nil {
		release()
		publish(nil, err)
		return
	}
	if m.private && model.IsSecretDialog(msg.Key.ChatID) && msg.Kind != model.MessageSticker {
		// The file as it was decrypted for this alone: every decoder
		// opened below is closed by then.
		defer clear(data)
	}
	var frame func(time.Duration) (image.Image, error)
	// period is how long a frame of the animation lasts.
	var period time.Duration
	var loopFrames int
	var close func()
	switch {
	case msg.Media.MIMEType == "application/x-tgsticker":
		var rt *lottie.Runtime
		var done func()
		rt, done, err = m.lottie.acquire(ctx)
		// Released after the animation, whose close is deferred later.
		defer done()
		if err == nil {
			var a *lottie.Animation
			a, err = rt.Open(ctx, msg.Media.ID, data, min(256, max(e.box.X, e.box.Y)))
			if err == nil && a.FrameCount <= 1 {
				// One frame is a picture, as some emoji statuses are: it is
				// drawn once, and no ticker draws it again for nothing.
				im, _, er := a.FrameAt(ctx, 0)
				a.Close(context.Background())
				release()
				if er != nil {
					publish(nil, er)
					return
				}
				publish(clone(im), nil)
				return
			}
			e.mu.Lock()
			fullRate := e.fullRate
			e.mu.Unlock()
			if err == nil && lottieClipFits(a) && (m.uiClips || !fullRate && smallLottieLoop(a)) {
				var clip *stickerClip
				clip, err = m.decodeLottieLoop(ctx, e, rt, a, data, release, publish)
				done()
				if clip != nil {
					frame, period = m.clipPictures(e, clip), clip.frameDuration
				}
			} else if err == nil {
				var ring pictureRing
				frame = func(t time.Duration) (image.Image, error) {
					if dst := ring.next(m, e, a.Size); dst != nil {
						_, er := a.FrameInto(ctx, t, dst)
						return dst, er
					}
					im, _, er := a.FrameAt(ctx, t)
					return clone(im), er
				}
				period = time.Duration(float64(time.Second) / a.FPS)
				loopFrames = a.FrameCount
				close = func() { a.Close(context.Background()) }
			}
		}
	case msg.Kind == model.MessageSticker && msg.Media.MIMEType == "video/webm":
		// Static previews never start an external process or retain decoder
		// instances. The compiled WASM runtime is shared across stickers.
		e.mu.Lock()
		e.animated = true
		preview := e.still
		e.mu.Unlock()
		if preview == nil {
			preview, err = m.stickerPreview(ctx, msg.Media.ID, data, e.box)
			if err != nil {
				break
			}
		}
		publish(preview, nil)
		release()
		// Dormant stickers sleep until hover/autoplay, without a frame ticker
		// or a semaphore slot held while another sticker needs decoding.
		release, err = m.waitStickerPlayback(ctx, e)
		if err != nil {
			return
		}
		defer release()
		if !e.wasm {
			if f, d, ok := m.ffmpegSticker(ctx, e, data); ok {
				frame, period = f, d
				break
			}
		}
		var rt *vp9.Runtime
		var done func()
		rt, done, err = m.vp9.acquire(ctx)
		defer done()
		if err == nil {
			var a *vp9.Sticker
			a, err = m.openSticker(ctx, rt, e, msg.Media.ID, data)
			if err == nil {
				e.mu.Lock()
				animate := e.animate
				e.mu.Unlock()
				// A loop the view plays itself is of pictures: it shows them
				// as they are. One the browser decodes comes as pictures, for
				// less than planes take to become them.
				planes := !stickerClipFits(a, e.box) && !m.uiClips && !a.InPage() && stickerPlanesFit(a, e.box)
				if animate && (planes || stickerClipFits(a, e.box)) {
					e.mu.Lock()
					e.animated, e.caching = true, true
					e.mu.Unlock()
					var clip *stickerClip
					clip, err = decodeStickerClip(ctx, a, e.box, planes, func(im *image.RGBA) { publish(im, nil) })
					a.Close(context.Background())
					done()
					e.mu.Lock()
					e.caching = false
					if err == nil && ctx.Err() == nil {
						e.clip = clip
					}
					e.mu.Unlock()
					if err == nil && clip != nil {
						frame = m.clipPictures(e, clip)
						period = clip.frameDuration
					}
				} else {
					var lastIndex = -1
					var last image.Image
					var ring pictureRing
					size := resample.Fit(a.Size.X, a.Size.Y, e.box, false)
					frame = func(t time.Duration) (image.Image, error) {
						index := int(t/a.File.FrameDuration) % a.FrameCount()
						if index == lastIndex {
							return last, nil
						}
						var im *image.RGBA
						var er error
						if dst := ring.next(m, e, size); dst != nil {
							im, er = a.FrameSizedInto(ctx, t, dst)
						} else {
							im, er = stickerFrame(ctx, a, t, e.box)
						}
						if er != nil {
							return nil, er
						}
						last = im
						lastIndex = index
						return last, nil
					}
					period = a.File.FrameDuration
					loopFrames = a.FrameCount()
					close = func() { a.Close(context.Background()) }
				}
			}
		}
	case msg.Kind == model.MessageGIF:
		// Like a video sticker, a GIF shown still keeps no decoder. It shows
		// Telegram's thumbnail, published before the download, as Telegram
		// Desktop does; Telegram gives large GIFs none, and they show nothing
		// until played. An ffmpeg plays a GIF only on request.
		e.mu.Lock()
		e.animated = true
		still := e.still
		e.mu.Unlock()
		if still == nil && msg.Media.MIMEType == "image/gif" {
			// A real GIF file has its first frame decoded in the process.
			if im, er := gif.Decode(bytes.NewReader(data)); er == nil {
				publish(toRGBA(im), nil)
			}
		}
		if e.systemGIF && msg.Media.MIMEType != "image/gif" {
			e.mu.Lock()
			e.waiting = true
			e.mu.Unlock()
			m.changed()
			release()
			if m.playGIFSystem(ctx, e, msg.Media.ID, data, publish) {
				return
			}
		}
		if e.hardwareGIF && msg.Media.MIMEType != "image/gif" {
			e.mu.Lock()
			e.waiting = true
			e.mu.Unlock()
			m.changed()
			release()
			if m.playGIFHardware(ctx, e, msg.Media.ID, data, publish) {
				return
			}
			// Not decoded in hardware: played as any other GIF is.
		}
		if e.sandboxGIF {
			e.mu.Lock()
			e.waiting = true
			e.mu.Unlock()
			m.changed()
			release()
			if msg.Media.MIMEType != "image/gif" && !m.playGIFPage(ctx, e, msg, data, publish) {
				m.playGIFSandbox(ctx, e, data, publish)
			}
			return
		}
		var stream *player.Stream
		stream, err = player.Serve("animation", bytes.NewReader(data), int64(len(data)))
		if err != nil {
			break
		}
		defer stream.Close()
		e.mu.Lock()
		e.waiting = true
		e.mu.Unlock()
		m.changed()
		release()
		m.playGIF(ctx, e, stream.URL(), msg.Media.Duration, publish)
		return
	default:
		// Decoded and scaled off the UI thread. Gio can then upload an
		// immutable RGBA frame without copying pixels in Layout.
		im, er := stills.Decode(ctx, data, func(w, h int) image.Point {
			size := resample.Fit(w, h, e.box, e.cover)
			// Covering a narrow box can ask for a long side past the limit.
			return resample.Fit(size.X, size.Y, image.Pt(m.imageSize, m.imageSize), false)
		})
		if er == nil {
			publish(im, nil)
			release()
			return
		}
		err = er
	}
	release()
	if err != nil {
		publish(nil, err)
		return
	}
	if close != nil {
		defer close()
	}
	if m.uiClips {
		e.mu.Lock()
		clip := e.clip
		e.mu.Unlock()
		if clip != nil {
			// The view plays the loop from here on.
			m.changed()
			return
		}
	}
	if frame == nil {
		return
	}
	e.mu.Lock()
	if e.clip != nil {
		loopFrames = len(e.clip.frames)
	}
	e.loopFrames, e.lottieLoop = int64(loopFrames), msg.Media.MIMEType == "application/x-tgsticker"
	e.mu.Unlock()
	m.playAnimation(ctx, e, frame, period, publish)
}

func (m *Manager) publish(ctx context.Context, e *entry, im image.Image, err error, number int64) {
	if ctx.Err() != nil {
		return
	}
	im = nilImage(im)
	e.mu.Lock()
	changed := im != e.frame || err != nil
	if im != nil {
		if e.still == nil {
			e.still = im
		}
		e.frame, e.frameNumber = im, number
	}
	e.err = err
	e.mu.Unlock()
	if changed {
		m.changed()
	}
}

// gifThumbnail decodes the first picture of a GIF while its frames load.
func (m *Manager) gifThumbnail(ctx context.Context, msg model.Message) image.Image {
	for _, thumb := range []*model.MessageMedia{msg.Media.LocalPreview, msg.Media.Thumbnail} {
		if thumb == nil || thumb.Width <= 0 || thumb.Height <= 0 {
			continue
		}
		target := msg.WithMedia(thumb)
		target.Kind = model.MessagePhoto
		data, err := m.source.Media(ctx, target)
		if err == nil {
			if im, err := stills.Decode(ctx, data, nil); err == nil {
				return im
			}
		}
	}
	return nil
}

// toRGBA copies im into an RGBA image at the origin.
func toRGBA(im image.Image) *image.RGBA {
	rgba := image.NewRGBA(image.Rectangle{Max: im.Bounds().Size()})
	draw.Draw(rgba, rgba.Rect, im, im.Bounds().Min, draw.Src)
	return rgba
}

// gifIdle is how long a GIF that stopped playing keeps its ffmpeg, so that
// the pointer passing over it again, or a short scroll, does not restart it.
const gifIdle = time.Second

// playGIF plays a GIF from url, of length long, whenever it is to animate,
// with an ffmpeg that it stops once the GIF has not animated for gifIdle.
// The file is probed for the size of its frames once, when it first plays.
// A GIF held where it stood plays on from there, and one asked to go
// elsewhere starts an ffmpeg there.
func (m *Manager) playGIF(ctx context.Context, e *entry, url string, long time.Duration, publish func(image.Image, error)) {
	var info video.Info
	seek := time.Duration(-1)
	for {
		// Asked to go elsewhere, it goes, still or not.
		if seek < 0 {
			if err := waitAnimation(ctx, e); err != nil {
				return
			}
		}
		from := seek
		if from < 0 {
			if at, ok := e.resumeAt(); ok {
				from = at
			}
		}
		// Standing still, it shows the picture there.
		e.mu.Lock()
		still := !e.animate
		e.mu.Unlock()
		var p *video.Player
		if info.Width == 0 {
			var err error
			p, err = video.NewPlayerWithFFmpeg(url, m.videoHeight, e.ffmpeg)
			if err != nil {
				publish(nil, err)
				return
			}
			// Decoded to the size of its view, as the H.264 sandbox
			// decodes it: a list of GIFs read and uploaded frames
			// several times the size of its tiles.
			info = p.Info().Fit(e.box, e.cover)
			p = video.NewPlayerAs(url, info, e.ffmpeg)
		} else {
			p = video.NewPlayerAs(url, info, e.ffmpeg)
		}
		if long > 0 && from >= long {
			from = 0
		}
		if still {
			// The picture there alone, from an FFmpeg that decodes it and
			// stops: one that plays would read ahead of it.
			seek = -1
			frames, err := video.NewFrames(url, e.ffmpeg, max(from, 0), image.Pt(info.Width, info.Height), image.Pt(info.Width, info.Height), max(info.FPS, 1))
			if err != nil {
				publish(nil, err)
				return
			}
			im, at, err := frames.Next()
			frames.Close()
			switch {
			case err == nil:
				if long > 0 {
					at %= long
				}
				e.setPosition(at)
				showStill(e, im, publish)
			case !errors.Is(err, io.EOF):
				publish(nil, err)
				return
			}
			continue
		}
		if from > 0 {
			p.StartAt(from)
		}
		p.Start()
		var err error
		seek, err = m.playGIFFrames(ctx, e, p, long)
		p.Stop()
		if err != nil {
			publish(nil, err)
			return
		}
		if ctx.Err() != nil {
			return
		}
	}
}

// playGIFSandbox plays an MP4 GIF with the H.264 decoder whenever it is to
// animate, with a decoder instance it closes once the GIF has not animated
// for gifIdle, as playGIF does with FFmpeg.
func (m *Manager) playGIFSandbox(ctx context.Context, e *entry, data []byte, publish func(image.Image, error)) {
	for {
		if err := waitAnimation(ctx, e); err != nil {
			return
		}
		from, resume := e.resumeAt()
		if !resume {
			from = -1
		}
		rt, done, err := m.avc.acquire(ctx)
		if err != nil {
			publish(nil, err)
			return
		}
		v, err := rt.OpenVideo(ctx, data)
		if err != nil {
			done()
			publish(nil, err)
			return
		}
		err = m.playVideoFrames(ctx, e, v, from, publish)
		v.Close(context.Background())
		done()
		if err != nil {
			publish(nil, err)
			return
		}
		if ctx.Err() != nil {
			return
		}
	}
}

// showStill shows im, a picture of e that stands still, at once, over a
// picture of the animation left for a frame.
func showStill(e *entry, im image.Image, publish func(image.Image, error)) {
	e.mu.Lock()
	e.pending = nil
	e.mu.Unlock()
	publish(im, nil)
}

// playVideoFrames plays the pictures of v, from from (below 0, the start),
// each on the tick of the clock every animation shares that is its time,
// while the GIF animates, and returns once it has not for gifIdle. Asked to
// go elsewhere, it goes on from there; standing still, it shows the picture
// there.
func (m *Manager) playVideoFrames(ctx context.Context, e *entry, v gifVideo, from time.Duration, publish func(image.Image, error)) error {
	size := resample.Fit(v.Size().X, v.Size().Y, e.box, e.cover)
	if roughlyDecoded(v.Size(), size) {
		// A module without the setting decodes as it did.
		_ = v.SetFast(ctx, true)
	}
	defer m.byWorker(e)()
	var ring pictureRing
	var idle, start time.Time
	for {
		e.mu.Lock()
		animate := e.animate
		e.mu.Unlock()
		if at, ok := e.takeSeek(); ok {
			from = at
		}
		if from >= 0 && !animate {
			i, err := seekPicture(ctx, v, from)
			if err != nil {
				return err
			}
			e.setPosition(v.Time(i))
			still := v.Picture(size)
			if still == nil {
				return noPicture(v)
			}
			showStill(e, still, publish)
			// Played on, it goes on from there.
			from, start, idle = -1, time.Time{}, time.Now()
		}
		if !animate {
			start = time.Time{}
			if idle.IsZero() {
				idle = time.Now()
			} else if time.Since(idle) > gifIdle {
				return nil
			}
			timer := time.NewTimer(time.Second / 30)
			select {
			case <-ctx.Done():
				timer.Stop()
				return nil
			case <-timer.C:
			case <-e.wake:
				// Animation asked for again: the paused GIF resumes at once.
				timer.Stop()
			}
			continue
		}
		idle = time.Time{}
		var i int
		var err error
		if from >= 0 {
			i, err = seekPicture(ctx, v, from)
			from, start = -1, time.Time{}
		} else {
			i, err = v.Next(ctx)
		}
		if err != nil {
			return err
		}
		e.setPosition(v.Time(i))
		soonest := tickCeil(time.Now().Add(time.Nanosecond), 2)
		if i == 0 || start.IsZero() {
			// A loop, or a pause, starts the clock again.
			start = soonest.Add(-v.Time(i))
		}
		at := tickCeil(start.Add(v.Time(i)-frameTick/2), 2)
		if i+1 < v.Pictures() && !tickCeil(start.Add(v.Time(i+1)-frameTick/2), 2).After(at) {
			// The next picture is due on the same tick, as every other one
			// of a GIF of 60 a second is: this one is never seen, and is
			// neither scaled nor waited for. Shown for a tick each, the
			// GIF played at half its speed.
			continue
		}
		var im *image.RGBA
		if dst := ring.next(m, e, size); dst != nil {
			im = v.PictureInto(dst)
		} else {
			im = v.Picture(size)
		}
		if im == nil {
			return noPicture(v)
		}
		if at.Before(soonest) {
			// Behind time, the next picture follows at once: a slow machine
			// plays slower rather than skipping, which H.264 cannot.
			start = start.Add(soonest.Sub(at))
			at = soonest
		}
		if !m.offer(ctx, e, im, at, 2, 0, true) {
			return nil
		}
	}
}

// roughlyDecoded reports whether a video of source, shown in size, is
// decoded without the deblocking filter: shown four times smaller or more,
// as in a tile of the panel of GIFs, where every pixel is the average of the
// blocks the filter smooths the edges of. A list of such tiles decodes
// video of high definition for each, and that is most of what it costs.
func roughlyDecoded(source, size image.Point) bool {
	return size.X > 0 && size.Y > 0 && source.X >= 4*size.X && source.Y >= 4*size.Y
}

// seekPicture decodes the picture of v that shows at at, or the last one,
// and returns its index.
func seekPicture(ctx context.Context, v gifVideo, at time.Duration) (int, error) {
	if last := v.Pictures() - 1; last >= 0 && at > v.Time(last) {
		at = v.Time(last)
	}
	if _, err := v.Seek(ctx, at); err != nil {
		return 0, err
	}
	for {
		i, err := v.Next(ctx)
		if err != nil || i+1 >= v.Pictures() || v.Time(i+1) > at {
			return i, err
		}
	}
}

// playGIFFrames shows the frames p plays, which ffmpeg paces itself, while
// the GIF of length long animates, and returns once it has not for
// gifIdle, or once it is asked to go elsewhere: then with where, else -1.
// It looks for a new frame on every tick of the clock every animation
// shares a GIF shows one on, and leaves it for that tick.
func (m *Manager) playGIFFrames(ctx context.Context, e *entry, p *video.Player, long time.Duration) (time.Duration, error) {
	defer m.byWorker(e)()
	var idle time.Time
	var last *image.RGBA
	// offered are the frames left for the view, given back to p once they
	// are not shown, as pictureRing does with its own.
	var offered []*image.RGBA
	for {
		e.mu.Lock()
		animate := e.animate
		e.mu.Unlock()
		if at, ok := e.takeSeek(); ok {
			return at, nil
		}
		p.SetPaused(!animate)
		if m.clocked.Load() {
			offered = slices.DeleteFunc(offered, func(im *image.RGBA) bool {
				if e.uses(im.Pix) {
					return false
				}
				p.Release(im)
				return true
			})
		}
		tick := tickFloor(time.Now(), 2)
		if animate {
			idle = time.Time{}
			im, err := p.Frame()
			if err != nil {
				return -1, err
			}
			if im != nil && im != last {
				last = im
				at := p.Position()
				if long > 0 {
					at %= long
				}
				e.setPosition(at)
				m.offer(ctx, e, im, tick, 2, 0, false)
				offered = append(offered, im)
			}
		} else if idle.IsZero() {
			idle = time.Now()
		} else if time.Since(idle) > gifIdle {
			return -1, nil
		}
		timer := time.NewTimer(time.Until(tick.Add(2 * frameTick)))
		select {
		case <-ctx.Done():
			timer.Stop()
			return -1, nil
		case <-timer.C:
		}
	}
}

// byWorker marks e as played by a worker, which offers its pictures, until
// the returned function is called.
func (m *Manager) byWorker(e *entry) func() {
	e.mu.Lock()
	e.animated, e.worker = true, true
	// A GIF announces the download before it opens its decoder. A window
	// that drew then saw no worker and scheduled no tick. Wake it once
	// now that it can schedule playback, even if a still is already shown.
	startGIF := e.waiting && e.animate && m.clocked.Load()
	if startGIF {
		e.every = 2
	}
	e.mu.Unlock()
	if startGIF {
		m.changed()
	}
	return func() {
		e.mu.Lock()
		e.worker, e.pending = false, nil
		e.mu.Unlock()
	}
}

// offer shows im, a picture of e, from at, a tick of every k-th. For a view
// on the frame's clock the picture is left for the frame due, and with wait
// offer returns once the frame took it, or e stopped animating; otherwise
// it wakes the window at at. It reports false once ctx is done.
func (m *Manager) offer(ctx context.Context, e *entry, im image.Image, at time.Time, k, number int64, wait bool) bool {
	if !m.clocked.Load() {
		if d := time.Until(at); d > 0 {
			timer := time.NewTimer(d)
			select {
			case <-ctx.Done():
				timer.Stop()
				return false
			case <-timer.C:
			}
		}
		m.publish(ctx, e, im, nil, number)
		return true
	}
	e.mu.Lock()
	e.pending, e.pendingAt, e.every, e.pendingNumber = im, at, k, number
	e.mu.Unlock()
	if !wait {
		return true
	}
	// Stopped, it is not taken: the worker is to see it has to wait.
	if e.check == nil {
		e.check = time.NewTicker(gifIdle / 4)
	} else {
		e.check.Reset(gifIdle / 4)
	}
	check := e.check
	defer check.Stop()
	for {
		select {
		case <-e.consumed:
			return true
		case <-ctx.Done():
			return false
		case <-check.C:
			e.mu.Lock()
			animate := e.animate
			e.mu.Unlock()
			if !animate {
				return true
			}
		}
	}
}

// waitAnimation blocks until e is to animate, or to show another picture of
// a GIF that stands still (SeekGIF).
func waitAnimation(ctx context.Context, e *entry) error {
	for {
		e.mu.Lock()
		animate := e.animate || e.seekSet
		e.mu.Unlock()
		if animate {
			return nil
		}
		select {
		case <-e.wake:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// playAnimation plays the animation frame draws, whose own frames last
// period: its first picture at once, and the others, while it is to
// animate, on the ticks of the clock every animation shares, each drawn
// ahead of its tick. For a view on the frame's clock the picture is left for
// the frame due, which shows it and schedules the next; otherwise it wakes
// the window when due.
func (m *Manager) playAnimation(ctx context.Context, e *entry, frame func(time.Duration) (image.Image, error), period time.Duration, publish func(image.Image, error)) {
	defer m.byWorker(e)()
	im, err := frame(0)
	if err != nil {
		publish(nil, err)
		return
	}
	publish(im, nil)
	var started time.Time
	// resume is the picture a held animation plays on from.
	shown, resume := int64(-1), int64(0)
	loopEndPrepared := false
	for {
		e.mu.Lock()
		animate, fullRate := e.animate, e.fullRate
		e.mu.Unlock()
		if !animate {
			if waitAnimation(ctx, e) != nil {
				return
			}
			e.mu.Lock()
			held := e.held
			e.mu.Unlock()
			// Played again, it starts over, unless it was held where it is:
			// then it goes on from the picture after the one shown.
			resume = 0
			if held && shown >= 0 {
				resume = shown + 1
			}
			started, shown = time.Time{}, resume-1
			continue
		}
		k := ticksPer(period, fullRate)
		step := period
		if step <= 0 {
			step = time.Duration(k) * frameTick
		}
		soonest := tickCeil(time.Now().Add(time.Nanosecond), k)
		if started.IsZero() {
			started = soonest.Add(-step * time.Duration(resume))
			resume = 0
		}
		// The tick of the next picture that differs from the one shown: a
		// slow animation skips the ticks that would show the same.
		at := pictureTick(started, shown+1, step, k)
		if at.Before(soonest) {
			at = soonest
		}
		index := pictureAt(at.Sub(started), step)
		if !loopEndPrepared && e.wantLoopEnd.Load() {
			loopEndPrepared = prepareLoopEnd(e, frame, step, index)
		}
		// The middle of the picture's frame, which no rounding moves.
		im, err := frame(step*time.Duration(index) + step/2)
		if err != nil {
			publish(nil, err)
			return
		}
		shown = index
		if !m.offer(ctx, e, im, at, k, index, true) {
			return
		}
	}
}

// nilImage turns a typed nil, such as a nil *image.RGBA stored in an
// image.Image, into a plain nil so that "im != nil" means there are pixels.
func nilImage(im image.Image) image.Image {
	switch v := im.(type) {
	case *image.RGBA:
		if v == nil {
			return nil
		}
	case *image.NRGBA:
		if v == nil {
			return nil
		}
	case *image.YCbCr:
		if v == nil {
			return nil
		}
	}
	return im
}

func clone(im *image.RGBA) image.Image {
	if im == nil {
		return nil
	}
	return cloneRGBA(im)
}

// cloneRGBA copies im, which the renderer reuses, into an image of its own.
func cloneRGBA(im *image.RGBA) *image.RGBA {
	out := image.NewRGBA(im.Bounds())
	draw.Draw(out, out.Bounds(), im, im.Bounds().Min, draw.Src)
	return out
}

// Play opens a single external player of kind, the one at path or the one
// found when path is "", and owns its in-memory stream until exit.
func (m *Manager) Play(msg model.Message, kind player.Kind, path string, report func(error)) {
	m.PlayFrom(msg, kind, path, -1, report)
}

// PlayFrom is Play from start, a time from the start of the file; below 0,
// from the start, or, when msg plays already, from where it is. A
// message that plays already moves to start.
func (m *Manager) PlayFrom(msg model.Message, kind player.Kind, path string, start time.Duration, report func(error)) {
	if player.HandsOver {
		m.handOver(msg, start, report, func(source string, media player.Media) error {
			return player.HandOver(kind, source, media)
		})
		return
	}
	if !m.playing.CompareAndSwap(false, true) {
		m.playMu.Lock()
		p, played := m.player, m.played
		m.playMu.Unlock()
		if start >= 0 && p != nil && played == msg.Key {
			if err := p.SeekTo(start); err != nil {
				report(err)
			}
		}
		return
	}
	m.playMu.Lock()
	m.played = msg.Key
	m.playMu.Unlock()
	m.wg.Go(func() {
		defer m.playing.Store(false)
		defer func() {
			m.playMu.Lock()
			m.played, m.player = model.MessageKey{}, nil
			m.playMu.Unlock()
		}()
		defer crash.Recover("chatmedia play", func(p *crash.Panic) { report(p) })

		stream, done, err := m.serve(m.ctx, msg, report)
		if err != nil {
			report(err)
			return
		}
		defer done()
		args := kind.PrivateArgs()
		if msg.Media != nil {
			args = append(args, kind.SizeArgs(msg.Media.Width, msg.Media.Height)...)
		}
		args = append(args, kind.StartArgs(start)...)
		p, err := player.Open(m.ctx, kind, path, stream.URL(), args...)
		if err != nil {
			report(err)
			return
		}
		defer p.Close()
		m.playMu.Lock()
		m.player = p
		m.playMu.Unlock()
		ticker := time.NewTicker(500 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-m.ctx.Done():
				return
			case <-ticker.C:
				// A player that could not play the file says so, and may
				// keep its window open on nothing: the error is shown here.
				status := p.Status()
				if status.Err != nil {
					report(status.Err)
					return
				}
				if !status.Running {
					return
				}
			}
		}
	})
}

// serve publishes msg's file for a player, until done is called.
func (m *Manager) serve(ctx context.Context, msg model.Message, report func(error)) (stream *player.Stream, done func(), err error) {
	var reader io.ReaderAt
	var size int64
	release := func() {}
	if source, ok := m.source.(interface {
		MediaStream(context.Context, model.Message) (io.ReaderAt, int64, func(), error)
	}); ok {
		reader, size, release, err = source.MediaStream(ctx, msg)
	} else {
		var data []byte
		data, err = m.source.Media(ctx, msg)
		reader = bytes.NewReader(data)
		size = int64(len(data))
	}
	if err != nil {
		return nil, nil, err
	}
	stream, err = player.Serve("video", reportReader{reader, report}, size)
	if err != nil {
		release()
		return nil, nil, err
	}
	return stream, func() {
		stream.Close()
		release()
	}, nil
}

type reportReader struct {
	io.ReaderAt
	report func(error)
}

func (r reportReader) ReadAt(p []byte, off int64) (int, error) {
	n, e := r.ReaderAt.ReadAt(p, off)
	if e != nil && e != io.EOF && !errors.Is(e, context.Canceled) {
		r.report(e)
	}
	return n, e
}

type Status struct {
	Frame, Preview     image.Image
	Err                error
	Downloaded, Total  int64
	Loading, Cancelled bool
	// Fetching is set while the media come from the network: Loading ends
	// for a GIF once its still shows.
	Fetching bool
	// PlayingFullRate reports active playback on the 60 Hz media clock.
	PlayingFullRate bool
	// Hole shows the media over Frame, once that is drawn, where the page
	// plays it: the zero one elsewhere.
	Hole pagevideo.Hole
}

func (m *Manager) Status(msg model.Message, animate bool) Status {
	return m.StatusFit(msg, animate, image.Point{}, false)
}

// StatusFit is Status for media shown in want pixels. Still images are decoded
// to fit or cover; animated stickers keep a close, step-rounded pixel size.
func (m *Manager) StatusFit(msg model.Message, animate bool, want image.Point, cover bool) Status {
	return m.status(msg, animate, want, cover, false, nil)
}

// StatusFullRate is StatusFit for media whose animation shows up to 60
// pictures a second, as Telegram Desktop plays stickers in messages; others
// show 30.
func (m *Manager) StatusFullRate(msg model.Message, animate bool, want image.Point, cover bool) Status {
	return m.status(msg, animate, want, cover, true, nil)
}

func (m *Manager) status(msg model.Message, animate bool, want image.Point, cover, fullRate bool, hover *HoverPlayback) Status {
	frame, _ := m.frame(msg, animate, want, cover, fullRate, hover)
	if hover != nil {
		animate = hover.playing
	}
	if msg.Media == nil {
		return Status{}
	}
	e := m.entries[msg.Media.ID]
	if e == nil {
		if !m.quiet {
			m.loadingSeen++
		}
		return Status{Loading: true, Preview: m.held[msg.Media.ID]}
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	st := Status{Frame: frame, Preview: e.preview, Err: e.err, Downloaded: e.downloaded, Total: e.total, Loading: e.frame == nil && e.err == nil && !e.cancelled && !e.refused && !e.waiting, Cancelled: e.cancelled || e.refused, Fetching: e.fetching && !e.cancelled}
	st.PlayingFullRate = fullRate && animate && !m.quiet && !m.paused && !m.holding &&
		e.worker && e.every == 1 && e.played == m.generation && !m.stopped[msg.Media.ID]
	if st.Loading && !m.quiet {
		m.loadingSeen++
	}
	if animate && !m.quiet {
		st.Hole = e.page.Hole(!m.paused && !m.holding && !m.stopped[msg.Media.ID])
	}
	return st
}

// LoadingSeen tells how many of the media asked for since it was last
// called were still loading, and starts counting anew: what draws them
// once, as a snapshot, draws them again until none is.
func (m *Manager) LoadingSeen() int {
	n := m.loadingSeen
	m.loadingSeen = 0
	return n
}

// OfferLoad tells that the view asking for msg draws a button to load it
// (Status.Cancelled, Retry): cleared from the cache while shown, it waits
// for a click rather than download again what the user has just cleared.
// The rest, avatars, stickers, emoji and small pictures, loads again when
// drawn. It runs on the UI goroutine, after the media was asked for.
func (m *Manager) OfferLoad(msg model.Message) {
	if msg.Media == nil {
		return
	}
	if e := m.entries[msg.Media.ID]; e != nil {
		e.offered = true
	}
}

func (m *Manager) Cancel(msg model.Message) {
	if msg.Media == nil {
		return
	}
	m.cancelled[msg.Media.ID] = true
	if e := m.entries[msg.Media.ID]; e != nil {
		e.mu.Lock()
		e.cancelled = true
		e.mu.Unlock()
		e.cancel()
	}
	m.changed()
}

// NewSized returns a manager keeping up to limit media, with still images
// decoded no larger than imageSize on either side.
func NewSized(source Source, changed func(), limit, imageSize int) *Manager {
	m := New(source, changed)
	m.limit, m.imageSize = limit, imageSize
	return m
}

func NewAvatars(source Source, changed func()) *Manager {
	m := New(source, changed)
	m.limit = 64
	m.imageSize = 160
	m.uiClips = true
	m.videoHeight = 160
	m.sem = make(chan struct{}, 2)
	return m
}

// NewPreviews keeps the pictures of a chat list's last messages, their
// thumbnails and custom emoji: a few screens of small ones, decoded no
// larger than they are drawn, their loops played on the UI's clock, as the
// avatars' are.
func NewPreviews(source Source, changed func()) *Manager {
	m := New(source, changed)
	m.limit = 96
	m.imageSize = 64
	m.uiClips = true
	m.sem = make(chan struct{}, 2)
	return m
}

// Stats runs on the owning UI goroutine. Bytes estimates decoded pixel storage,
// excluding codec runtimes, texture copies and shared frame deduplication.
func (m *Manager) Stats() (entries int, bytes int64) {
	entries = len(m.entries)
	for _, e := range m.entries {
		e.mu.Lock()
		bytes += e.bytes()
		e.mu.Unlock()
	}
	return
}

// bytes estimates the decoded pixels e holds. The caller holds e.mu.
func (e *entry) bytes() (bytes int64) {
	frames := []image.Image{e.frame, e.preview}
	bytes += imageBytes(e.loopEnd)
	// A picture of a cached loop is counted with the loop.
	if e.pending != nil && e.pending != e.frame && e.clip == nil {
		bytes += imageBytes(e.pending)
	}
	if e.still != nil && e.still != e.frame && (e.clip == nil || len(e.clip.frames) == 0 || e.still != e.clip.frames[0]) {
		frames = append(frames, e.still)
	}
	if e.page != nil {
		bytes += e.page.Bytes()
	}
	if e.clip != nil {
		bytes += e.clip.bytes
		// The current frame already belongs to the cached loop.
		frames = frames[1:]
	}
	for _, im := range frames {
		bytes += imageBytes(im)
	}
	return bytes
}

// imageBytes estimates the pixel storage of im.
func imageBytes(im image.Image) int64 {
	switch im := nilImage(im).(type) {
	case *image.RGBA:
		return int64(len(im.Pix))
	case *image.NRGBA:
		return int64(len(im.Pix))
	case *image.YCbCr:
		return int64(len(im.Y) + len(im.Cb) + len(im.Cr))
	case nil:
		return 0
	default:
		size := im.Bounds().Size()
		return int64(size.X) * int64(size.Y) * 4
	}
}

// NewShared keeps a few screens of thumbnails, bounded by both count and pixels.
// Off-screen animations pause immediately; cached loops survive brief scrolls.
func NewShared(source Source, changed func()) *Manager {
	m := NewSized(source, changed, 160, 512)
	m.videoHeight = 256
	m.retainAnimations = 15 * time.Second
	m.byteLimit = 96 << 20
	return m
}
func (m *Manager) trimBytes() {
	if m.byteLimit == 0 {
		return
	}
	for {
		_, bytes := m.Stats()
		// Loops and large pictures go before the stills of stickers.
		if bytes <= m.byteLimit || !m.evict(true) && !m.evict(false) {
			return
		}
	}
}

func (m *Manager) trimAnimations() {
	if m.retainAnimations == 0 {
		return
	}
	for {
		active := 0
		var oldest *entry
		var when time.Time
		for _, e := range m.entries {
			e.mu.Lock()
			if e.animated && !e.expired {
				active++
				if e.seen+1 < m.generation && (oldest == nil || e.lastVisible.Before(when)) {
					oldest, when = e, e.lastVisible
				}
			}
			e.mu.Unlock()
		}
		if active <= 24 || oldest == nil {
			return
		}
		oldest.mu.Lock()
		oldest.cancel()
		oldest.expired = true
		oldest.mu.Unlock()
	}
}

// maxHeld bounds the previews kept of media held back.
const maxHeld = 512

// PreviewOnly returns the blurred embedded thumbnail without fetching or
// decoding the original, even if a larger version is already in the cache.
func (m *Manager) PreviewOnly(msg model.Message) image.Image {
	if msg.Media == nil || len(msg.Media.Preview) == 0 {
		return nil
	}
	m.holdPreview(msg)
	return m.held[msg.Media.ID]
}

// holdPreview decodes the preview msg carries, once, for the media held
// back to show it as a load that began would: from the message itself,
// without a download.
func (m *Manager) holdPreview(msg model.Message) {
	id := msg.Media.ID
	if _, ok := m.held[id]; ok {
		return
	}
	if m.held == nil || len(m.held) >= maxHeld {
		m.held = make(map[string]image.Image)
	}
	m.held[id] = previewImage(msg.Media.Preview)
}
