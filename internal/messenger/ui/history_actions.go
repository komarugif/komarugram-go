// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"image"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"sync"
	"time"

	"gio-mw/token"
	"gio-mw/wdk"

	"gioui.org/gpu/headless"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/unit"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
	"komarugram/pkg/userdirs"
)

// selectionBar holds the buttons over selected messages, as Telegram
// Desktop's top bar has them: forward, delete and snapshot, each with the
// number of messages, and cancel at the end. A button shows only when its
// action is allowed for every selected message. Where they do not fit, as in
// a phone's window, the buttons are icons: see layoutNarrow.
type selectionBar struct {
	forward, remove, snapshot, cancel, sendNow surface
	// tips are the icons' tooltips.
	tips tooltips
	// bar brings the buttons and takes them away; rights and count are what
	// they last told, for the way out.
	bar    headBar
	rights model.MessageRights
	count  int
}

// selectedParts are the selected messages in order, with the parts of an
// album as messages of their own, as Telegram counts them.
func (p *chatPage) selectedParts() []model.Message {
	var out []model.Message
	for _, m := range p.messages {
		if p.selection.selected[m.Key.MessageID] {
			out = appendSelectedParts(out, m, p.selection.parts[m.Key.MessageID])
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key.MessageID < out[j].Key.MessageID })
	return out
}

func appendSelectedParts(out []model.Message, m model.Message, picked map[model.MessageID]bool) []model.Message {
	parts := messageParts(m)
	if picked == nil {
		return append(out, parts...)
	}
	for _, part := range parts {
		if picked[part.Key.MessageID] {
			out = append(out, part)
		}
	}
	return out
}

// messageParts are the messages m shows: the parts of an album, or m.
func messageParts(m model.Message) []model.Message {
	if len(m.Attachments) > 0 {
		return m.Attachments
	}
	return []model.Message{m}
}

// selectionRights tells what may be done with the selected messages.
func (p *chatPage) selectionRights() model.MessageRights {
	if p.secret != nil {
		// The same restriction applies to every private message. Only
		// collect and sort the selected parts when deletion is requested.
		return model.MessageRights{Delete: len(p.selection.selected) > 0 && !p.frozen.Frozen(), Everyone: true}
	}
	return p.rightsFor(p.selectedParts())
}

// rightsFor tells what may be done with parts, messages of the open chat.
func (p *chatPage) rightsFor(parts []model.Message) model.MessageRights {
	return p.rightsForChat(p.chat, parts)
}

func (p *chatPage) rightsForChat(chat int64, parts []model.Message) model.MessageRights {
	var r model.MessageRights
	if source, ok := p.source.(model.RightsSource); ok {
		r = source.MessageRights(chat, parts)
	} else {
		// Without a store that knows the rights, nothing is protected, and
		// channels delete for everyone.
		r = model.MessageRights{Forward: true, Save: true, Delete: true, Revoke: true, Everyone: chat <= -1000000000000}
		for _, m := range parts {
			if m.Kind == model.MessageService || m.NoForwards {
				r.Forward = false
			}
			if m.NoForwards {
				r.Save = false
			}
		}
	}
	for _, m := range parts {
		if m.Ephemeral != nil {
			r.Revoke, r.Everyone = false, false
			if m.Ephemeral.Anchored {
				r.Forward, r.Save = false, false
			}
		}
		// Telegram deleted it: only this computer has it.
		if m.Deleted {
			r.Forward = false
		}
	}
	if _, ok := p.source.(model.MessageForwarder); !ok {
		r.Forward = false
	}
	if _, ok := p.source.(model.MessageDeleter); !ok {
		r.Delete = false
	}
	if p.frozen.Frozen() {
		// A frozen account can only read.
		r.Forward, r.Delete = false, false
	}
	return r
}

