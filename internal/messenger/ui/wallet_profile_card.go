// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"io"
	"math"
	"strings"
	"time"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"

	"gio-mw/token"

	"gioui.org/f32"
	"gioui.org/io/clipboard"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"

	"rsc.io/qr"
)

// The flight of the wallet card out of the balance pill, as Telegram
// Desktop's wallet_card_view has it, in the timings of its motion:
// the pill's content lifts out, the card slides down standing upright,
// then turns to its place in front of the dimmed info with a small
// spring overshoot. Closing flies it back and inserts it into the pill
// again, the content returning into the pill as it arrives.
const (
	walletCardLift     = 100 * time.Millisecond
	walletCardSlide    = 180 * time.Millisecond
	walletCardTurn     = 370 * time.Millisecond
	walletCardTurnPeak = 205 * time.Millisecond
	walletCardGlide    = 205 * time.Millisecond
	walletCardDim      = 350 * time.Millisecond
	// The blur of the info behind comes only once the card has nearly
	// landed (kBlurDelay/kBlurDuration), and the card's actions fade in
	// as it turns (kButtonDelay/kButtonDuration).
	walletCardBlur         = 290 * time.Millisecond
	walletCardBlurDelay    = 350 * time.Millisecond
	walletCardActions      = 300 * time.Millisecond
	walletCardActionsDelay = 300 * time.Millisecond
	walletCardOpeningEnd   = 640 * time.Millisecond
	walletCardOvershot     = 0.037
	walletCardGrowth       = 1.02
	walletCardFallback     = 200 * time.Millisecond
	walletCardNoSlotScl    = 0.9
	// The card standing in the slot is taller at the free end, below the
	// pill, than at the end still inside it.
	walletCardSlotFree = 1.41

	walletCardCloseDelay  = 80 * time.Millisecond
	walletCardCloseFlight = 175 * time.Millisecond
	walletCardCloseInsert = 105 * time.Millisecond
	walletCardLiftReturn  = 60 * time.Millisecond
	walletCardCloseBlur   = 100 * time.Millisecond
	walletCardCloseDim    = 310 * time.Millisecond
	// The card's actions fade out before the card flies back
	// (kCloseButtonDelay/kCloseButtonDuration).
	walletCardCloseActions      = 110 * time.Millisecond
	walletCardCloseActionsDelay = 130 * time.Millisecond
)

// profileCardView is the wallet card of the profile's user, over the
// info: the same card the Money section shows — its gradient, balance,
// name and address, and the address's actions — opened from the
// balance pill under the status. Escape, or a press outside the card,
// puts it back into the pill the way it came.
type profileCardView struct {
	// card is the card the Money section shows too; data is the
	// profile user's on it.
	card walletCard
	data walletCardData
	// tips shows the card buttons' tooltips.
	tips tooltips
	// receive shows the QR code under the card, explorer opens the
	// address in a block explorer of one's choice (the Money section's
	// menu), copy copies the address, copyAddress is the address drawn
	// as its copy target, copyBalance the balance, and sendButton opens
	// the transfer to the user's wallet.
	receive, copy, copyAddress, copyBalance, sendButton surface
	explorer                                            walletExplorer
	send                                                chatWalletDialog
	// qr is the QR code of the user's wallet address, under the card.
	qr profileCardQR
	// pill is the card as the balance pill shows it, which lifts out of
	// the pill while the card flies.
	pill model.WalletCard
	// slot is the pill's place and rest the card's, in the overlay's
	// coordinates, taken anew each frame, so that a resize moves them.
	slot, rest image.Rectangle
	// outside takes the presses around the card, which close it.
	outside byte
	// started is when the flight began; closing tells which way the card
	// goes, from the frame it began at.
	started time.Time
	closing bool
	from    cardFrame
	// scale is the fallback's, when the slot cannot take the card.
	fallback bool
}

// profileCardQR is the QR code of the user's wallet address, shown
// under the card: fading in as it rises from below, and out the same
// way, as far as the window has room for it.
type profileCardQR struct {
	// shown tells the QR's place; at is when it last began moving, from
	// where it began.
	shown bool
	at    time.Time
	from  float32
	code  *qr.Code
	copy  surface
}

