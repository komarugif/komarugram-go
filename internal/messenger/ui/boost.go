// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"errors"
	"fmt"
	"image"
	"io"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"gio-mw/token"
	"gio-mw/wdk"
	"gio-mw/widget/scroll"

	"gioui.org/io/clipboard"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/paint"
	"gioui.org/text"
	"gioui.org/unit"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

const (
	boostWidth   = 440
	boostHeight  = 640
	boostTimeout = 35 * time.Second
)

// boostDialog boosts a channel or a group, as Telegram Desktop's BoostBox: how
// far its next level is, what the levels let it do, and the button that gives
// it a boost of the account's. Questions of it are asked over it (boostAsk).
type boostDialog struct {
	store      model.BoostStore
	avatar     avatarLayout
	invalidate func()
	// subscribe opens the page about Telegram Premium, and page that of the
	// chat's boosts, for its admins.
	subscribe func(layout.Context)
	page      func(model.Chat)

	modal  modal
	list   scroll.List
	chat   model.Chat
	stop   context.CancelFunc
	ctx    context.Context
	loaded bool
	// need is what the chat lacks a level for: the dialog asks for boosts then,
	// and gives none. lift is how many boosts more let the account write, 0 for a
	// dialog not about that; had are those it had given before.
	need *boostNeed
	lift int
	had  int
	// counted: had is known, and what is given since counts.
	counted  bool
	status   model.BoostStatus
	features *model.BoostFeatures
	err      error
	// results brings what the request that is going on came to, to be done in
	// a frame. giving: it gives a boost, and the dialog waits for it.
	results            chan func(localization.Catalog)
	giving             bool
	gauge              boostGauge
	loader             loadingIndicator
	close, give, retry surface
	link, stats        surface
	ask                boostAsk
	layingOut          bool
}

// boostDialogs are the dialogs about boosts, over the window: the one that
// boosts a chat, and the page of its admins.
type boostDialogs struct {
	store model.BoostStore
	boost boostDialog
	page  boostsPage
}

func newBoostDialogs(boosts model.BoostStore, chats model.Store, draw avatarLayout, invalidate func()) *boostDialogs {
	d := &boostDialogs{
		store: boosts,
		boost: boostDialog{store: boosts, avatar: draw, invalidate: invalidate},
		page:  boostsPage{store: boosts, chats: chats, avatar: draw, invalidate: invalidate},
	}
	d.boost.page = d.page.open
	return d
}

func (d *boostDialogs) shown() bool { return d != nil && (d.boost.shown() || d.page.shown()) }

// offered tells whether chat may be boosted, available whether the account may
// see who does.
func (d *boostDialogs) offered(chat int64) bool   { return d.store.BoostOffered(chat) }
func (d *boostDialogs) available(chat int64) bool { return d.store.BoostsAvailable(chat) }
func (d *boostDialogs) give(chat model.Chat)      { d.boost.open(d.target(chat)) }

// target is the chat that chat's boosts are of: a topic's are its group's.
func (d *boostDialogs) target(chat model.Chat) model.Chat {
	if t := d.store.BoostTarget(chat.ID); t.ID != 0 && t.ID != chat.ID {
		return t
	}
	return chat
}

// lift boosts chat for the account to write there, which takes boosts more.
func (d *boostDialogs) lift(chat model.Chat, boosts int) {
	d.give(chat)
	d.boost.lift = boosts
}

// ask tells an admin of chat that it lacks the level need is for, with the
// link to ask for boosts by.
func (d *boostDialogs) ask(chat model.Chat, need boostNeed) {
	d.boost.open(chat)
	d.boost.need = &need
}

func (d *boostDialogs) layout(gtx layout.Context, l localization.Catalog) {
	if d == nil {
		return
	}
	d.page.layout(gtx, l)
	d.boost.layout(gtx, l)
}

func (d *boostDialogs) dismiss() {
	d.boost.dismiss()
	d.page.dismiss()
}

func (d *boostDialogs) recoverFrame() bool {
	return d != nil && (d.boost.recoverFrame() || d.page.recoverFrame())
}

func (d *boostDialog) shown() bool { return d != nil && d.modal.Shown() }

func (d *boostDialog) open(chat model.Chat) {
	if d.shown() {
		if d.giving {
			return
		}
		d.dismiss()
	}
	d.chat = chat
	d.list = scroll.List{List: layout.List{Axis: layout.Vertical}}
	d.ctx, d.stop = context.WithCancel(context.Background())
	d.modal.Open()
	d.load()
}

