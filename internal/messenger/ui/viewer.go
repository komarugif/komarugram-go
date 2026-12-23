// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"fmt"
	"image"
	"image/color"
	"math"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"

	"gio-mw/token"
	"gio-mw/wdk"

	"gioui.org/f32"
	"gioui.org/gesture"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/io/semantic"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"

	"komarugram/internal/appwindow"
	"komarugram/internal/crash"
	"komarugram/internal/messenger/chatmedia"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
	"komarugram/internal/pagevideo"
	"komarugram/pkg/resample"
)

// The viewer's background: nearly opaque over the chat, and in a window of
// its own lighter the more the compositor does to keep the picture readable
// over whatever the desktop shows.
var (
	viewerBackdrop        = color.NRGBA{R: 8, G: 9, B: 12, A: 244}
	viewerBackdropClear   = color.NRGBA{R: 8, G: 9, B: 12, A: 215}
	viewerBackdropBlurred = color.NRGBA{R: 8, G: 9, B: 12, A: 150}
)

const (
	viewerBar       = unit.Dp(56)
	viewerStrip     = unit.Dp(84)
	viewerThumb     = unit.Dp(56)
	viewerThumbGap  = unit.Dp(6)
	viewerArrow     = unit.Dp(48)
	viewerSide      = unit.Dp(72)
	viewerPage      = 60 // items asked for per request
	viewerPrefetch  = 8  // read more when this close to a loaded end
	viewerFullLimit = 4  // decoded full-size pictures: current, neighbours, the one before
	// viewerRingDelay keeps a picture that decodes quickly from flashing a
	// progress ring on the way.
	viewerRingDelay = 400 * time.Millisecond
)

// mediaViewer shows a chat's photos, videos or GIFs over the whole window:
// the current one at its own size, as far as the window allows, arrows to
// its neighbours and a strip of thumbnails below. It pages the chat's photos and videos, its
// GIFs, or the photos of its profile, as the strip comes near either end.
type mediaViewer struct {
	// window is the one it is drawn in, and under what is of a video of the
	// page there: see viewer_page.go.
	window       *appwindow.Window
	under        videoUnder
	inline       *inlinePreview
	rounds       *roundStrip
	inlineButton widget.Clickable
	news         *newsGallery
	// configureDecoders gives its media managers the settings of the decoders, in its
	// own frames; nil leaves them as they are.
	configureDecoders func()
	// tips shows what the buttons do: see tooltip.go.
	tips tooltips
	// avatar deletes a profile's photo or makes it the main one: see
	// viewer_avatar.go.
	avatar viewerAvatar
	// told tells what was done once the viewer closed on it, where the window
	// shows it; nil tells it in the viewer.
	told func(string)
	// moveTo is where the photo a profile opened with turned out to be, for the next
	// frame to show; zero for nowhere new. v.mu guards it.
	moveTo model.MessageID
	// shownMotion is the picture of a profile photo's video drawn last, nil for none.
	shownMotion image.Image
	shortcuts   shortcutPreferences
	source      model.ConversationStore
	// caption takes the clicks on a caption with spoilers, which uncover
	// them on the message captionRevealed.
	caption         gesture.Click
	captionRevealed model.MessageKey
	// photos, gifs and profiles page the galleries of viewerGallery.
	photos     model.PhotoGallery
	gifs       model.GIFGallery
	profiles   model.ProfilePhotoSource
	images     *imageOps
	invalidate func()
	// full decodes the picture on screen for the space it has; thumbs decodes
	// the smallest variant that covers a thumbnail; mid decodes one that
	// covers half the stage, shown while the original is on its way. A
	// chat tile has usually cached that one already.
	full, mid, thumbs *chatmedia.Manager

	open    bool
	focus   bool
	chat    int64
	current model.MessageID
	center  bool // scroll the strip to the current item on the next frame
	// previous is the item shown before current, kept decoded so that
	// going back is instant; since is when current was chosen.
	previous                     model.MessageID
	feedIndex, previousFeedIndex int // Positions in the ordered, multi-channel feed snapshot.
	since                        time.Time

	mu        sync.Mutex
	session   int
	ctx       context.Context // ends when the gallery is discarded
	cancel    context.CancelFunc
	items     []model.Message // sorted by message ID
	loading   [2]bool         // older, newer
	exhausted [2]bool         // nothing more is asked for on that side
	// fails counts the pages of a profile that failed in a row on a side,
	// and retryAt is when it is asked again: see profileRetry.
	fails   [2]int
	retryAt [2]time.Time
	// ended tells the sides the gallery is known to end at, which, with
	// total, the count of all its items, places the items shown in it.
	ended [2]bool
	total int
	// gallery is what items are; the photos of a profile are paged from
	// offset, not by their messages.
	gallery viewerGallery
	offset  string

	backdrop, picture, prev, next, close, detach widget.Clickable
	// save and copy keep the photo on screen; kept brings what they gave,
	// and toast tells it, over the strip.
	save, copy widget.Clickable
	kept       chan viewerFile
	toast      toast
	zoom       viewerZoom
	touch      viewerTouch
	// popout, when set, is what the button beside ✕ calls to show the
	// gallery in a window of its own; the viewer then closes.
	popout func(chat int64, current model.Message, known mediaList)
	// standalone is set in such a window: the background does not close it.
	standalone bool
	// backdrop is the colour under the picture; a translucent window lets
	// the desktop show through it.
	backdropColor color.NRGBA
	// overlays says how the overlays are drawn; nil draws them without
	// blur. With the toasts' blur on, the plates over the picture, of the
	// caption and of a video's controls, blur what is under them: behind
	// is the recording of it in this frame, in the viewer's coordinates,
	// nil when they do not.
	overlays   func() overlayPrefs
	behind     *op.CallOp
	keys       struct{}
	strip      layout.List
	drag       stripDrag
	thumbState map[model.MessageKey]*viewerThumbState
	targets    map[model.MessageKey]model.Message
	// layingOut stays set when Layout panics, for recoverFrame.
	layingOut bool
	// play opens a video in the external player from a time, below 0 from
	// the start; playErrs bring what it failed with.
	play     func(gtx layout.Context, m model.Message, start time.Duration, l localization.Catalog)
	playErrs chan error
	// video plays a video in the viewer, as videoEngine says where one
	// plays (videoEngineOf; external for none), with the FFmpeg ffmpeg
	// names; pauseAudio pauses what the window's audio player plays when
	// one starts. controls are its controls; autoplay is a video to play
	// once it is shown, from autoplayAt.
	video       *viewerVideo
	videoEngine func(model.Message) string
	ffmpeg      func() string
	pauseAudio  func()
	controls    videoControls
	autoplay    model.MessageID
	autoplayAt  time.Duration
	// media is what the desktop's media controls are told of the video
	// shown (media_controls_sources.go).
	media viewerMedia
	// externalNext is a video the player gave up on, for the window's
	// goroutine to open in the external player.
	externalMu   sync.Mutex
	externalNext *externalVideo
	// drawn is the item the last frame drew, for tests to compare with
	// current.
	drawn       model.MessageID
	openPointer viewerOpenPointer
	opening     viewerOpening
	closing     viewerClosing
	// stories are the stories galleryStories shows; seen is the story told
	// to it as seen last. storyRows are the peers of the row it goes
	// through, storyLoaded the first and the last of them whose stories
	// are in items (the last before the first for none), storyOpen the
	// one opened: see viewer_stories.go. v.mu guards them.
	stories     model.StorySource
	chatStories model.ChatStoryGallery
	// shared pages galleryShared, the section of kind sharedKind.
	shared      model.SharedMediaSource
	sharedKind  model.SharedKind
	roundBefore model.MessageID // cursor of the unfiltered voice section, under mu
	// storyGone is set when the story alone is no more.
	storyGone   bool
	seen        model.MessageID
	storyRows   []int64
	storyLoaded [2]int
	storyOpen   int
	// alone is set for an item shown without a gallery.
	alone bool
	// share is what the viewer forwards: see viewer_share.go.
	share viewerShare
	// gif saves a video as a GIF: see viewer_gif.go.
	gif viewerGIF
	// edit edits what is shown: see viewer_edit.go.
	edit viewerEdit
	// savedChat is the account's own chat, where the editor saves what it made; nil
	// for none.
	savedChat func() int64
	// silentAsVideo tells that what the editor sends goes as a video when it has no
	// sound; nil is as Telegram takes it, a GIF.
	silentAsVideo func() bool
	// editSink, when set, takes what the editor makes instead of a message: the
	// box of files', which has no message yet to reply to or replace. stickerStore
	// is where its stickers come from, its source being the box's alone.
	editSink     func(ctx context.Context, m model.Message, path string) (editedFile, error)
	stickerStore model.ConversationStore
	// replaced shows what the editor made of an item until its new file, on its
	// way from Telegram, has come.
	replaced viewerReplaced
}

type viewerThumbState struct {
	click widget.Clickable
	// msg shows the variant that suits the thumbnail size it was made for;
	// mid the one shown while the original loads.
	msg, mid model.Message
	size     int
	// of is the file msg was made of: a message's file may be replaced.
	of string
}

// stripDrag scrolls the thumbnail strip by dragging it with a mouse. Touch
// drags and horizontal swipes are scrolled by the list itself.
type stripDrag struct {
	pressed, dragging bool
	id                pointer.ID
	last, moved, rest float32
}

// mediaList is what a viewer knows of the gallery it shows, for another one
// to go on from, such as the viewer of a window of their own.
type mediaList struct {
	news    *newsGallery
	items   []model.Message
	total   int
	ended   [2]bool
	gallery viewerGallery
	offset  string
	// shared is the section galleryShared goes through.
	shared model.SharedKind
	// rows, loaded and open are the row of stories galleryStories goes
	// through: see mediaViewer.storyRows.
	rows   []int64
	loaded [2]int
	open   int
}