// selectionHeader draws the selection's buttons over the chat's header.
func (p *chatPage) selectionHeader(gtx layout.Context, l localization.Catalog) layout.Dimensions {
	b := &p.actions
	if count := p.selectionCount(); count > 0 {
		b.rights, b.count = p.selectionRights(), count
	}
	rights := b.rights
	if b.cancel.Clicked(gtx) {
		p.clearSelection()
		gtx.Execute(op.InvalidateCmd{})
	}
	if p.templates != nil {
		allowed := !p.frozen.Frozen()
		if b.remove.Clicked(gtx) && allowed {
			p.templates.ask(p.selectedParts(), false)
		}
		return b.layoutNarrow(gtx, l, model.MessageRights{Delete: allowed}, b.count, false)
	}
	if p.queue != nil {
		allowed := !p.overChat.frozen.Frozen()
		if b.sendNow.Clicked(gtx) && allowed {
			p.queue.ask(gtx, actionSendNow, p.selectedParts())
		}
		if b.remove.Clicked(gtx) && allowed {
			p.queue.ask(gtx, actionDelete, p.selectedParts())
		}
		return b.layoutNarrow(gtx, l, model.MessageRights{Delete: allowed}, b.count, allowed)
	}
	if b.forward.Clicked(gtx) && rights.Forward {
		p.openForward(gtx)
	}
	if b.remove.Clicked(gtx) && rights.Delete {
		p.openDelete(gtx, rights)
	}
	if b.snapshot.Clicked(gtx) && rights.Save {
		p.shot.open(p, p.selectedMessages())
		gtx.Execute(op.InvalidateCmd{})
	}
	count := b.count
	size := gtx.Constraints.Max
	if !b.fits(gtx, l, rights, count) {
		return b.layoutNarrow(gtx, l, rights, count, false)
	}
	gap := layout.Rigid(layout.Spacer{Width: 8}.Layout)
	var buttons []layout.FlexChild
	add := func(s *surface, key string) {
		if len(buttons) > 0 {
			buttons = append(buttons, gap)
		}
		buttons = append(buttons, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return tonalButton(gtx, s, l.T(key), count)
		}))
	}
	if rights.Forward {
		add(&b.forward, "history.select_forward")
	}
	if rights.Delete {
		add(&b.remove, "history.select_delete")
	}
	if rights.Save {
		add(&b.snapshot, "history.select_snapshot")
	}
	// Cancel sits at the end, the actions at the start, both in the middle
	// of the header's height.
	measure := func(w layout.Widget) (layout.Dimensions, op.CallOp) {
		macro := op.Record(gtx.Ops)
		dims := w(gtx)
		return dims, macro.Stop()
	}
	gtx.Constraints.Min = image.Point{}
	cancel, cancelCall := measure(func(gtx layout.Context) layout.Dimensions {
		return textButton(gtx, &b.cancel, l.T("history.cancel"))
	})
	end := size.X - gtx.Dp(8) - cancel.Size.X
	offset(gtx, image.Pt(end, (size.Y-cancel.Size.Y)/2), func(gtx layout.Context) layout.Dimensions {
		cancelCall.Add(gtx.Ops)
		return cancel
	})
	start := gtx.Dp(12)
	area := gtx
	area.Constraints = layout.Constraints{Max: image.Pt(max(end-start-gtx.Dp(8), 0), size.Y)}
	actions, actionsCall := measure(func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints = area.Constraints
		if len(buttons) == 0 {
			// Nothing may be done with this selection: it only counts.
			return label(gtx, l.Count("history.selection_count", count, nil), token.TypestyleTitleSmall, scheme(gtx).Surface.OnColor, 1)
		}
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx, buttons...)
	})
	func() {
		defer clip.Rect{Max: image.Pt(end-gtx.Dp(8), size.Y)}.Push(gtx.Ops).Pop()
		offset(gtx, image.Pt(start, (size.Y-actions.Size.Y)/2), func(gtx layout.Context) layout.Dimensions {
			actionsCall.Add(gtx.Ops)
			return actions
		})
	}()
	return layout.Dimensions{Size: size}
}

