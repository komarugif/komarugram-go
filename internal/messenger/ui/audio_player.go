// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"io"
	"log"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/chatmedia"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/sendfiles"
	"komarugram/internal/messenger/wasmmodule"
	"komarugram/internal/pagevideo"
	"komarugram/pkg/aac"
	"komarugram/pkg/audio"
	"komarugram/pkg/drdec"
	"komarugram/pkg/mediacodec"
	"komarugram/pkg/mp4"
	"komarugram/pkg/opus"
	"komarugram/pkg/voice"

	"gio-mw/token"
	"gio-mw/wdk"

	"gioui.org/io/event"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/widget"
)

// audioPlayer plays the voice messages, the video messages and the music of
// a window's chats in the client, one at a time, whatever chat is shown
// meanwhile, each decoder in a WebAssembly sandbox of its own: libopus
// (pkg/opus) for Opus, dr_libs (pkg/drdec) for MP3, FLAC and WAV, fdk-aac
// (pkg/aac, fetched) for M4A and the sound of video messages, whose
// pictures FFmpeg's H.264 decoder (pkg/h264, fetched) makes as the sound
// comes to them (roundVideo); pkg/audio puts the sound out. A file that
// downloads plays as it does: the decoders read it a range at a time, and
// the rest downloads ahead. A format none of them takes opens in the
// external player.
type audioPlayer struct {
	timed      cloudView
	plainBar   atomic.Bool
	lyricsFile *audioFile
	changed    func(music bool) // Update the music window after a transport change.
	// redrawOwner redraws the main window attached to the player (Music),
	// which may not be the one of the page what plays was played from.
	redrawOwner func()
	mu          sync.Mutex
	// key is the message playing or loading; zero for none. msg is that
	// message, page the one it was played from, which tells its failures
	// and has the store, and list the chat, or the thread, it is shown in:
	// the voice message or the music after it there plays next.
	key     model.MessageKey
	msg     model.Message
	page    *chatPage
	list    int64
	loading bool
	// queue is the list of a page's own (chatPage.audioList, an info's
	// section) that what plays was played from, which it goes on through:
	// kept, as the page's goes when its dialog closes, and taken afresh
	// while the page has it, which grows as it loads; nil for a history.
	queue []model.Message
	pages *audioPages
	music *musicQueue
	// Short songs and voice/podcast playback keep separate tempo preferences.
	// Zero means the original tempo for either.
	stretch        tempoControl
	speed          float64
	saveSpeed      func(float64)
	musicSpeed     float64
	saveMusicSpeed func(float64)
	// volume is how loud what plays is, from 0 to 1, and unmuted what the
	// muted button brings back; saveVolume keeps the choice.
	volume, unmuted float64
	saveVolume      func(float64)
	// before and after tell whether a message of its kind precedes and
	// follows what plays, as of revision aroundRev of the history of
	// aroundKey.
	before, after bool
	aroundKey     model.MessageKey
	aroundRev     uint64
	// playback and source are the message's while it is loaded; they go
	// when another plays, or the chat changes, and release then frees the
	// decoder and the file under them.
	playback audioPlayback
	source   *audioSource
	release  func()
	// video makes the pictures of a video message that plays.
	video *roundVideo
	// pageRound is it where the page plays it, sound and all.
	pageRound *pageRound
	// work counts what else uses the decoder or the file: they are freed
	// once it is done.
	work    *sync.WaitGroup
	samples int64
	cancel  context.CancelFunc
	// waveforms are those worked out for voice messages sent without one,
	// by media ID. shown are the IDs whose waveform was sought as soon as
	// they were shown, each once; busy tells one is: one at a time.
	waveforms map[string][]byte
	shown     map[string]bool
	busy      bool
	// external is a message whose format no decoder here takes, for the
	// page to open in the external player on its next frame, from
	// externalAt (below 0, from the start).
	external   *model.Message
	externalAt time.Duration
	// prepare opens a paused output. Tests replace audio.Prepare here.
	prepare func(audio.Source) (audioPlayback, error)
	// fade is how long music fades out and in when the queue goes on by
	// itself, and overlap how long the next track plays over the end of
	// the one before it then; manualFade and manualOverlap are the same
	// for a track skipped or picked while another plays (audio_fade.go).
	// arriving is how long the track the queue goes on to fades in.
	// fading are the tracks left that still fade out.
	// repeat and shuffle are the order music plays in, the setting every
	// queue takes (music_order.go); saveOrder keeps a change of it.
	repeat                    musicRepeat
	shuffle                   bool
	saveOrder                 func(musicRepeat, bool)
	fade, overlap             time.Duration
	manualFade, manualOverlap time.Duration
	arriving                  time.Duration
	fading                    []*fadingTrack
}

type tempoControl interface {
	SetTempo(float64)
	Tempo() float64
}

// audioPlayback is an *audio.Playback, or what a test gives instead.
type audioPlayback interface {
	Pause()
	Resume()
	Playing() bool
	Ended() bool
	Position() int64
	SeekSample(pos int64) error
	SetVolume(volume float64)
	Close()
}

// preparePlayback opens a paused output for tracks, messages and the video
// viewer. Native builds and browsers without AudioWorklet use Oto's mixer.
func preparePlayback(ctx context.Context, kind model.MessageKind, reader audio.Source, src *audioSource, stretch *audio.Stretched, samples int64, fail func(error)) (audioPlayback, error) {
	out, err := prepareWorklet(ctx, kind, reader, src, stretch, samples, fail)
	if err != nil || out != nil {
		return out, err
	}
	mixed, err := audio.Prepare(src)
	if err != nil {
		return nil, err
	}
	return mixed, nil
}

// audioState is what the player tells of a message.
type audioState struct {
	frameAt                  time.Duration
	timescale                uint32
	rate, bytes              int64
	active, loading, playing bool
	// progress is how much of the message was heard, from 0 to 1.
	progress float32
	elapsed  time.Duration
	duration time.Duration
	// uploading says the file is on its way to Telegram, or that a timed one
	// is on its way from it (chatPage.transferring), uploaded how far it
	// went: a ring of it takes the button, whose cross cancels it.
	uploading bool
	uploaded  float32
}

// audioFormat is how voice message, video message or music m is decoded in
// the client: "opus", "dr" for pkg/drdec, "aac", "round" for an MP4 video
// message, or "" when it is not.
func audioFormat(m model.Message) string {
	if m.Kind == model.MessageRound && m.Media != nil && (m.Media.MIMEType == "video/mp4" || m.Media.MIMEType == "") {
		return "round"
	}
	if m.Kind != model.MessageVoice && m.Kind != model.MessageMusic || m.Media == nil {
		return ""
	}
	mime := m.Media.MIMEType
	switch {
	case mime == "audio/ogg" || mime == "audio/opus" || mime == "" && m.Kind == model.MessageVoice:
		return "opus"
	case drdec.FormatOf(mime) != 0:
		return "dr"
	case mime == "audio/mp4" || mime == "audio/m4a" || mime == "audio/x-m4a":
		return "aac"
	}
	return ""
}