func (d *boostDialog) dismiss() {
	if d.stop != nil {
		d.stop()
	}
	*d = boostDialog{store: d.store, avatar: d.avatar, invalidate: d.invalidate, subscribe: d.subscribe, page: d.page}
}

func (d *boostDialog) recoverFrame() bool {
	if d == nil || !d.layingOut {
		return false
	}
	d.dismiss()
	return true
}

// run does work off the frame, and what it returns in the next one.
func (d *boostDialog) run(ctx context.Context, work func(context.Context) func(localization.Catalog)) {
	results := make(chan func(localization.Catalog), 1)
	d.results = results
	invalidate := d.invalidate
	go func() {
		defer invalidate()
		defer crash.Recover("boost", func(e *crash.Panic) {
			results <- func(l localization.Catalog) { d.fail(e, l) }
		})
		ctx, cancel := context.WithTimeout(ctx, boostTimeout)
		defer cancel()
		results <- work(ctx)
	}()
}

// fail tells of an error: in place of what did not load, over what did.
func (d *boostDialog) fail(err error, l localization.Catalog) {
	if !d.loaded {
		d.err = err
		return
	}
	d.modal.Toast(boostErrorText(l, err))
}

func boostErrorText(l localization.Catalog, err error) string {
	var wait model.StatsWait
	switch {
	case errors.As(err, &wait):
		return l.Format("stats.wait", map[string]string{"time": waitText(wait.Delay, l)})
	case errors.Is(err, model.ErrChatInaccessible):
		return l.T("boost.denied")
	}
	return l.Format("boost.failed", map[string]string{"error": mediaErrorText(err)})
}

func (d *boostDialog) load() {
	d.err = nil
	store, chat := d.store, d.chat.ID
	d.run(d.ctx, func(ctx context.Context) func(localization.Catalog) {
		var features model.BoostFeatures
		var missing error
		var wait sync.WaitGroup
		wait.Go(func() {
			defer crash.Recover("boost features", func(e *crash.Panic) { missing = e })
			features, missing = store.BoostFeatures(ctx, chat)
		})
		status, err := store.BoostStatus(ctx, chat)
		wait.Wait()
		return func(l localization.Catalog) {
			if err != nil {
				d.fail(err, l)
				return
			}
			if !d.loaded && !d.counted {
				d.had, d.counted = status.Mine, true
			}
			d.loaded, d.status = true, status
			// Without them the dialog still boosts.
			if missing == nil {
				d.features = &features
			}
		}
	})
}

// canGive tells whether the button gives a boost: there is a level to reach,
// and a chat takes several of an account's only where gifting Premium earns
// more.
func (d *boostDialog) canGive() bool {
	return !d.status.Top() && (d.status.Mine == 0 || d.status.PerGift > 0)
}

// lifting is how many boosts more let the account write.
func (d *boostDialog) lifting() int { return max(0, d.lift-max(0, d.status.Mine-d.had)) }

// begin looks for a boost to give: a free one goes at once, one of another
// chat after a question.
func (d *boostDialog) begin() {
	store, chat := d.store, d.chat.ID
	d.run(d.ctx, func(ctx context.Context) func(localization.Catalog) {
		mine, err := store.MyBoosts(ctx, chat)
		return func(l localization.Catalog) {
			if err != nil {
				d.fail(err, l)
				return
			}
			d.choose(mine, l)
		}
	})
}

func (d *boostDialog) choose(mine model.MyBoosts, l localization.Catalog) {
	now := time.Now()
	name := map[string]string{"channel": l.ChatTitle(d.chat)}
	perGift := d.status.PerGift
	switch other := mine.Other; {
	case len(mine.Free) > 0:
		d.apply(mine.Free[:1], nil)
	case len(other) == 1 && other[0].Wait(now) > 0:
		d.ask.tell(l.T("boost.flood_title"), l.Format(boostKey("boost.flood", other[0].Chat.Kind), map[string]string{"left": "**" + boostWait(other[0].Wait(now), l) + "**"}))
	case len(other) == 1:
		d.ask.replace(other[0], l.Format("boost.instead", map[string]string{"channel": "**" + l.ChatTitle(other[0].Chat) + "**", "other": "**" + l.ChatTitle(d.chat) + "**"}))
	case len(other) > 1:
		d.ask.reassign(other, now)
	case len(mine.Here) > 0 && perGift > 0:
		d.ask.tell(l.T("boost.more"), l.Count("boost.more_again", perGift, name))
	case len(mine.Here) > 0:
		d.ask.tell(l.T("boost.already_title"), l.T(boostKey("boost.already", d.chat.Kind)))
	case !mine.Premium:
		d.ask.premium(l.T("boost.premium_title"), l.T(boostKey("boost.premium", d.chat.Kind)))
	case perGift > 0:
		d.ask.tell(l.T("boost.more"), l.Count("boost.more_text", perGift, name))
	default:
		d.ask.tell(l.T("boost.gifted_title"), l.T(boostKey("boost.gifted", d.chat.Kind)))
	}
}

