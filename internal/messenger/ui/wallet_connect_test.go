// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"testing"
	"time"

	"gio-mw/defaults/schemes"
	"gio-mw/wdk"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/miniapps"
	"komarugram/internal/messenger/model"
)

// walletConnectFrame draws one frame of a connect's dialog, as the window
// that carries it does, on a context of the test's own.
func walletConnectFrame() (func(*walletConnectDialog), func()) {
	ops := new(op.Ops)
	gtx := layout.Context{
		Ops:         ops,
		Now:         time.Now(),
		Constraints: layout.Exact(image.Pt(480, 560)),
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Values:      map[string]any{},
	}
	return func(d *walletConnectDialog) {
		wdk.InitMaterialThemeInContext(gtx, testTheme(gtx, schemes.SchemeBaselineLight()))
		gtx.Now = gtx.Now.Add(time.Second / 60)
		d.Update(gtx)
		d.Layout(gtx)
	}, func() { _ = ops }
}

// The dialog a dApp's connect is confirmed on asks for the account's
// password, answers the runner with it, and refuses the connect when the
// window is closed instead.
func TestWalletConnectDialog(t *testing.T) {
	skipFrames(t)
	frame, stop := walletConnectFrame()
	defer stop()
	answered := make(chan miniapps.WalletConnectAnswer, 1)
	d := newWalletConnectDialog(walletConnectAsk{
		ask: miniapps.WalletConnect{WalletConnectPrompt: model.WalletConnectPrompt{
			Dapp: "Fragment", Domain: "fragment.com",
			Address: "0QDVFpbPruKp0vUAhGl9TtYsj5T1q9KfEhy84ebLMNCypC2Z",
			Proof:   true,
		}},
		answer: func(a miniapps.WalletConnectAnswer) { answered <- a },
	}, localization.For("en"))
	frame(d)

	// The connect needs the account's password; an empty one says so and
	// answers nothing.
	d.connect.click.Click()
	frame(d)
	select {
	case <-answered:
		t.Fatal("the connect went on without a password")
	default:
	}
	if d.status == "" {
		t.Error("the dialog did not say the password was needed")
	}

	// With the password typed, the connect goes on with it.
	d.password.editor.Insert("the account's password")
	d.connect.click.Click()
	frame(d)
	select {
	case a := <-answered:
		if !a.Allow || string(a.Password) != "the account's password" {
			t.Fatalf("answered %+v", a)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the dialog did not answer")
	}
	if !d.answered {
		t.Error("the dialog stayed after its answer")
	}

	// Refusing after the answer is not answering twice.
	d.decline()
	select {
	case <-answered:
		t.Error("the dialog answered twice")
	default:
	}
}

// Refusing the connect — closing the window, or its cancel — answers with
// no password, which sends nothing.
func TestWalletConnectDialogRefused(t *testing.T) {
	skipFrames(t)
	frame, stop := walletConnectFrame()
	defer stop()
	answered := make(chan miniapps.WalletConnectAnswer, 1)
	d := newWalletConnectDialog(walletConnectAsk{
		ask: miniapps.WalletConnect{WalletConnectPrompt: model.WalletConnectPrompt{
			Dapp: "Fragment", Domain: "fragment.com",
		}},
		answer: func(a miniapps.WalletConnectAnswer) { answered <- a },
	}, localization.For("en"))
	frame(d)

	d.decline()
	select {
	case a := <-answered:
		if a.Allow || len(a.Password) != 0 {
			t.Fatalf("refused with %+v", a)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the dialog did not answer")
	}
}