// internalAudio reports whether m plays in the client.
func internalAudio(m model.Message) bool { return audioFormat(m) != "" }

// errFormat marks a file no decoder here takes. Only direct playback
// hands it to the external player.
var errFormat = errors.New("audio: format not supported")

// audioFile is the file of a message as the player reads it.
type audioFile struct {
	rate int64 // Decoder sample rate, before resampling.
	r    io.ReaderAt
	size int64
	// data is the file when it is all there; nil while it downloads.
	data  []byte
	close func()
}

// openFile gives m's file: a stream that downloads as it is read, when the
// store has one and the file is not all there yet, or else the file.
func openFile(ctx context.Context, source model.ConversationStore, m model.Message) (*audioFile, error) {
	// Inline web documents use upload.getWebFile via Media, not the
	// document range reader. Telegram-hosted audio still streams.
	if s, ok := source.(interface {
		MediaStream(context.Context, model.Message) (io.ReaderAt, int64, func(), error)
	}); ok && m.Media.Size > 0 && !strings.HasPrefix(m.Media.ID, "inline/") {
		streamCtx := context.Background()
		if m.TimedMedia() || model.IsSecretDialog(m.Key.ChatID) {
			// Nothing of a secret chat goes on loading once it is left.
			streamCtx = ctx
		}
		r, size, closeStream, err := s.MediaStream(streamCtx, m)
		if err != nil {
			return nil, err
		}
		f := &audioFile{r: r, size: size, close: closeStream}
		if b, ok := r.(*bytes.Reader); ok {
			// Cached whole: no stream.
			f.data = make([]byte, b.Size())
			if _, err := b.ReadAt(f.data, 0); err != nil && !errors.Is(err, io.EOF) {
				f.data = nil
			}
		}
		return f, nil
	}
	data, err := source.Media(ctx, m)
	if err != nil {
		return nil, err
	}
	return fileOf(data), nil
}

// fileOf is data as an audioFile.
func fileOf(data []byte) *audioFile {
	return &audioFile{r: bytes.NewReader(data), size: int64(len(data)), data: data, close: func() {}}
}

// all is the whole file, downloaded if it is not yet.
func (f *audioFile) all() ([]byte, error) {
	if f.data != nil {
		return f.data, nil
	}
	data := make([]byte, f.size)
	if _, err := f.r.ReadAt(data, 0); err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	return data, nil
}

// openSound gives the sound of a recording, and what frees it.
type openSound func(ctx context.Context, source model.ConversationStore, m model.Message) (audio.Source, func(), error)

// recordingSound opens the sound of m, a voice or a video message, whatever
// plays them.
func recordingSound(ctx context.Context, source model.ConversationStore, m model.Message) (audio.Source, func(), error) {
	f, err := openFile(ctx, source, m)
	if err != nil {
		return nil, nil, err
	}
	sound, _, release, err := openAudio(ctx, m, f)
	if err != nil {
		f.close()
		return nil, nil, err
	}
	return sound, func() { release(); f.close() }, nil
}

// openAudio opens m's file, f, with a decoder of its own, and returns it as
// a source with its length and what frees the decoder. A file of a format
// the decoder does not take fails with errFormat.
func openAudio(ctx context.Context, m model.Message, f *audioFile) (audio.Source, int64, func(), error) {
	resampled := func(d interface {
		audio.Source
		Rate() int64
		Frames() int64
	}, err error, release func()) (audio.Source, int64, func(), error) {
		var src *audio.Resampled
		if err == nil {
			f.rate = d.Rate()
			src, err = audio.Resample(d, f.rate, d.Frames())
		}
		if err != nil {
			release()
			return nil, 0, nil, fmt.Errorf("%w: %w", errFormat, err)
		}
		return src, src.Samples(), release, nil
	}
	switch audioFormat(m) {
	case "aac", "round":
		if stream, err := mp4Opus(f); err == nil {
			return playOpus(ctx, stream)
		} else if !errors.Is(err, mp4.ErrUnsupportedAudio) {
			return nil, 0, nil, fmt.Errorf("%w: %w", errFormat, err)
		}
		system := &systemDecoding.audio
		if m.Kind == model.MessageRound {
			system = &systemDecoding.video
		}
		if system.Load() {
			s, err := mediacodec.OpenSound(f.r, f.size)
			if err == nil {
				return resampled(s, nil, func() { _ = s.Close() })
			}
			log.Printf("a sound is not decoded by the system: %v", err)
		}
		module, err := wasmmodule.AACDec.Load(ctx)
		if err != nil {
			// No decoder to fetch, offline say: the external player may
			// have one.
			return nil, 0, nil, fmt.Errorf("%w: %w", errFormat, err)
		}
		rt, err := aac.NewRuntime(ctx, module)
		if err != nil {
			return nil, 0, nil, err
		}
		release := func() { rt.Close(context.Background()) }
		// Reading goes on after ctx, which only bounds the opening.
		d, err := rt.OpenAt(context.Background(), f.r, f.size)
		return resampled(d, err, release)
	case "dr":
		rt, err := drdec.NewRuntime(ctx)
		if err != nil {
			return nil, 0, nil, err
		}
		release := func() { rt.Close(context.Background()) }
		// An MP3 still downloading takes its length from Telegram, not from
		// reading it through.
		var length time.Duration
		if f.data == nil {
			length = m.Media.Duration
		}
		d, err := rt.OpenAt(context.Background(), drdec.FormatOf(m.Media.MIMEType), f.r, f.size, length)
		return resampled(d, err, release)
	}
	// An OGG file is read whole: its last page tells its length, and voice
	// messages are small.
	data, err := f.all()
	if err != nil {
		return nil, 0, nil, err
	}
	stream, err := opus.Parse(data)
	if err != nil {
		// Vorbis, say.
		return nil, 0, nil, fmt.Errorf("%w: %w", errFormat, err)
	}
	return playOpus(ctx, stream)
}