// boostKey is the key of a text a group has of its own.
func boostKey(key string, kind model.ChatKind) string {
	if kind == model.KindGroup {
		return key + "_group"
	}
	return key
}

// boostWait is how long a boost cannot be given yet, the longest unit alone.
func boostWait(d time.Duration, l localization.Catalog) string {
	if days := int(d / (24 * time.Hour)); days > 1 {
		return l.Count("duration.days", days, nil)
	}
	return waitText(d, l)
}

// apply gives the boosts of slots, taken from the chats of from.
func (d *boostDialog) apply(slots []int, from []model.BoostSlot) {
	store, chat := d.store, d.chat.ID
	d.giving = true
	// The boost may be given though the answer is lost: the chat is asked
	// about again either way, and the dialog does not end it by closing.
	d.run(context.Background(), func(ctx context.Context) func(localization.Catalog) {
		err := store.ApplyBoosts(ctx, chat, slots)
		after, cancel := context.WithTimeout(context.WithoutCancel(ctx), boostTimeout)
		defer cancel()
		status, unread := store.BoostStatus(after, chat)
		return func(l localization.Catalog) {
			if unread == nil {
				d.status = status
				d.list.Position = layout.Position{}
			}
			switch {
			case err != nil:
				d.fail(err, l)
			case unread != nil:
				d.loaded, d.err = false, unread
			case d.lift > 0 && d.lifting() == 0:
				// The account may write now: its message field is back.
				d.modal.Close()
			case len(from) > 0:
				d.modal.Toast(reassignedText(from, l))
			}
		}
	})
}

// reassignedText tells how many boosts went, and from how many chats.
func reassignedText(from []model.BoostSlot, l localization.Catalog) string {
	seen := map[int64]bool{}
	groups := 0
	for _, s := range from {
		if !seen[s.Chat.ID] && s.Chat.Kind == model.KindGroup {
			groups++
		}
		seen[s.Chat.ID] = true
	}
	key := "boost.from_mixed"
	switch groups {
	case 0:
		key = "boost.from_channels"
	case len(seen):
		key = "boost.from_groups"
	}
	return l.Count("boost.reassigned", len(from), map[string]string{"channels": l.Count(key, len(seen), nil)})
}

func (d *boostDialog) update(gtx layout.Context, l localization.Catalog) {
	select {
	case done := <-d.results:
		d.results, d.giving = nil, false
		if !d.modal.closing {
			done(l)
		}
	default:
	}
	switch answer := d.ask.update(gtx); {
	case !answer.yes || d.modal.closing:
	case answer.premium:
		d.modal.Close()
		if d.subscribe != nil {
			d.subscribe(gtx)
		}
	case len(answer.from) > 0 && d.results == nil:
		var slots []int
		for _, s := range answer.from {
			slots = append(slots, s.ID)
		}
		d.apply(slots, answer.from)
	}
	if d.modal.closing || d.ask.modal.Shown() {
		return
	}
	if d.close.Clicked(gtx) && !d.giving {
		d.modal.Close()
	}
	if d.retry.Clicked(gtx) && d.err != nil && d.results == nil {
		d.load()
	}
	if d.need != nil && d.loaded {
		link, button := d.link.Clicked(gtx), d.give.Clicked(gtx)
		if link || button {
			gtx.Execute(clipboard.WriteCmd{Type: "application/text", Data: io.NopCloser(strings.NewReader(d.status.Link))})
			d.modal.Toast(l.T("info.link_copied"))
		}
		if d.stats.Clicked(gtx) && d.page != nil {
			d.page(d.chat)
			d.modal.Close()
		}
		return
	}
	if d.give.Clicked(gtx) && d.loaded && d.results == nil {
		if d.canGive() {
			d.begin()
		} else {
			d.modal.Close()
		}
	}
}

