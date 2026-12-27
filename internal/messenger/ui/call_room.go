// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"image"
	"log"
	"math"
	"time"

	"gio-mw/token"
	"gio-mw/wdk"
	"gio-mw/widget/button"
	"gio-mw/widget/scroll"
	"gio-mw/widget/slider"

	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

const (
	callHeadHeight = unit.Dp(56)
	// callListWidth is the widest the list of members is.
	callListWidth = unit.Dp(560)
	// callButton is the size of the buttons of who is in a call.
	callButton = unit.Dp(56)
	// callMoreNear is how many rows from the end the next page is asked for.
	callMoreNear = 10
	// callVolumeWait is how long a volume rests before it is sent.
	callVolumeWait = 250 * time.Millisecond
)

// callRoom is what the room of a call shows, in a window of its own or as a
// page over the main one: who is in it, what may be done with them, and the
// account's own microphone.
type callRoom struct {
	calls  *Calls
	place  *callPlace
	avatar avatarLayout
	// back puts the page away, nil in a window, which has its own cross; close
	// closes the room.
	back, close func()

	jobs   callJobs
	list   scroll.List
	rows   map[int64]*personButtons
	menu   manageMenu
	volume callVolume
	ask    callAsk
	as     callAs
	toast  toast
	tips   tooltips
	loader loadingIndicator

	// loading: the call is being read; err is why it was not. paging and stuck
	// are the same of the next page of its members.
	loading, paging, stuck bool
	err                    error
	// entering: a request to enter goes on.
	entering, reminding bool

	backButton, more, retry, done, microphone, exit surface
	join                                            *button.Button
	talk                                            pushToTalk
	layingOut                                       bool
}

func newCallRoom(calls *Calls, place *callPlace, avatar avatarLayout, invalidate func()) *callRoom {
	r := &callRoom{
		calls: calls, place: place, avatar: avatar, jobs: callJobs{invalidate: invalidate}, rows: map[int64]*personButtons{},
		list: scroll.List{List: layout.List{Axis: layout.Vertical}}, join: button.Filled(),
	}
	r.load()
	return r
}

func (r *callRoom) call() *model.GroupCall { return r.place.store.GroupCall(r.place.chat.ID) }

func (r *callRoom) channel() bool { return r.place.chat.Kind == model.KindChannel }

// load reads the call and the first page of its members.
func (r *callRoom) load() {
	r.loading, r.err = true, nil
	store, chat := r.place.store, r.place.chat.ID
	r.jobs.run("read a call", func(ctx context.Context) error { return store.LoadGroupCall(ctx, chat) }, func(_ localization.Catalog, err error) {
		r.loading, r.err = false, err
	})
}

// page reads the next members as the list comes near its end.
func (r *callRoom) page(c *model.GroupCall) {
	at := r.list.Position
	if c.All || r.paging || r.stuck || r.loading || at.First+at.Count < len(c.Members)-callMoreNear {
		return
	}
	r.paging = true
	store, chat := r.place.store, r.place.chat.ID
	r.jobs.run("read members of a call", func(ctx context.Context) error { return store.MoreCallMembers(ctx, chat) }, func(l localization.Catalog, err error) {
		r.paging = false
		if err != nil {
			r.stuck = true
			r.toast.Show(callErrorText(l, r.channel(), err))
		}
	})
}

// enter begins to enter the call: with whom as, when there is a choice, or when
// the others there are to see the account for the first time.
func (r *callRoom) enter() {
	session := r.place.store.CallSession()
	if session == nil || r.entering || r.place.presence().In() {
		return
	}
	r.entering = true
	chat, channel := r.place.chat.ID, r.channel()
	join := func(as model.Chat) {
		r.entering = true
		r.jobs.run("enter a call", func(ctx context.Context) error { return session.JoinCall(ctx, chat, as.ID) }, func(l localization.Catalog, err error) {
			if r.entering = false; err != nil {
				r.toast.Show(callErrorText(l, channel, err))
			}
		})
	}
	var chats []model.Chat
	r.jobs.run("whom to enter a call as", func(ctx context.Context) (err error) {
		chats, err = session.CallAs(ctx, chat)
		return err
	}, func(l localization.Catalog, err error) {
		switch r.entering = false; {
		case err != nil:
			r.toast.Show(callErrorText(l, channel, err))
		case len(chats) == 1 && r.calls.told.Load():
			join(chats[0])
		case len(chats) > 0:
			r.as.open(channel, chats, func(as model.Chat) {
				r.calls.told.Store(true)
				join(as)
			})
		}
	})
}