// mp4Opus is the Opus sound of the MP4 file f, which video messages recorded
// in a browser without an AAC encoder have; mp4.ErrUnsupportedAudio when its
// sound is of another codec.
func mp4Opus(f *audioFile) (*opus.Stream, error) {
	track, err := mp4.DemuxOpusAt(f.r, f.size)
	if err != nil {
		return nil, err
	}
	// Opus has 48000 units a second in MP4, whatever it was made of.
	if track.Timescale != opus.Rate {
		return nil, fmt.Errorf("Opus of %d units a second", track.Timescale)
	}
	return opus.NewTimedStream(track.Config, track.Starts, track.Unit)
}

// playOpus is openAudio for an Opus stream.
func playOpus(ctx context.Context, stream *opus.Stream) (audio.Source, int64, func(), error) {
	rt, err := opus.NewRuntime(ctx)
	if err != nil {
		return nil, 0, nil, err
	}
	release := func() { rt.Close(context.Background()) }
	decoder, err := rt.NewDecoder(ctx)
	var reader *opus.Reader
	if err == nil {
		reader, err = stream.NewReader(context.Background(), decoder)
	}
	if err != nil {
		release()
		return nil, 0, nil, err
	}
	return reader, stream.Samples(), release, nil
}

// state is what the player tells of m.
func (v *audioPlayer) state(m model.Message) audioState {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.stateLocked(m)
}

func (v *audioPlayer) stateLocked(m model.Message) audioState {
	if v.key != m.Key || v.key == (model.MessageKey{}) {
		return audioState{}
	}
	s := audioState{active: true, loading: v.loading}
	if v.lyricsFile != nil {
		s.rate, s.bytes = v.lyricsFile.rate, v.lyricsFile.size
	}
	if v.playback != nil {
		pos := v.playback.Position()
		if v.samples > 0 {
			s.duration = time.Duration(v.samples) * time.Second / audio.Rate
			if v.playback.Ended() {
				pos = v.samples
			}
			s.progress = min(1, float32(pos)/float32(v.samples))
		}
		s.playing = v.playback.Playing()
		s.elapsed = time.Duration(pos) * time.Second / audio.Rate
	}
	if v.video != nil {
		s.frameAt, s.timescale = time.Duration(v.video.shownAt.Load()), v.video.timescale
	} else if v.pageRound != nil {
		s.frameAt, s.timescale = s.elapsed, v.pageRound.timescale
	}
	return s
}