// cardFrame is one moment of the flight: where the card stands and how
// it leans in the slot's perspective, how much of it is still over the
// pill, how far the pill's content has lifted out, how much the info
// behind is dimmed and blurred, and how far the card's actions have
// faded in.
type cardFrame struct {
	center                      f32.Point
	angle, length, height, lift float32
	// lean is the perspective of the card standing in the pill: the free
	// end below it is taller than the end inside, kSlotFreeEnd's spread.
	lean                      float32
	slide, dim, blur, actions float32
	glide                     float32
	clip, hidden, done        bool
}

// cardSlot is the pill as the card's slot: the mouth it slides out of,
// how tall it stands there, and the slide at which it is inside.
type cardSlot struct {
	rect   image.Rectangle
	mouth  f32.Point
	height float32
	scale  float32
	length float32
	end    float32
}

// cardSlotOf is the slot the pill makes for the card of rest's size, as
// tdesktop's ComputeSlot: nil when the pill cannot take the card.
func cardSlotOf(slot, rest image.Rectangle) (cardSlot, bool) {
	if slot.Empty() || rest.Empty() {
		return cardSlot{}, false
	}
	opening := float32(slot.Dx()) - float32(slot.Dy())/2
	if opening <= 0 {
		return cardSlot{}, false
	}
	out := cardSlot{rect: slot, mouth: f32.Pt(float32(slot.Min.X+slot.Max.X)/2, float32(slot.Max.Y))}
	out.height = opening / float32(rest.Dy())
	out.scale = out.height * (1 + walletCardSlotFree) / 2
	out.length = out.scale * float32(rest.Dx())
	out.end = -float32(slot.Dy()) / out.length
	return out, true
}

// cardTurn is the card's settling, an underdamped spring with the
// overshoot and the peak of tdesktop's Turn.
func cardTurn(t time.Duration) float32 {
	damping := -math.Log(walletCardOvershot)
	zeta := damping / math.Sqrt(math.Pi*math.Pi+damping*damping)
	root := math.Sqrt(1 - zeta*zeta)
	w := math.Pi / walletCardTurnPeak.Seconds()
	seconds := t.Seconds()
	return 1 - float32(math.Exp(-zeta*w/root*seconds)*(math.Cos(w*seconds)+zeta/root*math.Sin(w*seconds)))
}

// ramp is the linear climb of a channel of the flight, from start for
// its duration.
func ramp(t, start, duration time.Duration) float32 {
	if t >= start+duration {
		return 1
	}
	if t <= start {
		return 0
	}
	return float32(t-start) / float32(duration)
}

// cardEaseOut is the glide of the flight, a cubic ease-out.
func cardEaseOut(p float32) float32 {
	q := 1 - p
	return 1 - q*q*q
}

// slotPose is the card standing in the slot, slide out of it: 0 at the
// mouth, 1 clear of it, end inside the pill.
func slotPose(s cardSlot, out float32) cardFrame {
	spread := float32(walletCardSlotFree) - 1
	return cardFrame{
		center: f32.Pt(s.mouth.X, s.mouth.Y+(out-0.5)*s.length),
		angle:  -math.Pi / 2,
		length: s.scale,
		height: s.height * (1 + (out-0.5)*spread),
		// The end inside the pill is seen foreshortened: the free end
		// carries the spread (SlidePose's lean).
		lean:  spread / (2 + (2*out-1)*spread),
		slide: out,
		clip:  true,
	}
}

// turnPose is the card on its way from the slot to its rest: turned by
// the spring, gliding to the place, its scale settling past one.
func turnPose(s cardSlot, rest image.Rectangle, turn, glide float32) cardFrame {
	out := slotPose(s, 1)
	scale := s.scale + (1-s.scale)*turn
	if turn > 1 {
		scale = min(scale, walletCardGrowth)
	}
	to := f32.Pt(float32(rest.Min.X+rest.Max.X)/2, float32(rest.Min.Y+rest.Max.Y)/2)
	return cardFrame{
		center: out.center.Add(to.Sub(out.center).Mul(cardEaseOut(glide))),
		angle:  -math.Pi / 2 * (1 - turn),
		length: scale,
		height: scale,
		// The foreshortening eases out with the glide (TurnPose).
		lean:  out.lean * (1 - cardEaseOut(glide)),
		slide: 1,
		glide: cardEaseOut(glide),
	}
}

