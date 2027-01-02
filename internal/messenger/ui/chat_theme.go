// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"encoding/json"
	"errors"
	"hash/crc32"
	"image"
	"math"
	"reflect"
	"slices"
	"time"
	"unsafe"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/chattheme"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/preferences"

	"gio-mw/token"
	"gio-mw/wdk"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/paint"
	"gioui.org/widget"
)

// themeResult is a chat's look, worked out off the frame.
type themeResult struct {
	generation uint64
	look       chatLook
	// background is nil when the wallpaper is the one drawn already, of the
	// look's key; whole, when its picture, if it has one, came too.
	background *chattheme.Background
	whole      bool
	image      *image.RGBA
	size       image.Point
	// early is the look before its wallpaper, and guess the wallpaper of
	// the look guessed: another result follows.
	early, guess bool
	// unknown is set when the chat's look could not be had, and the
	// settings' is drawn; err tells that, and a picture that failed.
	unknown bool
	err     error
}

// chatLook is what a chat is drawn in: its own theme and wallpaper, or the
// settings'.
type chatLook struct {
	appearance model.ChatAppearance
	style      *model.ChatThemeStyle
	// wallpaper is nil for the application's colors; file names its picture
	// among the settings', and key tells it from others.
	wallpaper *model.ChatWallpaper
	file, key string
}

func newChatLook(a model.ChatAppearance, dark bool, mode preferences.ChatMode) chatLook {
	look := chatLook{appearance: a}
	look.style, look.wallpaper = resolveLook(a, dark, mode)
	if look.wallpaper == nil && mode.Wallpaper != nil {
		look.wallpaper, look.file = settingsWallpaper(mode.Wallpaper, dark)
	}
	look.key = wallpaperKey(look.wallpaper, look.file)
	return look
}

// withoutPictures is the look without the pictures its theme brought, which
// may be megabytes: what is kept of every chat.
func (l chatLook) withoutPictures() chatLook {
	theme := l.appearance.Theme
	l.appearance = model.ChatAppearance{Theme: model.ChatTheme{ID: theme.ID, Title: theme.Title}, Local: l.appearance.Local}
	if l.style != nil {
		style := *l.style
		style.Wallpaper = nil
		l.style = &style
	}
	if l.wallpaper != nil {
		w := *l.wallpaper
		w.Image = nil
		l.wallpaper = &w
	}
	return l
}

// keptWallpaper is a wallpaper drawn before the one drawn now.
type keptWallpaper struct {
	key        string
	background *chattheme.Background
	image      *image.RGBA
	size       image.Point
}

func (w keptWallpaper) bytes() int { return len(w.image.Pix) + w.background.Bytes() }

const (
	// keptWallpapers and keptWallpaperBytes bound the wallpapers kept for
	// the chats switched between, as Telegram Desktop keeps five themes.
	keptWallpapers     = 4
	keptWallpaperBytes = 32 << 20
	// guessWait is how long the chat's look may take to come before the
	// wallpaper of the look guessed is made: the cache answers sooner,
	// Telegram does not.
	guessWait = 50 * time.Millisecond
	// plainSide is the longer side of a wallpaper drawn before its picture
	// is there, made within a frame.
	plainSide = 80
)

// renderResult is the wallpaper rendered at the size the history took.
type renderResult struct {
	generation uint64
	image      *image.RGBA
	size       image.Point
}

type themeChoicesResult struct {
	themes []model.ChatTheme
	err    error
}

