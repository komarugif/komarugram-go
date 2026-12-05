// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"bytes"
	"context"
	"errors"
	"image"
	"time"

	"gioui.org/app"
	"gioui.org/io/system"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/paint"
	"gioui.org/unit"

	"gio-mw/defaults"
	"gio-mw/exp/appearance"
	"gio-mw/token"

	"komarugram/internal/appwindow"
	"komarugram/internal/crash"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

// A connected dApp's request is asked about in a window of its own, like
// the connect: a request the wallet did not answer is money asked of the
// user, not to be missed behind anything. The store decodes it — a kept
// session key opens it with no password, the account's password otherwise
// — and the window shows what the dApp asks, the confirm and the decline;
// the answer itself is the store's, claim and signature and sealed reply.

// walletDappResult is how a request's work reports back to its dialog.
type walletDappResult struct {
	ask  *model.WalletDappAsk
	err  error
	done bool
}

// walletDappDialog is one request the user is asked to answer.
type walletDappDialog struct {
	request model.WalletDappRequest
	store   model.WalletDappStore
	// reopen is called when an answer failed: the request is asked about
	// again, from its start.
	reopen   func()
	l        localization.Catalog
	password *textField
	confirm  surface
	decline  surface
	// results carries the open's and the answer's outcome; ask is the
	// decoded request once the open answered.
	results chan walletDappResult
	ask     *model.WalletDappAsk
	// phase is what the dialog waits for: the open, the password, the
	// user's answer, or its own end.
	phase  string
	status string
}

const (
	walletDappOpening = "opening"
	walletDappLocked  = "locked"
	walletDappAsked   = "asked"
	walletDappBusy    = "busy"
)

func newWalletDappDialog(request model.WalletDappRequest, store model.WalletDappStore, reopen func(), l localization.Catalog) *walletDappDialog {
	d := &walletDappDialog{
		request: request, store: store, reopen: reopen, l: l,
		password: newTextField('•', ""), results: make(chan walletDappResult, 4),
		phase: walletDappOpening,
	}
	d.open(nil)
	return d
}

// run takes one piece of the request's work to a goroutine of its own,
// reporting what it answered on the dialog's channel.
func (d *walletDappDialog) run(work func(context.Context) walletDappResult) {
	go func() {
		defer crash.Recover("dApp request", func(p *crash.Panic) {
			d.results <- walletDappResult{err: p, done: true}
		})
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		d.results <- work(ctx)
	}()
}

// open decodes the request: with the password when the session key was not
// kept, with none when it was.
func (d *walletDappDialog) open(password []byte) {
	d.phase, d.status = walletDappOpening, ""
	request := d.request
	d.run(func(ctx context.Context) walletDappResult {
		ask, err := d.store.WalletDappOpen(ctx, request, password)
		if err != nil {
			return walletDappResult{err: err, done: errors.Is(err, model.ErrWalletDappKeyNeeded)}
		}
		return walletDappResult{ask: &ask}
	})
}

// confirm answers the ask as asked; decline refuses it. One answer ends
// the dialog, however the store's work went.
func (d *walletDappDialog) answer(confirm bool, password []byte) {
	if d.ask == nil {
		return
	}
	d.phase, d.status = walletDappBusy, ""
	ask := *d.ask
	if !confirm {
		d.run(func(ctx context.Context) walletDappResult {
			return walletDappResult{done: true, err: d.store.WalletDappDecline(ctx, ask)}
		})
		return
	}
	d.run(func(ctx context.Context) walletDappResult {
		return walletDappResult{done: true, err: d.store.WalletDappConfirm(ctx, ask, password)}
	})
}

// Update takes what the user did and what the store answered.
func (d *walletDappDialog) Update(gtx layout.Context) bool {
	select {
	case result := <-d.results:
		switch {
		case result.ask != nil:
			d.ask = result.ask
			d.phase = walletDappAsked
			if result.ask.Kind == model.WalletDappUnsupported {
				d.status = result.ask.ErrorText
			}
			return true
		case errors.Is(result.err, model.ErrWalletDappKeyNeeded):
			d.phase = walletDappLocked
			return true
		case result.err != nil:
			// The work failed: the word of it stays until the window is
			// closed. An answer that failed is asked about again — the
			// request is still the user's to answer; an open that failed
			// is not, or the same broken request would return at once.
			if d.phase == walletDappBusy && d.reopen != nil {
				d.reopen()
			}
			d.phase, d.status = "failed", result.err.Error()
			return true
		case result.done:
			d.phase = "closed"
			return true
		}
		return true
	default:
	}
	if d.decline.click.Clicked(gtx) {
		d.answer(false, nil)
	}
	if d.status != "" && d.password.editor.Len() > 0 {
		d.status = ""
	}
	entered := d.password.Submitted(gtx)
	if d.confirm.click.Clicked(gtx) || entered {
		var password bytes.Buffer
		password.Grow(d.password.editor.Len())
		_, _ = d.password.editor.WriteTo(&password)
		d.password.Clear()
		switch d.phase {
		case walletDappLocked:
			d.open(password.Bytes())
		case walletDappAsked:
			if d.ask.Password && password.Len() == 0 {
				d.status = d.l.T("wallet.dapp_need_password")
				clear(password.Bytes())
				return true
			}
			d.answer(true, password.Bytes())
		}
		clear(password.Bytes())
	}
	return true
}