// viewerGallery is what the viewer goes through: the photos and videos of
// a chat, its GIFs, the photos of its profile, as Telegram Desktop's
// shared media of a type, or the stories someone has now. Each is paged from a source of its own, and holds
// its own kind of media alone: a GIF opened goes on to the chat's GIFs,
// a photo to its photos and videos.
type viewerGallery uint8

const (
	galleryPhotos viewerGallery = iota
	galleryGIFs
	galleryProfile
	galleryStories
	// galleryChatStories are the stories a chat's history carries, from
	// its cache: model.ChatStoryGallery. galleryOneStory is a story alone,
	// asked for by its id: the one a message replies to.
	galleryChatStories
	galleryOneStory
	// galleryShared is a section of a chat's info, its photos or its
	// videos alone, as Telegram Desktop's viewer goes through those of
	// the shared media it opened from: see mediaViewer.sharedKind.
	galleryShared
	// galleryBox is the files about to go in the box of files, read from the
	// disk: all it holds comes with it, none of any chat (viewer_box.go).
	galleryBox
	galleryNews
	galleryInline
	galleryRounds
)

// before reports whether the item of a goes before b's: by their ids, the
// stories the oldest first, whose ids are theirs below zero.
func (g viewerGallery) before(a, b model.MessageID) bool {
	if g == galleryStories {
		return a > b
	}
	return a < b
}

// holds reports whether m is of the gallery's kind of media.
func (g viewerGallery) holds(m model.Message) bool {
	if m.Media == nil {
		return false
	}
	if g == galleryGIFs {
		return m.Kind == model.MessageGIF
	}
	if g == galleryRounds {
		return m.Kind == model.MessageVideo // normalized by roundPreviews
	}
	if g == galleryBox || g == galleryNews || g == galleryInline {
		return m.Kind == model.MessagePhoto || m.Kind == model.MessageVideo || m.Kind == model.MessageGIF
	}
	if g == galleryShared {
		// Filtered by the section's kind in mediaViewer.holds.
		return m.StoryOf == nil && (m.Kind == model.MessagePhoto || m.Kind == model.MessageVideo)
	}
	if (m.StoryOf != nil) != (g == galleryChatStories) {
		// A story of the history is not among its photos, and the
		// stories hold nothing else.
		return false
	}
	return m.Kind == model.MessagePhoto || m.Kind == model.MessageVideo
}

// pages reports whether v has where to page gallery g from.
func (v *mediaViewer) pages(g viewerGallery) bool {
	switch g {
	case galleryGIFs:
		return v.gifs != nil
	case galleryProfile:
		return v.profiles != nil
	case galleryStories, galleryOneStory:
		return v.stories != nil
	case galleryChatStories:
		return v.chatStories != nil
	case galleryShared:
		return v.shared != nil
	case galleryRounds:
		_, ok := v.source.(model.RoundGallery)
		return ok || v.shared != nil
	case galleryBox, galleryNews, galleryInline:
		return false
	}
	return v.photos != nil
}

func newMediaViewer(source model.ConversationStore, images *imageOps, invalidate func()) *mediaViewer {
	v := &mediaViewer{source: source, images: images, invalidate: invalidate, thumbState: map[model.MessageKey]*viewerThumbState{}, backdropColor: viewerBackdrop, playErrs: make(chan error, 1)}
	v.video = newViewerVideo(invalidate)
	v.photos, _ = source.(model.PhotoGallery)
	v.gifs, _ = source.(model.GIFGallery)
	v.profiles, _ = source.(model.ProfilePhotoSource)
	v.stories, _ = source.(model.StorySource)
	v.chatStories, _ = source.(model.ChatStoryGallery)
	v.shared, _ = source.(model.SharedMediaSource)
	v.share.forwarder, _ = source.(model.MessageForwarder)
	v.share.rights, _ = source.(model.RightsSource)
	v.share.picker.presence, _ = source.(model.PresenceSource)
	v.share.picker.usernames, _ = source.(model.UsernameSource)
	v.gif.maker, _ = source.(model.GIFMaker)
	v.full = chatmedia.NewSized(source, invalidate, viewerFullLimit, 4096)
	// Until it is told otherwise, GIFs play in the sandbox: see configureViewer.
	v.mid = chatmedia.NewSized(source, invalidate, 3, 1024)
	v.thumbs = chatmedia.NewSized(source, invalidate, 96, 256)
	v.strip.Axis = layout.Horizontal
	return v
}

// Open shows photo or video m of chat among the chat's photos and videos.
// known are messages the caller already has, of which those are taken, such
// as those of the loaded history, so that the strip is not empty while the
// cache is read.
func (v *mediaViewer) Open(chat int64, m model.Message, known []model.Message) {
	gallery := galleryPhotos
	if model.IsProfilePhoto(m.Key.MessageID) {
		gallery = galleryProfile
	}
	v.openList(chat, m, mediaList{items: known, gallery: gallery})
}

// OpenGIF shows GIF m of chat among the chat's GIFs, as Open shows a photo
// among its photos; known are messages the caller has, of which the GIFs
// are taken.
func (v *mediaViewer) OpenGIF(chat int64, m model.Message, known []model.Message) {
	v.openList(chat, m, mediaList{items: known, gallery: galleryGIFs})
}

// openList shows m of chat among what list tells of the others.
func (v *mediaViewer) openList(chat int64, m model.Message, list mediaList) {
	var ctx context.Context
	var session int
	var first, last model.MessageID
	func() {
		// Deferred: a panic while it is held would hang every frame after.
		v.mu.Lock()
		defer v.mu.Unlock()
		if v.cancel != nil {
			v.cancel()
		}
		v.session++
		v.moveTo = 0
		v.news = list.news
		v.sharedKind = list.shared
		v.roundBefore = 0
		v.items = v.sharedOnly(mergeMedia(list.gallery, nil, list.items))
		// Stories open before Telegram has told them: m is the one to show.
		if list.gallery == galleryNews {
			v.feedIndex = slices.IndexFunc(v.items, func(other model.Message) bool { return other.Key == m.Key })
			if v.feedIndex < 0 {
				v.feedIndex = len(v.items)
				v.items = append(v.items, m)
			}
			v.previousFeedIndex = -1
		} else if m.Media != nil && !slices.ContainsFunc(v.items, func(o model.Message) bool { return o.Key.MessageID == m.Key.MessageID }) {
			v.items = append(v.items, m)
			sort.Slice(v.items, func(i, j int) bool { return list.gallery.before(v.items[i].Key.MessageID, v.items[j].Key.MessageID) })
		}
		v.total, v.ended, v.gallery, v.offset = list.total, list.ended, list.gallery, list.offset
		v.storyRows, v.storyLoaded, v.storyOpen = list.rows, list.loaded, list.open
		pageless := !v.pages(v.gallery)
		switch v.gallery {
		case galleryProfile:
			// The photos of a profile start at the one it shows now.
			v.ended[0] = true
		case galleryStories:
			// Paged by the peers of the row.
		case galleryOneStory:
			// Asked for once.
			v.ended[0] = true
		case galleryShared:
			// A section is read from its latest: none is newer than
			// those it has.
			v.ended[1] = true
		default:
			// A message not sent yet is in no gallery.
			pageless = pageless || m.Key.MessageID < 0
		}
		v.loading, v.exhausted = [2]bool{}, [2]bool{pageless || v.ended[0], pageless || v.ended[1]}
		v.fails, v.retryAt = [2]int{}, [2]time.Time{}
		v.ctx, v.cancel = context.WithCancel(context.Background())
		ctx, session = v.ctx, v.session
		if len(v.items) > 0 {
			first, last = v.items[0].Key.MessageID, v.items[len(v.items)-1].Key.MessageID
		}
	}()
	v.showList(chat, m.Key.MessageID)
	v.fetch(ctx, session, -1, first)
	v.fetch(ctx, session, 1, last)
}

func (v *mediaViewer) showList(chat int64, current model.MessageID) {
	v.inline = nil
	v.rounds = nil
	if v.gallery == galleryRounds {
		v.rounds = new(roundStrip)
	}
	v.open, v.focus, v.center, v.alone, v.seen, v.storyGone = true, true, true, false, 0, false
	v.opening = viewerOpening{}
	v.closing = viewerClosing{}
	v.since = time.Time{}
	// A GIF plays by itself: its controls show for a moment, as a video's do.
	v.controls.wake(time.Now())
	v.zoom.reset()
	v.touch = viewerTouch{}
	v.chat, v.current = chat, current
	v.strip.Position = layout.Position{}
	clear(v.thumbState)
	clear(v.targets)
}

// OpenVideo shows video m of chat among known, as Open does, and plays it
// from at, below 0 from the start: in the viewer, or in the external
// player, as the settings choose. One that plays already moves to at.
func (v *mediaViewer) OpenVideo(chat int64, m model.Message, known []model.Message, at time.Duration) {
	if v.open && v.current == m.Key.MessageID && v.video.state(m).active {
		if at >= 0 {
			v.video.seek(at)
		}
		v.invalidate()
		return
	}
	v.Open(chat, m, known)
	v.autoplay, v.autoplayAt = m.Key.MessageID, at
}

// OpenAlone shows m without a gallery, as a GIF is.
func (v *mediaViewer) OpenAlone(chat int64, m model.Message) {
	v.openList(chat, m, mediaList{ended: [2]bool{true, true}})
	v.alone = true
}