// chatThemeController is how the chats of a window look: the chat's own
// theme, else the look the settings give every chat, and the wallpaper
// behind the history, rendered at its size off the frame.
type chatThemeController struct {
	source     model.ChatThemeSource
	media      model.ConversationStore
	images     *imageOps
	invalidate func()
	// look is the look of every chat in a theme of the application, and
	// loadWallpaper reads a picture it names; without them the chats have
	// the application's colors.
	look          func(dark bool) preferences.ChatMode
	loadWallpaper func(name string) ([]byte, error)

	chat     int64
	dark     bool
	revision uint64
	mode     preferences.ChatMode
	// appearance is the chat's own theme and wallpaper; style, what its
	// messages are drawn in, nil for the application's colors.
	appearance model.ChatAppearance
	style      *model.ChatThemeStyle
	// background is the wallpaper, key what it was made of, and image it
	// rendered at size; until whole, only what is known of it without its
	// picture.
	background *chattheme.Background
	key        string
	image      *image.RGBA
	size       image.Point
	whole      bool
	// want is the size of the page the history is on.
	want image.Point
	// kept are the wallpapers drawn before, the last of them last.
	kept []keptWallpaper
	// known are the looks of the chats in the theme and the settings of
	// now, so that a chat is drawn in its own from the first frame; learned
	// brings those the store has cached. guessed is set while the chat's
	// is not known, and it is drawn as the settings say.
	known       map[int64]chatLook
	learned     chan map[int64]chatLook
	learnCancel context.CancelFunc
	guessed     bool
	// generation tells the results of a load from the ones of loads
	// before it.
	generation uint64
	// released is set by Release until the next Update.
	released  bool
	result    chan themeResult
	cancel    context.CancelFunc
	loading   bool
	rendering chan renderResult
	problem   error
	// told is the problem handed to be told last: see newProblem.
	told error
	// selected is the theme previewed on the chat's page; saving, while it
	// is applied.
	selected *model.ChatTheme
	saving   bool
	// local keeps the themes set only here for a store that cannot.
	local map[int64]model.ChatTheme
	// bubble is the gradient of outgoing bubbles at phase.
	bubble *image.RGBA
	phase  int64
	// contexts are the themed values of the contexts of the frame drawn
	// at contextsAt, made once for each map of values rather than for each
	// message; the first used of them, filled again in the next frame rather
	// than made anew. A map of another frame may have the address of one
	// gone.
	contexts   []*themedValues
	used       int
	contextsAt time.Time
	page       chatThemePage
}

// themedValues are the values of a context with its theme's scheme
// changed, and the theme they hold.
type themedValues struct {
	key    contextKey
	values map[string]any
	theme  token.Theme
	scheme token.Scheme
}

type contextKey struct {
	values unsafe.Pointer
	kind   int
}

const (
	historyValues = iota
	incomingValues
	outgoingValues
	pageValues
)

func newChatThemeController(source model.ConversationStore, images *imageOps, invalidate func()) *chatThemeController {
	t := &chatThemeController{media: source, images: images, invalidate: invalidate, local: map[int64]model.ChatTheme{}}
	t.source, _ = source.(model.ChatThemeSource)
	t.page.init(t)
	return t
}

func (t *chatThemeController) Close() {
	if t.cancel != nil {
		t.cancel()
	}
	if t.learnCancel != nil {
		t.learnCancel()
	}
	t.page.close()
}

// Release drops the wallpapers of a hidden window, and what is on its way
// to be one; the chat's is made again by the first frame of the window shown
// (Update), not before: made here, it was held for as long as the window
// was hidden.
func (t *chatThemeController) Release() {
	// A theme on its way to Telegram goes on; a wallpaper being made does not.
	if !t.saving {
		if t.cancel != nil {
			t.cancel()
		}
		t.generation++
		t.result, t.loading = nil, false
	}
	t.rendering = nil
	t.image, t.background, t.key, t.size, t.whole = nil, nil, "", image.Point{}, false
	t.kept = nil
	t.bubble = nil
	t.contexts, t.used = nil, 0
	t.released = true
	t.page.release()
}

// modeFor is the settings' look of the chats in the application's theme.
func (t *chatThemeController) modeFor(dark bool) preferences.ChatMode {
	if t.look == nil {
		return preferences.ChatMode{}
	}
	return t.look(dark)
}