func (d *boostDialog) layout(gtx layout.Context, l localization.Catalog) {
	if !d.shown() {
		return
	}
	d.layingOut = true
	d.update(gtx, l)
	under := gtx
	if d.ask.modal.Shown() {
		under = gtx.Disabled()
	}
	d.modal.confirms(&d.give.click, &d.retry.click)
	shown := d.modal.Layout(under, d.giving, func(gtx layout.Context) layout.Dimensions {
		size := image.Pt(min(gtx.Constraints.Max.X, gtx.Dp(boostWidth)), min(gtx.Constraints.Max.Y, gtx.Dp(boostHeight)))
		gtx.Constraints = layout.Constraints{Min: image.Pt(size.X, 0), Max: size}
		return d.modal.Card(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return giftSendHead(gtx, l.ChatTitle(d.chat), &d.close, l)
				}),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints.Min.Y = 0
					return d.body(gtx, l)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions { return d.button(gtx, l) }))
		}, 0)
	})
	d.ask.layout(gtx, l, d.chat, d.avatar)
	if !shown {
		d.dismiss()
	}
	d.layingOut = false
}

func (d *boostDialog) button(gtx layout.Context, l localization.Catalog) layout.Dimensions {
	if !d.loaded {
		return layout.Dimensions{}
	}
	return layout.Inset{Left: giftSendPadding, Right: giftSendPadding, Top: 8, Bottom: giftSendPadding}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		if d.results != nil {
			return boostLoading(gtx, &d.loader, l, 40)
		}
		text := l.T("boost.done")
		switch {
		case d.need != nil:
			text = l.T("info.copy_link")
		case !d.canGive():
		case d.status.Mine > 0:
			text = l.T("boost.again")
		default:
			text = l.T(boostKey("boost.give", d.chat.Kind))
		}
		return filledButton(gtx, &d.give, text)
	})
}

// boostLoading draws a loading indicator in the middle of a line height high.
func boostLoading(gtx layout.Context, loader *loadingIndicator, l localization.Catalog, height unit.Dp) layout.Dimensions {
	gtx.Constraints = layout.Exact(image.Pt(gtx.Constraints.Max.X, min(gtx.Constraints.Max.Y, gtx.Dp(height))))
	return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Min = image.Point{}
		return loader.sized(gtx, l, 32)
	})
}

// boostRetry draws an error with a button that tries again.
func boostRetry(gtx layout.Context, l localization.Catalog, err error, retry *surface) layout.Dimensions {
	return layout.UniformInset(24).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		return layout.Flex{Axis: layout.Vertical, Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return centeredLabel(gtx, boostErrorText(l, err), token.TypestyleBodyMedium, scheme(gtx).SurfaceVariant.OnColor, 0)
			}),
			vspace(8), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Min = image.Point{}
				return textButton(gtx, retry, l.T("history.retry"))
			}))
	})
}

func (d *boostDialog) body(gtx layout.Context, l localization.Catalog) layout.Dimensions {
	if d.err != nil {
		return boostRetry(gtx, l, d.err, &d.retry)
	}
	if !d.loaded {
		return boostLoading(gtx, &d.loader, l, 200)
	}
	var levels []int
	next := d.status.Level
	if !d.status.Top() {
		next++
	}
	if d.features != nil {
		levels = d.features.Levels(next)
	}
	return d.list.Layout(gtx, 1+len(levels), func(gtx layout.Context, i int) layout.Dimensions {
		return layout.Inset{Left: giftSendPadding, Right: giftSendPadding, Bottom: 12}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			if i == 0 {
				return d.head(gtx, l)
			}
			return d.level(gtx, l, levels[i-1], levels[i-1] == next)
		})
	})
}

// title and about are Telegram Desktop's of BoostBox.
func (d *boostDialog) title(l localization.Catalog) string {
	switch {
	case d.need != nil:
		if d.chat.Kind == model.KindGroup {
			switch d.need.kind {
			case needColor:
				return l.T("manage.profileColor")
			case needWallpaper:
				return l.T("manage_group.wallpaper")
			case needEmojiPack:
				return l.T("manage_group.emojiSet")
			}
		}
		return l.T("boost.need." + d.need.key())
	case d.status.Mine > 0:
		return l.Format("boost.you", map[string]string{"channel": l.ChatTitle(d.chat)})
	case d.status.Top():
		return l.T("boost.top")
	case d.status.Level > 0:
		return l.T(boostKey("boost.help", d.chat.Kind))
	}
	return l.T(boostKey("boost.first", d.chat.Kind))
}