// edit changes a member of the call.
func (r *callRoom) edit(member int64, edit model.CallEdit) {
	store, chat := r.place.store, r.place.chat.ID
	r.jobs.run("change a member of a call", func(ctx context.Context) error { return store.EditCallMember(ctx, chat, member, edit) }, r.told)
}

// told shows an error of what was done.
func (r *callRoom) told(l localization.Catalog, err error) {
	if err != nil {
		r.toast.Show(callErrorText(l, r.channel(), err))
	}
}

func (r *callRoom) end() {
	store, chat := r.place.store, r.place.chat.ID
	r.jobs.run("end a call", func(ctx context.Context) error { return store.EndCall(ctx, chat) }, r.told)
}

// leave leaves the call: at once, or for who may end it for all, after they
// were asked, as in Telegram Desktop.
func (r *callRoom) leave(c *model.GroupCall, l localization.Catalog) {
	if !c.CanManage {
		r.calls.leave(r.place)
		r.close()
		return
	}
	r.ask.open(callLeaveAsk(c, l, func(end bool) {
		if end {
			r.end()
			return
		}
		r.calls.leave(r.place)
		r.close()
	}))
}

// recoverFrame puts away what a frame that panicked was drawing.
func (r *callRoom) recoverFrame() bool {
	if r == nil || !r.layingOut {
		return false
	}
	r.layingOut = false
	r.calls.leave(r.place)
	return true
}

func (r *callRoom) layout(gtx layout.Context, l localization.Catalog) {
	r.layingOut = true
	r.jobs.take(l)
	over := r.ask.modal.Shown() || r.as.modal.Shown() || r.menu.open
	r.talk.update(gtx, r, over)
	r.volume.send(gtx, r)
	c := r.call()
	if r.place.join.Swap(false) && c != nil && !c.Scheduled() {
		r.enter()
	}
	r.update(gtx, c, l)

	sc := scheme(gtx)
	size := gtx.Constraints.Max
	gtx.Constraints = layout.Exact(size)
	fillRect(gtx, sc.Surface.Color, size)
	page := gtx
	if r.ask.modal.Shown() || r.as.modal.Shown() {
		page = gtx.Disabled()
	}
	area := r.tips.begin(page)
	layout.Flex{Axis: layout.Vertical}.Layout(page,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions { return r.layoutHead(gtx, c, l) }),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions { return r.layoutBody(gtx, c, l) }),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions { return r.layoutFoot(gtx, c, l) }),
	)
	area.Pop()
	r.menu.layout(gtx)
	r.tips.layout(gtx)
	r.as.layout(gtx, l, r.avatar)
	r.ask.layout(gtx, l)
	r.toast.Layout(gtx, image.Rectangle{Max: size.Sub(image.Pt(0, gtx.Dp(96)))})
	if r.back != nil && !over {
		for {
			ev, ok := gtx.Event(key.Filter{Name: key.NameEscape})
			if !ok {
				break
			}
			if e, ok := ev.(key.Event); ok && e.State == key.Press {
				r.back()
			}
		}
	}
	r.layingOut = false
}