// OpenProfile shows the photos of chat's profile, the one it shows now
// first: at once, from what is known, and with the older ones added when
// Telegram has told them. It tells whether the store has a photo of the chat.
func (v *mediaViewer) OpenProfile(chat int64) bool {
	if v.profiles == nil {
		return false
	}
	current, ok := v.profiles.ProfilePhoto(chat)
	if !ok {
		return false
	}
	if id := v.interruptedProfilePhoto(chat, current.Media); id != 0 {
		v.showList(chat, id)
		return true
	}
	// The photo shown stays as it is, already decoded: the first page's
	// photo of the same place is not merged.
	v.openList(chat, current, mediaList{gallery: galleryProfile})
	return true
}

// A reversed entrance keeps its gallery, including any page still on the
// way. Reuse it only if the profile still shows the same photo.
func (v *mediaViewer) interruptedProfilePhoto(chat int64, photo *model.MessageMedia) model.MessageID {
	if v.open || v.chat != chat || photo == nil {
		return 0
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.gallery != galleryProfile || v.cancel == nil || (v.exhausted[1] && !v.ended[1]) {
		return 0
	}
	for _, m := range v.items {
		if m.Media != nil && m.Media.ID == photo.ID {
			return m.Key.MessageID
		}
	}
	return 0
}

func (v *mediaViewer) Close() {
	v.closeViewer(false)
}

func (v *mediaViewer) closeViewer(interrupted bool) {
	if !interrupted || v.gallery != galleryProfile {
		v.mu.Lock()
		if v.cancel != nil {
			v.cancel()
			v.cancel = nil
		}
		v.session++
		v.items, v.total, v.offset, v.moveTo = nil, 0, "", 0
		v.mu.Unlock()
	}
	if v.news != nil && v.news.detached && v.news.list.cancel != nil {
		v.news.list.cancel()
	}
	v.news = nil
	v.inline = nil
	v.rounds = nil
	v.open = false
	v.opening = viewerOpening{}
	v.closing = viewerClosing{}
	v.tips = tooltips{}
	v.avatar.reset()
	v.video.stop()
	v.publishMedia(nil, -1)
	v.closeGIF()
	v.closeEdit()
	v.replaced = viewerReplaced{}
	v.autoplay = 0
	// A closed viewer keeps no decoded pixels.
	v.full.Clear()
	v.mid.Clear()
	v.thumbs.Clear()
	v.full.PlayGIFs()
	clear(v.thumbState)
}

// Destroy stops the viewer's workers for good, when its window closes.
func (v *mediaViewer) Destroy() {
	v.Close()
	v.media.controls.remove(v)
	v.full.Close()
	v.mid.Close()
	v.thumbs.Close()
}

// Release drops the decoded pictures of a hidden window; the open item and
// its strip are decoded again when the window is shown.
func (v *mediaViewer) Release() {
	v.opening = viewerOpening{}
	v.full.Release()
	v.mid.Release()
	v.thumbs.Release()
	v.edit.releaseView()
}

// fetch reads the next gallery page past anchor in the background; the
// photos of a profile are paged from where the last page ended.
func (v *mediaViewer) fetch(ctx context.Context, session, dir int, anchor model.MessageID) {
	side := (dir + 1) / 2
	v.mu.Lock()
	if v.session != session || v.loading[side] || v.exhausted[side] || time.Now().Before(v.retryAt[side]) {
		v.mu.Unlock()
		return
	}
	row, peer := 0, int64(0)
	if v.gallery == galleryStories {
		var ok bool
		if row, ok = v.nextStoryRowLocked(dir); !ok {
			v.mu.Unlock()
			return
		}
		peer = v.storyRows[row]
	}
	v.loading[side] = true
	chat, gallery, offset, one, sharedKind := v.chat, v.gallery, v.offset, v.current, v.sharedKind
	if gallery == galleryRounds && dir < 0 && v.roundBefore != 0 {
		anchor = v.roundBefore
	}
	v.mu.Unlock()
	go func() {
		defer crash.Recover("photo gallery", func(*crash.Panic) {
			v.mu.Lock()
			if v.session == session {
				v.loading[side], v.exhausted[side] = false, true
			}
			v.mu.Unlock()
		})
		var page model.GalleryPage
		var before model.MessageID
		var err error
		switch gallery {
		case galleryProfile:
			page, err = v.profiles.ProfilePhotos(ctx, chat, offset, viewerPage)
		case galleryGIFs:
			page, err = v.gifs.ChatGIFs(ctx, chat, anchor, dir, viewerPage)
		case galleryStories:
			// All the peer's, those known at least when Telegram cannot be
			// asked.
			page.Messages, err = v.stories.PeerStories(ctx, peer)
		case galleryChatStories:
			page, err = v.chatStories.ChatStories(ctx, chat, anchor, dir, viewerPage)
		case galleryRounds:
			page, before, err = v.roundPage(ctx, chat, anchor, dir)
		case galleryShared:
			var shared model.SharedPage
			shared, err = v.shared.SharedMedia(ctx, chat, sharedKind, anchor, viewerPage)
			page = model.GalleryPage{Messages: shared.Messages, Total: shared.Total, More: shared.More}
		case galleryOneStory:
			var m model.Message
			m, err = v.stories.Story(ctx, chat, one)
			if err == nil {
				page.Messages = []model.Message{m}
			}
		default:
			page, err = v.photos.ChatPhotos(ctx, chat, anchor, dir, viewerPage)
		}
		v.mu.Lock()
		defer v.invalidate()
		defer v.mu.Unlock()
		if v.session != session {
			return
		}
		v.loading[side] = false
		if gallery == galleryStories {
			v.takeStoriesLocked(row, page.Messages)
			return
		}
		if gallery == galleryOneStory {
			v.ended, v.exhausted = [2]bool{true, true}, [2]bool{true, true}
			v.storyGone = err != nil
			v.items = mergeMedia(gallery, v.items, page.Messages)
			return
		}
		if err != nil {
			if gallery == galleryProfile {
				// Telegram limits what a profile asks (FLOOD_WAIT): the other
				// photos come later, not never. The one shown stays meanwhile.
				v.fails[side]++
				wait := profileRetry(v.fails[side])
				v.retryAt[side] = time.Now().Add(wait)
				time.AfterFunc(wait, v.invalidate)
				return
			}
			// A failed page ends the strip there; items already known stay available.
			v.exhausted[side] = true
			return
		}
		v.fails[side] = 0
		if gallery == galleryRounds && dir < 0 {
			v.roundBefore = before
		}
		v.ended[side] = !page.More
		v.exhausted[side] = v.ended[side]
		if page.Total > 0 {
			v.total = page.Total
		}
		v.offset = page.Next
		if gallery == galleryProfile && offset == "" {
			v.items, page.Messages = placeShown(v.items, page)
			// The next frame goes there, if it is still on the one opened.
			v.moveTo = page.Current
		}
		// A frame can still be drawing the old slice. In particular a page
		// prepended to the round strip must not reorder that snapshot.
		v.items = v.sharedOnly(mergeMedia(gallery, v.items[:len(v.items):len(v.items)], page.Messages))
	}()
}

// profileRetryStep is the wait after the first failure; a test shortens it.
var profileRetryStep = 2 * time.Second

// profileRetry is how long to wait to ask for a profile's photos again after
// the n-th failure in a row: 2 s, doubling, up to 30 s.
func profileRetry(n int) time.Duration {
	return min(profileRetryStep<<min(max(n, 1)-1, 4), 15*profileRetryStep)
}

// viewerTarget is what the viewer decodes for m: a video's thumbnail, in the
// video's proportions; ok is false for a video without one.
func (v *mediaViewer) viewerTarget(m model.Message) (model.Message, bool) {
	if m.Kind != model.MessageVideo {
		return m, m.Media != nil
	}
	return v.thumbnailTarget(m)
}

// stripTarget is what the strip shows of m: a GIF's thumbnail, as a
// video's, rather than the GIF, which would be read whole for a frame; one
// without a thumbnail shows its own first frame.
func (v *mediaViewer) stripTarget(m model.Message) (model.Message, bool) {
	if m.Kind == model.MessageGIF && m.Media != nil && m.Media.Thumbnail != nil {
		return v.thumbnailTarget(m)
	}
	return v.viewerTarget(m)
}

// thumbnailTarget is m's thumbnail as a photo, in m's proportions; ok is
// false when m has none.
func (v *mediaViewer) thumbnailTarget(m model.Message) (model.Message, bool) {
	if m.Media == nil || m.Media.Thumbnail == nil {
		return m, false
	}
	// Kept for the file it is of: a message's file may be replaced.
	if t, ok := v.targets[m.Key]; ok && t.Media.ID == m.Media.Thumbnail.ID {
		return t, true
	}
	thumb := *m.Media.Thumbnail
	thumb.Width, thumb.Height = m.Media.Width, m.Media.Height
	if thumb.Preview == nil {
		thumb.Preview = m.Media.Preview
	}
	t := m.WithMedia(&thumb)
	t.Kind = model.MessagePhoto
	if v.targets == nil {
		v.targets = map[model.MessageKey]model.Message{}
	}
	v.targets[m.Key] = t
	return t, true
}

// mergeMedia adds the media of gallery's kind to a sorted list, once each.
func mergeMedia(gallery viewerGallery, items, add []model.Message) []model.Message {
	if gallery == galleryNews {
		// The feed list already deduplicates by MessageKey and orders album members.
		for _, m := range add {
			if gallery.holds(m) {
				items = append(items, m)
			}
		}
		return items
	}
	seen := make(map[model.MessageID]bool, len(items))
	for _, m := range items {
		seen[m.Key.MessageID] = true
	}
	for _, m := range add {
		if gallery.holds(m) && !seen[m.Key.MessageID] {
			seen[m.Key.MessageID] = true
			items = append(items, m)
		}
	}
	sort.Slice(items, func(i, j int) bool { return gallery.before(items[i].Key.MessageID, items[j].Key.MessageID) })
	return items
}

// placeShown puts the photo a profile opened with, known from the chat alone, where
// the first page of its photos tells it is, as Telegram Desktop opens it there: in
// the place of the page's, whose video it takes, staying as it is, already decoded.
// It stays first when the page tells none: a photo the list lacks. Copies: the frame
// under way goes through the list it has.
func placeShown(items []model.Message, page model.GalleryPage) (kept, add []model.Message) {
	opened := model.ProfilePhotoID(0)
	i := slices.IndexFunc(items, func(o model.Message) bool { return o.Key.MessageID == opened })
	j := slices.IndexFunc(page.Messages, func(o model.Message) bool { return o.Key.MessageID == page.Current })
	if page.Current == 0 || i < 0 || j < 0 || items[i].Media == nil || page.Messages[j].Media == nil {
		return items, page.Messages
	}
	shown := *items[i].Media
	shown.Motion = page.Messages[j].Media.Motion
	add = slices.Clone(page.Messages)
	add[j] = add[j].WithMedia(&shown)
	return slices.Delete(slices.Clone(items), i, i+1), add
}

// motionPlaying is the video of photo m, when it is to play: not in the editor, where
// what is edited is the photo.
func (v *mediaViewer) motionPlaying(m model.Message) (model.Message, bool) {
	motion, ok := motionOf(m)
	return motion, ok && !v.edit.opened()
}

// motionOf is the video photo m plays, as a looping GIF is drawn.
func motionOf(m model.Message) (model.Message, bool) {
	if m.Media == nil || m.Media.Motion == nil {
		return m, false
	}
	motion := m.WithMedia(m.Media.Motion)
	motion.Kind = model.MessageGIF
	return motion, true
}

// place is where item i of items is in the whole gallery, and how many
// items it has, when that is known: counted from the end the gallery is
// known to end at, as Telegram Desktop does. Without a total from Telegram
// only a gallery read to both ends is counted.
func (v *mediaViewer) place(items []model.Message, i int) (n, amount int, ok bool) {
	if v.gallery == galleryStories {
		// Each peer's stories come whole.
		n, amount = storyPlace(items, i)
		return n, amount, true
	}
	v.mu.Lock()
	total, ended := v.total, v.ended
	v.mu.Unlock()
	if total == 0 {
		if !ended[0] || !ended[1] {
			return 0, 0, false
		}
		total = len(items)
	}
	// Items that came after Telegram counted them are counted too.
	amount = max(total, len(items))
	switch {
	case ended[0]:
		n = i + 1
	case ended[1]:
		n = amount - (len(items) - 1 - i)
	default:
		return 0, 0, false
	}
	return n, amount, n >= 1 && n <= amount
}

func (v *mediaViewer) snapshot() (items []model.Message, loading, exhausted [2]bool, ctx context.Context, session int) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.moveTo != 0 {
		// Taken with the list that has it in its place.
		if v.current == model.ProfilePhotoID(0) {
			v.current, v.center = v.moveTo, true
		}
		v.moveTo = 0
	}
	return v.items, v.loading, v.exhausted, v.ctx, v.session
}