func (d *boostDialog) about(l localization.Catalog) string {
	s := d.status
	switch n := d.lifting(); {
	case d.need != nil:
		if d.chat.Kind == model.KindGroup {
			return levelText(l, d.need.level) + "\n\n" + l.T("boost.link_about_group")
		}
		return d.need.text(l) + "\n\n" + l.T("boost.need.ask")
	case n > 1:
		return l.Count("boost.lift_many", n, nil)
	case n == 1:
		return l.T("boost.lift")
	}
	if left := s.Left(); left > 0 || s.Mine == 0 && !s.Top() {
		return l.Count("boost.needs", left, map[string]string{"channel": "**" + l.ChatTitle(d.chat) + "**"})
	}
	if s.Level == 0 {
		return l.T(boostKey("boost.reached_first", d.chat.Kind))
	}
	return l.Count(boostKey("boost.reached", d.chat.Kind), s.Level, map[string]string{"post": l.Count("boost.post_stories", s.Level, nil)})
}

func (d *boostDialog) head(gtx layout.Context, l localization.Catalog) layout.Dimensions {
	sc := scheme(gtx)
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		vspace(8),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return d.gauge.layout(gtx, l, d.status.BoostCounters, d.modal.Entered())
		}),
		vspace(20),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			title := d.title(l)
			if d.status.Mine > 1 && d.need == nil {
				title += " ×" + strconv.Itoa(d.status.Mine)
			}
			return centeredLabel(gtx, title, token.TypestyleTitleLarge, sc.Surface.OnColor, 0)
		}),
		vspace(8),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return boostText(gtx, d.about(l))
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if d.need == nil {
				return layout.Dimensions{}
			}
			return layout.Inset{Top: 14}.Layout(gtx, func(gtx layout.Context) layout.Dimensions { return d.asking(gtx, l) })
		}))
}

// asking is the link that asks for boosts, and the way to the page about them.
func (d *boostDialog) asking(gtx layout.Context, l localization.Catalog) layout.Dimensions {
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions { return boostLink(gtx, &d.link, d.status.Link) }),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if d.page == nil {
				return layout.Dimensions{}
			}
			return navigationButtonColor(gtx, &d.stats, iconStatistics, l.T("boost.title"), scheme(gtx).Primary.Color)
		}))
}

// boostLink draws a link in a field of its own, which a click copies.
func boostLink(gtx layout.Context, s *surface, url string) layout.Dimensions {
	sc := scheme(gtx)
	link := strings.TrimPrefix(url, "https://")
	size := image.Pt(gtx.Constraints.Max.X, gtx.Dp(44))
	style := surfaceStyle{radius: gtx.Dp(10), background: sc.SurfaceContainerHigh, content: sc.Surface.OnColor, button: link}
	return s.Layout(gtx, size, style, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints = layout.Exact(size)
		return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints = layout.Constraints{Max: image.Pt(size.X-gtx.Dp(24), size.Y)}
			return label(gtx, link, token.TypestyleBodyMedium, sc.Surface.OnColor, 1)
		})
	})
}

// boostNeed is what a channel lacks a level for.
type boostNeed struct {
	kind  boostNeedKind
	level int
}

type boostNeedKind uint8

const (
	needColor boostNeedKind = iota
	needIcon
	needStatus
	needWallpaper
	needReactions
	needTranslation
	needEmojiPack
)

func (n boostNeed) key() string {
	return [...]string{"color", "icon", "status", "wallpaper", "reactions", "translation", "emojiPack"}[n.kind]
}

func (n boostNeed) text(l localization.Catalog) string {
	return l.Count("boost.need."+n.key()+"_level", n.level, map[string]string{"same_count": strconv.Itoa(n.level)})
}

// boostText draws a text of the catalog in the middle, its bold parts bold.
func boostText(gtx layout.Context, s string) layout.Dimensions {
	gtx.Constraints.Min.X = gtx.Constraints.Max.X
	return richLabel{runs: markedRuns(s), style: token.TypestyleBodyMedium, color: scheme(gtx).Surface.OnColor, align: text.Middle}.Layout(gtx)
}

// level draws what a level lets the chat do, under its name.
func (d *boostDialog) level(gtx layout.Context, l localization.Catalog, level int, next bool) layout.Dimensions {
	key := "boost.level"
	if next {
		key = "boost.unlocks"
	}
	rows := []layout.FlexChild{vspace(4), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
		return boostLevelHead(gtx, l.Count(key, level, nil))
	}), vspace(4)}
	for _, perk := range d.features.At(level) {
		rows = append(rows, layout.Rigid(func(gtx layout.Context) layout.Dimensions { return boostPerkRow(gtx, l, d.features.Group, perk) }))
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...)
}