// waveform is m's, or the one worked out for it; nil if there is neither.
func (v *audioPlayer) waveform(m model.Message) []byte {
	if len(m.Media.Waveform) > 0 {
		return m.Media.Waveform
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.waveforms[m.Media.ID]
}

// roundPicture is the picture of video message m to draw, side pixels
// across, while m plays; nil otherwise, and before its first picture. Where
// the page plays it that is a still, and the hole shows the video over it.
func (v *audioPlayer) roundPicture(m model.Message, now time.Time, side int) (image.Image, pagevideo.Hole) {
	v.mu.Lock()
	video, page := v.video, v.pageRound
	playing := v.key == m.Key && v.key != (model.MessageKey{})
	v.mu.Unlock()
	switch {
	case !playing:
		return nil, pagevideo.Hole{}
	case page != nil:
		return page.still, page.clip.Hole(true)
	case video == nil:
		return nil, pagevideo.Hole{}
	}
	return video.take(now, side), pagevideo.Hole{}
}

// takeExternal is the message to open in the external player, once, and
// the time to open it at (below 0, the start).
func (v *audioPlayer) takeExternal() (*model.Message, time.Duration) {
	if v == nil {
		return nil, -1
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	m := v.external
	v.external = nil
	return m, v.externalAt
}

// audioSeek is where to move what plays, of samples in all: the sample
// to play from.
type audioSeek func(samples int64) int64

// fractionSeek moves to at, from 0 to 1, of what plays; nil below 0.
func fractionSeek(at float32) audioSeek {
	if at < 0 {
		return nil
	}
	return func(samples int64) int64 { return int64(at * float32(samples)) }
}

// timeSeek moves to at from the start, or to the end of what is shorter.
func timeSeek(at time.Duration) audioSeek {
	return func(samples int64) int64 {
		return min(samples, int64(at*audio.Rate/time.Second))
	}
}

// toggle plays m, or pauses it, or goes on with it. at, from 0 to 1, moves
// it there first; below 0, it plays from where it is.
func (v *audioPlayer) toggle(p *chatPage, m model.Message, at float32) {
	v.toggleIn(p, p.chat, m, at)
}

// playFrom plays m from at, a time from its start, as a timestamp names
// one: m goes on from there when it plays already.
func (v *audioPlayer) playFrom(p *chatPage, m model.Message, at time.Duration) {
	v.start(p, p.chat, m, timeSeek(at), at, audioStep{})
}

// toggleIn is toggle for a message shown in list, a chat or a thread of
// p's store, whatever p shows now.
func (v *audioPlayer) toggleIn(p *chatPage, list int64, m model.Message, at float32) {
	v.start(p, list, m, fractionSeek(at), -1, audioStep{})
}

// A zero step opens a message directly. Queue navigation carries both
// the track it replaces and the direction to continue if decoding fails.
type audioStep struct {
	from  model.MessageKey
	delta int
}

// start is toggleIn moving to seek, unless it is nil; externalAt is the
// time the external player is to start at when no decoder here takes m.
func (v *audioPlayer) start(p *chatPage, list int64, m model.Message, seek audioSeek, externalAt time.Duration, step audioStep) {
	if p.secret != nil && p.secret.pauseMusic != nil {
		// Its player is not the window's: the two would play at once.
		p.secret.pauseMusic()
	}
	if p.secret != nil && timedSecretMedia(m) {
		if step.from == (model.MessageKey{}) {
			p.secret.requestOpen(m, func() {
				v.mu.Lock()
				v.startLocked(p, list, m, seek, externalAt, step)
			})
		}
		return
	}
	v.mu.Lock()
	v.startLocked(p, list, m, seek, externalAt, step)
}

// startLocked releases the player lock before starting the decoder.
func (v *audioPlayer) startLocked(p *chatPage, list int64, m model.Message, seek audioSeek, externalAt time.Duration, step audioStep) {
	from := step.from
	fadeIn, delay := v.arriving, time.Duration(0)
	v.arriving = 0
	if from != (model.MessageKey{}) && v.key != from {
		v.mu.Unlock()
		return
	}
	if v.key == m.Key && v.key != (model.MessageKey{}) {
		defer v.mu.Unlock()
		defer v.notifyMusicWindowLocked()
		if v.loading || v.playback == nil {
			return
		}
		if seek != nil {
			_ = v.playback.SeekSample(seek(v.samples))
			v.playback.Resume()
			return
		}
		v.togglePlaybackLocked()
		return
	}
	var origin musicListOrigin
	if from == (model.MessageKey{}) && p.audioListOrigin != nil {
		origin = p.audioListOrigin()
	}
	changedOrigin := from == (model.MessageKey{}) && v.music != nil && origin != v.music.origin
	pages := v.pages
	if from == (model.MessageKey{}) && (p != v.page || list != v.list || changedOrigin || pages != nil && !queued(pages.items, m.Key)) {
		pages = nil
	}
	queue := v.queue
	// Going on through the list kept, the player has it; what is played
	// from a page takes the page's, a list of its own or none.
	if from == (model.MessageKey{}) && (p != v.page || list != v.list || changedOrigin || !queued(queue, m.Key)) {
		v.mu.Unlock()
		queue = nil
		if p.audioList != nil {
			queue = slices.Clone(p.audioList())
		}
		if pages == nil {
			pages = newAudioPages(p, list, m, origin, queue)
		}
		v.mu.Lock()
	}
	music := v.music
	if m.Kind != model.MessageMusic {
		music = nil
	} else if music == nil || p != v.page || list != v.list || changedOrigin || (from == (model.MessageKey{}) && !music.contains(m.Key)) {
		music = &musicQueue{anchor: m.Key, origin: origin, repeat: v.repeat}
		if p.audioList != nil {
			music.sync(queue, m.Key)
		}
		if v.shuffle {
			// The order chosen goes on with another queue, as Telegram
			// Desktop's playerOrderMode does.
			music.shuffle = true
			music.fillBag(m.Key, false)
		}
	} else if from == (model.MessageKey{}) && music.shuffle {
		music.remember(v.key)
		music.selectTrack(m.Key)
	}
	if m.Kind != model.MessageMusic {
		// Speech is not heard over music fading out.
		v.stopFadingLocked()
	} else if v.msg.Kind == model.MessageMusic && v.playback != nil && v.playback.Playing() {
		// The track left ends as if its end came max(fade, overlap) from
		// now, fading out before it; the next starts the overlap before
		// that end, fading in.
		fade, overlap := v.manualFade, v.manualOverlap
		if end := max(fade, overlap); end > 0 {
			v.detachLocked(end, fade)
			delay = end - overlap
		}
		fadeIn = fade
	}
	if pages == v.pages {
		v.pages = nil // A track change keeps the queue's outstanding reads.
	}
	v.stopLocked()
	v.external = nil
	v.pages = pages
	v.music = music
	ctx, cancel := context.WithCancel(context.Background())
	v.key, v.loading, v.cancel, v.work = m.Key, true, cancel, new(sync.WaitGroup)
	v.msg, v.page, v.list, v.externalAt, v.queue = m, p, list, externalAt, queue
	if pages != nil && music != nil && !music.haveSource {
		music.sync(pages.items, m.Key)
		music.haveSource = true
	}
	v.prefetchAudioLocked()
	work := v.work
	work.Add(1)
	v.notifyMusicWindowLocked()
	v.mu.Unlock()
	go func() {
		defer work.Done()
		defer crash.Recover("audio", func(e *crash.Panic) { v.fail(ctx, m, p, step.delta, e) })
		err := v.load(ctx, p, m, seek, fadeIn, delay, work)
		if err != nil && ctx.Err() == nil {
			v.fail(ctx, m, p, step.delta, err)
		}
		v.redraw(p)
	}()
}

// queued reports whether queue has the message of key.
func queued(queue []model.Message, key model.MessageKey) bool {
	return slices.ContainsFunc(queue, func(m model.Message) bool { return m.Key == key })
}

// streamPart is how far ahead of what plays the file is downloaded, a part
// at a time: MediaStream's parts.
const streamPart = 128 << 10

// load opens m's file, and starts playing it; the rest of a file that
// downloads as it plays is downloaded ahead, counted in work.
func (v *audioPlayer) load(ctx context.Context, p *chatPage, m model.Message, seek audioSeek, fadeIn, delay time.Duration, work *sync.WaitGroup) error {
	f, err := openFile(ctx, p.source, m)
	if err != nil {
		return err
	}
	var video *roundVideo
	if m.Kind == model.MessageRound {
		// A video message is small, and its pictures are demuxed from the
		// whole file: it plays once it is all there. One that is not, a
		// video sent as one, goes to the external player.
		if f.size > model.MaxMediaBytes {
			f.close()
			return fmt.Errorf("%w: a video message of %d bytes", errFormat, f.size)
		}
		data, err := f.all()
		f.close()
		if err != nil {
			return err
		}
		if pagevideo.Supported {
			err := v.loadPageRound(ctx, p, m, data, seek, work)
			if !errors.Is(err, pagevideo.ErrFormat) {
				return err
			}
			// Decoded here, then.
		}
		f = fileOf(data)
		if video, err = openRound(ctx, data); err != nil {
			return err
		}
	}
	reader, samples, releaseDecoder, err := openAudio(ctx, m, f)
	if video != nil && errors.Is(err, mp4.ErrNoAudio) {
		// Silent, it plays on a clock of its own length.
		silent := silenceOf(video.duration())
		reader, samples, releaseDecoder, err = silent, silent.samples, func() {}, nil
	}
	if err != nil {
		f.close()
		if video != nil {
			video.close()
		}
		return err
	}
	release := func() {
		releaseDecoder()
		f.close()
		if p.secret != nil {
			clear(f.data)
		}
		if video != nil {
			video.close()
		}
	}
	if seek != nil {
		if pos := seek(samples); pos > 0 {
			err = reader.SeekSample(pos)
		}
	}
	stretch := audio.Stretch(reader)
	source := &audioSource{reader: stretch}
	var playback audioPlayback
	if err == nil {
		v.mu.Lock()
		prepare, fadeOut := v.prepare, v.fade
		v.mu.Unlock()
		if m.Kind == model.MessageMusic {
			source.setFade(samplesOf(fadeIn), samplesOf(fadeOut), samples)
			source.setDelay(samplesOf(delay))
		}
		if prepare != nil {
			playback, err = prepare(source)
		} else {
			playback, err = preparePlayback(ctx, m.Kind, reader, source, stretch, samples, func(err error) {
				v.fail(ctx, m, p, 0, err)
			})
		}
	}
	var timed cloudView
	if err == nil && ctx.Err() == nil && m.TimedMedia() && !timed.begin(p.source, m) {
		err = context.Canceled
	}
	v.mu.Lock()
	if err != nil || ctx.Err() != nil || v.key != m.Key {
		v.mu.Unlock()
		timed.close()
		if playback != nil {
			playback.Close()
		}
		source.close()
		release()
		return err
	}
	v.timed = timed
	v.loading, v.playback, v.source, v.release, v.samples = false, playback, source, release, samples
	v.lyricsFile = f
	v.stretch, v.video = stretch, video
	playback.SetVolume(v.volume)
	if tempo, ok := playback.(tempoControl); ok {
		v.stretch = tempo
	}
	v.stretch.SetTempo(v.tempoLocked())
	// A replacement may have been selected while the output was opening.
	// Only the current request reaches the mixer, serialized with stopLocked.
	playback.Resume()
	v.notifyMusicWindowLocked()
	v.mu.Unlock()
	// A skipped voice or video message was never listened to.
	if listenable(m) && m.MediaUnread && !m.Outgoing && !m.TimedMedia() && !m.Deleted {
		if r, ok := p.source.(model.ContentReader); ok {
			r.ReadContents(m)
		}
	}
	work.Add(1)
	go func() {
		defer work.Done()
		defer crash.Recover("audio playback", func(e *crash.Panic) { v.fail(ctx, m, p, 0, e) })
		v.watch(ctx, m, playback)
	}()
	if video != nil {
		// release, which closes the decoder, waits for it.
		work.Add(1)
		go func() {
			defer work.Done()
			defer crash.Recover("video message", nil)
			clock := func() time.Duration {
				if playback.Ended() {
					return video.duration()
				}
				return time.Duration(playback.Position()) * time.Second / audio.Rate
			}
			if err := video.run(ctx, clock, p.invalidate); err != nil && ctx.Err() == nil {
				// The sound goes on without the pictures.
				p.reportMedia(err)
			}
		}()
	}
	if f.data == nil {
		// The rest downloads while it plays, a part at a time, so that
		// what plays next is there, and a move ahead finds it.
		work.Add(1)
		go func() {
			defer work.Done()
			defer crash.Recover("audio stream", nil)
			buf := make([]byte, streamPart)
			for off := int64(0); off < f.size && ctx.Err() == nil; off += streamPart {
				if _, err := f.r.ReadAt(buf[:min(int64(streamPart), f.size-off)], off); err != nil && !errors.Is(err, io.EOF) {
					return
				}
			}
		}()
	}
	if m.Kind == model.MessageVoice {
		// One that came without a waveform gets one, from a decoder of its
		// own, while it plays.
		v.workOutWaveform(ctx, p.source, m, f)
	}
	return nil
}

// workOutWaveform makes the waveform of voice message m of source from its
// file, unless it has one.
func (v *audioPlayer) workOutWaveform(ctx context.Context, source model.ConversationStore, m model.Message, f *audioFile) {
	v.mu.Lock()
	has := len(m.Media.Waveform) > 0 || v.waveforms[m.Media.ID] != nil
	v.mu.Unlock()
	if has {
		return
	}
	w, err := waveformOf(ctx, m, f)
	if err != nil {
		return
	}
	v.mu.Lock()
	if v.waveforms == nil {
		v.waveforms = map[string][]byte{}
	}
	v.waveforms[m.Media.ID] = w
	v.mu.Unlock()
	// A store that keeps it has it the next time, without the file.
	if k, ok := source.(model.WaveformKeeper); ok && !inlineAudioMessage(m) {
		k.KeepWaveform(m, w)
	}
}

// waveformOf decodes voice message m through and makes its waveform, as
// Telegram Desktop does for a voice message that came without one.
func waveformOf(ctx context.Context, m model.Message, f *audioFile) ([]byte, error) {
	// The file is shown as it plays: its rate is of the decoder that plays it.
	own := *f
	reader, samples, release, err := openAudio(ctx, m, &own)
	if err != nil {
		return nil, err
	}
	defer release()
	loudness := voice.NewLoudness(samples)
	pcm := make([]audio.Frame, audio.Rate/10)
	mono := make([]int16, len(pcm))
	for ctx.Err() == nil {
		n, err := reader.Read(pcm)
		for i, f := range pcm[:n] {
			mono[i] = f.Mono()
		}
		loudness.Add(mono[:n])
		if errors.Is(err, io.EOF) {
			return loudness.Waveform(), nil
		}
		if err != nil {
			return nil, err
		}
	}
	return nil, ctx.Err()
}

// waveformMax is the largest voice message whose waveform is worked out as
// soon as it is shown: a longer one gets it when it is played.
const waveformMax = 3 << 20

// showWaveform works out, in the background, the waveform of voice message
// m shown without one, as Telegram Desktop does once it has the file: one
// at a time, each once.
func (v *audioPlayer) showWaveform(p *chatPage, m model.Message) {
	if m.Kind != model.MessageVoice || !internalAudio(m) || len(m.Media.Waveform) > 0 || m.Media.Size > waveformMax || timedSecretMedia(m) || m.TimedMedia() {
		return
	}
	v.mu.Lock()
	if v.busy || v.shown[m.Media.ID] {
		v.mu.Unlock()
		return
	}
	if v.shown == nil {
		v.shown = map[string]bool{}
	}
	v.busy, v.shown[m.Media.ID] = true, true
	v.mu.Unlock()
	// The worker takes a copy of its own: captured, m itself would be moved
	// to the heap on every call, every frame, for each voice message shown.
	voiceMessage := m
	go func() {
		defer func() {
			v.mu.Lock()
			v.busy = false
			v.mu.Unlock()
			p.invalidate()
		}()
		defer crash.Recover("voice waveform", nil)
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		data, err := p.source.Media(ctx, voiceMessage)
		if err != nil {
			// Offline, say: it is tried again when played.
			return
		}
		v.workOutWaveform(ctx, p.source, voiceMessage, fileOf(data))
	}()
}

// A cancelled attempt must not affect a newer attempt at the same message.
func (v *audioPlayer) fail(ctx context.Context, m model.Message, p *chatPage, delta int, err error) {
	v.mu.Lock()
	if ctx.Err() != nil || v.key != m.Key {
		v.mu.Unlock()
		return
	}
	external := errors.Is(err, errFormat)
	if external && delta != 0 {
		v.skipUnsupportedLocked(ctx, delta)
		return
	}
	v.stopLocked()
	v.notifyMusicWindowLocked()
	external = external && !inlineAudioMessage(m) && !timedSecretMedia(m) && !m.TimedMedia()
	if external {
		v.external = &m
	}
	v.mu.Unlock()
	if !external {
		p.reportMedia(err)
	}
	v.redraw(p)
}

// skipUnsupportedLocked runs on the decoder goroutine and releases mu.
// No playback or end watcher exists yet, so wait here if the next item
// is still being fetched. A new play request cancels this one.
func (v *audioPlayer) skipUnsupportedLocked(ctx context.Context, delta int) {
	for {
		var next model.Message
		var ok bool
		if v.music == nil {
			items := v.queue
			if v.pages != nil {
				items = v.pages.items
			} else if v.page.audioList == nil {
				items = v.page.audioMessages(v.list)
			}
			next, ok = neighborAudio(items, v.msg, delta)
		}
		if !ok && v.waitingForAudioLocked(delta) {
			ready := make(chan struct{})
			v.pages.ready = ready
			v.mu.Unlock()
			select {
			case <-ctx.Done():
				return
			case <-ready:
			}
			v.mu.Lock()
			if ctx.Err() != nil {
				v.mu.Unlock()
				return
			}
			continue
		}
		if v.music != nil {
			v.music.reject(v.msg)
			// A rejected track cannot repeat, even in repeat-one mode.
			next, ok = v.music.step(v.key, delta, false)
		}
		if ok {
			v.startLocked(v.page, v.list, next, nil, -1, audioStep{v.key, delta})
		} else {
			v.stopLocked()
			v.notifyMusicWindowLocked()
			v.mu.Unlock()
		}
		return
	}
}

// pause pauses what plays, as a video that starts in the viewer does.
func (v *audioPlayer) pause() {
	if v == nil {
		return
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	v.stopFadingLocked()
	if v.playback != nil && v.playback.Playing() {
		v.playback.Pause()
		v.skipDelayLocked()
		v.notifyMusicWindowLocked()
	}
}

// stop ends what plays and gives back its memory.
func (v *audioPlayer) stop() {
	if v == nil {
		return
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	v.stopFadingLocked()
	v.stopLocked()
	v.notifyMusicWindowLocked()
}

func (v *audioPlayer) stopLocked() {
	v.timed.close()
	if v.pages != nil && v.pages.cancel != nil {
		v.pages.cancel()
	}
	v.pages = nil
	v.lyricsFile = nil
	if v.cancel != nil {
		v.cancel()
	}
	if v.playback != nil {
		v.playback.Close()
	}
	if v.pageRound != nil {
		v.pageRound.clip.Close()
		v.pageRound = nil
	}
	if release, source, work := v.release, v.source, v.work; release != nil {
		// The output may be reading the source: its decoder is freed once
		// it is done, and the UI does not wait for that.
		go func() {
			defer crash.Recover("audio release", nil)
			source.close()
			if work != nil {
				work.Wait()
			}
			release()
		}()
	}
	v.key, v.loading, v.playback, v.release, v.source, v.work, v.samples, v.cancel = model.MessageKey{}, false, nil, nil, nil, nil, 0, nil
	v.msg, v.list, v.stretch, v.video, v.queue, v.music = model.Message{}, 0, nil, nil, nil, nil
}

// audioSource is the reader of a voice message, as the output reads it
// from its own goroutine: once closed, it reads nothing more, so that the
// runtime under it can close.
type audioSource struct {
	meter  atomic.Pointer[rhythmMeter]
	mu     sync.Mutex
	reader audio.Source
	closed bool
	// fade shapes a music track's sound: its fades in and out, and its
	// fade when it is left for another (audio_fade.go).
	fade audioFade
}

func (s *audioSource) Read(pcm []audio.Frame) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.fade.over() {
		return 0, io.EOF
	}
	if s.fade.delay > 0 {
		// Silence while the track left fades out, before this one starts.
		n := int(min(int64(len(pcm)), s.fade.delay))
		clear(pcm[:n])
		s.fade.delay -= int64(n)
		return n, nil
	}
	meter := s.meter.Load()
	shaped := s.fade.shapes()
	if meter == nil && !shaped {
		return s.reader.Read(pcm)
	}
	from := s.reader.Position()
	n, err := s.reader.Read(pcm)
	to := s.reader.Position()
	if meter != nil {
		// The rhythm is the track's as it is, not as it fades.
		meter.analyze(pcm[:n], from, to)
	}
	if shaped {
		s.fade.shape(pcm[:n], from, to)
	}
	return n, err
}

func (s *audioSource) SeekSample(pos int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	if meter := s.meter.Load(); meter != nil {
		meter.reset()
	}
	// A track moved plays from where it is moved to at once.
	s.fade.delay = 0
	return s.reader.SeekSample(pos)
}

func (s *audioSource) Position() int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.reader.Position()
}

// close waits for a read under way, and ends reading.
func (s *audioSource) close() {
	s.mu.Lock()
	s.closed = true
	s.mu.Unlock()
}

// audioRow is what the row of a voice message or music keeps between
// frames: where its waveform or bar was, and where a drag across it is.
type audioRow struct {
	button widget.Clickable
	// ring turns on the button while the file opens, as a file's
	// download does.
	ring downloadRing
	// width is the waveform's or the bar's on the last frame; drag is where
	// a press on it is, from 0 to 1, below 0 when there is none.
	width   int
	drag    float32
	pressed bool
	// bars are the waveform's bars, worked out of waveform once rather than
	// in every frame.
	waveform []byte
	bars     []int
	// round is a video message's: where a press on it is.
	round roundSeek
	// cover is the picture of the music of media coverOf, while it is sent,
	// decoded once rather than in every frame.
	coverOf string
	cover   image.Image
	// wave is how much the bar's part played waves: while it plays.
	wave wdk.FloatTween
}

// waveformBars returns the bars of waveform, kept from the last frame while
// it is the same.
func (r *audioRow) waveformBars(waveform []byte) []int {
	if r.bars == nil || !bytes.Equal(r.waveform, waveform) {
		r.waveform, r.bars = waveform, voice.Bars(waveform)
	}
	return r.bars
}

// updateSeek handles a click or drag on a waveform or music bar. A
// release starts playback at that fraction, even on an inactive row.
func (vr *audioRow) updateSeek(gtx layout.Context, p *chatPage, list int64, m model.Message) {
	if !vr.pressed {
		vr.drag = -1
	}
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: vr, Kinds: pointer.Press | pointer.Drag | pointer.Release | pointer.Cancel})
		if !ok {
			break
		}
		e, ok := ev.(pointer.Event)
		if !ok || vr.width <= 0 {
			continue
		}
		at := max(0, min(1, e.Position.X/float32(vr.width)))
		switch e.Kind {
		case pointer.Press:
			if e.Source == pointer.Mouse && e.Buttons != pointer.ButtonPrimary {
				continue
			}
			vr.pressed, vr.drag = true, at
		case pointer.Drag:
			if vr.pressed {
				vr.drag = at
			}
		case pointer.Release:
			if vr.pressed {
				p.audio.toggleIn(p, list, m, at)
			}
			vr.pressed, vr.drag = false, -1
		case pointer.Cancel:
			vr.pressed, vr.drag = false, -1
		}
	}
}