// update takes the presses of the room's buttons.
func (r *callRoom) update(gtx layout.Context, c *model.GroupCall, l localization.Catalog) {
	r.menu.update(gtx)
	if r.back != nil && r.backButton.Clicked(gtx) {
		r.back()
	}
	if r.retry.Clicked(gtx) && !r.loading {
		r.load()
	}
	if r.done.Clicked(gtx) {
		r.close()
	}
	if c == nil {
		return
	}
	if r.join.Clicked(gtx) {
		if c.Scheduled() {
			r.remind(c)
		} else {
			r.enter()
		}
	}
	if r.more.Clicked(gtx) {
		r.menu.show(r.actions(c, l)...)
	}
	if r.exit.Clicked(gtx) {
		r.leave(c, l)
	}
	if r.microphone.Clicked(gtx) {
		r.calls.pressMicrophone(r.place)
	}
}

func (r *callRoom) remind(c *model.GroupCall) {
	if r.reminding {
		return
	}
	r.reminding = true
	store, chat, on := r.place.store, r.place.chat.ID, !c.Reminder
	r.jobs.run("remind of a call", func(ctx context.Context) error { return store.RemindOfCall(ctx, chat, on) }, func(l localization.Catalog, err error) {
		r.reminding = false
		r.told(l, err)
	})
}

// actions are those of the room's menu.
func (r *callRoom) actions(c *model.GroupCall, l localization.Catalog) []manageAction {
	if !c.CanManage || r.place.presence().Phase != model.CallIn {
		return nil
	}
	text := l.T(callKey("group_call.end", c.Channel))
	return []manageAction{{iconCallEnd, text, func() {
		r.ask.open(callAsk{title: text, text: l.T(callKey("group_call.end_sure", c.Channel)), action: l.T("group_call.end_do"), danger: true, do: func(bool) { r.end() }})
	}}}
}

func (r *callRoom) layoutHead(gtx layout.Context, c *model.GroupCall, l localization.Catalog) layout.Dimensions {
	sc := scheme(gtx)
	size := image.Pt(gtx.Constraints.Max.X, gtx.Dp(callHeadHeight))
	gtx.Constraints = layout.Exact(size)
	title, status := l.ChatTitle(r.place.chat), l.T(callKey("group_call.title", r.channel()))
	if c != nil {
		if c.Title != "" {
			title = c.Title
		}
		if c.Loaded {
			status = callStatus(c, l, "group_call.empty")
		}
	}
	parts := []layout.FlexChild{}
	if r.back != nil {
		parts = append(parts, layout.Rigid(layout.Spacer{Width: 4}.Layout), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min = image.Point{}
			return navigationButton(gtx, &r.backButton, iconBack, l.T("nav.back"))
		}), layout.Rigid(layout.Spacer{Width: 4}.Layout))
	} else {
		parts = append(parts, layout.Rigid(layout.Spacer{Width: 16}.Layout))
	}
	parts = append(parts, layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Min.Y = 0
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return label(gtx, title, token.TypestyleTitleMedium, sc.Surface.OnColor, 1)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return label(gtx, status, token.TypestyleBodySmall, sc.SurfaceVariant.OnColor, 1)
			}))
	}))
	if c != nil && len(r.actions(c, l)) > 0 {
		parts = append(parts, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min = image.Point{}
			return navigationButton(gtx, &r.more, iconMore, l.T(callKey("group_call.more", c.Channel)))
		}), layout.Rigid(layout.Spacer{Width: 4}.Layout))
	} else {
		parts = append(parts, layout.Rigid(layout.Spacer{Width: 16}.Layout))
	}
	layout.Flex{Alignment: layout.Middle}.Layout(gtx, parts...)
	barEdge(gtx, size)
	return layout.Dimensions{Size: size}
}