// Update takes the looks worked out and starts working one out when the
// chat, the theme or the settings changed. Another chat is drawn in its own
// look at once, not in the one of the chat before until its own is made.
func (t *chatThemeController) Update(chat int64, dark bool) {
	t.drain()
	revision := uint64(0)
	if source, ok := t.media.(interface{ ChatThemeRevision(int64) uint64 }); ok {
		revision = source.ChatThemeRevision(chat)
	}
	mode := t.modeFor(dark)
	entered, turned, changed := chat != t.chat, dark != t.dark, !sameChatMode(mode, t.mode)
	released := t.released && !t.saving
	t.released = t.released && t.saving
	if !entered && !turned && !released && (t.selected != nil || revision == t.revision && !changed) {
		return
	}
	if entered || turned {
		t.selected = nil
	}
	entered = entered || released && t.selected == nil
	t.chat, t.dark, t.revision, t.mode = chat, dark, revision, mode
	if t.known == nil || turned || changed {
		t.learn()
	}
	if entered {
		look, ok := t.known[chat]
		if !ok {
			look = newChatLook(model.ChatAppearance{}, dark, mode)
		}
		t.guessed = !ok
		t.show(look)
	}
	t.reload()
}

// learn asks the store for the looks of the chats it has cached.
func (t *chatThemeController) learn() {
	t.known = map[int64]chatLook{}
	if t.learnCancel != nil {
		t.learnCancel()
		t.learned = nil
	}
	source, ok := t.source.(model.CachedChatThemeSource)
	if !ok {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	ch := make(chan map[int64]chatLook, 1)
	t.learned, t.learnCancel = ch, cancel
	dark, mode := t.dark, t.mode
	go func() {
		defer cancel()
		// Without them a chat's look is guessed until it comes.
		defer crash.Recover("known chat themes", nil)
		looks := map[int64]chatLook{}
		source.CachedChatAppearances(ctx, func(chat int64, a model.ChatAppearance) {
			looks[chat] = newChatLook(a, dark, mode).withoutPictures()
		})
		ch <- looks
	}()
}

// show draws the chat in look from this frame: on its wallpaper if that was
// drawn before, else on what is known of it without its picture, until the
// job brings it.
func (t *chatThemeController) show(look chatLook) {
	t.take(look)
	if look.key == t.key {
		return
	}
	t.keep()
	t.key, t.background, t.image, t.size, t.whole = look.key, nil, nil, image.Point{}, false
	if look.wallpaper == nil {
		return
	}
	i := slices.IndexFunc(t.kept, func(w keptWallpaper) bool { return w.key == look.key })
	if i >= 0 {
		w := t.kept[i]
		t.kept = slices.Delete(t.kept, i, i+1)
		t.background, t.image, t.size, t.whole = w.background, w.image, w.size, true
		if w.size == t.want {
			return
		}
	}
	// One of another size would jump to its place and scale once rendered
	// at this one.
	plain := chattheme.Plain(look.wallpaper)
	if plain == nil {
		return
	}
	if i < 0 {
		t.background = plain
	}
	size := t.wanted()
	side := max(size.X, size.Y)
	t.image, t.size = plain.Render(image.Pt(size.X*plainSide/side, size.Y*plainSide/side)), image.Point{}
}

// take sets the colors of the messages.
func (t *chatThemeController) take(look chatLook) {
	t.appearance, t.style = look.appearance, look.style
	t.bubble = nil
	t.contexts, t.used = nil, 0
}

// keep puts the wallpaper drawn among the ones kept, for the chats switched
// between, and forgets the oldest over the bounds.
func (t *chatThemeController) keep() {
	if !t.whole || t.background == nil || t.image == nil || t.size == (image.Point{}) {
		return
	}
	t.kept = slices.DeleteFunc(t.kept, func(w keptWallpaper) bool { return w.key == t.key })
	t.kept = append(t.kept, keptWallpaper{t.key, t.background, t.image, t.size})
	total := 0
	for i := len(t.kept) - 1; i >= 0; i-- {
		total += t.kept[i].bytes()
		if len(t.kept)-i > keptWallpapers || total > keptWallpaperBytes {
			t.kept = slices.Delete(t.kept, 0, i+1)
			return
		}
	}
}

// wanted is the size to render at: a guess until a history is drawn.
func (t *chatThemeController) wanted() image.Point {
	if t.want.X <= 0 || t.want.Y <= 0 {
		return image.Pt(720, 900)
	}
	return t.want
}

func sameChatMode(a, b preferences.ChatMode) bool {
	return reflect.DeepEqual(a, b)
}

func (t *chatThemeController) drain() {
	if t.learned != nil {
		select {
		case looks := <-t.learned:
			t.learned = nil
			for chat, look := range looks {
				if _, ok := t.known[chat]; !ok {
					t.known[chat] = look
				}
			}
		default:
		}
	}
	for t.result != nil {
		select {
		case r := <-t.result:
			t.takeResult(r)
			continue
		default:
		}
		break
	}
	if t.rendering != nil {
		select {
		case r := <-t.rendering:
			t.rendering = nil
			if r.generation == t.generation {
				t.image, t.size = r.image, r.size
			}
		default:
		}
	}
}

func (t *chatThemeController) takeResult(r themeResult) {
	if r.generation != t.generation {
		t.result, t.loading = nil, false
		return
	}
	switch {
	case r.early:
		t.guessed = false
		t.show(r.look)
		return
	case r.guess:
		if r.look.key == t.key && !t.whole {
			t.background, t.image, t.size, t.whole = r.background, r.image, r.size, r.whole
		}
		return
	}
	t.result, t.loading, t.guessed = nil, false, false
	if r.err == nil && t.saving {
		t.selected = nil
	}
	t.saving = false
	t.problem = r.err
	t.take(r.look)
	if r.background != nil || r.look.key != t.key {
		if r.look.key != t.key {
			t.keep()
		}
		t.key, t.background, t.image, t.size, t.whole = r.look.key, r.background, r.image, r.size, r.whole
	}
	// None are known before the first Update, as in a window released.
	if t.known != nil && t.selected == nil && !r.unknown {
		t.known[t.chat] = r.look.withoutPictures()
	}
}

// reload works the chat's look out again.
func (t *chatThemeController) reload() {
	chat := t.chat
	if a, ok := t.local[chat]; ok && t.selected == nil {
		t.job(func(context.Context) (model.ChatAppearance, error) {
			return model.ChatAppearance{Theme: a, Local: true}, nil
		})
		return
	}
	if t.selected != nil {
		theme := *t.selected
		t.job(func(context.Context) (model.ChatAppearance, error) { return model.ChatAppearance{Theme: theme}, nil })
		return
	}
	if t.source == nil {
		t.job(func(context.Context) (model.ChatAppearance, error) { return model.ChatAppearance{}, nil })
		return
	}
	t.job(func(ctx context.Context) (model.ChatAppearance, error) { return t.source.ChatAppearance(ctx, chat) })
}

// job works out a look from the appearance fn gives: the chat's theme or
// the settings', and the wallpaper, rendered at the size last drawn. While
// the chat's look is guessed, the look comes before its wallpaper.
func (t *chatThemeController) job(fn func(context.Context) (model.ChatAppearance, error)) {
	if t.cancel != nil {
		t.cancel()
	}
	t.generation++
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.cancel = cancel
	// Room for all a job sends: the guess, the early look, the result and a
	// panic after them.
	ch := make(chan themeResult, 4)
	t.result = ch
	t.loading = true
	t.problem = nil
	generation, dark, mode, size := t.generation, t.dark, t.mode, t.wanted()
	// The wallpaper that needs no work, if there is one.
	key := ""
	if t.whole {
		key = t.key
	}
	guessed, unmade := t.guessed, t.guessed && !t.whole
	go func() {
		defer cancel()
		defer crash.Recover("chat theme", func(e *crash.Panic) {
			select {
			case ch <- themeResult{generation: generation, unknown: true, err: e}:
				t.invalidate()
			default:
			}
		})
		var guess *time.Timer
		if unmade {
			guess = time.AfterFunc(guessWait, func() {
				defer crash.Recover("wallpaper guessed", nil)
				r := themeResult{generation: generation, look: newChatLook(model.ChatAppearance{}, dark, mode), guess: true}
				if r.look.wallpaper != nil {
					t.paint(ctx, &r, size)
					ch <- r
					t.invalidate()
				}
			})
		}
		// A chat whose theme cannot be had is drawn as the settings say.
		a, err := fn(ctx)
		if err != nil {
			a = model.ChatAppearance{}
		}
		if guess != nil {
			guess.Stop()
		}
		r := themeResult{generation: generation, look: newChatLook(a, dark, mode), unknown: err != nil, err: err}
		if guessed {
			ch <- themeResult{generation: generation, look: r.look, early: true}
			t.invalidate()
		}
		if r.look.wallpaper != nil && r.look.key != key {
			// Keep the colors if the picture fails, but tell why.
			r.err = errors.Join(r.err, t.paint(ctx, &r, size))
		}
		ch <- r
		t.invalidate()
	}()
}

// paint makes the wallpaper of r's look, at size.
func (t *chatThemeController) paint(ctx context.Context, r *themeResult, size image.Point) error {
	data, err := wallpaperData(ctx, t.media, r.look.wallpaper, r.look.file, t.loadWallpaper, false)
	background, perr := chattheme.Prepare(r.look.wallpaper, data)
	r.background, r.image, r.size = background, background.Render(size), size
	err = errors.Join(err, perr)
	r.whole = err == nil
	return err
}

// resolveLook is what a chat is drawn in: its theme's variant for dark,
// else the settings' preset, and the wallpaper the chat or its theme has;
// nil for the settings' wallpaper.
func resolveLook(a model.ChatAppearance, dark bool, mode preferences.ChatMode) (*model.ChatThemeStyle, *model.ChatWallpaper) {
	style := a.Theme.Light
	if dark || style == nil {
		if a.Theme.Dark != nil {
			style = a.Theme.Dark
		}
	}
	if style == nil && a.Theme.Light != nil {
		style = a.Theme.Light
	}
	own := style != nil
	if !own {
		style = chattheme.Style(chattheme.Preset(mode.Theme), mode.Accent)
	}
	w := a.Wallpaper
	if w == nil && own && style.Wallpaper != nil {
		w = style.Wallpaper
	}
	if w == nil && !own && mode.Wallpaper == nil && style != nil {
		w = style.Wallpaper
	}
	return style, w
}

// settingsWallpaper is the wallpaper of the settings, with the name of its
// picture.
func settingsWallpaper(p *preferences.Wallpaper, dark bool) (*model.ChatWallpaper, string) {
	return &model.ChatWallpaper{ID: p.ID, Colors: p.Colors, Rotation: p.Rotation, Intensity: p.Intensity, Blur: p.Blur, Pattern: p.Pattern, Tile: p.Tile, Dark: p.Dark || dark}, p.File
}

// wallpaperKey tells wallpapers apart, so that one drawn already is kept.
func wallpaperKey(w *model.ChatWallpaper, file string) string {
	if w == nil {
		return ""
	}
	c := *w
	sum := crc32.ChecksumIEEE(c.Image)
	c.Image = nil
	b, _ := json.Marshal(struct {
		W     model.ChatWallpaper
		Image uint32
		N     int
		File  string
	}{c, sum, len(w.Image), file})
	return string(b)
}

// LoadChoices asks for the themes offered, for the chat's page.
func (t *chatThemeController) LoadChoices() { t.page.loadChoices() }

func (t *chatThemeController) choose(theme model.ChatTheme) {
	t.selected = &theme
	t.reload()
}

// SetPage tells the size of the page the history is on, before Update.
func (t *chatThemeController) SetPage(size image.Point) { t.want = size }

// Background draws the wallpaper over the page, rendering it again off the
// frame when the page's size changed.
func (t *chatThemeController) Background(gtx layout.Context) {
	if t.background == nil {
		return
	}
	size := gtx.Constraints.Max
	t.want = size
	if size.X > 0 && size.Y > 0 && size != t.size && t.rendering == nil && !t.loading {
		t.render(size)
	}
	if t.image != nil {
		widget.Image{Src: t.images.Op(t.image), Fit: widget.Cover, Position: layout.Center}.Layout(gtx)
	}
}

func (t *chatThemeController) render(size image.Point) {
	ch := make(chan renderResult, 1)
	t.rendering = ch
	b, generation := t.background, t.generation
	go func() {
		defer crash.Recover("wallpaper", func(*crash.Panic) { ch <- renderResult{generation: generation, size: size}; t.invalidate() })
		ch <- renderResult{generation: generation, image: b.Render(size), size: size}
		t.invalidate()
	}()
}

// Bubble fills a bubble in the theme's colors, the outgoing ones in their
// gradient, which the theme may animate.
func (t *chatThemeController) Bubble(gtx layout.Context, outgoing, animate bool, shape bubbleShape) {
	if t.style == nil {
		return
	}
	size := gtx.Constraints.Min
	if !outgoing {
		paint.FillShape(gtx.Ops, token.NewMatColorFromHexRGBA(t.style.Incoming).AsNRGBA(), shape.rrect(size).Op(gtx.Ops))
		return
	}
	colors := t.style.Outgoing
	if len(colors) == 0 {
		return
	}
	if len(colors) == 1 {
		paint.FillShape(gtx.Ops, chattheme.RGB(colors[0]), shape.rrect(size).Op(gtx.Ops))
		return
	}
	phase := int64(0)
	if t.style.Animated && animate && wdk.AnimationAllowed(gtx, wdk.AnimationMessageContent) && len(colors) > 2 {
		phase = gtx.Now.UnixMilli() / 100
		gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(100 * time.Millisecond)})
	}
	if t.bubble == nil || t.phase != phase {
		t.phase = phase
		t.bubble = chattheme.Gradient(colors, 48, 64, 0, float64(phase)/20)
	}
	defer shape.rrect(size).Push(gtx.Ops).Pop()
	gtx.Constraints = layout.Exact(size)
	widget.Image{Src: t.images.Op(t.bubble), Fit: widget.Fill}.Layout(gtx)
}

