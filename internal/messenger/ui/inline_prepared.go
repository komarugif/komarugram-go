// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"errors"
	"time"

	"gio-mw/token"
	"gioui.org/layout"
	"gioui.org/op"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/miniapps"
	"komarugram/internal/messenger/model"
)

// The switch picker and prepared-message picker have the same recipients.
// Only a prepared message starts with a preview and ends with a send.
type inlineDialog struct {
	bot    int64
	query  string
	peers  model.InlinePeers
	picker forwardPicker

	app     miniapps.InlineRequest
	cancel  context.CancelFunc
	stop    func() bool
	loading <-chan preparedReply
	choice  *model.InlineChoice
	shown   model.Message
	row     *messageRow
	list    layout.List
	preview bool
}

type preparedReply struct {
	message model.PreparedInline
	err     error
}

func (a *App) previewPrepared(gtx layout.Context, req miniapps.InlineRequest) {
	store, ok := a.store.(model.InlineSwitchStore)
	if !ok || a.history.composer == nil {
		req.Result <- "MESSAGE_SEND_FAILED"
		return
	}
	done := make(chan preparedReply, 1)
	ctx, cancel := context.WithCancel(req.Context)
	d := &inlineDialog{app: req, bot: req.Launch.Bot, preview: true, cancel: cancel, loading: done}
	a.inline.dialog = d
	d.stop = context.AfterFunc(ctx, a.window.Invalidate)
	d.picker.modal.Open()
	d.list.Axis = layout.Vertical
	gtx.Execute(op.InvalidateCmd{})
	go func() {
		var reply preparedReply
		defer func() { done <- reply; a.window.Invalidate() }()
		defer crash.Recover("prepared inline message", func(e *crash.Panic) { reply.err = e })
		ctx, cancel := context.WithTimeout(ctx, time.Minute)
		defer cancel()
		reply.message, reply.err = store.PreparedInlineMessage(ctx, req.Launch.Bot, req.MessageID)
	}()
}

func (d *inlineDialog) dismiss(a *App) {
	a.inline.dialog = nil
	if d.app.Result != nil {
		d.stop()
		d.cancel()
	}
	a.window.Invalidate()
}

func (d *inlineDialog) finish(a *App, code string) {
	d.dismiss(a)
	if d.app.Result != nil {
		d.app.Result <- code
	}
}

func (d *inlineDialog) choose(gtx layout.Context, a *App) {
	d.preview = false
	f := &d.picker
	f.inline, f.prepared = true, d.choice != nil
	f.folders = a.store.Folders
	f.usernames, _ = a.store.(model.UsernameSource)
	f.presence, _ = a.store.(model.PresenceSource)
	f.open(gtx)
}

func (d *inlineDialog) allowed(a *App, c model.Chat) bool {
	if !d.peers.Allows(c, d.bot) || a.history.composer == nil || a.frozen.Frozen() {
		return false
	}
	needed := model.SendText
	if d.choice != nil {
		needed = model.InlineSendKind(*d.choice)
	}
	return a.history.composer.permissions(c.ID).Allows(model.SendInline | needed)
}

func (d *inlineDialog) layout(gtx layout.Context, a *App, l localization.Catalog) {
	f := &d.picker
	if d.app.Context != nil && d.app.Context.Err() != nil {
		d.finish(a, "USER_DECLINED")
		return
	}
	if !f.modal.Shown() {
		d.finish(a, "USER_DECLINED")
		return
	}
	if d.preview {
		d.layoutPreview(gtx, a, l)
		return
	}
	var chats []model.Chat
	for _, c := range a.store.Chats() {
		if d.allowed(a, c) {
			chats = append(chats, c)
		}
	}
	targets := f.recipients(gtx, chats, nil, l)
	ok := f.layout(gtx, l, targets, a.layoutAvatar)
	if !f.modal.Shown() {
		d.finish(a, "USER_DECLINED")
		return
	}
	if !ok || f.modal.closing {
		return
	}
	target := f.chosen[0]
	if !d.allowed(a, target) {
		f.modal.Toast(l.T("inline.switch_cant"))
		return
	}
	if d.choice == nil {
		if a.putInline(gtx, chatReturn{from: target}, a.inlineName(d.bot), d.query) {
			d.finish(a, "")
		}
		return
	}
	// Only after the user confirmed this recipient. Send waits for delivery,
	// unlike the composer's QueueMessage which returns after a local save.
	store, ok := a.store.(model.ComposerStore)
	if !ok {
		d.finish(a, "MESSAGE_SEND_FAILED")
		return
	}
	msg := model.OutgoingMessage{Inline: d.choice, RandomID: randomMessageID()}
	// A queued send may outlive the picker's one-minute timeout. Free the
	// window now and report the actual outcome while the Mini App is open.
	req := d.app
	d.dismiss(a)
	go func() {
		code := "MESSAGE_SEND_FAILED"
		defer func() { req.Result <- code }()
		defer crash.Recover("send prepared message", nil)
		err := store.Send(req.Context, target.ID, msg)
		if err == nil {
			code = ""
		} else if errors.Is(err, model.ErrInlineExpired) {
			code = "MESSAGE_EXPIRED"
		}
	}()
}

