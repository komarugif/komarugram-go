// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"image"
	"time"

	"gio-mw/token"
	"gio-mw/wdk"
	"gio-mw/widget/button"

	"gioui.org/io/semantic"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

const (
	callBarHeight = unit.Dp(52)
	// callBarAvatars is how many of those in a call the bar shows.
	callBarAvatars = 3
)

// callJobs does work about calls off the frame, and what it comes to in the
// next one.
type callJobs struct {
	done       chan func(localization.Catalog)
	invalidate func()
}

// run does work, and then in a frame what came of it, an error or nil.
func (j *callJobs) run(where string, work func(context.Context) error, then func(localization.Catalog, error)) {
	if j.done == nil {
		j.done = make(chan func(localization.Catalog), 32)
	}
	done, invalidate := j.done, j.invalidate
	tell := func(err error) {
		select {
		case done <- func(l localization.Catalog) { then(l, err) }:
		default: // Nobody has drawn for long: what asked is gone.
		}
		if invalidate != nil {
			invalidate()
		}
	}
	go func() {
		defer crash.Recover(where, func(p *crash.Panic) { tell(p) })
		ctx, cancel := context.WithTimeout(context.Background(), callTimeout)
		defer cancel()
		tell(work(ctx))
	}()
}

// take does what the work that ended came to.
func (j *callJobs) take(l localization.Catalog) {
	for {
		select {
		case f := <-j.done:
			f(l)
		default:
			return
		}
	}
}

// callKey is key as a call of c is named: a live stream has texts of its own.
func callKey(key string, channel bool) string {
	if channel {
		return key + "_channel"
	}
	return key
}

func callErrorText(l localization.Catalog, channel bool, err error) string {
	if callOver(err) {
		return l.T(callKey("group_call.over", channel))
	}
	return mediaErrorText(err)
}

// callTitle names c.
func callTitle(c *model.GroupCall, l localization.Catalog) string {
	switch {
	case c.Title != "":
		return c.Title
	case c.Scheduled():
		return l.T(callKey("group_call.scheduled", c.Channel))
	}
	return l.T(callKey("group_call.title", c.Channel))
}

// callStatus is the line under the title: how many are in it, or when it
// starts.
func callStatus(c *model.GroupCall, l localization.Catalog, none string) string {
	switch {
	case c.Scheduled():
		return l.Format("group_call.starts", map[string]string{"when": l.CallStart(c.Start, time.Now())})
	case c.Count == 0:
		return l.T(none)
	}
	return l.Count("group_call.members", c.Count, map[string]string{"count": groupDigits(c.Count)})
}

// callBar tells over a chat's history of its video chat or live stream, as
// Telegram Desktop's (Ui::GroupCallBar): what it is, how many are in it, some
// of them, and the button that opens its room. A press anywhere on it does too.
type callBar struct {
	chat int64
	// asked is the call whose members were asked for.
	asked  int64
	height heightTransition
	// shown is the call the bar told of last, drawn as it goes away.
	shown     *model.GroupCall
	bar, join surface
	jobs      callJobs
	// reminding: the reminder is being changed.
	reminding bool
}

// chatCall is the call of the open chat its bar tells of: none in a thread, and
// none the account is in, of which the strip tells.
func (p *chatPage) chatCall() *model.GroupCall {
	if p.groupCalls == nil || p.thread || p.threadRoot != 0 || p.overChat != nil {
		return nil
	}
	if at := p.calls.going(); at != nil && at.store == p.groupCalls && at.chat.ID == p.chat {
		return nil
	}
	return p.groupCalls.GroupCall(p.chat)
}

// callGoing tells whether the chat open has a call whose room can be opened.
func (p *chatPage) callGoing() bool {
	return p.groupCalls != nil && !p.thread && p.threadRoot == 0 && p.overChat == nil && p.groupCalls.CallMark(p.chat).Going()
}

// callPill tells whether a press on m, which tells of a call, opens the room:
// while the chat has one.
func (p *chatPage) callPill(m model.Message) bool {
	if m.Service == nil {
		return false
	}
	switch m.Service.Kind {
	case model.ServiceGroupCall:
		// With a duration it tells of the end.
		return m.Service.Count == 0 && p.callGoing()
	case model.ServiceGroupCallScheduled, model.ServiceInviteToGroupCall:
		return p.callGoing()
	}
	return false
}