// fits tells whether the buttons with their labels, count included, have
// room in the header.
func (b *selectionBar) fits(gtx layout.Context, l localization.Catalog, rights model.MessageRights, count int) bool {
	width := func(txt string, style token.Typestyle, pad unit.Dp) int {
		tgtx := gtx
		tgtx.Constraints = layout.Constraints{Max: image.Pt(1<<16, gtx.Constraints.Max.Y)}
		macro := op.Record(gtx.Ops)
		dims := label(tgtx, txt, style, scheme(gtx).Surface.OnColor, 1)
		macro.Stop()
		return dims.Size.X + 2*gtx.Dp(pad)
	}
	// The paddings are textButton's and tonalButton's, the gaps
	// selectionHeader's: 12 before the actions, 8 between and after them,
	// and 8 after Cancel.
	need := gtx.Dp(12) + gtx.Dp(8) + width(l.T("history.cancel"), token.TypestyleLabelLarge, 12)
	number := gtx.Dp(6) + width(strconv.Itoa(count), token.TypestyleLabelLargeEmphasized, 0)
	for _, a := range []struct {
		shown bool
		key   string
	}{{rights.Forward, "history.select_forward"}, {rights.Delete, "history.select_delete"}, {rights.Save, "history.select_snapshot"}} {
		if a.shown {
			need += width(l.T(a.key), token.TypestyleLabelLarge, 14) + number + gtx.Dp(8)
		}
	}
	return need <= gtx.Constraints.Max.X
}

// layoutNarrow draws the bar in a narrow window as Telegram for Android's
// action mode has it (ChatActivity.createActionMode): what closes the
// selection and the number of messages at the start, the actions as icons at
// the end, delete the last.
func (b *selectionBar) layoutNarrow(gtx layout.Context, l localization.Catalog, rights model.MessageRights, count int, sendNow bool) layout.Dimensions {
	size := gtx.Constraints.Max
	area := b.tips.begin(gtx)
	icon := func(s *surface, icon wdk.IconWidget, key string) layout.FlexChild {
		return layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints = layout.Constraints{Max: size}
			return withTooltip(gtx, &b.tips, &s.click, l.T(key), func(gtx layout.Context) layout.Dimensions {
				return navigationButton(gtx, s, icon, l.T(key))
			})
		})
	}
	row := []layout.FlexChild{
		icon(&b.cancel, iconClear, "history.cancel"),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min.Y = 0
			return layout.Inset{Left: 8, Right: 8}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return label(gtx, l.Count("history.selection_count", count, nil), token.TypestyleTitleMedium, scheme(gtx).Surface.OnColor, 1)
			})
		}),
	}
	if sendNow {
		row = append(row, icon(&b.sendNow, iconSend, "schedule.send_now"))
	}
	if rights.Save {
		row = append(row, icon(&b.snapshot, iconSnapshot, "history.select_snapshot"))
	}
	if rights.Forward {
		row = append(row, icon(&b.forward, iconForward, "history.select_forward"))
	}
	if rights.Delete {
		row = append(row, icon(&b.remove, iconDelete, "history.select_delete"))
	}
	layout.Inset{Left: 4, Right: 4}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx, row...)
	})
	area.Pop()
	// The tooltip goes below the header, over the messages.
	b.tips.size = image.Pt(size.X, 3*size.Y)
	macro := op.Record(gtx.Ops)
	b.tips.layout(gtx)
	op.Defer(gtx.Ops, macro.Stop())
	return layout.Dimensions{Size: size}
}

func (p *chatPage) openForward(gtx layout.Context) {
	p.openForwardParts(gtx, p.selectedParts(), true)
}

func (p *chatPage) selectedAlbumCaptions() map[model.MessageID]bool {
	var omitCaptions map[model.MessageID]bool
	for _, m := range p.messages {
		picked := p.selection.parts[m.Key.MessageID]
		if picked == nil {
			continue
		}
		if omitCaptions == nil {
			omitCaptions = make(map[model.MessageID]bool)
		}
		// Forwarding a subset without its caption needs the API flags
		// only if a selected member actually carries caption text.
		if slices.ContainsFunc(m.Attachments, func(part model.Message) bool {
			return picked[part.Key.MessageID] && part.Text != ""
		}) {
			for id := range picked {
				omitCaptions[id] = true
			}
		}
	}
	return omitCaptions
}

// openForwardParts opens the picker to forward parts, messages of the open
// chat; selection tells that they are the selected ones.
func (p *chatPage) openForwardParts(gtx layout.Context, parts []model.Message, selection bool) {
	p.openForwardFrom(gtx, p.chat, parts, selection)
}