// abandon drops the ask without answering it: the request stays for the
// user to be asked about again, but the engine it held — and the phrase
// the password unlocked — is not held any longer.
func (d *walletDappDialog) abandon() {
	if d.ask != nil && d.store != nil {
		d.store.WalletDappAbandon(*d.ask)
	}
	d.ask = nil
}

// ended tells whether the dialog is finished: an answer that settled, or
// a request that is no more.
func (d *walletDappDialog) ended() bool {
	return d.phase == "closed"
}

// Layout draws the request the user is asked to answer.
func (d *walletDappDialog) Layout(gtx layout.Context) layout.Dimensions {
	gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(480))
	sc := scheme(gtx)
	children := []layout.FlexChild{
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return label(gtx, d.l.T("wallet.dapp_title"), token.TypestyleTitleMedium, sc.Surface.OnColor, 2)
		}),
		vspace(8),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			text := d.l.Format("wallet.dapp_topic_"+d.topicKey(), map[string]string{"dapp": d.request.Dapp})
			return label(gtx, text, token.TypestyleBodyMedium, sc.Surface.OnColor, 4)
		}),
	}
	if d.phase == walletDappOpening || d.phase == walletDappBusy {
		children = append(children, vspace(8), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return label(gtx, d.l.T("wallet.dapp_working"), token.TypestyleBodyMedium, sc.SurfaceVariant.OnColor, 4)
		}))
	} else if d.phase == walletDappLocked {
		children = append(children, vspace(12), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return d.password.Layout(gtx, d.l.T("wallet.dapp_password"), d.status != "" && d.password.editor.Len() == 0)
		}))
	} else if d.phase == walletDappAsked {
		children = append(children, d.askChildren(gtx, sc)...)
	}
	if d.status != "" {
		children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return label(gtx, d.status, token.TypestyleBodyMedium, sc.Error.Color, 2)
		}))
	}
	if d.phase == walletDappOpening || d.phase == walletDappBusy {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
	}
	children = append(children, vspace(12), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Spacing: layout.SpaceStart}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return textButton(gtx, &d.decline, d.l.T("wallet.dapp_decline"))
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return textButton(gtx, &d.confirm, d.l.T(d.confirmKey()))
			}),
		)
	}))
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
}

// topicKey is the request's own topic, or the decoded ask's kind once the
// request is open.
func (d *walletDappDialog) topicKey() string {
	if d.ask != nil {
		switch d.ask.Kind {
		case model.WalletDappSend:
			return "send"
		case model.WalletDappSign:
			return "sign"
		case model.WalletDappClose:
			return "disconnect"
		}
		return "unsupported"
	}
	switch d.request.Topic {
	case model.WalletDappSend:
		return "send"
	case model.WalletDappSign:
		return "sign"
	case model.WalletDappClose:
		return "disconnect"
	}
	return "unsupported"
}

func (d *walletDappDialog) confirmKey() string {
	if d.ask != nil {
		switch d.ask.Kind {
		case model.WalletDappSend, model.WalletDappSign:
			return "wallet.dapp_confirm"
		case model.WalletDappClose:
			return "wallet.dapp_disconnect"
		}
		return "wallet.dapp_answer"
	}
	return "wallet.dapp_open"
}

// askChildren draws what the decoded ask says: the messages of a transfer
// with what it costs, the text of a signData, the refusal an unsupported
// request is answered with.
func (d *walletDappDialog) askChildren(gtx layout.Context, sc *token.Scheme) []layout.FlexChild {
	if d.ask == nil {
		return nil
	}
	var children []layout.FlexChild
	switch d.ask.Kind {
	case model.WalletDappSend:
		total := uint64(0)
		for _, message := range d.ask.Messages {
			total += message.Amount
			major, minor := walletGrams(message.Amount)
			children = append(children, vspace(8),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return label(gtx, major+"."+minor+" Gram", token.TypestyleBodyLarge, sc.Surface.OnColor, 1)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return label(gtx, message.Destination, token.TypestyleBodySmall, sc.SurfaceVariant.OnColor, 1)
				}))
			if message.Comment != "" {
				children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return label(gtx, message.Comment, token.TypestyleBodySmall, sc.SurfaceVariant.OnColor, 2)
				}))
			}
		}
		if d.ask.Estimate > total {
			feeMajor, feeMinor := walletGrams(d.ask.Estimate - total)
			children = append(children, vspace(8), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return label(gtx, d.l.Format("wallet.dapp_fee", map[string]string{"fee": feeMajor + "." + feeMinor}), token.TypestyleBodyMedium, sc.SurfaceVariant.OnColor, 1)
			}))
		}
		if d.ask.Password {
			children = append(children, vspace(12), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return d.password.Layout(gtx, d.l.T("wallet.dapp_password"), d.status != "" && d.password.editor.Len() == 0)
			}))
		}
	case model.WalletDappSign:
		children = append(children, vspace(8), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return label(gtx, d.ask.Text, token.TypestyleBodyMedium, sc.Surface.OnColor, 4)
		}))
		if d.ask.Password {
			children = append(children, vspace(12), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return d.password.Layout(gtx, d.l.T("wallet.dapp_password"), d.status != "" && d.password.editor.Len() == 0)
			}))
		}
	case model.WalletDappUnsupported:
		children = append(children, vspace(8), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return label(gtx, d.l.T("wallet.dapp_unsupported"), token.TypestyleBodyMedium, sc.SurfaceVariant.OnColor, 4)
		}))
	}
	return children
}