// restPose is the card at its place.
func restPose(rest image.Rectangle) cardFrame {
	return cardFrame{
		center: f32.Pt(float32(rest.Min.X+rest.Max.X)/2, float32(rest.Min.Y+rest.Max.Y)/2),
		length: 1,
		height: 1,
		slide:  1,
		glide:  1,
	}
}

// mixPose blends two poses, as tdesktop's Mix.
func mixPose(from, to cardFrame, p float32) cardFrame {
	if p <= 0 {
		return from
	}
	if p >= 1 {
		return to
	}
	return cardFrame{
		center: from.center.Add(to.center.Sub(from.center).Mul(p)),
		angle:  from.angle + (to.angle-from.angle)*p,
		length: from.length + (to.length-from.length)*p,
		height: from.height + (to.height-from.height)*p,
		lean:   from.lean + (to.lean-from.lean)*p,
		slide:  from.slide + (to.slide-from.slide)*p,
		glide:  from.glide + (to.glide-from.glide)*p,
		clip:   from.clip || to.clip && p > 0.5,
	}
}

// openingFrame is the flight out of the pill at t since it began.
func (v *profileCardView) openingFrame(t time.Duration) cardFrame {
	if s, ok := cardSlotOf(v.slot, v.rest); ok {
		var f cardFrame
		switch {
		case t < walletCardSlide:
			f = slotPose(s, ramp(t, 0, walletCardSlide))
		case t < walletCardSlide+walletCardTurn:
			f = turnPose(s, v.rest, cardTurn(t-walletCardSlide), ramp(t-walletCardSlide, 0, walletCardGlide))
		default:
			f = restPose(v.rest)
		}
		f.lift = ramp(t, 0, walletCardLift)
		f.dim = ramp(t, 0, walletCardDim)
		f.blur = ramp(t, walletCardBlurDelay, walletCardBlur)
		f.actions = ramp(t, walletCardActionsDelay, walletCardActions)
		f.done = t >= walletCardOpeningEnd
		return f
	}
	// Without a slot the card simply appears in its place.
	p := cardEaseOut(ramp(t, 0, walletCardFallback))
	f := restPose(v.rest)
	f.length = walletCardNoSlotScl + (1-walletCardNoSlotScl)*p
	f.height = f.length
	f.dim = p
	f.blur = ramp(t, walletCardBlurDelay, walletCardBlur)
	// The fallback's actions come with the card itself
	// (kFallbackButtonDelay/kFallbackButtonDuration).
	f.actions = ramp(t, 100*time.Millisecond, 250*time.Millisecond)
	f.done = t >= walletCardOpeningEnd
	return f
}

// closingFrame is the flight back into the pill at t since it began,
// from the frame the close started at.
func (v *profileCardView) closingFrame(t time.Duration) cardFrame {
	from := v.from
	f := cardFrame{lift: from.lift}
	// The blur washes out first, the dim after it, and the card's
	// actions before the card moves (closing's channels).
	blurAfter := time.Duration(from.blur * float32(walletCardCloseBlur))
	dimAfter := time.Duration(from.dim * float32(walletCardCloseDim))
	actionsDelay := time.Duration(0)
	if from.done {
		actionsDelay = walletCardCloseActionsDelay
	}
	f.blur = from.blur * (1 - ramp(t, 0, blurAfter))
	f.dim = from.dim * (1 - ramp(t, blurAfter, dimAfter))
	f.actions = from.actions * (1 - ramp(t, actionsDelay, time.Duration(from.actions*float32(walletCardCloseActions))))
	end := blurAfter + dimAfter
	if from.actions > 0 {
		end = max(end, actionsDelay+time.Duration(from.actions*float32(walletCardCloseActions)))
	}
	if s, ok := cardSlotOf(v.slot, v.rest); ok && !from.hidden {
		switch {
		case from.slide < 1:
			// Still in the slot: straight back inside.
			duration := time.Duration(float32(walletCardCloseInsert) * (from.slide - s.end) / (1 - s.end))
			f = slotPose(s, from.slide+(s.end-from.slide)*ramp(t, 0, duration))
			f.done = t >= duration
		default:
			insert := walletCardCloseDelay + walletCardCloseFlight
			inserted := insert + walletCardCloseInsert
			switch {
			case t < insert:
				p := ramp(t, walletCardCloseDelay, walletCardCloseFlight)
				f = mixPose(from, slotPose(s, 1), p*p*p)
				f.slide = 1
			case t < inserted:
				f = slotPose(s, 1+(s.end-1)*ramp(t, insert, walletCardCloseInsert))
			default:
				f = slotPose(s, s.end)
				f.hidden = true
			}
			// The pill's content returns as the card arrives in it.
			returning := max(inserted-walletCardLiftReturn, walletCardCloseDelay)
			f.lift = 1 - ramp(t, returning, inserted-returning)
			end = max(end, inserted)
			f.done = t >= end
		}
	} else {
		// No slot to return to: the card fades where it is.
		p := ramp(t, 0, walletCardFallback)
		f = from
		f.length = from.length * (1 - (1-walletCardNoSlotScl)*p)
		f.height = f.length
		f.hidden = p >= 1
		f.done = p >= 1 || t >= end
	}
	return f
}