func (r *callRoom) layoutBody(gtx layout.Context, c *model.GroupCall, l localization.Catalog) layout.Dimensions {
	size := gtx.Constraints.Max
	switch {
	case (c == nil || !c.Loaded) && r.loading:
		return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions { return r.loader.sized(gtx, l, loadingSize) })
	case c == nil && (r.err == nil || callOver(r.err)):
		return r.message(gtx, l.T(callKey("group_call.over", r.channel())), "", &r.done, l.T("group_call.close"))
	case c == nil || !c.Loaded && r.err != nil:
		return r.message(gtx, l.T("group_call.failed"), mediaErrorText(r.err), &r.retry, l.T("composer.retry"))
	case c.Scheduled():
		return r.message(gtx, callStatus(c, l, ""), l.T(callKey("group_call.scheduled", c.Channel)), nil, "")
	case len(c.Members) == 0:
		return r.message(gtx, l.T("group_call.empty"), "", nil, "")
	}
	r.page(c)
	now := time.Now()
	members := c.CallOrder(now)
	for _, m := range members {
		if at := m.Quiet(now); !at.IsZero() {
			gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(at.Sub(now))})
		}
	}
	tail := 0
	if !c.All || c.ListenersHidden {
		tail = 1
	}
	width := min(size.X, gtx.Dp(callListWidth))
	inRect(gtx, image.Rect((size.X-width)/2, 0, (size.X+width)/2, size.Y), func(gtx layout.Context) layout.Dimensions {
		return r.list.Layout(gtx, len(members)+tail, func(gtx layout.Context, i int) layout.Dimensions {
			if i < len(members) {
				return layout.Inset{Left: 8, Right: 8}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return r.member(gtx, c, members[i], now, l)
				})
			}
			if c.All {
				return layout.Inset{Left: 16, Right: 16, Top: 12, Bottom: 12}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return centeredLabel(gtx, l.T("group_call.hidden"), token.TypestyleBodySmall, scheme(gtx).SurfaceVariant.OnColor, 0)
				})
			}
			return layout.UniformInset(12).Layout(gtx, func(gtx layout.Context) layout.Dimensions { return r.loader.centered(gtx, l, 32) })
		})
	})
	return layout.Dimensions{Size: size}
}

// message tells one thing in the middle of the room, with a button under it.
func (r *callRoom) message(gtx layout.Context, title, detail string, s *surface, action string) layout.Dimensions {
	return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		sc := scheme(gtx)
		gtx.Constraints = layout.Constraints{Max: image.Pt(min(gtx.Constraints.Max.X-gtx.Dp(32), gtx.Dp(360)), gtx.Constraints.Max.Y)}
		parts := []layout.FlexChild{layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return centeredLabel(gtx, title, token.TypestyleTitleMedium, sc.Surface.OnColor, 0)
		})}
		if detail != "" {
			parts = append(parts, vspace(8), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return centeredLabel(gtx, detail, token.TypestyleBodyMedium, sc.SurfaceVariant.OnColor, 0)
			}))
		}
		if s != nil {
			parts = append(parts, vspace(16), layout.Rigid(func(gtx layout.Context) layout.Dimensions { return tonalButton(gtx, s, action, 0) }))
		}
		return layout.Flex{Axis: layout.Vertical, Alignment: layout.Middle}.Layout(gtx, parts...)
	})
}

// callMemberLook is how a row tells of a member's state: in words, and by an
// icon with a name of its own.
func callMemberLook(m model.CallMember, state model.CallMemberState, l localization.Catalog) (text string, icon wdk.IconWidget, name string) {
	switch state {
	case model.CallSpeaking:
		return l.T("group_call.speaking"), iconMic, l.T("group_call.mic_on")
	case model.CallHand:
		return l.T("group_call.hand"), iconHand, l.T("group_call.hand")
	case model.CallMutedHere:
		return l.T("group_call.muted_here"), iconVolumeOff, l.T("group_call.muted_here")
	}
	text = l.T("group_call.listening")
	switch {
	case m.Self:
		text = l.T("group_call.you")
	case m.About != "":
		text = m.About
	}
	switch {
	case state == model.CallSilenced:
		return text, iconMicOff, l.T("group_call.silenced")
	case m.Muted:
		return text, iconMicOff, l.T("group_call.mic_off")
	}
	return text, iconMic, l.T("group_call.mic_on")
}