func indexOf(items []model.Message, id model.MessageID) int {
	// Stories go down from the first: see viewerGallery.before.
	down := len(items) > 1 && items[0].Key.MessageID > items[len(items)-1].Key.MessageID
	i := sort.Search(len(items), func(i int) bool {
		if down {
			return items[i].Key.MessageID <= id
		}
		return items[i].Key.MessageID >= id
	})
	return min(i, len(items)-1)
}

func (v *mediaViewer) currentIndex(items []model.Message) int {
	if v.gallery == galleryNews {
		return v.feedIndex
	}
	return indexOf(items, v.current)
}

// show makes item i current. center scrolls the strip to it, which a
// click on the strip itself does not want.
func (v *mediaViewer) show(items []model.Message, i int, center bool) {
	if i >= 0 && i < len(items) && (items[i].Key.MessageID != v.current || v.gallery == galleryNews && i != v.feedIndex) {
		// What plays stops with another item.
		v.video.stop()
		v.opening = viewerOpening{}
		if v.gallery == galleryNews {
			v.previousFeedIndex, v.feedIndex = v.feedIndex, i
			if v.news != nil {
				v.news.scrollTo(items[i].Key)
			}
			v.chat = items[i].Key.ChatID
			v.autoplay = 0
		}
		v.previous, v.current = v.current, items[i].Key.MessageID
		v.since = time.Time{}
		v.zoom.reset()
		v.touch.shift = f32.Point{}
		v.controls.wake(time.Now())
		v.center = v.center || center
	}
}

func (v *mediaViewer) Layout(gtx layout.Context, l localization.Catalog, animate bool) {
	if v.configureDecoders != nil {
		v.configureDecoders()
	}
	v.updateOpening(gtx, animate)
	v.updateClosingInput(gtx)
	if !v.open {
		return
	}
	v.layingOut = true
	input := gtx
	if !v.blocksInput() {
		input = gtx.Disabled()
		defer pointer.PassOp{}.Push(gtx.Ops).Pop()
	}
	// What its buttons do shows over all of it, the dialogs too.
	tips := v.tips.begin(input)
	v.layout(input, l, animate)
	v.publishCurrent()
	if v.open {
		v.tips.layout(input)
		if !v.blocksInput() {
			// The disabled input source also drops InvalidateCmd.
			gtx.Execute(op.InvalidateCmd{})
		}
	}
	tips.Pop()
	v.layingOut = false
}

// recoverFrame closes the viewer when its layout panicked, and reports
// whether it did: an item it cannot draw would panic in every frame, and
// the viewer covers what the window could show instead.
func (v *mediaViewer) recoverFrame() bool {
	if !v.layingOut {
		return false
	}
	v.layingOut = false
	v.Close()
	return true
}