// openWalletCardView opens the wallet card of the profile's user from
// the balance pill, whose place in the cover the last frame drew.
func (p *chatInfo) openWalletCardView(gtx layout.Context) {
	if p.profile.WalletCard == nil || p.balance.slot.Empty() {
		return
	}
	if p.walletCard != nil {
		return
	}
	v := &profileCardView{
		pill: *p.profile.WalletCard,
		data: walletCardData{
			address:  p.profile.WalletCard.Address,
			balance:  p.profile.WalletCard.Balance,
			name:     p.chat.Title,
			status:   model.WalletActive,
			ready:    true,
			stickers: p.profile.WalletCard.Stickers,
			media:    p.renderer.media,
			images:   p.renderer.images,
		},
		started: gtx.Now,
	}
	// The QR code of the address, for the QR button under the card.
	if code, err := qr.Encode(v.data.address, qr.Q); err == nil {
		v.qr.code = code
	}
	v.card.tips = &v.tips
	p.walletCard = v
	p.balance.empty = true
	gtx.Execute(key.FocusCmd{Tag: v})
	gtx.Execute(op.InvalidateCmd{})
}

// walletCardRest is where the card settles over the info: exactly the
// Money section's card — its page's width capped at pageMaxWidth with
// the page's 24 dp margins in — centered as the dialog is.
func (p *chatInfo) walletCardRest(gtx layout.Context) image.Rectangle {
	area := gtx.Constraints.Max
	skip := gtx.Dp(24)
	size := image.Pt(max(0, min(gtx.Dp(pageMaxWidth), area.X)-2*skip), gtx.Dp(walletCardHeight))
	at := image.Pt((area.X-size.X)/2, max(skip, (area.Y-size.Y)/3))
	return image.Rectangle{Min: at, Max: at.Add(size)}
}

// balanceSlotOverlay is the balance pill's place in the overlay's
// coordinates: its place in the cover, the column's margin and the
// scroll off it, and the dialog's own place in the window. The page
// of the account's own profile has the info at the overlay's origin.
func (p *chatInfo) balanceSlotOverlay(gtx layout.Context) image.Rectangle {
	slot := p.balance.slot
	if slot.Empty() {
		return slot
	}
	at := slot.Min.Add(image.Pt(p.margin, -p.list.Position.Offset))
	if p.own == nil {
		// The modal centers the dialog in the window (modal.Layout).
		dialog := image.Pt(min(gtx.Constraints.Max.X, gtx.Dp(640)), min(gtx.Constraints.Max.Y, gtx.Dp(740)))
		at = at.Add(gtx.Constraints.Max.Sub(dialog).Div(2))
	}
	return image.Rectangle{Min: at, Max: at.Add(slot.Size())}
}

// closeWalletCardView starts the flight back into the pill.
func (p *chatInfo) closeWalletCardView(gtx layout.Context, from cardFrame) {
	v := p.walletCard
	if v == nil || v.closing {
		return
	}
	v.closing = true
	v.from = from
	v.started = gtx.Now
	// The QR code hides the way it came, while the card flies back.
	if v.qr.shown {
		v.qr.toggle(gtx.Now, false)
	}
	gtx.Execute(op.InvalidateCmd{})
}