// themed returns gtx with its theme's scheme changed by edit, making the
// values once for each map of values of the frame.
func (t *chatThemeController) themed(gtx layout.Context, kind int, edit func(*token.Scheme)) layout.Context {
	if !gtx.Now.Equal(t.contextsAt) {
		// The values of the last frame are no longer read.
		t.used, t.contextsAt = 0, gtx.Now
	}
	key := contextKey{reflect.ValueOf(gtx.Values).UnsafePointer(), kind}
	for _, c := range t.contexts[:t.used] {
		if c.key == key {
			gtx.Values = c.values
			return gtx
		}
	}
	if t.used == len(t.contexts) {
		t.contexts = append(t.contexts, &themedValues{values: make(map[string]any, len(gtx.Values))})
	}
	c := t.contexts[t.used]
	t.used++
	c.key = key
	c.theme = *wdk.GetMaterialTheme(gtx)
	c.scheme = *c.theme.Scheme
	c.theme.Scheme = &c.scheme
	edit(&c.scheme)
	clear(c.values)
	for k, v := range gtx.Values {
		c.values[k] = v
	}
	c.values[wdk.ThemeNamespace] = &c.theme
	gtx.Values = c.values
	return gtx
}

// historyContext is gtx for what lies on the wallpaper: dates, service
// messages and the times of stickers, on plates of the wallpaper's hue
// that read on it.
func (t *chatThemeController) historyContext(gtx layout.Context) layout.Context {
	if t.background == nil {
		return gtx
	}
	dark := t.dark
	if t.style != nil {
		dark = t.style.Dark
	}
	plate := serviceColor(t.background.Average(), dark)
	return t.themed(gtx, historyValues, func(sc *token.Scheme) {
		sc.SecondaryContainer.Color = plate
		sc.SecondaryContainer.OnColor = token.NewMatColorFromHexRGB(0xffffff)
		sc.InverseSurface.Color = plate.SetOpacity(1)
		sc.InverseSurface.OnColor = token.NewMatColorFromHexRGB(0xffffff)
	})
}

