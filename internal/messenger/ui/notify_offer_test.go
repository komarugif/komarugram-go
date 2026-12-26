// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gio-mw/defaults/schemes"
	"gio-mw/wdk"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/preferences"
	"komarugram/internal/notify"
)

// The offer comes once, after the window has been there for a while and not
// over another dialog; the browser is asked only when the user agrees.
func TestNotifyOffer(t *testing.T) {
	prefs := preferences.Notify{Desktop: true}
	allowed, asked := notify.Askable, 0
	s := newNotifySettings()
	s.get = func() preferences.Notify { return prefs }
	s.set = func(n preferences.Notify) { prefs = n }
	s.allowed = func() notify.Permission { return allowed }
	s.ask = func() { asked++ }
	now := time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)
	frame := func(o *notifyOffer, after time.Duration, busy bool) {
		now = now.Add(after)
		gtx := layout.Context{Ops: new(op.Ops), Now: now, Constraints: layout.Exact(image.Pt(600, 900)), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Values: map[string]any{}}
		wdk.InitMaterialThemeInContext(gtx, testTheme(gtx, schemes.SchemeBaselineLight()))
		o.Update(gtx, s, busy)
		o.Layout(gtx, s, localization.For("en"))
	}

	o := newNotifyOffer()
	frame(o, 0, false)
	if o.modal.Shown() {
		t.Error("the offer comes at once")
	}
	frame(o, notifyOfferDelay, true)
	if o.modal.Shown() {
		t.Error("the offer comes over another dialog")
	}
	frame(o, time.Second, false)
	if !o.modal.Shown() || asked != 0 {
		t.Fatalf("shown %v, asked %d", o.modal.Shown(), asked)
	}
	o.answer(s, prefs, false)
	if !prefs.Offered || asked != 0 {
		t.Errorf("refused: offered %v, asked %d", prefs.Offered, asked)
	}
	again := newNotifyOffer()
	frame(again, 0, false)
	frame(again, notifyOfferDelay, false)
	if again.modal.Shown() {
		t.Error("the offer comes back after a refusal")
	}

	prefs.Offered = false
	o = newNotifyOffer()
	frame(o, 0, false)
	frame(o, notifyOfferDelay, false)
	o.answer(s, prefs, true)
	if asked != 1 {
		t.Errorf("agreed: asked %d times", asked)
	}

	prefs.Offered, allowed = false, notify.Denied
	o = newNotifyOffer()
	frame(o, 0, false)
	frame(o, notifyOfferDelay, false)
	if o.modal.Shown() {
		t.Error("the offer comes where the browser has refused")
	}
}

// TestRenderNotifyPermission draws what a browser's client shows of its
// permission: the offer, and the settings before it is given.
func TestRenderNotifyPermission(t *testing.T) { rendering(t, notifyPermissionRender) }

func notifyPermissionRender(t *testing.T) {
	dir := os.Getenv("NOTIFY_PNG_DIR")
	if dir == "" {
		t.Skip("set NOTIFY_PNG_DIR to a directory")
	}
	draw := func(lang, name string, p notify.Permission) {
		l := localization.For(lang)
		s := newNotifySettings()
		s.get = func() preferences.Notify { return preferences.Notify{Desktop: true, Background: true} }
		s.allowed = func() notify.Permission { return p }
		size := image.Pt(560, 320)
		if p == notify.Granted {
			size.Y = 820
		}
		renderFrames(t, size, filepath.Join(dir, lang+"-notify-"+name+".png"), func(gtx layout.Context) {
			layout.UniformInset(16).Layout(gtx, func(gtx layout.Context) layout.Dimensions { return s.Layout(gtx, l, 1) })
		})
		if p != notify.Askable {
			return
		}
		o := newNotifyOffer()
		o.at = time.Unix(0, 1)
		renderFrames(t, image.Pt(560, 360), filepath.Join(dir, lang+"-notify-offer"+strings.TrimPrefix(name, "askable")+".png"), func(gtx layout.Context) {
			o.Update(gtx, s, false)
			o.Layout(gtx, s, l)
		})
	}
	for _, lang := range []string{"ru", "en"} {
		for name, p := range map[string]notify.Permission{"askable": notify.Askable, "denied": notify.Denied, "unsupported": notify.Unsupported} {
			draw(lang, name, p)
		}
		func() {
			defer func(was bool) { notifyAndroid = was }(notifyAndroid)
			notifyAndroid = true
			draw(lang, "askable-android", notify.Askable)
			draw(lang, "allowed-android", notify.Granted)
		}()
	}
}