func (p *chatPage) openForwardFrom(gtx layout.Context, from int64, parts []model.Message, selection bool) {
	f := &p.forwarding
	if f.busy || !f.prepare(p.source, from, parts) {
		return
	}
	f.selection = selection
	if from == p.chat && p.title != "" {
		f.origin.Name, f.origin.Saved = p.title, p.kind == model.KindSaved
	} else if p.chats != nil {
		f.origin = forwardSource(p.chats(), from)
	}
	if selection {
		f.omitAlbumCaptions = p.selectedAlbumCaptions()
	}
	f.open(gtx)
}

// forwardTargets are the chats messages may be forwarded to, matching the
// search, Saved Messages first.
func (p *chatPage) forwardTargets(gtx layout.Context, l localization.Catalog) []model.Chat {
	if p.chats == nil {
		return nil
	}
	rights, _ := p.source.(model.RightsSource)
	return p.forwarding.recipients(gtx, p.chats(), rights, l)
}

// updateForward takes the result of a forward.
func (p *chatPage) updateForward(l localization.Catalog) {
	f := &p.forwarding
	if told, done := f.result(l); done && told != "" {
		if f.from == p.chat && f.selection {
			p.clearSelection()
		}
		p.toast.Show(told)
	}
}

func (p *chatPage) forward() {
	ctx := context.Background()
	if p.composer != nil {
		ctx = p.composer.ctx
	}
	p.forwarding.forwardTo(ctx, p.source, p.invalidate)
}

// forwardDialog draws the picker when it is open.
func (p *chatPage) forwardDialog(gtx layout.Context, l localization.Catalog) {
	if !p.forwarding.modal.Shown() {
		return
	}
	if p.forwarding.layout(gtx, l, p.forwardTargets(gtx, l), p.avatar) {
		p.forward()
	}
}

// snapshotMaxHeight bounds a snapshot to what a GPU texture holds.
const snapshotMaxHeight = 16384

// snapshots lets one snapshot be drawn at a time: with EGL the headless
// contexts are of one display, which the first of them released ends for
// the others, in the middle of their frames.
var snapshots sync.Mutex

// renderSnapshot draws ops of size in a headless GPU context.
func renderSnapshot(ops *op.Ops, size image.Point) (*image.RGBA, error) {
	snapshots.Lock()
	defer snapshots.Unlock()
	// The context is current on this thread only.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	win, err := headless.NewWindow(size.X, size.Y)
	if err != nil {
		return nil, err
	}
	defer win.Release()
	if err := win.Frame(ops); err != nil {
		return nil, err
	}
	img := image.NewRGBA(image.Rectangle{Max: size})
	if err := win.Screenshot(img); err != nil {
		return nil, err
	}
	return img, nil
}

// saveSnapshot saves a snapshot's PNG as name in the user's pictures.
func saveSnapshot(png []byte, name string) (string, error) {
	return savePicture(name, png)
}

// picturesDir and downloadsDir are the user's pictures and downloads
// directories, which may not exist yet. Tests save elsewhere: on Windows the
// system names them, whatever the environment says.
var (
	picturesDir  = userdirs.Pictures
	downloadsDir = userdirs.Downloads
)

// canRepeat reports whether m may be sent again, as AyuGram's Repeat
// Message does: a message that may be forwarded, in a private chat or a
// group, where the account may write.
func (p *chatPage) canRepeat(m model.Message) bool {
	if _, ok := p.source.(model.MessageForwarder); !ok || p.threadRoot != 0 || p.kind == model.KindChannel || !p.canReply(m) {
		return false
	}
	return m.Kind != model.MessageService && p.rightsFor(messageParts(m)).Forward
}

// repeat forwards m to its own chat, "+1".
func (p *chatPage) repeat(m model.Message) {
	forwarder, ok := p.source.(model.MessageForwarder)
	if !ok {
		return
	}
	var ids []model.MessageID
	for _, part := range messageParts(m) {
		ids = append(ids, part.Key.MessageID)
	}
	chat := p.chat
	go func() {
		defer crash.Recover("forward to the chat", func(e *crash.Panic) { p.reportMedia(e) })
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err := forwarder.ForwardMessages(ctx, chat, ids, chat); err != nil {
			p.reportMedia(err)
		}
	}()
}