// layoutWalletCardView draws the wallet card over the info while it is
// open: the info dimmed behind, the pill's content lifting out of it,
// the card sliding out of the pill and turning to its place.
func (p *chatInfo) layoutWalletCardView(gtx layout.Context, l localization.Catalog, animate bool) {
	v := p.walletCard
	if v == nil {
		return
	}
	for {
		ev, ok := gtx.Event(key.FocusFilter{Target: v}, key.Filter{Name: key.NameEscape})
		if !ok {
			break
		}
		if e, ok := ev.(key.Event); ok && e.State == key.Press {
			// The transfer dialog and the explorer's menu close first,
			// then the QR code hides before the card goes.
			switch {
			case v.send.Shown():
				v.send.close()
			case v.explorer.dismiss():
			case v.qr.shown:
				v.qr.toggle(gtx.Now, false)
				gtx.Execute(op.InvalidateCmd{})
			default:
				p.closeWalletCardView(gtx, p.walletCardFrame(gtx))
			}
		}
	}
	area := gtx.Constraints.Max
	event.Op(gtx.Ops, v)
	// The card's buttons show tooltips, as the Money section's do: the
	// area of the overlay holds them.
	tipArea := v.tips.begin(gtx)
	defer v.tips.layout(gtx)
	defer tipArea.Pop()
	// The flight follows the places of the frame, so that a resize moves
	// the card and the pill it came out of. Visual privacy hides the
	// account's own balance, not the other users' published cards.
	v.rest = p.walletCardRest(gtx)
	v.slot = p.balanceSlotOverlay(gtx)
	v.data.private = p.own != nil && p.hideWalletBalance != nil && p.hideWalletBalance()
	t := gtx.Now.Sub(v.started)
	f := v.openingFrame(t)
	if v.closing {
		f = v.closingFrame(t)
	}
	if !f.done {
		gtx.Execute(op.InvalidateCmd{})
	}
	if f.done && v.closing {
		// The pill has its content back: give up the focus and retire.
		v.explorer.dismiss()
		v.send.close()
		p.walletCard = nil
		p.balance.empty = false
		gtx.Execute(key.FocusCmd{Tag: &p.modal})
		return
	}
	// The transfer dialog of the send button, the way the composer's
	// "Send Grams" goes: to this user's wallet.
	sender := p.walletChatSender(v)
	if key := v.send.update(gtx, sender != nil); key != "" {
		p.walletToast.Show(l.T(key))
	}
	if v.sendButton.Clicked(gtx) && sender != nil {
		v.send.openChat(context.Background(), p.invalidate, sender, p.chat.ID, v.data.name)
	}
	// The explorer's menu over the address, the Money section's own.
	v.explorer.update(gtx, v.data.address, nil)
	// The card's actions: the address and the balance copied, the QR
	// code of the address shown under the card.
	if (v.copy.Clicked(gtx) || v.copyAddress.Clicked(gtx)) && v.data.address != "" {
		gtx.Execute(clipboard.WriteCmd{Type: clipboard.TypeText, Data: io.NopCloser(strings.NewReader(v.data.address))})
		p.walletToast.Show(l.T("info.copied"))
	}
	if v.copyBalance.Clicked(gtx) {
		major, minor := walletGrams(v.data.balance)
		gtx.Execute(clipboard.WriteCmd{Type: clipboard.TypeText, Data: io.NopCloser(strings.NewReader(major + minor))})
		p.walletToast.Show(l.T("info.copied"))
	}
	if v.receive.Clicked(gtx) && v.qr.code != nil {
		v.qr.toggle(gtx.Now, !v.qr.shown)
		gtx.Execute(op.InvalidateCmd{})
	}
	if v.qr.copy.Clicked(gtx) {
		gtx.Execute(clipboard.WriteCmd{Type: "image/png", Data: io.NopCloser(bytes.NewReader(v.qr.code.PNG()))})
		p.walletToast.Show(l.T("info.qr_copied"))
	}
	// The pill's patch, under the dim and the blur as tdesktop paints it:
	// its background at its place, and the content lifted out of it while
	// the card slides — the cover's pill is drawn empty.
	slot := v.slot
	offset(gtx, slot.Min, func(gtx layout.Context) layout.Dimensions {
		fillRounded(gtx, p.balance.fill, slot.Size(), slot.Dy()/2)
		return layout.Dimensions{Size: slot.Size()}
	})
	if f.lift < 1 {
		// The content is clipped to the pill: the card over it shows
		// through its own fade, not the content's. It is placed as the
		// cover's pill has it — from its left edge, centered in its
		// height — and laid out with its own constraints: the overlay's
		// minimum would spread its labels apart and drop its icons
		// (the Flex-under-a-tall-Min pitfall), which read as the text
		// jumping into the pill's corner. tdesktop lifts it straight up.
		liftClip := clip.Rect(slot).Push(gtx.Ops)
		gtx.Constraints.Min = image.Point{}
		macro := op.Record(gtx.Ops)
		dims := p.layoutBalancePillContent(gtx, l, v.pill)
		content := macro.Stop()
		at := slot.Min.Add(image.Pt(gtx.Dp(14), (slot.Dy()-dims.Size.Y)/2)).
			Sub(image.Pt(0, int(f.lift*float32(slot.Dy()))))
		lifted := op.Offset(at).Push(gtx.Ops)
		content.Add(gtx.Ops)
		lifted.Pop()
		liftClip.Pop()
	}
	// The dim over the info, as the dialogs' scrim, by the flight's dim.
	scrimOf := func(opacity float32) color.NRGBA {
		scrim := scheme(gtx).Scrim.SetOpacity(scrimOpacity(gtx))
		scrim.A = uint8(float32(scrim.A)*opacity + .5)
		return scrim.AsNRGBA()
	}
	paint.FillShape(gtx.Ops, scrimOf(f.dim), clip.Rect{Max: area}.Op())
	// The blur of the info behind, only once the card has nearly landed:
	// tdesktop's backdrop image carries its overlay's darkness, so the
	// blur dims itself here too.
	if f.blur > 0 && p.pageBackdrop != nil {
		record := op.Record(gtx.Ops)
		p.pageBackdrop.call.Add(gtx.Ops)
		p.infoBackdrop.Add(gtx.Ops)
		content := record.Stop()
		blur := paint.PushOpacity(gtx.Ops, f.blur)
		layoutBackdrop(gtx, area, image.Point{}, content)
		paint.FillShape(gtx.Ops, scrimOf(f.blur), clip.Rect{Max: area}.Op())
		blur.Pop()
	}
	if f.hidden {
		return
	}
	// A press outside the card closes it, as the scrim of a dialog does;
	// the card's own buttons are laid out over it and take theirs.
	defer clip.Rect{Max: area}.Push(gtx.Ops).Pop()
	event.Op(gtx.Ops, &v.outside)
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: &v.outside, Kinds: pointer.Press})
		if !ok {
			break
		}
		if e, ok := ev.(pointer.Event); ok && !e.Position.Round().In(v.rest) {
			p.closeWalletCardView(gtx, f)
		}
	}
	// The card, drawn in its rest size and set where the flight has it.
	// The pose is a perspective quad, which Gio's affines cannot draw in
	// one piece: the card is warped by the affine of its middle, exact
	// along its midline, and cut to the quad for its shape. A mesh of
	// affine strips, tried before, cost a replay of the whole card per
	// strip and showed a seam on each. The part of the card still over
	// the pill fades in as it emerges, tdesktop's SlotBand.
	if f.lean != 0 || f.clip {
		defer cardQuadClip(gtx, v.rest.Size(), f).Pop()
	}
	if !f.clip {
		// Clear of the pill the card is drawn whole, in one piece: no
		// recording, so its buttons take the pointer and the semantics
		// tree as the Money section's do.
		warp := op.Affine(cardAffine(v.rest.Size(), f)).Push(gtx.Ops)
		v.drawCard(gtx, l, f.actions, sender != nil)
		warp.Pop()
	} else {
		// Below the pill the card is whole; over it, it fades in, a
		// row at a time: one recording of the card serves each row. Its
		// actions are not shown yet, so nothing interactive is lost.
		// A clip before the warp is in the overlay's own coordinates;
		// the warp inside each pass places the card.
		macro := op.Record(gtx.Ops)
		v.drawCard(gtx, l, f.actions, sender != nil)
		call := macro.Stop()
		drawPass := func(screen clip.Stack, alpha float32) {
			warp := op.Affine(cardAffine(v.rest.Size(), f)).Push(gtx.Ops)
			if alpha < 1 {
				opacity := paint.PushOpacity(gtx.Ops, alpha)
				call.Add(gtx.Ops)
				opacity.Pop()
			} else {
				call.Add(gtx.Ops)
			}
			warp.Pop()
			screen.Pop()
		}
		drawPass(clip.Rect{Min: image.Pt(0, slot.Max.Y), Max: area}.Push(gtx.Ops), 1)
		const fadeRows = 4
		for i := range fadeRows {
			drawPass(clip.Rect{
				Min: image.Pt(0, slot.Min.Y+slot.Dy()*i/fadeRows),
				Max: image.Pt(area.X, slot.Min.Y+slot.Dy()*(i+1)/fadeRows),
			}.Push(gtx.Ops), walletCardBandAlpha((float32(i)+0.5)/fadeRows))
		}
	}
	// The QR code under the card, then the transfer dialog and the
	// explorer's menu over everything.
	p.layoutWalletCardQR(gtx, l, v, f)
	v.send.layout(gtx, l)
	v.explorer.layout(gtx, l)
}