// plainPage is gtx for a history of plain messages, which lie on the page
// itself (history_plain.go): the page has the color of the bubbles they
// would have, and dates, service messages and buttons are on plates a shade
// off it, as Telegram Desktop's AdjustPaletteForPage makes them.
func (t *chatThemeController) plainPage(gtx layout.Context) layout.Context {
	return t.themed(gtx, pageValues, func(sc *token.Scheme) {
		if s := t.style; s != nil {
			// Its color may let what is behind through: the window's is.
			in := token.NewMatColorFromHexRGBA(s.Incoming)
			sc.Surface.Color = token.LerpColor(sc.Surface.Color, in.SetOpacity(1), float32(s.Incoming&0xff)/255)
			sc.Surface.OnColor = token.NewMatColorFromHexRGBA(s.Text)
		}
		shade := float32(.07)
		if token.IsDarkColorSet(sc.Surface) {
			shade = .10
		}
		sc.SecondaryContainer.Color = token.LerpColor(sc.Surface.Color, sc.Surface.OnColor, shade)
		sc.SecondaryContainer.OnColor = sc.Surface.OnColor
	})
}

// serviceColor is the plate of what lies on a wallpaper of average color:
// its hue, dark enough for white text, as Telegram's service messages.
func serviceColor(average uint32, dark bool) token.MatColor {
	c := chattheme.RGB(average)
	r, g, b := float64(c.R)/255, float64(c.G)/255, float64(c.B)/255
	hi, lo := math.Max(r, math.Max(g, b)), math.Min(r, math.Min(g, b))
	l := (hi + lo) / 2
	s := 0.
	if hi != lo {
		s = (hi - lo) / (1 - math.Abs(2*l-1))
	}
	h := 0.
	switch {
	case hi == lo:
	case hi == r:
		h = math.Mod((g-b)/(hi-lo)+6, 6)
	case hi == g:
		h = (b-r)/(hi-lo) + 2
	default:
		h = (r-g)/(hi-lo) + 4
	}
	light, alpha := .3, .55
	if dark {
		light, alpha = .18, .8
	}
	s = math.Min(s, .6)
	ch := (1 - math.Abs(2*light-1)) * s
	x := ch * (1 - math.Abs(math.Mod(h, 2)-1))
	m := light - ch/2
	var rr, gg, bb float64
	switch int(h) {
	case 0:
		rr, gg = ch, x
	case 1:
		rr, gg = x, ch
	case 2:
		gg, bb = ch, x
	case 3:
		gg, bb = x, ch
	case 4:
		rr, bb = x, ch
	default:
		rr, bb = ch, x
	}
	v := uint32((rr+m)*255+.5)<<24 | uint32((gg+m)*255+.5)<<16 | uint32((bb+m)*255+.5)<<8 | uint32(alpha*255+.5)
	return token.NewMatColorFromHexRGBA(v)
}