func (vr *audioRow) update(gtx layout.Context, p *chatPage, m model.Message) (audioState, float32) {
	vr.updateSeek(gtx, p, p.chat, m)
	upload, uploading := p.transferring(gtx, m)
	if vr.button.Clicked(gtx) {
		if uploading {
			p.cancelTransfer(m)
		} else if p.audio.state(m).loading {
			// The cross in the ring cancels it, as a file's download.
			p.audio.stop()
		} else {
			p.audio.toggle(p, m, -1)
		}
	}
	state := p.audio.state(m)
	state.uploading, state.uploaded = uploading, transferShare(upload.Done, upload.Total)
	if state.playing || state.loading {
		// The time and the progress move while it plays.
		gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(audioRowInterval())})
	}
	return state, vr.progress(state)
}

func (vr *audioRow) progress(state audioState) float32 {
	if vr.pressed {
		return vr.drag
	}
	return state.progress
}

// seekArea makes size, at the current origin, take the presses that move
// the row's audio.
func (vr *audioRow) seekArea(gtx layout.Context, size image.Point) {
	vr.width = size.X
	area := clip.Rect{Max: size}.Push(gtx.Ops)
	event.Op(gtx.Ops, vr)
	pointer.CursorPointer.Add(gtx.Ops)
	area.Pop()
}