func (d *inlineDialog) layoutPreview(gtx layout.Context, a *App, l localization.Catalog) {
	f := &d.picker
	select {
	case r := <-d.loading:
		d.loading = nil
		d.choice, d.peers = r.message.Choice, r.message.Peers
		if r.err != nil && !errors.Is(r.err, model.ErrInlineExpired) {
			d.finish(a, "MESSAGE_SEND_FAILED")
			a.toast.Show(mediaErrorText(r.err))
			return
		}
		if r.err != nil || d.choice == nil || d.choice.Shown == nil {
			d.finish(a, "MESSAGE_EXPIRED")
			a.toast.Show(l.T("inline.expired"))
			return
		}
		m := *d.choice.Shown
		m.Outgoing, m.Date = true, gtx.Now
		m.ViaBotID, m.ViaBot = d.bot, d.choice.BotName
		d.shown = m
		d.row = newMessageRow(m, l, gtx.Now)
		for _, row := range m.Buttons {
			d.row.buttons = append(d.row.buttons, make([]surface, len(row)))
		}
	default:
	}
	if f.cancel.Clicked(gtx) {
		f.modal.Close()
	}
	if d.choice != nil && !f.modal.closing && f.confirm.Clicked(gtx) {
		d.choose(gtx, a)
		return
	}
	f.modal.confirms(&f.confirm.click)
	f.modal.Layout(gtx, false, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Max.X = min(gtx.Dp(420), gtx.Constraints.Max.X)
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		return f.modal.Card(gtx, func(gtx layout.Context) layout.Dimensions {
			sc := scheme(gtx)
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return label(gtx, l.T("inline.share_title"), token.TypestyleTitleMedium, sc.Surface.OnColor, 1)
				}), vspace(12),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					if d.choice == nil {
						return f.loader.centered(gtx, l, 32)
					}
					return label(gtx, l.Format("inline.share_about", map[string]string{"bot": "@" + d.choice.BotName}), token.TypestyleBodyMedium, sc.SurfaceVariant.OnColor, 0)
				}), vspace(12),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					if d.choice == nil {
						return layout.Dimensions{}
					}
					gtx.Constraints.Min.Y = 0
					gtx.Constraints.Max.Y = min(gtx.Constraints.Max.Y, gtx.Dp(360))
					return d.list.Layout(gtx, 1, func(gtx layout.Context, _ int) layout.Dimensions {
						// Show the actual outgoing bubble, including buttons, with its
						// interactions disabled. The bot's title or thumb can be unrelated.
						m, p := d.shown, a.history
						bubble := func(gtx layout.Context) layout.Dimensions { return p.bubble(gtx, d.row, m, 0, l, false) }
						if len(m.Buttons) > 0 {
							return p.withKeyboard(gtx.Disabled(), d.row, m, 0, l, bubble)
						}
						return bubble(gtx.Disabled())
					})
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.E.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return layout.Flex{}.Layout(gtx,
							layout.Rigid(func(gtx layout.Context) layout.Dimensions { return textButton(gtx, &f.cancel, l.T("history.cancel")) }),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								if d.choice == nil {
									return layout.Dimensions{}
								}
								return textButton(gtx, &f.confirm, l.T("inline.share_button"))
							}))
					})
				}),
			)
		}, defaultCardPadding)
	})
	if !f.modal.Shown() {
		d.finish(a, "USER_DECLINED")
	}
}