func (v *mediaViewer) layout(gtx layout.Context, l localization.Catalog, animate bool) {
	v.full.BeginFrame()
	defer v.full.EndFrame()
	v.mid.BeginFrame()
	defer v.mid.EndFrame()
	v.thumbs.BeginFrame()
	defer v.thumbs.EndFrame()

	if v.news != nil {
		v.news.update(v)
	}
	if v.inline != nil {
		v.inline.update(v)
		if !v.open {
			return
		}
	}
	items, loading, exhausted, ctx, session := v.snapshot()
	if len(items) == 0 {
		v.mu.Lock()
		gone := v.storyGone
		v.mu.Unlock()
		if loading[0] || loading[1] || gone {
			// Stories, opened before Telegram has told them, or a story
			// Telegram has no more.
			v.layoutWaiting(gtx, l, gone)
			return
		}
		v.Close()
		return
	}
	// The editor is a mode of the viewer, over the same backdrop and picture. All
	// the input is its own meanwhile: Escape closes it, not the viewer.
	editing := v.edit.opened()
	if editing {
		v.updateEdit(gtx, l, animate && wdk.AnimationAllowed(gtx, wdk.AnimationViewer))
		editing = v.edit.opened()
	}
	size := gtx.Constraints.Max
	bar, strip, side := gtx.Dp(viewerBar), gtx.Dp(viewerStrip), gtx.Dp(viewerSide)
	rounds := v.rounds
	if rounds != nil {
		rounds.align(items)
		side, strip = 0, 0
	}
	stage := image.Rect(side, bar, max(side, size.X-side), max(bar, size.Y-strip))
	if size.X < 3*side {
		stage.Min.X, stage.Max.X = 0, size.X
	}
	// An enlarged picture spreads under the side zones, up to the window edges.
	view := image.Rect(0, stage.Min.Y, size.X, stage.Max.Y)
	i := v.currentIndex(items)
	if !v.mediaMoves(items, i) {
		return
	}
	i = v.currentIndex(items)
	if !editing {
		photo := native(items[i])
		if rounds != nil {
			photo = image.Point{} // No zoom in the strip.
		}
		v.keyEvents(gtx, items, i, photo, stage.Size())
		if !v.open {
			return
		}
		i = v.currentIndex(items)
		if rounds != nil {
			rounds.input(gtx, v, items, i)
		} else if v.opening.start.IsZero() {
			v.zoomEvents(gtx, items, i, view, native(items[i]), fitScale(native(items[i]), stage.Size()))
		}
		i = v.currentIndex(items)
	}
	if v.prev.Clicked(gtx) {
		v.show(items, i-1, true)
	}
	if v.next.Clicked(gtx) {
		v.show(items, i+1, true)
	}
	// Thumbnail clicks are handled here, before anything is drawn, like the
	// arrows: handled while laying out the strip, they would change the item
	// after it was drawn, and nothing would draw it until the next input.
	for key, st := range v.thumbState {
		if st.click.Clicked(gtx) {
			i := slices.IndexFunc(items, func(m model.Message) bool { return m.Key == key })
			v.show(items, i, false)
		}
	}
	v.updateKept(gtx)
	v.updateShare(gtx, items[v.currentIndex(items)], l)
	if !v.open {
		return
	}
	v.updateGIF(gtx, items[v.currentIndex(items)], l)
	v.updateEditButton(gtx, items[v.currentIndex(items)])
	v.updateAvatar(gtx, items[v.currentIndex(items)], l)
	select {
	case err := <-v.playErrs:
		v.toast.Show(mediaErrorText(err))
	default:
	}
	if err := v.video.takeErr(); err != nil {
		v.toast.Show(mediaErrorText(err))
	}
	if cur := items[v.currentIndex(items)]; v.autoplay != 0 && v.autoplay == cur.Key.MessageID {
		v.autoplay = 0
		v.playVideo(gtx, cur, v.autoplayAt, l)
	}
	v.updateVideo(gtx, items[v.currentIndex(items)], l)
	if cur := items[v.currentIndex(items)]; canKeep(cur) {
		if v.save.Clicked(gtx) && v.canSave(cur) {
			v.keepPhoto(cur, false, l)
		}
		if v.copy.Clicked(gtx) {
			v.keepPhoto(cur, true, l)
		}
	}
	if g := v.inline; g != nil && v.inlineButton.Clicked(gtx) {
		id := v.current
		v.Close()
		g.send(id)
		return
	}
	if v.detach.Clicked(gtx) && v.popout != nil && v.inline == nil {
		i := v.currentIndex(items)
		v.mu.Lock()
		list := mediaList{items: items, total: v.total, ended: v.ended, gallery: v.gallery, offset: v.offset, shared: v.sharedKind, rows: v.storyRows, loaded: v.storyLoaded, open: v.storyOpen}
		v.mu.Unlock()
		if v.news != nil {
			list.news = v.news.clone()
		}
		v.popout(v.chat, items[i], list)
		v.Close()
		return
	}
	i = v.currentIndex(items)
	if v.since.IsZero() {
		v.since = gtx.Now
	}
	v.readStory(items[i])
	// Keep decoded only what the arrows lead to and the way back.
	var keep []string
	previous := v.previousFeedIndex
	if v.gallery != galleryNews {
		previous = indexOf(items, v.previous)
	}
	for _, j := range []int{i, i - 1, i + 1, previous} {
		if j >= 0 && j < len(items) {
			if t, ok := v.viewerTarget(items[j]); ok {
				keep = append(keep, t.Media.ID)
			}
		}
	}
	// The video of the one shown too, which goes on from where it is.
	if motion, ok := motionOf(items[i]); ok {
		keep = append(keep, motion.Media.ID)
	}
	v.full.Retain(keep...)
	// Read further into the cache before the strip runs out.
	if v.inline != nil && len(items)-i <= 3 {
		v.inline.prefetch(v.current)
	}
	prefetch := viewerPrefetch
	if v.gallery == galleryStories {
		prefetch = storyPrefetch
	}
	if i < prefetch && !exhausted[0] && !loading[0] {
		v.fetch(ctx, session, -1, items[0].Key.MessageID)
	}
	if len(items)-1-i < prefetch && !exhausted[1] && !loading[1] {
		v.fetch(ctx, session, 1, items[len(items)-1].Key.MessageID)
	}

	photo := native(items[i])
	fit := fitScale(photo, stage.Size())
	travel, opened := v.opening.step(gtx, animate)
	closeChrome, closeGone, closed := v.closing.step(gtx, animate)
	if closed {
		v.closeViewer(false)
		return
	}
	opened *= closeChrome
	closeFade := 1 - closeGone
	if v.zoom.step(gtx.Now, animate && wdk.AnimationAllowed(gtx, wdk.AnimationViewer), fit, photo, view.Size()) {
		gtx.Execute(op.InvalidateCmd{})
	}
	// A picture swiped away leaves from where it was let go.
	if !v.closing.requested && v.touch.step(gtx.Now, animate && wdk.AnimationAllowed(gtx, wdk.AnimationViewer)) {
		gtx.Execute(op.InvalidateCmd{})
	}

	area := clip.Rect{Max: size}.Push(gtx.Ops)
	defer area.Pop()
	event.Op(gtx.Ops, &v.keys)
	// Any move over the viewer shows the controls of a video. Registered
	// here, under everything drawn after it, it takes no clicks from them.
	event.Op(gtx.Ops, &v.controls.moves)
	// The open viewer's backdrop takes clicks outside the picture.
	v.backdrop.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		fill := v.backdropColor
		fill.A = uint8(float32(fill.A) * travel * closeFade)
		paint.Fill(gtx.Ops, fill)
		return layout.Dimensions{Size: size}
	})

	if editing {
		v.edit.placeStage(gtx, size)
	}
	v.behind = nil
	v.under.begin(closeGone > 0 || editing)
	func() {
		// A picture that is closing shrinks and fades where it is.
		if closeGone > 0 {
			center := layout.FPt(view.Min.Add(view.Max)).Mul(.5)
			scale := 1 - viewerCloseShrink*closeGone
			defer op.Affine(f32.Affine2D{}.Scale(center, f32.Pt(scale, scale))).Push(gtx.Ops).Pop()
			defer paint.PushOpacity(gtx.Ops, closeFade).Pop()
		}
		blur := v.overlays != nil && v.overlays().toasts
		var recording op.MacroOp
		if blur {
			recording = op.Record(gtx.Ops)
		}
		picture := stage
		if rounds != nil {
			picture = rounds.layout(gtx, v, items, i, animate, l)
		}
		v.layoutCurrent(gtx, items[i], picture, view, fit, travel, opened, l, animate)
		if blur {
			call := recording.Stop()
			call.Add(gtx.Ops)
			v.behind = &call
			v.under.blur = true
		}
	}()
	captionTop := math.MaxInt
	// What the editor puts away fades out, and takes no input from then on.
	chrome := v.edit.chromeAlpha() * opened
	chromeGtx := gtx
	if editing || opened < 1 {
		chromeGtx = gtx.Disabled()
	}
	if chrome > 0 {
		v.under.chrome = chrome
		over := op.Record(gtx.Ops)
		fading := paint.PushOpacity(gtx.Ops, chrome)
		if rounds != nil {
			rounds.area(chromeGtx, view)
		}
		captionStage := stage
		top, menus, ok := v.layoutVideoControls(chromeGtx, items[i], stage, l)
		if ok {
			// The caption goes over the controls.
			captionStage.Max.Y = top
		}
		captionTop = v.layoutCaption(chromeGtx, items[i], captionStage, l, animate)
		if rounds == nil {
			v.layoutSides(chromeGtx, view, i > 0, i < len(items)-1, l)
			if !editing && opened == 1 && gtx.Enabled() {
				// Over the side zones, so that the wheel works there too; it passes
				// clicks on to them.
				v.zoomArea(gtx, view, photo)
			}
		}
		v.layoutBar(chromeGtx, items, i, l)
		// The controls' menus open over all of it.
		menus.Add(gtx.Ops)
		fading.Pop()
		call := over.Stop()
		v.under.clearPlates(gtx)
		call.Add(gtx.Ops)
	}
	v.video.place(v.window, v.under.videoPlace)
	// The strip goes down out of the window, and comes back up: for the editor,
	// and as the viewer opens and closes, when it comes up from below the
	// window instead of fading in.
	if down := int(max(v.edit.stripShift(), 1-opened) * float32(strip)); down < strip {
		v.layoutStrip(chromeGtx, items, i, image.Rect(0, size.Y-strip+down, size.X, size.Y+down))
	}
	if opened > 0 {
		func() {
			if opened < 1 {
				defer paint.PushOpacity(gtx.Ops, opened).Pop()
			}
			v.toast.Layout(gtx, image.Rect(0, bar, size.X, min(size.Y-strip, captionTop)))
		}()
	}
	if editing {
		v.layoutEdit(gtx, l, animate)
		return
	}
	// Decode the neighbours ahead, so that the arrows switch at once.
	for _, j := range []int{i - 1, i + 1} {
		if j >= 0 && j < len(items) {
			if t, ok := v.viewerTarget(items[j]); ok {
				v.full.StatusFit(t, false, stage.Size(), false)
			}
		}
	}
	v.layoutShare(gtx, l)
	v.layoutGIF(gtx, l)
	v.layoutAvatar(gtx, l)
}

func (v *mediaViewer) keyEvents(gtx layout.Context, items []model.Message, i int, photo, stage image.Point) {
	if v.focus {
		gtx.Execute(key.FocusCmd{Tag: &v.keys})
		// Early dismissal skips the frame that closes the editor. Register
		// the viewer's focus target here so Gio keeps the restored focus.
		gtx.Event(key.FocusFilter{Target: &v.keys})
		v.focus = false
	}
	for {
		id, e, ok := v.shortcuts.next(gtx, &v.keys, "viewer.previous", "viewer.next", "viewer.first", "viewer.last", "viewer.zoom_in", "viewer.zoom_out", "viewer.zoom_reset", "viewer.copy", "viewer.save",
			"viewer.play_pause", "viewer.seek_back", "viewer.seek_forward", "viewer.mute")
		if !ok {
			return
		}
		if e.State != key.Press {
			continue
		}
		// Chromium's: a key hides the tooltip.
		v.tips.hide()
		switch id {
		case "viewer.previous":
			v.show(items, i-1, true)
		case "viewer.next":
			v.show(items, i+1, true)
		case "viewer.first":
			v.show(items, 0, true)
		case "viewer.last":
			v.show(items, len(items)-1, true)
		case "viewer.zoom_in":
			if photo != (image.Point{}) {
				v.zoom.zoomBy(zoomStep, f32.Point{}, fitScale(photo, stage))
			}
		case "viewer.zoom_out":
			if v.zoom.active() {
				v.zoom.zoomBy(1/zoomStep, f32.Point{}, fitScale(photo, stage))
			}
		case "viewer.zoom_reset":
			v.zoom.unzoom(fitScale(photo, stage))
		case "viewer.copy":
			v.copy.Click()
		case "viewer.save":
			v.save.Click()
		case "viewer.play_pause", "viewer.seek_back", "viewer.seek_forward", "viewer.mute":
			v.videoKey(gtx, items[i], id)
		}
		i = v.currentIndex(items)
	}
}