// callBarSize is how much of the page's top the bar takes.
func (p *chatPage) callBarSize(gtx layout.Context) int {
	b := &p.callBar
	if b.chat != p.chat {
		// Another chat's bar is there from the first frame.
		*b = callBar{chat: p.chat}
	}
	target, c := 0, p.chatCall()
	if c != nil {
		b.shown = c
		target = gtx.Dp(callBarHeight)
	}
	h := b.height.Value(gtx, target, p.animated)
	if h == 0 {
		b.shown = nil
	}
	return h
}

// layoutCallBar draws the bar across the top of gtx.
func (p *chatPage) layoutCallBar(gtx layout.Context, l localization.Catalog) {
	b := &p.callBar
	b.jobs.invalidate = p.invalidate
	b.jobs.take(l)
	height := p.callBarSize(gtx)
	c := b.shown
	if c == nil {
		return
	}
	live := p.chatCall() != nil
	if live && !c.Loaded && b.asked != c.ID {
		// The members to show, once for a call.
		b.asked = c.ID
		calls, chat := p.groupCalls, p.chat
		b.jobs.run("read a call for its bar", func(ctx context.Context) error { return calls.LoadGroupCall(ctx, chat) }, func(localization.Catalog, error) {})
	}
	if !live {
		gtx = gtx.Disabled()
	}
	joined := b.join.Clicked(gtx)
	opened := b.bar.Clicked(gtx)
	switch {
	case joined && c.Scheduled():
		p.remindOfCall(c)
	case joined || opened:
		p.openCall(p.chatShown(), joined)
	}

	sc := scheme(gtx)
	size := image.Pt(gtx.Constraints.Max.X, gtx.Dp(callBarHeight))
	defer clip.Rect{Max: image.Pt(size.X, height)}.Push(gtx.Ops).Pop()
	fillRect(gtx, sc.Surface.Color, size)
	gtx.Constraints = layout.Exact(size)
	title := callTitle(c, l)
	b.bar.Layout(gtx, size, surfaceStyle{content: sc.Surface.OnColor, button: title}, func(gtx layout.Context) layout.Dimensions {
		return layout.Dimensions{Size: size}
	})
	pad := gtx.Dp(16)
	free := gtx
	free.Constraints = layout.Constraints{Max: size}
	text := l.T("group_call.join")
	if c.Scheduled() {
		if text = l.T("group_call.remind"); c.Reminder {
			text = l.T("group_call.remind_off")
		}
	}
	macro := op.Record(gtx.Ops)
	button := tonalButton(free, &b.join, text, 0).Size
	call := macro.Stop()
	right := size.X - pad - button.X
	offset(gtx, image.Pt(right, (size.Y-button.Y)/2), func(gtx layout.Context) layout.Dimensions {
		call.Add(gtx.Ops)
		return layout.Dimensions{}
	})
	right -= gtx.Dp(12)
	members := c.CallOrder(time.Now())
	members = members[:min(len(members), callBarAvatars)]
	if w := callAvatarsWidth(gtx, len(members)); w > 0 && right-w-pad >= gtx.Dp(180) {
		right -= w
		offset(gtx, image.Pt(right, (size.Y-gtx.Dp(callAvatarSize+2*callAvatarRing))/2), func(gtx layout.Context) layout.Dimensions {
			callAvatars(gtx, members, l, p.avatar)
			return layout.Dimensions{}
		})
		right -= gtx.Dp(12)
	}
	words := gtx
	words.Constraints = layout.Constraints{Max: image.Pt(max(right-pad, 0), size.Y)}
	offset(words, image.Pt(pad, gtx.Dp(7)), func(gtx layout.Context) layout.Dimensions {
		return label(gtx, title, token.TypestyleLabelLargeEmphasized, sc.Primary.Color, 1)
	})
	offset(words, image.Pt(pad, gtx.Dp(27)), func(gtx layout.Context) layout.Dimensions {
		return label(gtx, callStatus(c, l, "group_call.no_members"), token.TypestyleBodyMedium, sc.Surface.OnColor, 1)
	})
	barEdge(gtx, size)
}

// barEdge is the line under a bar over a page.
func barEdge(gtx layout.Context, size image.Point) {
	offset(gtx, image.Pt(0, size.Y-gtx.Dp(1)), func(gtx layout.Context) layout.Dimensions {
		fillRect(gtx, scheme(gtx).OutlineVariant, image.Pt(size.X, gtx.Dp(1)))
		return layout.Dimensions{}
	})
}