// boostLevelHead draws the name of a level in a pill, between two lines.
func boostLevelHead(gtx layout.Context, name string) layout.Dimensions {
	sc := scheme(gtx)
	line := layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
		size := image.Pt(gtx.Constraints.Max.X, max(1, gtx.Dp(1)))
		fillRect(gtx, sc.OutlineVariant, size)
		return layout.Dimensions{Size: size}
	})
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx, line,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Left: 10, Right: 10}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return boostPill(gtx, nil, name, sc.PrimaryContainer)
			})
		}), line)
}

// boostPill draws words on a round background, after an icon if there is one.
func boostPill(gtx layout.Context, icon wdk.IconWidget, words string, colors token.MatColorSet) layout.Dimensions {
	text := measureLabel(gtx, words, token.TypestyleLabelLarge)
	pad, side := gtx.Dp(10), 0
	if icon != nil {
		pad, side = gtx.Dp(8), gtx.Dp(16)
	}
	size := image.Pt(2*pad+side+text.X, text.Y+gtx.Dp(6))
	fillRounded(gtx, colors.Color, size, size.Y/2)
	if icon != nil {
		offset(gtx, image.Pt(pad-gtx.Dp(2), (size.Y-side)/2), func(gtx layout.Context) layout.Dimensions {
			return exact(gtx, image.Pt(side, side), func(gtx layout.Context) layout.Dimensions { return icon(gtx, colors.OnColor) })
		})
	}
	offset(gtx, image.Pt(pad+side, (size.Y-text.Y)/2), func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Min = image.Point{}
		return label(gtx, words, token.TypestyleLabelLarge, colors.OnColor, 1)
	})
	return layout.Dimensions{Size: size}
}

// boostPerks are the texts of what a level gives and their icons.
var boostPerks = map[model.BoostPerkKind]struct {
	key  string
	icon *wdk.IconWidget
	// group: a group's text is another.
	group bool
}{
	model.BoostNoAds:           {"boost.perk.no_ads", &iconBlock, false},
	model.BoostCustomWallpaper: {"boost.perk.custom_wallpaper", &iconWallpaper, true},
	model.BoostWallpapers:      {"boost.perk.wallpapers", &iconWallpaper, true},
	model.BoostEmojiStatus:     {"boost.perk.emoji_status", &iconEditStar, false},
	model.BoostProfileIcon:     {"boost.perk.profile_icon", &iconEditSticker, true},
	model.BoostProfileColors:   {"boost.perk.profile_colors", &iconPalette, true},
	model.BoostLinkIcon:        {"boost.perk.link_icon", &iconLink, false},
	model.BoostLinkStyles:      {"boost.perk.link_styles", &iconQuote, false},
	model.BoostNameColors:      {"boost.perk.name_colors", &iconEditBrush, false},
	model.BoostReactions:       {"boost.perk.reactions", &iconReacted, false},
	model.BoostStories:         {"boost.perk.stories", &iconHistory, false},
	model.BoostTranslation:     {"boost.perk.translation", &iconTranslate, false},
	model.BoostTranscription:   {"boost.perk.transcription", &iconMic, false},
	model.BoostEmojiPack:       {"boost.perk.emoji_pack", &iconEmojiPeople, false},
}

func boostPerkText(l localization.Catalog, group bool, perk model.BoostPerk) string {
	p := boostPerks[perk.Kind]
	key := p.key
	if group && p.group {
		key += "_group"
	}
	if perk.Count > 0 {
		return l.Count(key, perk.Count, nil)
	}
	return l.T(key)
}

func boostPerkRow(gtx layout.Context, l localization.Catalog, group bool, perk model.BoostPerk) layout.Dimensions {
	sc := scheme(gtx)
	return layout.Inset{Top: 6, Bottom: 6, Left: 8, Right: 8}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return exact(gtx, image.Pt(gtx.Dp(24), gtx.Dp(24)), func(gtx layout.Context) layout.Dimensions {
					return (*boostPerks[perk.Kind].icon)(gtx, sc.Primary.Color)
				})
			}),
			layout.Rigid(layout.Spacer{Width: 16}.Layout),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				return richLabel{runs: markedRuns(boostPerkText(l, group, perk)), style: token.TypestyleBodyMedium, color: sc.Surface.OnColor}.Layout(gtx)
			}))
	})
}