// member draws the row of m, a press on which opens its menu.
func (r *callRoom) member(gtx layout.Context, c *model.GroupCall, m model.CallMember, now time.Time, l localization.Catalog) layout.Dimensions {
	b := r.rows[m.Chat.ID]
	if b == nil {
		b = new(personButtons)
		r.rows[m.Chat.ID] = b
	}
	sc := scheme(gtx)
	state := m.State(now)
	text, icon, name := callMemberLook(m, state, l)
	color := sc.SurfaceVariant.OnColor
	switch state {
	case model.CallSpeaking, model.CallHand:
		color = sc.Primary.Color
	case model.CallSilenced:
		color = sc.Error.Color
	}
	draw := r.avatar
	if state == model.CallSpeaking {
		draw = callRing(draw)
	}
	asked := b.open.Clicked(gtx) || b.more.Clicked(gtx)
	dims := personRow(gtx, l, m.Chat, text, draw, &b.open, func(gtx layout.Context) layout.Dimensions {
		// It opens the menu too, and its tooltip tells the state in words.
		size := image.Pt(gtx.Dp(40), gtx.Dp(40))
		return b.more.Layout(gtx, size, surfaceStyle{radius: size.Y / 2, content: color, button: name, tips: &r.tips}, func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints = layout.Exact(size)
			return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return exact(gtx, image.Pt(gtx.Dp(20), gtx.Dp(20)), func(gtx layout.Context) layout.Dimensions { return icon(gtx, color) })
			})
		})
	})
	if b.context(gtx, dims.Size) || asked {
		r.openMember(c, m, l)
	}
	return dims
}

// callRing draws a ring around the avatar of who speaks.
func callRing(draw avatarLayout) avatarLayout {
	if draw == nil {
		draw = avatar
	}
	return func(gtx layout.Context, id int64, kind model.ChatKind, title string, size unit.Dp) layout.Dimensions {
		width, gap := gtx.Dp(2), gtx.Dp(2)
		d := gtx.Dp(size) + 2*gap + width
		stack := op.Offset(image.Pt(-gap-width/2, -gap-width/2)).Push(gtx.Ops)
		paint.FillShape(gtx.Ops, scheme(gtx).Primary.Color.AsNRGBA(), clip.Stroke{Path: avatarShape(gtx, image.Pt(d, d)).Path(gtx.Ops), Width: float32(width)}.Op())
		stack.Pop()
		return draw(gtx, id, kind, title, size)
	}
}

// openMember shows the menu of m: what the account may do with them.
func (r *callRoom) openMember(c *model.GroupCall, m model.CallMember, l localization.Catalog) {
	id, yes, no := m.Chat.ID, true, false
	in := r.place.presence().Phase == model.CallIn
	var items []manageAction
	muted := func(icon wdk.IconWidget, key string, to *bool) {
		items = append(items, manageAction{icon, l.T(key), func() { r.edit(id, model.CallEdit{Muted: to}) }})
	}
	switch {
	case m.Self && m.Hand != 0:
		items = append(items, manageAction{iconHand, l.T("group_call.take_back"), func() { r.calls.pressMicrophone(r.place) }})
	case m.Self || !in:
	case c.CanManage && m.Silenced():
		muted(iconMic, "group_call.allow", &no)
	case c.CanManage:
		muted(iconMicOff, "group_call.mute", &yes)
	case m.MutedHere:
		muted(iconVolumeUp, "group_call.unmute_for_me", &no)
	default:
		muted(iconVolumeOff, "group_call.mute_for_me", &yes)
	}
	if owner := r.calls.owner(r.place, false); owner != nil && !m.Self {
		items = append(items, manageAction{iconProfile, l.T("group_call.profile"), func() {
			if r.back != nil {
				r.back()
			}
			r.calls.ask(owner, func(a *App) { a.info.OpenOver(m.Chat, func() { a.OpenChat(id) }) })
		}})
	}
	if in && c.CanManage && !m.Self {
		user := map[string]string{"user": l.ChatTitle(m.Chat)}
		items = append(items, manageAction{iconDelete, l.T("group_call.remove"), func() {
			r.ask.open(callAsk{title: l.T("group_call.remove"), text: l.Format(callKey("group_call.remove_sure", c.Channel), user), action: l.T("group_call.remove"), danger: true, do: func(bool) {
				store, chat := r.place.store, r.place.chat.ID
				r.jobs.run("remove a member of a call", func(ctx context.Context) error { return store.RemoveCallMember(ctx, chat, id) }, r.told)
			}})
		}})
	}
	if len(items) == 0 {
		return
	}
	r.menu.show(items...)
	if in && !m.Self && !m.Silenced() && !m.MutedHere {
		r.volume.open(m)
		r.menu.footer, r.menu.footerHeight = func(gtx layout.Context) layout.Dimensions { return r.volume.layout(gtx, l) }, 80
	}
}