// remindOfCall has Telegram tell of the scheduled call as it starts, or not.
func (p *chatPage) remindOfCall(c *model.GroupCall) {
	b := &p.callBar
	if b.reminding {
		return
	}
	b.reminding = true
	calls, chat, on := p.groupCalls, p.chat, !c.Reminder
	b.jobs.run("remind of a call", func(ctx context.Context) error { return calls.RemindOfCall(ctx, chat, on) }, func(l localization.Catalog, err error) {
		b.reminding = false
		if err != nil {
			p.toast.Show(callErrorText(l, c.Channel, err))
		}
	})
}

const (
	callAvatarSize = unit.Dp(28)
	callAvatarStep = unit.Dp(20)
	callAvatarRing = unit.Dp(2)
)

func callAvatarsWidth(gtx layout.Context, n int) int {
	if n == 0 {
		return 0
	}
	return gtx.Dp(callAvatarSize+2*callAvatarRing) + (n-1)*gtx.Dp(callAvatarStep)
}

// callAvatars draws who is in a call, each over the one after them.
func callAvatars(gtx layout.Context, members []model.CallMember, l localization.Catalog, draw avatarLayout) {
	if draw == nil {
		draw = avatar
	}
	ring, d := gtx.Dp(callAvatarRing), gtx.Dp(callAvatarSize+2*callAvatarRing)
	for i := len(members) - 1; i >= 0; i-- {
		c := members[i].Chat
		offset(gtx, image.Pt(i*gtx.Dp(callAvatarStep), 0), func(gtx layout.Context) layout.Dimensions {
			paint.FillShape(gtx.Ops, scheme(gtx).Surface.Color.AsNRGBA(), avatarShape(gtx, image.Pt(d, d)).Op(gtx.Ops))
			return offset(gtx, image.Pt(ring, ring), func(gtx layout.Context) layout.Dimensions {
				return draw(gtx, c.ID, c.Kind, l.ChatTitle(c), callAvatarSize)
			})
		})
	}
}

// callStrip tells in a main window, in all of its sections, of the call the
// account is in: whose it is, with its microphone and the way out. A press
// brings its room.
type callStrip struct {
	height           heightTransition
	shown            *callPlace
	state            model.CallPresence
	bar              surface
	microphone, exit *button.Button
	tags             [2]widget.Clickable
	tips             tooltips
}

// callStripSize is how much of the page's top the strip takes.
func (p *chatPage) callStripSize(gtx layout.Context) int {
	b, target := &p.callStrip, 0
	if at := p.calls.going(); at != nil {
		b.shown, b.state = at, at.presence()
		target = gtx.Dp(callBarHeight)
	}
	h := b.height.Value(gtx, target, true)
	if h == 0 {
		b.shown = nil
	}
	return h
}