// layoutCurrent draws the current item centered in stage, never larger than
// its own pixels. Until it is decoded, its thumbnail or blurred preview is
// stretched to the same place.
func (v *mediaViewer) layoutCurrent(gtx layout.Context, item model.Message, stage, view image.Rectangle, fit, travel, opened float32, l localization.Catalog, animate bool) {
	v.drawn = item.Key.MessageID
	video := item.Kind == model.MessageVideo
	gif := item.Kind == model.MessageGIF
	m, decodable := v.viewerTarget(item)
	box := stage.Size()
	if v.zoom.active() && v.zoom.target > fit {
		// Enlarged, the picture is decoded at its own size; the fitted frame
		// stays on screen until then.
		box = native(m)
	}
	var status chatmedia.Status
	if decodable {
		// A GIF opened plays, with animations off too: it was asked for.
		status = v.full.StatusFit(m, animate || item.Kind == model.MessageGIF, box, false)
	}
	// The video of a profile photo plays over the photo, and what fails of it leaves the
	// photo: it is no failure to tell. As a GIF opened, it plays with animations off too:
	// it was asked for.
	motion, moving := v.motionPlaying(item)
	var motionFrame image.Image
	hole := status.Hole
	if moving {
		playing := v.full.StatusFit(motion, true, box, false)
		motionFrame, hole = playing.Frame, playing.Hole
	}
	w, h := m.Media.Width, m.Media.Height
	if status.Frame != nil && (w <= 0 || h <= 0) {
		b := status.Frame.Bounds()
		w, h = b.Dx(), b.Dy()
	}
	if w <= 0 || h <= 0 {
		w, h = 4, 3
	}
	shown := resample.Fit(w, h, stage.Size(), false)
	round := v.rounds != nil
	if round {
		shown = stage.Size()
	} else if m.Media.Width <= 0 && status.Frame == nil {
		// Unknown size: reserve the stage's width in a 4:3 frame.
		shown = resample.Fit(4000, 3000, stage.Size(), false)
	}
	origin := stage.Min.Add(stage.Size().Sub(shown).Div(2))
	if v.zoom.active() {
		s := v.zoom.scale
		shown = image.Pt(max(1, int(math.Round(float64(float32(w)*s)))), max(1, int(math.Round(float64(float32(h)*s)))))
		center := layout.FPt(view.Min.Add(view.Max)).Mul(.5).Add(v.zoom.offset)
		origin = image.Pt(int(math.Round(float64(center.X)-float64(shown.X)/2)), int(math.Round(float64(center.Y)-float64(shown.Y)/2)))
	}
	origin = origin.Add(v.touch.shift.Round())
	if travel < 1 {
		v.opening.tile.layout(gtx, v.images, image.Rectangle{Min: origin, Max: origin.Add(shown)}, travel)
		return
	}
	editing := v.edit.opened()
	if editing {
		// It moves over where the bar is, and takes no click.
		view = image.Rectangle{Max: gtx.Constraints.Max}
		gtx = gtx.Disabled()
	}
	defer clip.Rect(view).Push(gtx.Ops).Pop()
	im := status.Frame
	holding := false
	if r := &v.replaced; r.picture != nil && r.key == item.Key {
		if im != nil {
			r.picture = nil
		} else {
			im, holding = r.picture, true
		}
	}
	if tile := &v.opening.tile; tile.picture != nil {
		if im == nil {
			im = tile.picture
		}
		if opened == 1 && (status.Frame != nil || status.Err != nil || !decodable) {
			*tile = viewerOpenTile{}
		}
	}
	if im == nil && decodable {
		// Half the stage in a smaller variant, decoded in a few milliseconds
		// and usually cached by the chat tile, then the thumbnail, then the
		// blurred preview.
		half := stage.Size().Div(2)
		if mid := m.Media.Variant(half.X, half.Y); mid != m.Media {
			im = v.mid.StatusFit(v.variant(m, mid), false, half, false).Frame
		}
	}
	if im == nil && decodable {
		if t := v.thumb(m, gtx.Dp(viewerThumb)); t != nil {
			im = v.thumbs.StatusFit(*t, false, image.Pt(gtx.Dp(viewerThumb), gtx.Dp(viewerThumb)), true).Frame
		}
	}
	if im == nil {
		im = status.Preview
	}
	v.shownMotion = nil
	if motionFrame != nil {
		im, v.shownMotion = motionFrame, motionFrame
	}
	showRing := status.Err != nil
	if status.Loading {
		if wait := v.since.Add(viewerRingDelay); gtx.Now.Before(wait) {
			gtx.Execute(op.InvalidateCmd{At: wait})
		} else {
			showRing = true
		}
	}
	if v.picture.Clicked(gtx) && opened == 1 {
		switch {
		case video && v.video.state(item).active:
			v.video.toggle()
			v.controls.wake(gtx.Now)
		case video:
			v.playVideo(gtx, item, -1, l)
		case motionFrame != nil:
			v.full.ToggleGIF(motion)
			v.controls.wake(gtx.Now)
			gtx.Execute(op.InvalidateCmd{})
		case status.Err != nil || status.Cancelled:
			v.full.Retry(m)
		case gif:
			v.full.ToggleGIF(item)
			v.controls.wake(gtx.Now)
			gtx.Execute(op.InvalidateCmd{})
		}
	}
	// A video that plays here shows its pictures over its thumbnail, and a
	// ring while it opens.
	vs := v.video.state(item)
	if video && vs.active {
		v.under.picture = image.Rectangle{Min: origin, Max: origin.Add(shown)}
		if picture := v.video.picture(item, gtx.Now, shown); picture != nil {
			im = picture
		} else if page := v.video.onPage(item); page != nil && page.ready() {
			if v.under.covered {
				if still := page.still(shown); still != nil {
					im = still
				}
			} else {
				v.under.hole = true
			}
		}
	}
	showRing = (showRing || vs.loading) && !holding
	playMark := float32(1)
	if editing {
		e := &v.edit
		alpha := e.pictureAlpha()
		if alpha <= 0 {
			// The editor's own covers it; it stays decoded for the way back.
			return
		}
		if alpha < 1 {
			defer paint.PushOpacity(gtx.Ops, alpha).Pop()
		}
		origin, shown = e.pictureAt(origin, shown, image.Pt(w, h))
		playMark = e.chromeAlpha()
		showRing = false
	}
	offset(gtx, origin, func(gtx layout.Context) layout.Dimensions {
		if round {
			defer clip.Ellipse{Max: shown}.Push(gtx.Ops).Pop()
		}
		return v.picture.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			if gtx.Enabled() && (video || gif || motionFrame != nil || status.Err != nil || status.Cancelled) {
				// A press plays the video or the GIF, or pauses it, or loads the
				// picture again.
				pointer.CursorPointer.Add(gtx.Ops)
			}
			gtx.Constraints = layout.Exact(shown)
			if v.under.hole {
				clearWindow(gtx, clip.Rect{Max: shown}.Op(), 1)
			} else if im == nil {
				fillRect(gtx, token.NewMatColorFromHexRGB(0x1d2127), shown)
			} else if round {
				widget.Image{Src: v.images.Op(im), Fit: widget.Cover, Position: layout.Center}.Layout(gtx)
			} else {
				widget.Image{Src: v.images.Op(im), Fit: widget.Fill}.Layout(gtx)
				hole.Draw(gtx, shown, pagevideo.Style{Above: true})
			}
			if opened <= 0 {
				return layout.Dimensions{Size: shown}
			}
			if opened < 1 {
				defer paint.PushOpacity(gtx.Ops, opened).Pop()
			}
			if (video && !showRing && !vs.playing || gif && v.full.GIFPaused(item) || motionFrame != nil && v.full.GIFPaused(motion)) && playMark > 0 {
				d := min(gtx.Dp(64), shown.X, shown.Y)
				defer paint.PushOpacity(gtx.Ops, playMark).Pop()
				offset(gtx, shown.Sub(image.Pt(d, d)).Div(2), func(gtx layout.Context) layout.Dimensions {
					paint.FillShape(gtx.Ops, color.NRGBA{A: 150}, clip.Ellipse{Max: image.Pt(d, d)}.Op(gtx.Ops))
					inner := d * 3 / 4
					return offset(gtx, image.Pt((d-inner)/2, (d-inner)/2), func(gtx layout.Context) layout.Dimensions {
						return exact(gtx, image.Pt(inner, inner), func(gtx layout.Context) layout.Dimensions {
							return iconPlayFile(gtx, token.NewMatColorFromHexRGB(0xffffff))
						})
					})
				})
			}
			if showRing {
				diameter := min(gtx.Dp(56), shown.X, shown.Y)
				offset(gtx, shown.Sub(image.Pt(diameter, diameter)).Div(2), func(gtx layout.Context) layout.Dimensions {
					paint.FillShape(gtx.Ops, color.NRGBA{A: 150}, clip.Ellipse{Max: image.Pt(diameter, diameter)}.Op(gtx.Ops))
					switch {
					case vs.loading:
						ring(gtx, diameter, 0, animate, wdk.AnimationAttachmentLoading)
					case status.Loading:
						progress := float32(0)
						if status.Total > 0 {
							progress = min(1, float32(status.Downloaded)/float32(status.Total))
						}
						ring(gtx, diameter, progress, animate, wdk.AnimationAttachmentLoading)
					}
					return layout.Dimensions{Size: image.Pt(diameter, diameter)}
				})
			}
			if status.Err != nil && !editing {
				errGtx := gtx
				errGtx.Constraints = layout.Constraints{Max: image.Pt(shown.X, shown.Y/2)}
				offset(errGtx, image.Pt(0, shown.Y/2+gtx.Dp(36)), func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints.Min.X = gtx.Constraints.Max.X
					return centeredLabel(gtx, l.T("viewer.failed"), token.TypestyleLabelLarge, token.NewMatColorFromHexRGB(0xffffff), 2)
				})
			}
			return layout.Dimensions{Size: shown}
		})
	})
}