// songCoverShade darkens a cover under the white icon of its button as
// Telegram Desktop's songCoverOverlayFg does, to 60% of its brightness: Gio
// blends in linear light, where its alpha of 0x66 would leave 80%.
var songCoverShade = color.NRGBA{A: 172}

// songCover is the picture of music m for a round button of size: the
// thumbnail it was sent with, or its own while it is being sent. It is nil
// for what has none, and until it loads; one that does not load is no failure
// to tell, the button stays as it is without a cover.
func (p *chatPage) songCover(vr *audioRow, m model.Message, size image.Point) image.Image {
	if p.images == nil {
		return nil
	}
	return vr.songCover(p.media, m, size)
}

func (vr *audioRow) songCover(media *chatmedia.Manager, m model.Message, size image.Point) image.Image {
	if m.Kind != model.MessageMusic || m.Media == nil || media == nil {
		return nil
	}
	for _, thumb := range []*model.MessageMedia{m.Media.LocalPreview, m.Media.Thumbnail} {
		if thumb == nil {
			continue
		}
		target := m
		target.Kind, target.Media = model.MessagePhoto, thumb
		status := media.StatusFit(target, false, size, true)
		if status.Frame != nil {
			return status.Frame
		}
		if status.Err == nil && !status.Cancelled {
			return status.Preview
		}
	}
	if len(m.Media.Preview) == 0 {
		return nil
	}
	if vr.coverOf != m.Media.ID {
		vr.coverOf, vr.cover = m.Media.ID, nil
		if im, err := sendfiles.CoverThumbnail(m.Media.Preview, size.X); err == nil {
			vr.cover = im
		}
	}
	return vr.cover
}