// boostAsk is a dialog over the one that boosts: why it cannot, which boost to
// take from another chat, or whether to subscribe to Premium.
type boostAsk struct {
	modal       modal
	title, text string
	// kind is what an agreement does.
	kind  boostAskKind
	slots []boostSlotRow
	list  scroll.List

	cancel, confirm surface
}

type boostAskKind uint8

const (
	// askTell only tells.
	askTell boostAskKind = iota
	askPremium
	askReplace
	askReassign
)

type boostSlotRow struct {
	model.BoostSlot
	row    *chatPickerRow
	picked bool
}

// boostAnswer is what was agreed to: Premium, or the boosts to take.
type boostAnswer struct {
	yes, premium bool
	from         []model.BoostSlot
}

func (a *boostAsk) show(kind boostAskKind, title, text string, slots ...boostSlotRow) {
	*a = boostAsk{kind: kind, title: title, text: text, slots: slots, list: scroll.List{List: layout.List{Axis: layout.Vertical}}}
	a.modal.Open()
}

func (a *boostAsk) tell(title, text string)    { a.show(askTell, title, text) }
func (a *boostAsk) premium(title, text string) { a.show(askPremium, title, text) }
func (a *boostAsk) replace(slot model.BoostSlot, text string) {
	a.show(askReplace, "", text, boostSlotRow{BoostSlot: slot, picked: true})
}
func (a *boostAsk) reassign(slots []model.BoostSlot, now time.Time) {
	slots = slices.Clone(slots)
	model.SortBoostSlots(slots, now)
	var rows []boostSlotRow
	for _, s := range slots {
		rows = append(rows, boostSlotRow{BoostSlot: s, row: new(chatPickerRow)})
	}
	a.show(askReassign, "", "", rows...)
}

func (a *boostAsk) picked() []model.BoostSlot {
	var out []model.BoostSlot
	for _, s := range a.slots {
		if s.picked {
			out = append(out, s.BoostSlot)
		}
	}
	return out
}

func (a *boostAsk) update(gtx layout.Context) (answer boostAnswer) {
	if !a.modal.Shown() || a.modal.closing {
		return answer
	}
	if a.cancel.Clicked(gtx) {
		a.modal.Close()
		return answer
	}
	for i := range a.slots {
		if s := &a.slots[i]; s.row != nil && s.row.Clicked(gtx) {
			s.picked = !s.picked
		}
	}
	if !a.confirm.Clicked(gtx) {
		return answer
	}
	from := a.picked()
	if a.kind == askReassign && len(from) == 0 {
		return answer
	}
	a.modal.Close()
	return boostAnswer{yes: a.kind != askTell, premium: a.kind == askPremium, from: from}
}

func (a *boostAsk) layout(gtx layout.Context, l localization.Catalog, chat model.Chat, draw avatarLayout) {
	if !a.modal.Shown() {
		return
	}
	sc := scheme(gtx)
	title, words, confirm := a.title, a.text, l.T("boost.done")
	switch a.kind {
	case askPremium:
		confirm = l.T("boost.premium_yes")
	case askReplace:
		confirm = l.T("boost.replace")
	case askReassign:
		title = l.T("boost.reassign_title")
		words = l.Format("boost.reassign_text", map[string]string{"channel": "**" + l.ChatTitle(chat) + "**"})
		confirm = l.T("boost.reassign")
	}
	a.modal.confirms(&a.confirm.click)
	a.modal.Layout(gtx, false, func(gtx layout.Context) layout.Dimensions {
		size := image.Pt(min(gtx.Constraints.Max.X, gtx.Dp(400)), min(gtx.Constraints.Max.Y, gtx.Dp(560)))
		gtx.Constraints = layout.Constraints{Min: image.Pt(size.X, 0), Max: size}
		return a.modal.Card(gtx, func(gtx layout.Context) layout.Dimensions {
			rows := []layout.FlexChild{}
			if title != "" {
				rows = append(rows, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return centeredLabel(gtx, title, token.TypestyleTitleMedium, sc.Surface.OnColor, 0)
				}), vspace(12))
			}
			if len(a.slots) > 0 {
				rows = append(rows, layout.Rigid(func(gtx layout.Context) layout.Dimensions { return boostTransfer(gtx, l, a.picked(), chat, draw) }), vspace(12))
			}
			rows = append(rows, layout.Rigid(func(gtx layout.Context) layout.Dimensions { return boostText(gtx, words) }))
			if a.kind == askReassign {
				rows = append(rows, vspace(8), layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints.Min.Y = 0
					return a.list.Layout(gtx, len(a.slots), func(gtx layout.Context, i int) layout.Dimensions { return a.slot(gtx, l, &a.slots[i], draw) })
				}))
			}
			rows = append(rows, vspace(16), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				buttons := []layout.FlexChild{}
				if a.kind != askTell {
					buttons = append(buttons, layout.Rigid(func(gtx layout.Context) layout.Dimensions { return textButton(gtx, &a.cancel, l.T("history.cancel")) }))
				}
				buttons = append(buttons, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					col := sc.Primary.Color
					if a.kind == askReassign && len(a.picked()) == 0 {
						gtx, col = gtx.Disabled(), sc.Surface.OnColor.SetOpacity(token.OpacityLevel(0.38))
					}
					return textButtonColor(gtx, &a.confirm, confirm, col)
				}))
				return layout.E.Layout(gtx, func(gtx layout.Context) layout.Dimensions { return layout.Flex{}.Layout(gtx, buttons...) })
			}))
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...)
		}, 20)
	})
}