// layoutCallStrip draws the strip across the top of gtx.
func (p *chatPage) layoutCallStrip(gtx layout.Context, l localization.Catalog) {
	b := &p.callStrip
	if b.microphone == nil {
		b.microphone, b.exit = button.Text(), button.Text()
	}
	height := p.callStripSize(gtx)
	at := b.shown
	if at == nil {
		return
	}
	if p.calls.going() != at {
		gtx = gtx.Disabled()
	}
	if b.bar.Clicked(gtx) {
		p.showCall(at)
	}
	if b.exit.Clicked(gtx) {
		p.leaveCall(at)
	}
	if b.microphone.Clicked(gtx) {
		p.calls.pressMicrophone(at)
	}
	sc := scheme(gtx)
	size := image.Pt(gtx.Constraints.Max.X, gtx.Dp(callBarHeight))
	page := gtx.Constraints.Max
	bar := clip.Rect{Max: image.Pt(size.X, height)}.Push(gtx.Ops)
	tipsGtx := gtx
	tipsGtx.Constraints.Max = image.Pt(size.X, height)
	area := b.tips.begin(tipsGtx)
	fillRect(gtx, sc.PrimaryContainer.Color, size)
	inner := gtx
	inner.Constraints = layout.Exact(size)
	title := l.ChatTitle(at.chat)
	b.bar.Layout(inner, size, surfaceStyle{content: sc.PrimaryContainer.OnColor, button: l.Format("group_call.return", map[string]string{"chat": title})}, func(gtx layout.Context) layout.Dimensions {
		return layout.Dimensions{Size: size}
	})
	square := gtx.Dp(48)
	look := microphoneLook(b.state, l)
	x := size.X - gtx.Dp(4)
	for i, k := range []struct {
		b    *button.Button
		icon wdk.IconWidget
		name string
	}{{b.exit, iconCallEnd, l.T("group_call.leave")}, {b.microphone, look.icon, look.title}} {
		x -= square
		k.b.WithColorScheme(&button.AlternativeColorScheme{EnabledIconColor: sc.PrimaryContainer.OnColor})
		if k.b == b.microphone && b.state.Phase != model.CallIn {
			k.b.Disable()
		} else {
			k.b.Enable()
		}
		offset(inner, image.Pt(x, (size.Y-square)/2), func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints = layout.Exact(image.Pt(square, square))
			return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Min = image.Point{}
				return withTooltip(gtx, &b.tips, &b.tags[i], k.name, func(gtx layout.Context) layout.Dimensions {
					return k.b.LayoutIconOnly(gtx, k.name, k.icon)
				})
			})
		})
	}
	pad := gtx.Dp(16)
	words := gtx
	words.Constraints = layout.Constraints{Max: image.Pt(max(x-pad, 0), size.Y)}
	offset(words, image.Pt(pad, gtx.Dp(7)), func(gtx layout.Context) layout.Dimensions {
		return label(gtx, title, token.TypestyleLabelLargeEmphasized, sc.PrimaryContainer.OnColor, 1)
	})
	offset(words, image.Pt(pad, gtx.Dp(27)), func(gtx layout.Context) layout.Dimensions {
		return label(gtx, look.short, token.TypestyleBodyMedium, sc.PrimaryContainer.OnColor, 1)
	})
	area.Pop()
	bar.Pop()
	b.tips.size = page
	b.tips.layout(gtx)
}

// soundBarsSize is how much of a page's top the bars of what is heard take: of
// the call the account is in, and of what plays under it.
func (p *chatPage) soundBarsSize(gtx layout.Context) int {
	return p.callStripSize(gtx) + p.audioBarSize(gtx)
}

// layoutSoundBars draws those bars; see layoutAudioBar for away.
func (p *chatPage) layoutSoundBars(gtx layout.Context, l localization.Catalog, away bool) {
	h := p.callStripSize(gtx)
	below := gtx
	below.Constraints.Max.Y = max(0, below.Constraints.Max.Y-h)
	below.Constraints.Min.Y = min(below.Constraints.Min.Y, below.Constraints.Max.Y)
	offset(below, image.Pt(0, h), func(gtx layout.Context) layout.Dimensions {
		p.layoutAudioBar(gtx, l, away)
		return layout.Dimensions{}
	})
	p.layoutCallStrip(gtx, l)
}

// drawCallMark marks the avatar of size at at in the list as one whose chat has
// people in a call, at its lower right, or at the upper with above: a community's
// badge has the lower.
func drawCallMark(gtx layout.Context, at image.Point, size int, ring token.MatColor, above bool, name string) {
	outer, border := gtx.Dp(20), gtx.Dp(2)
	corner := at.Add(image.Pt(size-outer+gtx.Dp(3), size-outer+gtx.Dp(3)))
	if above {
		corner.Y = at.Y - gtx.Dp(3)
	}
	offset(gtx, corner, func(gtx layout.Context) layout.Dimensions {
		return exact(gtx, image.Pt(outer, outer), func(gtx layout.Context) layout.Dimensions {
			defer clip.Rect{Max: image.Pt(outer, outer)}.Push(gtx.Ops).Pop()
			semantic.LabelOp(name).Add(gtx.Ops)
			fillRounded(gtx, ring, image.Pt(outer, outer), outer/2)
			inner := outer - 2*border
			return offset(gtx, image.Pt(border, border), func(gtx layout.Context) layout.Dimensions {
				fillRounded(gtx, scheme(gtx).Primary.Color, image.Pt(inner, inner), inner/2)
				icon := gtx.Dp(12)
				return offset(gtx, image.Pt((inner-icon)/2, (inner-icon)/2), func(gtx layout.Context) layout.Dimensions {
					return exact(gtx, image.Pt(icon, icon), func(gtx layout.Context) layout.Dimensions { return iconMic(gtx, scheme(gtx).Primary.OnColor) })
				})
			})
		})
	})
}