// audioPlate draws the circle of a round button of size, cover under its
// shade when there is one and the primary color otherwise, and returns the
// color of what lies on it.
func (p *chatPage) audioPlate(gtx layout.Context, cover image.Image, size image.Point) token.MatColor {
	if cover == nil {
		sc := scheme(gtx)
		paint.FillShape(gtx.Ops, sc.Primary.Color.AsNRGBA(), clip.Ellipse{Max: size}.Op(gtx.Ops))
		return sc.Primary.OnColor
	}
	defer clip.Ellipse{Max: size}.Push(gtx.Ops).Pop()
	gtx.Constraints = layout.Exact(size)
	widget.Image{Src: p.images.Op(cover), Fit: widget.Cover, Position: layout.Center}.Layout(gtx)
	paint.Fill(gtx.Ops, songCoverShade)
	return token.NewMatColorFromHexRGB(0xffffff)
}

// audioButton is the round button of an audio row, on cover when it is not
// nil: play, pause, or, while the file opens, the ring of a file's download,
// whose cross cancels it.
func (p *chatPage) audioButton(gtx layout.Context, vr *audioRow, state audioState, cover image.Image) layout.Dimensions {
	return clickTarget(gtx, &vr.button, gtx.Dp(22), func(gtx layout.Context) layout.Dimensions {
		return p.audioButtonFace(gtx, vr, state, cover, gtx.Dp(44))
	})
}

func (p *chatPage) audioButtonFace(gtx layout.Context, vr *audioRow, state audioState, cover image.Image, d int) layout.Dimensions {
	size := image.Pt(d, d)
	ink := p.audioPlate(gtx, cover, size)
	gtx.Constraints = layout.Exact(size)
	if state.uploading {
		return vr.ring.layout(gtx, d, true, state.uploaded, iconClear, ink, wdk.AnimationsEnabled(gtx))
	}
	if state.loading {
		return vr.ring.layout(gtx, d, true, -1, iconClear, ink, wdk.AnimationsEnabled(gtx))
	}
	vr.ring.reset()
	layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		icon := iconPlayFile
		if state.playing {
			icon = iconPauseFile
		}
		return exact(gtx, image.Pt(gtx.Dp(24), gtx.Dp(24)), func(gtx layout.Context) layout.Dimensions {
			return icon(gtx, ink)
		})
	})
	return layout.Dimensions{Size: size}
}

// audioTime is the time an audio row tells: its length, and how far it
// played once it did.
func audioTime(state audioState, length time.Duration) string {
	text := playTime(length)
	if state.active && !state.loading && (state.playing || state.elapsed > 0) {
		text = playTime(state.elapsed) + " / " + text
	}
	return text
}