// reportPlay tells the viewer why a video did not play; it may be called
// from any goroutine.
func (v *mediaViewer) reportPlay(err error) {
	if err == nil {
		return
	}
	select {
	case v.playErrs <- err:
		v.invalidate()
	default:
	}
}

// captionLink is the color of the caption's links: Telegram Desktop's
// mediaviewTextLinkFg.
var captionLink = token.NewMatColorFromHexRGB(0x91d9ff)

// captionRuns are the runs of m's caption, as its text is in the history,
// without the spaces around it; none for no caption.
func captionRuns(m model.Message, l localization.Catalog, now time.Time) []model.TextRun {
	runs, _ := messageRuns(m, l, now, 0)
	for len(runs) > 0 && runs[0].Emoji == 0 && strings.TrimSpace(runs[0].Text) == "" {
		runs = runs[1:]
	}
	for len(runs) > 0 && runs[len(runs)-1].Emoji == 0 && strings.TrimSpace(runs[len(runs)-1].Text) == "" {
		runs = runs[:len(runs)-1]
	}
	if len(runs) == 0 {
		return nil
	}
	runs = slices.Clone(runs)
	runs[0].Text = strings.TrimLeftFunc(runs[0].Text, unicode.IsSpace)
	last := &runs[len(runs)-1]
	last.Text = strings.TrimRightFunc(last.Text, unicode.IsSpace)
	return runs
}

// layoutCaption draws m's caption over the bottom of the stage, with its
// formatting and custom emoji, as Telegram Desktop's viewer does, and
// returns where its top is. A click on it uncovers its spoilers.
func (v *mediaViewer) layoutCaption(gtx layout.Context, m model.Message, stage image.Rectangle, l localization.Catalog, animate bool) int {
	if v.inline != nil {
		m.Text = v.inline.caption(m.Key.MessageID, l)
	}
	runs := captionRuns(m, l, time.Now())
	if len(runs) == 0 {
		return math.MaxInt
	}
	spoilers := slices.ContainsFunc(runs, func(r model.TextRun) bool { return r.Spoiler })
	for {
		e, ok := v.caption.Update(gtx.Source)
		if !ok {
			break
		}
		if e.Kind == gesture.KindClick && spoilers {
			v.captionRevealed = m.Key
		}
	}
	revealed := v.captionRevealed == m.Key
	pad, margin := gtx.Dp(12), gtx.Dp(12)
	top, lines := math.MaxInt, 4
	if v.rounds != nil {
		// Anchor to the settled circle, not its changing size during a swipe.
		top = (gtx.Constraints.Max.Y+roundStripMetrics(gtx).large)/2 + margin
		line := gtx.Sp(wdk.GetMaterialTheme(gtx).Typescale[token.TypestyleBodyLarge].LineHeight)
		lines = max(1, min(lines, (stage.Max.Y-top-margin-2*gtx.Dp(8))/max(1, line)))
	}
	gtx.Constraints = layout.Constraints{Max: image.Pt(max(0, min(stage.Dx()-2*margin, gtx.Dp(640))-2*pad), stage.Dy()/3)}
	macro := op.Record(gtx.Ops)
	dims := richLabel{runs: runs, style: token.TypestyleBodyLarge, color: token.NewMatColorFromHexRGB(0xffffff), link: &captionLink, maxLines: lines, flat: v.inline != nil, revealed: revealed, media: v.thumbs, images: v.images, animate: animate}.Layout(gtx)
	call := macro.Stop()
	size := dims.Size.Add(image.Pt(2*pad, 2*gtx.Dp(8)))
	at := image.Pt(stage.Min.X+(stage.Dx()-size.X)/2, min(top, stage.Max.Y-margin-size.Y))
	offset(gtx, at, func(gtx layout.Context) layout.Dimensions {
		plate := clip.UniformRRect(image.Rectangle{Max: size}, gtx.Dp(8)).Push(gtx.Ops)
		if v.inline != nil {
			semantic.LabelOp(m.Text).Add(gtx.Ops)
		}
		v.plateFill(gtx, size, at, color.NRGBA{A: 150}, 1)
		plate.Pop()
		offset(gtx, image.Pt(pad, gtx.Dp(8)), func(gtx layout.Context) layout.Dimensions {
			call.Add(gtx.Ops)
			return dims
		})
		if gtx.Enabled() && spoilers && !revealed {
			defer clip.Rect{Max: size}.Push(gtx.Ops).Pop()
			pointer.CursorPointer.Add(gtx.Ops)
			v.caption.Add(gtx.Ops)
		}
		return layout.Dimensions{Size: size}
	})
	return at.Y
}

// plateFill fills the current clip, a plate of the viewer of size whose
// top left corner is at origin in the viewer, with the dark fill its white
// text is read on: over what is under the plate, blurred, when the plates
// blur (the toasts' switch), which shows through the fill as it did sharp.
// Over a video of the page, the page blurs it. shown is how much of the plate
// is seen, of the viewer's controls.
func (v *mediaViewer) plateFill(gtx layout.Context, size, origin image.Point, fill color.NRGBA, shown float32) {
	if v.under.hole {
		fill.A = pageShade(fill.A)
		if v.under.blur {
			v.under.plates = append(v.under.plates, pagePlate{area: image.Rectangle{Min: origin, Max: origin.Add(size)}, shown: shown * v.under.chrome})
		}
	} else if v.behind != nil {
		// Around the picture is the viewer's backdrop, which may be
		// translucent itself: opaque here, not to blur the desktop in.
		base := v.backdropColor
		base.A = 0xff
		layoutBackdropOver(gtx, size, origin, *v.behind, base)
	}
	paint.Fill(gtx.Ops, fill)
}

// layoutSides lays out the zones beside the picture that switch to its
// neighbours: the whole height of the stage, not only the arrow drawn in it,
// is the target.
func (v *mediaViewer) layoutSides(gtx layout.Context, view image.Rectangle, prev, next bool, l localization.Catalog) {
	w := gtx.Dp(viewerSide)
	if prev {
		sideZone(gtx, &v.tips, &v.prev, image.Rect(view.Min.X, view.Min.Y, view.Min.X+w, view.Max.Y), iconChevronLeft, l.T("viewer.tip_previous"))
	}
	if next {
		sideZone(gtx, &v.tips, &v.next, image.Rect(view.Max.X-w, view.Min.Y, view.Max.X, view.Max.Y), iconChevron, l.T("viewer.tip_next"))
	}
}

func sideZone(gtx layout.Context, tips *tooltips, c *widget.Clickable, r image.Rectangle, icon wdk.IconWidget, tip string) {
	offset(gtx, r.Min, func(gtx layout.Context) layout.Dimensions {
		size := r.Size()
		gtx.Constraints = layout.Exact(size)
		return c.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			wdk.Semantic{Class: semantic.Button, Label: tip}.Add(gtx.Ops)
			tips.target(gtx, c, tip)
			if gtx.Enabled() {
				pointer.CursorPointer.Add(gtx.Ops)
			}
			if c.Hovered() {
				paint.FillShape(gtx.Ops, color.NRGBA{R: 255, G: 255, B: 255, A: 10}, clip.Rect{Max: size}.Op())
			}
			d := gtx.Dp(viewerArrow)
			offset(gtx, size.Sub(image.Pt(d, d)).Div(2), func(gtx layout.Context) layout.Dimensions {
				return viewerIcon(gtx, c.Hovered(), icon, d)
			})
			return layout.Dimensions{Size: size}
		})
	})
}

// viewerIcon draws a round translucent button face that stays visible over
// any picture.
func viewerIcon(gtx layout.Context, hovered bool, icon wdk.IconWidget, d int) layout.Dimensions {
	size := image.Pt(d, d)
	alpha := uint8(110)
	if hovered {
		alpha = 170
	}
	paint.FillShape(gtx.Ops, color.NRGBA{R: 40, G: 44, B: 52, A: alpha}, clip.Ellipse{Max: size}.Op(gtx.Ops))
	inner := d * 3 / 5
	offset(gtx, size.Sub(image.Pt(inner, inner)).Div(2), func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints = layout.Exact(image.Pt(inner, inner))
		return icon(gtx, token.NewMatColorFromHexRGB(0xffffff))
	})
	return layout.Dimensions{Size: size}
}

// viewerButton is a round button of the viewer, whose tooltip tells tip.
func viewerButton(gtx layout.Context, tips *tooltips, c *widget.Clickable, icon wdk.IconWidget, d int, tip string) layout.Dimensions {
	return c.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		wdk.Semantic{Class: semantic.Button, Label: tip}.Add(gtx.Ops)
		tips.target(gtx, c, tip)
		if gtx.Enabled() {
			pointer.CursorPointer.Add(gtx.Ops)
		}
		return viewerIcon(gtx, c.Hovered(), icon, d)
	})
}