// walletChatSender is the source the transfer to the user's wallet goes
// by, as the composer's "Send Grams" takes it: nil when the chat's
// wallet is not available.
func (p *chatInfo) walletChatSender(v *profileCardView) model.WalletChatSender {
	if p.renderer == nil {
		return nil
	}
	source, ok := p.renderer.source.(model.WalletChatSender)
	if !ok || !source.WalletChatAvailable(p.chat.ID) {
		return nil
	}
	return source
}

// walletCardQRShow is how long the QR code under the card takes to come
// and go, and how far it rides.
const (
	walletCardQRShow = 200 * time.Millisecond
	walletCardQRMove = 16
	// walletCardQRMin is the smallest the QR code still shows as: a
	// window shorter than that has no room for it.
	walletCardQRMin = 96
	walletCardQRMax = 220
)

// toggle stands the QR code shown or hidden, animating from where it
// stands now: progress is read before the state flips — with the state
// already flipped, the stale `at` would put it at the target at once,
// and nothing would animate.
func (q *profileCardQR) toggle(now time.Time, shown bool) {
	q.from = q.progress(now)
	q.shown = shown
	q.at = now
}

// progress is where the QR's show stands, 0 hidden to 1 shown.
func (q *profileCardQR) progress(now time.Time) float32 {
	to := float32(0)
	if q.shown {
		to = 1
	}
	p := cardEaseOut(ramp(now.Sub(q.at), 0, walletCardQRShow))
	return q.from + (to-q.from)*p
}