// voiceLayout draws a voice message as Telegram Desktop does: a round
// button, the waveform, heard part in the primary color, and the time. A
// click on the waveform, or a drag across it, moves the message there.
func (p *chatPage) voiceLayout(gtx layout.Context, r *messageRow, m model.Message, l localization.Catalog) layout.Dimensions {
	vr := &r.audio
	state, progress := vr.update(gtx, p, m)
	p.audio.showWaveform(p, m)
	sc := scheme(gtx)
	dims := layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions { return p.audioButton(gtx, vr, state, nil) }),
		layout.Rigid(layout.Spacer{Width: 12}.Layout),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					size := image.Pt(gtx.Constraints.Max.X, gtx.Dp(22))
					drawWaveform(gtx, vr.waveformBars(p.audio.waveform(m)), size, progress, sc.Primary.Color, audioRest(sc))
					vr.seekArea(gtx, size)
					return layout.Dimensions{Size: size}
				}),
				vspace(4),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					// Measure the duration itself, not the waveform's full width.
					gtx.Constraints.Min.X = 0
					line := layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return label(gtx, p.recordingTime(gtx, m, audioTime(state, m.Media.Duration), l), token.TypestyleBodySmall, sc.SurfaceVariant.OnColor, 1)
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							if !m.MediaUnread {
								return layout.Dimensions{}
							}
							// Not listened to yet: a dot, as in Telegram Desktop.
							d := gtx.Dp(6)
							size := image.Pt(gtx.Dp(6)+d, d)
							paint.FillShape(gtx.Ops, sc.Primary.Color.AsNRGBA(), clip.Ellipse{Min: image.Pt(size.X-d, 0), Max: size}.Op(gtx.Ops))
							return layout.Dimensions{Size: size}
						}),
					)
					r.time.voiceLine = line.Size
					return line
				}),
			)
		}),
	)
	// Include the play button and gap to the left of the duration.
	r.time.voiceLine.X += dims.Size.X - vr.width
	return dims
}

// musicLayout draws music as Telegram Desktop does: a round button on its
// cover, the performer and the title, a bar of how much was heard, and the time. A
// click on the bar, or a drag across it, moves the music there.
func (p *chatPage) musicLayout(gtx layout.Context, r *messageRow, m model.Message, l localization.Catalog) layout.Dimensions {
	vr := &r.audio
	state, progress := vr.update(gtx, p, m)
	sc := scheme(gtx)
	title := m.Media.Title
	if title == "" {
		title = m.Media.FileName
	}
	if title == "" {
		title = l.T("history.file")
	}
	performer := m.Media.Performer
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			d := gtx.Dp(44)
			return p.audioButton(gtx, vr, state, p.songCover(vr, m, image.Pt(d, d)))
		}),
		layout.Rigid(layout.Spacer{Width: 12}.Layout),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return label(gtx, title, token.TypestyleBodyLargeEmphasized, sc.Surface.OnColor, 1)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					if performer == "" {
						return layout.Dimensions{}
					}
					return label(gtx, performer, token.TypestyleBodySmall, sc.SurfaceVariant.OnColor, 1)
				}),
				vspace(6),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return vr.musicSeekBar(gtx, state, progress)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return label(gtx, audioTime(state, m.Media.Duration), token.TypestyleBodySmall, sc.SurfaceVariant.OnColor, 1)
				}),
			)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			// What the page puts at the end, as the account's playlist
			// its handle.
			if p.songHandle == nil {
				return layout.Dimensions{}
			}
			return layout.Inset{Left: 8}.Layout(gtx, func(gtx layout.Context) layout.Dimensions { return p.songHandle(gtx, m) })
		}),
	)
}

// audioRest is the color of what was not heard yet of a waveform or a bar:
// the bubble's own text, faded, as in Telegram Desktop. The theme's outline
// it used to be was lost on bubbles of a color of their own, as a red one
// in a dark theme.
func audioRest(sc *token.Scheme) token.MatColor {
	return sc.SurfaceVariant.OnColor.SetOpacity(0.4)
}

// drawBar draws how much of music was heard: a thin track across size, the
// part before progress in heard, and a knob at progress while it plays.
func drawBar(gtx layout.Context, size image.Point, progress float32, knob bool, heard, rest token.MatColor) {
	h := gtx.Dp(3)
	y := (size.Y - h) / 2
	x := int(progress * float32(size.X))
	paint.FillShape(gtx.Ops, rest.AsNRGBA(), clip.UniformRRect(image.Rect(0, y, size.X, y+h), h/2).Op(gtx.Ops))
	paint.FillShape(gtx.Ops, heard.AsNRGBA(), clip.UniformRRect(image.Rect(0, y, x, y+h), h/2).Op(gtx.Ops))
	if knob {
		d := gtx.Dp(10)
		c := image.Pt(min(max(x, d/2), size.X-d/2), size.Y/2)
		paint.FillShape(gtx.Ops, heard.AsNRGBA(), clip.Ellipse{Min: c.Sub(image.Pt(d/2, d/2)), Max: c.Add(image.Pt(d/2, d/2))}.Op(gtx.Ops))
	}
}

func (vr *audioRow) musicSeekBar(gtx layout.Context, state audioState, progress float32) layout.Dimensions {
	sc := scheme(gtx)
	// The bar is thin; the area that moves it is taller.
	size := image.Pt(gtx.Constraints.Max.X, gtx.Dp(16))
	wave := vr.wave.AnimateFor(gtx, wdk.AnimationProgress, boolAmount(state.playing && wdk.AnimationEnabled(gtx, wdk.AnimationProgress)))
	style := seekBarStyle{heard: sc.Primary.Color, rest: audioRest(sc), stroke: 3, gap: 4, thumb: 14}
	if !state.active {
		style.thumb = 0
	}
	drawSeekBar(gtx, size, progress, wave, 0, seekWavePhase(gtx, wave), style)
	vr.seekArea(gtx, size)
	return layout.Dimensions{Size: size}
}

// drawWaveform draws bars, from 0 to 31, as rounded strokes across size,
// those before progress in heard and the rest in rest. Without bars, a flat
// line stands for the waveform.
func drawWaveform(gtx layout.Context, bars []int, size image.Point, progress float32, heard, rest token.MatColor) {
	stroke, gap := gtx.Dp(3), gtx.Dp(2)
	count := max(1, (size.X+gap)/(stroke+gap))
	for i := range count {
		value := 0
		if len(bars) > 0 {
			// Resample the bars to the strokes that fit, keeping peaks.
			from, to := i*len(bars)/count, max(i*len(bars)/count+1, (i+1)*len(bars)/count)
			for _, b := range bars[from:min(to, len(bars))] {
				value = max(value, b)
			}
		}
		h := max(stroke, size.Y*value/31)
		x := i * (stroke + gap)
		color := rest
		if float32(x+stroke/2) <= progress*float32(size.X) {
			color = heard
		}
		rect := image.Rect(x, (size.Y-h)/2, x+stroke, (size.Y+h)/2)
		paint.FillShape(gtx.Ops, color.AsNRGBA(), clip.UniformRRect(rect, stroke/2).Op(gtx.Ops))
	}
}

// playTime is a duration as a voice message tells it: 0:07, 1:23:45.
func playTime(d time.Duration) string {
	s := int(d.Round(time.Second) / time.Second)
	if s >= 3600 {
		return fmt.Sprintf("%d:%02d:%02d", s/3600, s/60%60, s%60)
	}
	return fmt.Sprintf("%d:%02d", s/60, s%60)
}