// incoming is the color of the theme's incoming bubbles; false for the
// application's colors.
func (t *chatThemeController) incoming() (token.MatColor, bool) {
	if t.style == nil {
		return token.MatColor{}, false
	}
	return token.NewMatColorFromHexRGBA(t.style.Incoming), true
}

// messageContext is gtx for a message's bubble: its text, time and links
// in the theme's colors.
func (t *chatThemeController) messageContext(gtx layout.Context, outgoing bool) layout.Context {
	s := t.style
	if s == nil {
		return gtx
	}
	kind := incomingValues
	if outgoing {
		kind = outgoingValues
	}
	return t.themed(gtx, kind, func(sc *token.Scheme) {
		fg, accent, date := s.Text, s.Accent, s.InDate
		if outgoing {
			fg, accent, date = s.OutText, s.OutAccent, s.OutDate
		}
		sc.Surface.OnColor = token.NewMatColorFromHexRGBA(fg)
		sc.SurfaceVariant.OnColor = sc.Surface.OnColor.SetOpacity(.65)
		if date != 0 {
			sc.SurfaceVariant.OnColor = token.NewMatColorFromHexRGBA(date)
		}
		sc.Primary.Color = token.NewMatColorFromHexRGB(accent & 0xffffff)
	})
}

// DiscardPreview goes back from a theme previewed to the chat's own.
func (t *chatThemeController) DiscardPreview() {
	if t.selected != nil && !t.saving {
		t.selected = nil
		t.reload()
	}
}

// newProblem returns the problem that came since it was last asked, for
// the page that shows the themes to tell in its toast; nil if none.
func (t *chatThemeController) newProblem() error {
	if p := t.page.problem; p != nil && p != t.told {
		t.told = p
		return p
	}
	if t.problem == t.told {
		return nil
	}
	t.told = t.problem
	return t.problem
}

// Backdrop draws the wallpaper as the history has it, for a view of the
// chat of another size, which renders nothing: a dialog over the history
// would make the two sizes render in turn.
func (t *chatThemeController) Backdrop(gtx layout.Context) {
	if t.image != nil {
		widget.Image{Src: t.images.Op(t.image), Fit: widget.Cover, Position: layout.Center}.Layout(gtx)
	}
}