// slot draws a boost of another chat: until when it lasts, or when it can be
// given again.
func (a *boostAsk) slot(gtx layout.Context, l localization.Catalog, s *boostSlotRow, draw avatarLayout) layout.Dimensions {
	detail, wait := l.Format("boost.expires", map[string]string{"date": statsDate(l, s.Expires, true)}), s.Wait(time.Now())
	if wait > 0 {
		secs := int((wait + time.Second - 1) / time.Second)
		left := fmt.Sprintf("%d:%02d", secs/60, secs%60)
		if secs >= 3600 {
			left = fmt.Sprintf("%d:%02d:%02d", secs/3600, secs/60%60, secs%60)
		}
		detail = l.Format("boost.available_in", map[string]string{"duration": left})
		gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(time.Second)})
	}
	title := l.ChatTitle(s.Chat)
	if s.Chat.ID == 0 {
		title = l.T("boost.unused")
	}
	return s.row.layout(gtx, s.Chat, title, detail, nil, draw, s.picked, wait > 0)
}

// boostTransfer draws the chats boosts are taken from and the one they go to.
func boostTransfer(gtx layout.Context, l localization.Catalog, from []model.BoostSlot, to model.Chat, draw avatarLayout) layout.Dimensions {
	const side, most = 56, 3
	if draw == nil {
		draw = avatar
	}
	sc := scheme(gtx)
	var chats []model.Chat
	for _, s := range from {
		if !slices.ContainsFunc(chats, func(c model.Chat) bool { return c.ID == s.Chat.ID }) {
			chats = append(chats, s.Chat)
		}
	}
	chats = chats[:min(len(chats), most)]
	d, step, gap := gtx.Dp(side), gtx.Dp(side/2), gtx.Dp(16)
	arrow := gtx.Dp(24)
	left := 0
	if len(chats) > 0 {
		left = d + (len(chats)-1)*step + gap + arrow + gap
	}
	size := image.Pt(gtx.Constraints.Max.X, d)
	x := (size.X - left - d) / 2
	one := func(x int, c model.Chat) {
		offset(gtx, image.Pt(x, 0), func(gtx layout.Context) layout.Dimensions {
			return draw(gtx, c.ID, c.Kind, l.ChatTitle(c), side)
		})
	}
	ring := gtx.Dp(2)
	for i, c := range slices.Backward(chats) {
		if i < len(chats)-1 {
			// The dialog's color sets an avatar off from the one under it.
			offset(gtx, image.Pt(x+i*step-ring, -ring), func(gtx layout.Context) layout.Dimensions {
				size := image.Pt(d+2*ring, d+2*ring)
				paint.FillShape(gtx.Ops, dialogSurface(gtx).AsNRGBA(), avatarShape(gtx, size).Op(gtx.Ops))
				return layout.Dimensions{Size: size}
			})
		}
		one(x+i*step, c)
	}
	if len(chats) > 0 {
		offset(gtx, image.Pt(x+left-gap-arrow, (d-arrow)/2), func(gtx layout.Context) layout.Dimensions {
			return exact(gtx, image.Pt(arrow, arrow), func(gtx layout.Context) layout.Dimensions { return iconAhead(gtx, sc.SurfaceVariant.OnColor) })
		})
	}
	one(x+left, to)
	return layout.Dimensions{Size: size}
}