// callVolume is how loud a member is here, in the member's menu. What is
// chosen is sent once it rests.
type callVolume struct {
	member  int64
	percent int
	slider  *slider.Slider
	// at is when it was moved, zero once it was sent.
	at    time.Time
	moved bool
}

// callVolumeStep is a step of the slider, in percent.
const callVolumeStep = 10

func (v *callVolume) open(m model.CallMember) {
	percent := (m.Volume*100 + model.CallVolumeFull/2) / model.CallVolumeFull
	steps := make([]int, 200/callVolumeStep+1)
	for i := range steps {
		steps[i] = i * callVolumeStep
	}
	*v = callVolume{member: m.Chat.ID, percent: percent}
	v.slider = slider.StandardSlider(steps, int(math.Round(float64(percent)/callVolumeStep))*callVolumeStep, func(n int) { v.percent, v.moved = n, true })
}

func (v *callVolume) send(gtx layout.Context, r *callRoom) {
	if v.moved {
		v.moved, v.at = false, gtx.Now.Add(callVolumeWait)
	}
	if v.at.IsZero() {
		return
	}
	if gtx.Now.Before(v.at) {
		gtx.Execute(op.InvalidateCmd{At: v.at})
		return
	}
	v.at = time.Time{}
	// Telegram takes no zero.
	volume := max(v.percent*model.CallVolumeFull/100, 1)
	r.edit(v.member, model.CallEdit{Volume: &volume})
}

func (v *callVolume) layout(gtx layout.Context, l localization.Catalog) layout.Dimensions {
	sc := scheme(gtx)
	size := gtx.Constraints.Max
	layout.Inset{Left: 16, Right: 16, Top: 4}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Min = image.Pt(gtx.Constraints.Max.X, 0)
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{}.Layout(gtx,
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return label(gtx, l.T("group_call.volume"), token.TypestyleBodyMedium, sc.Surface.OnColor, 1)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return label(gtx, l.Format("group_call.volume_value", map[string]string{"percent": groupDigits(v.percent)}), token.TypestyleBodyMedium, sc.SurfaceVariant.OnColor, 1)
					}))
			}),
			layout.Rigid(v.slider.Layout))
	})
	return layout.Dimensions{Size: size}
}

// callMicrophoneLook is how the account's microphone is told of.
type callMicrophoneLook struct {
	icon wdk.IconWidget
	// title and sub are the two lines over the button, title its name; short is
	// the line of the strip.
	title, sub, short string
	colors            func(*token.Scheme) token.MatColorSet
}