// layoutWalletCardQR draws the QR code of the user's wallet address
// under the card: fading in as it rises from below, and out the same
// way. A short window shrinks it; one without room for it shows nothing.
func (p *chatInfo) layoutWalletCardQR(gtx layout.Context, l localization.Catalog, v *profileCardView, f cardFrame) {
	progress := v.qr.progress(gtx.Now)
	if v.qr.code == nil || progress <= 0 || f.hidden {
		return
	}
	if progress < 1 {
		gtx.Execute(op.InvalidateCmd{})
	}
	skip := gtx.Dp(24)
	room := gtx.Constraints.Max.Y - v.rest.Max.Y - skip
	side := min(gtx.Dp(walletCardQRMax), room-gtx.Dp(12))
	if side < gtx.Dp(walletCardQRMin) {
		return
	}
	// A four-module quiet zone keeps the code scannable in either theme.
	const quiet = 4
	module := side / (v.qr.code.Size + 2*quiet)
	if module == 0 {
		return
	}
	size := image.Pt((v.qr.code.Size+2*quiet)*module, (v.qr.code.Size+2*quiet)*module)
	at := image.Pt((gtx.Constraints.Max.X-size.X)/2, v.rest.Max.Y+gtx.Dp(12)+
		int((1-progress)*float32(gtx.Dp(walletCardQRMove))))
	opacity := paint.PushOpacity(gtx.Ops, progress)
	defer opacity.Pop()
	offset(gtx, at, func(gtx layout.Context) layout.Dimensions {
		ink := token.NewMatColorFromHexRGB(0)
		style := surfaceStyle{background: white, content: ink, button: l.T("wallet.receive_copy_qr"), tips: &v.tips}
		return v.qr.copy.Layout(gtx, size, style, func(gtx layout.Context) layout.Dimensions {
			drawQR(gtx, v.qr.code, image.Pt(quiet*module, quiet*module), module, image.Rectangle{}, ink)
			return layout.Dimensions{Size: size}
		})
	})
}

