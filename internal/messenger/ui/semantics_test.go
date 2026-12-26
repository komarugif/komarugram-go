// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"slices"
	"testing"
	"time"

	"gioui.org/io/input"
	"gioui.org/io/semantic"
	"gioui.org/op"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/mockstore"
	"komarugram/internal/messenger/model"
)

// The trees of the screens a reader is told of, with the controls each
// must hold. A subtree has been lost from the tree before while its
// buttons still took clicks — the wallet card over the profile, when a
// handler on the root that took only keys dropped the root's node — and
// these catch a loss of the kind: a control missing, or no longer a
// button, or no longer taking a click.

// The wallet card the profile's balance pill opens tells all its
// buttons, as the Money section's card does.
func TestSemanticsWalletProfileCard(t *testing.T) {
	skipFrames(t)
	var router input.Router
	var ops op.Ops
	var images imageOps
	p := newChatInfo(mockstore.New(time.Now(), 0), &images, func() {})
	defer p.Destroy()
	p.Open(model.Chat{ID: 2, Title: "Анна Смирнова", Kind: model.KindUser})
	l := localization.For("en")
	size := image.Pt(760, 660)
	now := time.Now()
	frame := func() {
		settleBubble()
		now = now.Add(frameStep)
		ops.Reset()
		gtx := sharedContext(&ops, size)
		gtx.Now, gtx.Source = now, router.Source()
		images.BeginFrame()
		fillRect(gtx, scheme(gtx).Surface.Color, size)
		p.Layout(gtx, l, true)
		images.EndFrame()
		router.Frame(&ops)
	}
	waitFor(t, "the profile with its wallet card", frame, func() bool {
		return p.profile.WalletCard != nil && p.balance.slot.Dy() > 0 && p.modal.Entered()
	})
	requireSemantics(t, semanticsOf(&router),
		semanticWant{semantic.Button, l.T("info.wallet_balance")},
		semanticWant{semantic.Button, l.T("audio.close")},
	)
	clickLabel(t, &router, l.T("info.wallet_balance"), 0)
	frame()
	v := p.walletCard
	if v == nil {
		t.Fatal("the balance pill did not open the card")
	}
	waitFor(t, "the card at its place", frame, func() bool {
		f := v.frame(now)
		return f.done && !f.clip && f.lift >= 1 && f.dim >= 1
	})
	requireSemantics(t, semanticsOf(&router),
		semanticWant{semantic.Button, l.T("wallet.balance_copy_hint")},
		semanticWant{semantic.Button, l.T("wallet.receive_copy_hint")},
		semanticWant{semantic.Button, l.T("wallet.card_qr")},
		semanticWant{semantic.Button, l.T("wallet.open_explorer")},
		semanticWant{semantic.Button, l.T("wallet.send")},
	)
}

// The Money section tells its card's buttons, its keys entry and its
// tabs, the tab shown selected.
func TestSemanticsMoneySection(t *testing.T) {
	h := newWalletApp(t, image.Pt(760, 900))
	l := h.app.catalog()
	_, tree := h.page()
	requireSemantics(t, tree,
		semanticWant{semantic.Button, l.T("wallet.balance_copy_hint")},
		semanticWant{semantic.Button, l.T("wallet.receive_copy_hint")},
		semanticWant{semantic.Button, l.T("wallet.add_funds")},
		semanticWant{semantic.Button, l.T("wallet.open_explorer")},
		semanticWant{semantic.Button, l.T("wallet.send")},
		semanticWant{semantic.Button, l.T("wallet.keys_title")},
		semanticWant{semantic.Button, l.T("wallet.rows_title")},
		semanticWant{semantic.Button, l.T("wallet.rows_collectibles")},
	)
	if !tree.control(t, semantic.Button, l.T("wallet.rows_title")).Desc.Selected {
		t.Error("the tab shown is not selected")
	}
}