func microphoneLook(p model.CallPresence, l localization.Catalog) callMicrophoneLook {
	key, sub, icon := "group_call.unmute", "group_call.unmute_sub", iconMicOff
	if systemBack {
		// A phone has no space bar to hold.
		sub = "group_call.unmute_click"
	}
	colors := func(sc *token.Scheme) token.MatColorSet { return sc.SecondaryContainer }
	switch {
	case p.Phase == model.CallReturning:
		key, sub = "group_call.reconnecting", ""
	case p.Phase != model.CallIn:
		key, sub = "group_call.connecting", ""
	case p.Microphone == model.MicrophoneOn:
		key, sub, icon = "group_call.live", "group_call.live_sub", iconMic
		colors = func(sc *token.Scheme) token.MatColorSet { return sc.Primary }
	case p.Microphone == model.MicrophoneSilenced:
		key, sub = "group_call.force_muted", "group_call.force_muted_sub"
		colors = func(sc *token.Scheme) token.MatColorSet { return sc.ErrorContainer }
	case p.Microphone == model.MicrophoneHand:
		key, sub, icon = "group_call.raised", "group_call.raised_sub", iconHand
		colors = func(sc *token.Scheme) token.MatColorSet { return sc.TertiaryContainer }
	}
	look := callMicrophoneLook{icon: icon, title: l.T(key), colors: colors}
	if look.short = look.title; key == "group_call.unmute" {
		look.short = l.T("group_call.mic_is_off")
	}
	if sub != "" {
		look.sub = l.T(sub)
	}
	return look
}

// pressMicrophone turns the account's microphone in p's call on or off, or,
// where an admin keeps it off, asks to speak and takes that back.
func (c *Calls) pressMicrophone(p *callPlace) {
	at := p.presence()
	if at.Phase != model.CallIn {
		return
	}
	c.setMicrophone(p, at.Microphone == model.MicrophoneOff || at.Microphone == model.MicrophoneSilenced)
}

func (c *Calls) setMicrophone(p *callPlace, on bool) {
	session := p.store.CallSession()
	go func() {
		defer c.redraw()
		defer crash.Recover("turn the microphone of a call", nil)
		if err := session.SetMicrophone(on); err != nil {
			log.Printf("turn the microphone of a call: %v", err)
		}
	}()
}

// layoutFoot draws what the account may do: enter, or its microphone and the
// way out.
func (r *callRoom) layoutFoot(gtx layout.Context, c *model.GroupCall, l localization.Catalog) layout.Dimensions {
	if c == nil || !c.Loaded {
		return layout.Dimensions{}
	}
	sc := scheme(gtx)
	at := r.place.presence()
	line := image.Pt(gtx.Constraints.Max.X, gtx.Dp(1))
	fillRect(gtx, sc.OutlineVariant, line)
	return layout.Inset{Top: 12, Bottom: 16, Left: 16, Right: 16}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Min = image.Pt(gtx.Constraints.Max.X, 0)
		column := layout.Flex{Axis: layout.Vertical, Alignment: layout.Middle}
		if !at.In() {
			text, note := l.T("group_call.join"), ""
			r.join.Enable()
			switch {
			case c.Scheduled() && c.Reminder:
				text = l.T("group_call.remind_off")
			case c.Scheduled():
				text = l.T("group_call.remind")
			case r.place.store.CallSession() == nil:
				note = l.T("group_call.join_unready")
				r.join.Disable()
			}
			parts := []layout.FlexChild{}
			if note != "" {
				parts = append(parts, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints = layout.Constraints{Max: image.Pt(min(gtx.Constraints.Max.X, gtx.Dp(440)), gtx.Constraints.Max.Y)}
					return centeredLabel(gtx, note, token.TypestyleBodySmall, sc.SurfaceVariant.OnColor, 0)
				}), vspace(12))
			}
			return column.Layout(gtx, append(parts, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if r.entering || r.reminding {
					return r.loader.centered(gtx, l, 40)
				}
				gtx.Constraints.Min = image.Point{}
				return r.join.Layout(gtx, text)
			}))...)
		}
		look := microphoneLook(at, l)
		return column.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return centeredLabel(gtx, look.title, token.TypestyleTitleSmall, sc.Surface.OnColor, 1)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				// A line of its own even when empty: the buttons keep their place.
				return centeredLabel(gtx, look.sub+" ", token.TypestyleBodySmall, sc.SurfaceVariant.OnColor, 1)
			}),
			vspace(12),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Min = image.Point{}
				return layout.Flex{}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						if at.Phase == model.CallIn {
							return r.round(gtx, &r.microphone, look.icon, look.title, look.colors(sc))
						}
						size := image.Pt(gtx.Dp(callButton), gtx.Dp(callButton))
						return exact(gtx, size, func(gtx layout.Context) layout.Dimensions {
							fillRounded(gtx, sc.SecondaryContainer.Color, size, size.Y/2)
							return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions { return r.loader.sized(gtx, l, 32) })
						})
					}),
					layout.Rigid(layout.Spacer{Width: 24}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return r.round(gtx, &r.exit, iconCallEnd, l.T(callKey("group_call.leave_title", c.Channel)), sc.Error)
					}))
			}),
		)
	})
}