// walletDappWindow is the request confirmation in a window of its own.
type walletDappWindow struct {
	w   *appwindow.Window
	app *App
	d   *walletDappDialog
	// theme follows the application's, as the host was last told it: the
	// dialog depends on nothing from the main window's content.
	theme      *token.Theme
	themeFonts uint64
	dark       bool
}

func (x *walletDappWindow) Theme(gtx layout.Context) *token.Theme {
	mode := x.app.themeMode()
	dark := mode == themeDark || mode == themeAuto && x.w.Appearance.Scheme() == appearance.Dark
	if v := defaults.FontsVersion(); x.theme == nil || v != x.themeFonts || dark != x.dark {
		x.themeFonts, x.dark = v, dark
		x.theme = defaults.NewTheme(gtx, appColors{}.scheme(dark))
	}
	x.w.SetFrameDark(dark)
	x.w.SetFrameColor(x.theme.Scheme.Surface.Color.AsNRGBA())
	return x.theme
}

func (x *walletDappWindow) Update(gtx layout.Context) {
	changed := x.d.Update(gtx)
	if x.d.ended() {
		x.w.Perform(system.ActionClose)
		return
	}
	if changed {
		x.resize(gtx)
	}
}

func (x *walletDappWindow) resize(gtx layout.Context) {
	height := walletDappHeight(gtx, x.d)
	x.w.Option(app.Size(unit.Dp(480), height))
}

func (x *walletDappWindow) Layout(gtx layout.Context) {
	paint.Fill(gtx.Ops, scheme(gtx).Surface.Color.AsNRGBA())
	layout.UniformInset(unit.Dp(24)).Layout(gtx, x.d.Layout)
}

// walletDappHeight lays the dialog out once, without showing it, and
// tells the height its window is to have.
func walletDappHeight(gtx layout.Context, d *walletDappDialog) unit.Dp {
	macro := op.Record(gtx.Ops)
	saved := gtx.Constraints
	gtx.Constraints = layout.Constraints{
		Min: image.Pt(0, 0),
		Max: image.Pt(gtx.Dp(480)-gtx.Dp(24)*2, gtx.Dp(4096)),
	}
	dims := d.Layout(gtx)
	gtx.Constraints = saved
	macro.Stop() // measured, not drawn
	return unit.Dp(float32(dims.Size.Y+gtx.Dp(24)*2) / gtx.Metric.PxPerDp)
}

// watchWalletDappRequests opens a window for each request of a connected
// dApp as it arrives, one at a time: a request the wallet did not answer
// is money asked of the user, not to be missed behind anything. A request
// the window was opened for is not opened again — it was answered, or it
// is gone — whatever the list says of it later.
func (a *App) watchWalletDappRequests(gtx layout.Context) {
	store, ok := a.store.(model.WalletDappStore)
	if !ok {
		return
	}
	requests := store.WalletDappRequests()
	for _, request := range requests {
		key := walletDappKey{request.SessionID, request.MsgID}
		if a.dappSeen[key] || a.dappWindow != nil || a.openWindow == nil {
			continue
		}
		a.dappSeen[key] = true
		l := a.catalog()
		dialog := newWalletDappDialog(request, store, func() { delete(a.dappSeen, key) }, l)
		a.dappWindow = dialog
		a.openWindow(appwindow.Spec{
			Options: appwindow.Options{
				Title: l.T("wallet.dapp_title"), Width: unit.Dp(480),
				Height: walletDappHeight(gtx, dialog), TopMost: true, QuitOnEscape: true,
				Locale: a.Locale(),
			},
			Build: func(w *appwindow.Window) appwindow.Content {
				return &walletDappWindow{w: w, app: a, d: dialog}
			},
			// Closing the window leaves the request: the store keeps it,
			// and it is not asked about twice.
			Closed: func() {
				a.dappWindow = nil
			},
		})
		return
	}
}

// walletDappKey names one request of one dApp's session.
type walletDappKey struct {
	sessionID int64
	msgID     int
}