// frame is the card's moment of the flight at now.
func (v *profileCardView) frame(now time.Time) cardFrame {
	t := now.Sub(v.started)
	if v.closing {
		return v.closingFrame(t)
	}
	return v.openingFrame(t)
}

// walletCardFrame is the card's current moment of the flight.
func (p *chatInfo) walletCardFrame(gtx layout.Context) cardFrame {
	if p.walletCard == nil {
		return cardFrame{}
	}
	return p.walletCard.frame(gtx.Now)
}

// cardAffine sets the card of rest's size in its pose: its center, the
// turn from standing upright, and the scales of its sides.
func cardAffine(rest image.Point, f cardFrame) f32.Affine2D {
	s, c := math.Sincos(float64(f.angle))
	w, h := float32(rest.X)/2, float32(rest.Y)/2
	a := float32(c) * f.length
	b := float32(s) * f.height
	d := -float32(s) * f.length
	e := float32(c) * f.height
	return f32.NewAffine2D(a, b, f.center.X-(a*w+b*h), d, e, f.center.Y-(d*w+e*h))
}

// cardAt is the card's point (x, y) of size on the screen in the pose f:
// the pose's quad (CardViewTransform), the free end below the pill seen
// taller than the end still inside it, by the pose's lean.
func cardAt(size image.Point, f cardFrame, x, y float32) f32.Point {
	s, c := math.Sincos(float64(f.angle))
	u := f32.Pt(float32(c)*f.length, -float32(s)*f.length)
	v := f32.Pt(float32(s)*f.height, float32(c)*f.height)
	lean := 1 + f.lean*(2*x/max(1, float32(size.X))-1)
	return f.center.Add(u.Mul(x - float32(size.X)/2)).Add(v.Mul((y - float32(size.Y)/2) * lean))
}

// cardQuadClip holds the card's pose as a clip: the perspective quad of
// tdesktop's CardViewTransform. Gio's affines cannot draw one piece, so
// the card is warped by the affine of its middle — exact along the
// card's midline — and this clip gives the quad its shape.
func cardQuadClip(gtx layout.Context, size image.Point, f cardFrame) clip.Stack {
	w, h := float32(size.X), float32(size.Y)
	quad := [4]f32.Point{
		cardAt(size, f, 0, 0),
		cardAt(size, f, w, 0),
		cardAt(size, f, w, h),
		cardAt(size, f, 0, h),
	}
	var path clip.Path
	path.Begin(gtx.Ops)
	path.MoveTo(quad[0])
	for _, corner := range quad[1:] {
		path.LineTo(corner)
	}
	path.Close()
	return clip.Outline{Path: path.End()}.Op().Push(gtx.Ops)
}

// walletCardBandAlpha is the card's opacity over the pill's band, at
// the part t of its height: tdesktop's SlotBand, its stops 0, 0.5 and 1
// squared, linear between them.
func walletCardBandAlpha(t float32) float32 {
	switch {
	case t <= 0:
		return 0
	case t >= 1:
		return 1
	case t < 0.5:
		return t * 0.5
	default:
		return 0.25 + (t-0.5)*1.5
	}
}

// drawCard draws the shared wallet card of the profile's user: the
// balance and the name the pill showed, and the address's actions — the
// QR code, the explorer's menu, the copies and the transfer to the
// user's wallet — at the flight's fade of them.
func (v *profileCardView) drawCard(gtx layout.Context, l localization.Catalog, actions float32, canSend bool) {
	// No minimum: a tall one spreads the address's Flex lines down
	// the card, past its text (the Money section's card has none).
	gtx.Constraints = layout.Constraints{Max: v.rest.Size()}
	v.card.layout(gtx, l, v.data, walletCardDraw{
		receive:     &v.receive,
		receiveHint: l.T("wallet.card_qr"),
		explorer:    &v.explorer.button,
		copy:        &v.copy,
		copyBalance: &v.copyBalance,
		copyAddress: &v.copyAddress,
		send:        &v.sendButton,
		sendEnabled: canSend,
		actions:     actions,
	}, gtx.Source)
}