// The window, as the client draws it: the sidebar's sections, the chat
// list's rows, the open chat's header and composer, and the settings'
// rows, switches and radio buttons are named, and tell which is chosen.
func TestSemanticsWindow(t *testing.T) {
	h := newWalletApp(t, image.Pt(1100, 900))
	a := h.app
	l := a.catalog()
	var router input.Router
	draw := func() {
		gtx := h.context()
		gtx.Source = router.Source()
		a.window.Motion.Frame(gtx)
		a.Update(gtx)
		a.Layout(gtx)
		router.Frame(gtx.Ops)
	}
	settle := func(what string, done func(semanticTree) bool) semanticTree {
		t.Helper()
		var tree semanticTree
		waitFor(t, what, func() {
			h.now = h.now.Add(tabSwitchDuration)
			draw()
		}, func() bool {
			tree = semanticsOf(&router)
			return done(tree)
		})
		return tree
	}
	has := func(class semantic.ClassOp, label string) func(semanticTree) bool {
		return func(s semanticTree) bool { return len(s.controls(class, label)) > 0 }
	}

	a.openSection(h.context(), folderSection(0, false))
	chat, ok := chatByID(a.folderDialogs(), 2)
	if !ok {
		t.Fatal("the demo has no chat 2")
	}
	tree := settle("the chat list", has(semantic.Button, l.ChatTitle(chat)))
	requireSemantics(t, tree,
		semanticWant{semantic.Button, l.T("nav.all")},
		semanticWant{semantic.Button, l.ChatTitle(chat)},
		semanticWant{semantic.Button, l.T("stories.my")},
	)
	if !tree.control(t, semantic.Button, l.T("nav.all")).Desc.Selected {
		t.Error("All Chats, the section shown, is not selected")
	}

	a.open(chatPick{ID: chat.ID})
	tree = settle("the open chat", has(semantic.Editor, l.T("composer.message")))
	requireSemantics(t, tree,
		semanticWant{semantic.Editor, l.T("composer.message")},
		semanticWant{semantic.Button, l.T("info.open_avatar")},
	)
	if rows := tree.controls(semantic.Button, l.ChatTitle(chat)); len(rows) < 2 {
		// The row in the list, selected, and the chat's header.
		t.Errorf("%d buttons named %q, want the row and the header:\n%s", len(rows), l.ChatTitle(chat), tree)
	} else if !slices.ContainsFunc(rows, func(n input.SemanticNode) bool { return n.Desc.Selected }) {
		t.Errorf("the open chat's row is not selected:\n%s", tree)
	}

	a.openSection(h.context(), section{kind: sectionSettings})
	tree = settle("the settings", has(semantic.Button, l.T("settings.appearance")))
	requireSemantics(t, tree,
		semanticWant{semantic.Button, l.T("settings.appearance")},
		semanticWant{semantic.Button, l.T("settings.privacy")},
	)
	h.size.Y = 2700
	a.settings.show(settingsAppearance)
	tree = settle("the appearance", has(semantic.RadioButton, l.T("settings.theme_light")))
	requireSemantics(t, tree,
		semanticWant{semantic.Button, l.T("settings.back")},
		semanticWant{semantic.RadioButton, l.T("settings.theme_light")},
		semanticWant{semantic.RadioButton, l.T("settings.theme_dark")},
	)
	h.size.Y = 2500
	a.settings.show(settingsVisibility)
	tree = settle("the visibility", has(semantic.Switch, l.T("ghost.title")))
	requireSemantics(t, tree,
		semanticWant{semantic.Switch, l.T("ghost.title")},
		semanticWant{semantic.CheckBox, l.T("ghost.online")},
	)
	for _, later := range []bool{true, false} {
		name := map[bool]string{true: "ghost.send_later", false: "ghost.send_now"}[later]
		clickControlLabel(t, &router, semantic.RadioButton, l.T(name), 0)
		settle("the choice of "+name, func(s semanticTree) bool {
			return a.visibility().Ghost.SendLater == later && s.control(t, semantic.RadioButton, l.T(name)).Desc.Selected
		})
	}
}