// round is a round button of the room.
func (r *callRoom) round(gtx layout.Context, s *surface, icon wdk.IconWidget, name string, colors token.MatColorSet) layout.Dimensions {
	size := image.Pt(gtx.Dp(callButton), gtx.Dp(callButton))
	style := surfaceStyle{radius: size.Y / 2, background: colors.Color, content: colors.OnColor, button: name, tips: &r.tips}
	return s.Layout(gtx, size, style, func(gtx layout.Context) layout.Dimensions {
		return exact(gtx, size, func(gtx layout.Context) layout.Dimensions {
			return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return exact(gtx, image.Pt(gtx.Dp(24), gtx.Dp(24)), func(gtx layout.Context) layout.Dimensions { return icon(gtx, colors.OnColor) })
			})
		})
	})
}

// callPage is the room over all of the main window, where it has no window of
// its own: on a phone, and where no other window can be opened.
type callPage struct {
	room *callRoom
	// takes is the area that keeps the pointer from what is under it.
	takes byte
}

func (p *callPage) shown() bool { return p.room != nil }

func (p *callPage) layout(gtx layout.Context, l localization.Catalog) {
	if p.room == nil {
		return
	}
	area := clip.Rect{Max: gtx.Constraints.Max}.Push(gtx.Ops)
	event.Op(gtx.Ops, &p.takes)
	for {
		if _, ok := gtx.Event(pointer.Filter{Target: &p.takes, Kinds: pointer.Press}); !ok {
			break
		}
	}
	p.room.layout(gtx, l)
	area.Pop()
}

// talkRelease is how long the microphone stays on after the space bar is let go:
// Telegram Desktop's kSpacePushToTalkDelay.
const talkRelease = 250 * time.Millisecond

// pushToTalk has the account speak while the space bar is held in the room.
type pushToTalk struct {
	// held: the bar is down, on: it turned the microphone on, which until turns
	// off, once the bar is up.
	held, on bool
	until    time.Time
	// lost: the window lost the keyboard, and hears of no release.
	lost bool
}

// update asks for the space bar before the room's buttons do, which a press of
// it would click when one has the focus, as Telegram Desktop's panel does.
func (t *pushToTalk) update(gtx layout.Context, r *callRoom, over bool) {
	at := r.place.presence()
	if at.Phase != model.CallIn || at.Microphone == model.MicrophoneSilenced || at.Microphone == model.MicrophoneHand {
		*t = pushToTalk{}
		return
	}
	if !over || t.held {
		for {
			ev, ok := gtx.Event(key.Filter{Name: key.NameSpace})
			if !ok {
				break
			}
			e, ok := ev.(key.Event)
			switch {
			case !ok:
			case e.State == key.Press && !t.held:
				t.held, t.until = true, time.Time{}
				if at.Microphone == model.MicrophoneOff {
					t.on = true
					r.calls.setMicrophone(r.place, true)
				}
			case e.State == key.Release && t.held:
				t.held = false
				if t.on {
					t.until = gtx.Now.Add(talkRelease)
				}
			}
		}
	}
	if t.lost && t.held {
		t.held, t.until = false, gtx.Now
	}
	t.lost = false
	if t.until.IsZero() {
		return
	}
	if gtx.Now.Before(t.until) {
		gtx.Execute(op.InvalidateCmd{At: t.until})
		return
	}
	if t.on {
		r.calls.setMicrophone(r.place, false)
	}
	*t = pushToTalk{}
}