func (v *mediaViewer) layoutBar(gtx layout.Context, items []model.Message, i int, l localization.Catalog) {
	bar := gtx.Dp(viewerBar)
	white := token.NewMatColorFromHexRGB(0xffffff)
	dim := token.NewMatColorFromHexRGB(0xb8bec8)
	m := v.storyNow(items[i])
	d := gtx.Dp(40)
	barGtx := gtx
	barGtx.Constraints = layout.Exact(image.Pt(gtx.Constraints.Max.X, bar))
	layout.Inset{Left: 20, Right: 12}.Layout(barGtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Min.Y = gtx.Constraints.Max.Y
				return layout.W.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					// The column takes its own height, so that W centres it.
					gtx.Constraints.Min = image.Point{}
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return label(gtx, v.title(m, items, i, l), token.TypestyleTitleSmall, white, 1)
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							// A profile photo known only locally has no date yet.
							txt := m.SenderName
							if !m.Date.IsZero() {
								if txt != "" {
									txt += " · "
								}
								txt += m.Date.Local().Format("02.01.2006 15:04")
							}
							if v.isStory(m) && m.Views > 0 {
								// Who saw it, as a story tells.
								txt += " · " + l.Count("viewer.views", m.Views, nil)
							}
							return label(gtx, txt, token.TypestyleLabelMedium, dim, 1)
						}),
					)
				})
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if m.Story == nil || v.stories == nil || v.gallery != galleryStories {
					return layout.Dimensions{}
				}
				return layout.Inset{Right: 8}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layoutLike(gtx, &v.tips, &v.share.like, *m.Story, d, l)
				})
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if !v.canForward(m) {
					return layout.Dimensions{}
				}
				return layout.Inset{Right: 8}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return viewerButton(gtx, &v.tips, &v.share.forward, iconForward, d, l.T("viewer.tip_forward"))
				})
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if !v.canMakeGIF(m) {
					return layout.Dimensions{}
				}
				return layout.Inset{Right: 8}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return viewerButton(gtx, &v.tips, &v.gif.button, iconGIF, d, l.T("viewer.gif_title"))
				})
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if !v.canEdit(m) {
					return layout.Dimensions{}
				}
				return layout.Inset{Right: 8}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return viewerButton(gtx, &v.tips, &v.edit.button, iconEditBrush, d, l.T("viewer.tip_edit"))
				})
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if !v.canMakeAvatarMain(m) {
					return layout.Dimensions{}
				}
				return layout.Inset{Right: 8}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return viewerButton(gtx, &v.tips, &v.avatar.main, iconCheck, d, l.T("viewer.avatar_main"))
				})
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if !v.canDeleteAvatar(m) {
					return layout.Dimensions{}
				}
				return layout.Inset{Right: 8}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return viewerButton(gtx, &v.tips, &v.avatar.remove, iconDelete, d, l.T("viewer.avatar_delete"))
				})
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if !canKeep(m) {
					return layout.Dimensions{}
				}
				return layout.Inset{Right: 8}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return viewerButton(gtx, &v.tips, &v.copy, iconCopy, d, l.T("viewer.tip_copy"))
				})
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if !v.canSave(m) {
					return layout.Dimensions{}
				}
				return layout.Inset{Right: 8}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return viewerButton(gtx, &v.tips, &v.save, iconDownload, d, l.T("viewer.tip_save"))
				})
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if v.inline != nil {
					return layout.Inset{Right: 8}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return viewerButton(gtx, &v.tips, &v.inlineButton, iconSend, d, l.T("composer.send"))
					})
				}
				if v.popout == nil {
					return layout.Dimensions{}
				}
				return layout.Inset{Right: 8}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return viewerButton(gtx, &v.tips, &v.detach, iconOpenInNew, d, l.T("viewer.tip_window"))
				})
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return viewerButton(gtx, &v.tips, &v.close, iconClear, d, l.T("viewer.close"))
			}),
		)
	})
}

// title is the bar's title over item i of items, m: what it is, and where
// it is among the gallery's when that is known, worded by what the
// gallery goes through, as Telegram Desktop words its viewer's: "Photo 3
// of 10" where all are photos, "Video 3 of 10", "GIF 3 of 10", "Story 3 of
// 10", and the chat's photos and videos together an "Attachment 3 of 10".
func (v *mediaViewer) title(m model.Message, items []model.Message, i int, l localization.Catalog) string {
	what := l.T("viewer.photo")
	switch {
	case v.isStory(m) || m.StoryOf != nil:
		what = l.T("viewer.story")
	case v.rounds != nil:
		what = l.T("preview.round")
	case m.Kind == model.MessageVideo:
		what = l.T("viewer.video")
	case m.Kind == model.MessageGIF:
		what = "GIF"
	}
	n, amount, ok := v.place(items, i)
	if !ok {
		return what
	}
	switch {
	case v.gallery == galleryBox || v.gallery == galleryNews:
		// Both lists can mix media kinds.
		what = l.T("viewer.attachment")
	case v.gallery == galleryPhotos && !v.alone && !v.isStory(m) && m.StoryOf == nil:
		// The chat's photos and videos, one after the other.
		what = l.T("viewer.attachment")
	case what == l.T("viewer.photo"):
		return l.Format("viewer.position", map[string]string{"n": fmt.Sprint(n), "amount": fmt.Sprint(amount)})
	}
	return l.Format("viewer.file_position", map[string]string{"file": what, "n": fmt.Sprint(n), "amount": fmt.Sprint(amount)})
}

// variant returns m showing variant, with the original's blurred preview.
// The copy is kept with the thumbnail state, so drawing does not allocate.
func (v *mediaViewer) variant(m model.Message, variant *model.MessageMedia) model.Message {
	st := v.thumbState[m.Key]
	if st == nil {
		st = &viewerThumbState{}
		v.thumbState[m.Key] = st
	}
	if st.mid.Media == nil || st.mid.Media.ID != variant.ID {
		copy := *variant
		if copy.Preview == nil {
			copy.Preview = m.Media.Preview
		}
		st.mid = m.WithMedia(&copy)
	}
	return st.mid
}

// thumb returns the message showing the variant of m that covers a square
// thumbnail of side pixels, cached per item so that frames do not allocate.
func (v *mediaViewer) thumb(m model.Message, side int) *model.Message {
	st := v.thumbState[m.Key]
	if st == nil {
		st = &viewerThumbState{}
		v.thumbState[m.Key] = st
	}
	if st.size != side || st.msg.Media == nil || st.of != m.Media.ID {
		variant := *m.Media.Variant(side, side)
		if variant.Preview == nil {
			variant.Preview = m.Media.Preview
		}
		st.msg, st.size, st.of = m.WithMedia(&variant), side, m.Media.ID
	}
	return &st.msg
}

// stripThumb keeps videos selectable even when they have no poster.
func (v *mediaViewer) stripThumb(m model.Message, side int) (*viewerThumbState, image.Image, bool) {
	var im image.Image
	var loading bool
	if target, ok := v.stripTarget(m); ok {
		t := v.thumb(target, side)
		status := v.thumbs.StatusFit(*t, false, image.Pt(side, side), true)
		im, loading = status.Frame, status.Loading
		if im == nil {
			im = status.Preview
		}
	}
	st := v.thumbState[m.Key]
	if st == nil {
		st = new(viewerThumbState)
		v.thumbState[m.Key] = st
	}
	return st, im, loading
}

func (v *mediaViewer) layoutStrip(gtx layout.Context, items []model.Message, current int, area image.Rectangle) {
	side, gap := gtx.Dp(viewerThumb), gtx.Dp(viewerThumbGap)
	pitch := side + gap
	width := min(area.Dx(), len(items)*pitch)
	x := area.Min.X + (area.Dx()-width)/2
	y := area.Min.Y + (area.Dy()-side)/2
	visible := max(1, width/pitch)
	if v.center {
		v.strip.Position.First = max(0, min(current-visible/2, len(items)-visible))
		v.strip.Position.Offset = 0
		v.center = false
	}
	stripGtx := gtx
	stripGtx.Constraints = layout.Exact(image.Pt(width, side))
	offset(stripGtx, image.Pt(x, y), func(gtx layout.Context) layout.Dimensions {
		dims := v.strip.Layout(gtx, len(items), func(gtx layout.Context, i int) layout.Dimensions {
			st, im, _ := v.stripThumb(items[i], side)
			return layout.Inset{Right: unit.Dp(float32(gap) / gtx.Metric.PxPerDp)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return st.click.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					if gtx.Enabled() {
						pointer.CursorPointer.Add(gtx.Ops)
					}
					size := image.Pt(side, side)
					gtx.Constraints = layout.Exact(size)
					defer clip.UniformRRect(image.Rectangle{Max: size}, gtx.Dp(6)).Push(gtx.Ops).Pop()
					fillRect(gtx, token.NewMatColorFromHexRGB(0x2a2f37), size)
					if im != nil {
						if i != current {
							defer paint.PushOpacity(gtx.Ops, .55).Pop()
						}
						widget.Image{Src: v.images.Op(im), Fit: widget.Cover}.Layout(gtx)
					}
					if i == current {
						w := float32(gtx.Dp(2))
						paint.FillShape(gtx.Ops, color.NRGBA{R: 255, G: 255, B: 255, A: 230}, clip.Stroke{Path: clip.UniformRRect(image.Rectangle{Max: size}, gtx.Dp(6)).Path(gtx.Ops), Width: w}.Op())
					}
					return layout.Dimensions{Size: size}
				})
			})
		})
		v.dragStrip(gtx, width)
		return dims
	})
}

// dragStrip lets a mouse drag the strip and a vertical wheel scroll it. It
// sits over the thumbnails but passes the pointer on, so a click still
// selects one; once the pointer moves far enough to be a drag, it takes the
// pointer and the thumbnail under it sees a cancelled press, not a click.
func (v *mediaViewer) dragStrip(gtx layout.Context, width int) {
	dragHorizontalStrip(gtx, width, &v.drag, &v.strip, v.invalidate)
}
func (v *mediaViewer) scrollStrip(px float32) {
	scrollHorizontalStrip(&v.drag, &v.strip, v.invalidate, px)
}
