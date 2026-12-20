// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/mockstore"
	"komarugram/internal/messenger/model"

	"gioui.org/gpu/headless"
	"gioui.org/io/input"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
)

// TestLinksEditActivatesAndOrdersUsernames is the channel's links made
// active and put in another order from its info: what Fragment's message
// tells the owner of a channel to do with a collectible username it sold.
func TestLinksEditActivatesAndOrdersUsernames(t *testing.T) {
	skipFrames(t)
	for _, tc := range []struct {
		name   string
		width  int
		source pointer.Source
	}{
		{"one-line", 760, pointer.Mouse},
		{"wrapped", 265, pointer.Touch},
	} {
		t.Run(tc.name, func(t *testing.T) {
			testProfileLinkGesture(t, tc.name, image.Pt(tc.width, 660), tc.source)
		})
	}
}

func testProfileLinkGesture(t *testing.T, variant string, size image.Point, source pointer.Source) {
	now := time.Now()
	store := mockstore.New(now, 0)
	var router input.Router
	var ops op.Ops
	var images imageOps
	p := newChatInfo(store, &images, func() {})
	defer p.Destroy()
	p.Open(model.Chat{ID: 8, Title: "Material Design", Kind: model.KindChannel})
	l := localization.For("en")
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
	waitFor(t, "channel profile", frame, func() bool {
		return p.linksShown() && p.modal.Entered() && !p.loading
	})
	p.list.Position.Offset = 90
	frame()
	dir := os.Getenv("PROFILE_PNG_DIR")
	var win *headless.Window
	if dir != "" {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		var err error
		win, err = headless.NewWindow(size.X, size.Y)
		if err != nil {
			t.Fatal(err)
		}
		defer win.Release()
	}
	capture := func(stage string) {
		if win != nil {
			saveInfoFrame(t, win, &ops, size, filepath.Join(dir, "profile-links-"+variant+"-"+stage+".png"))
		}
	}
	// The profile card also names the main username. The chip is the later
	// label. Text bounds can span the column, so aim inside the first glyph.
	target := func(label string) image.Point {
		t.Helper()
		found := semanticsOf(&router).labeled(label)
		if len(found) == 0 {
			t.Fatalf("no visible %q", label)
		}
		return found[len(found)-1].Desc.Bounds.Min.Add(image.Pt(8, 8))
	}
	point := func(kind pointer.Kind, at image.Point) {
		buttons := pointer.ButtonPrimary
		if kind == pointer.Release {
			buttons = 0
		}
		router.Queue(pointer.Event{Kind: kind, Source: source, Position: layout.FPt(at), Buttons: buttons})
		frame()
	}
	click := func(at image.Point) {
		point(pointer.Press, at)
		point(pointer.Release, at)
	}
	click(target(l.T("info.links_edit")))
	if !p.links.editing {
		t.Fatal("edit did not open")
	}
	a, b := target("@material_design"), target("@komaru_gram")
	save := target(l.T("info.links_done"))
	if save.Y < b.Y-16 || (save.Y <= b.Y+16 && save.X <= b.X) {
		t.Fatalf("Done at %v overlaps the links ending at %v", save, b)
	}
	capture("edit")
	click(b)
	if len(p.links.links) != 2 || !p.links.links[1].Active {
		t.Fatal("inactive link did not activate")
	}
	offset := p.list.Position.Offset
	point(pointer.Press, a)
	if got := target(l.T("info.links_done")); got != save {
		t.Fatalf("press moved Done from %v to %v", save, got)
	}
	point(pointer.Move, a.Add(image.Pt(12, 0)))
	capture("pressed")
	point(pointer.Move, b)
	outside := image.Pt(a.X, 36) // Back over the profile header, on the original chip's side.
	point(pointer.Move, outside)
	frame()
	frame()
	movingA, movingB := target("@material_design"), target("@komaru_gram")
	capture("outside")
	point(pointer.Release, outside)
	now = now.Add(time.Second)
	frame()
	capture("dropped")
	checkTravel := func(start, middle, end image.Point) {
		t.Helper()
		rect := image.Rectangle{Min: start, Max: end}.Canon()
		rect.Max = rect.Max.Add(image.Pt(1, 1))
		if middle == start || middle == end || !middle.In(rect) {
			t.Fatalf("expected a frame between %v and %v, got %v over the header", start, end, middle)
		}
	}
	checkTravel(a, movingA, target("@material_design"))
	checkTravel(b, movingB, target("@komaru_gram"))
	if p.list.Position.Offset != offset {
		t.Fatal("drag scrolled the profile")
	}
	want := []model.Username{{Name: "komaru_gram", Collectible: true, Active: true}, {Name: "material_design", Collectible: true, Active: true}}
	if !slices.Equal(p.links.links, want) {
		t.Fatalf("links after drop: %+v", p.links.links)
	}
	click(target(l.T("info.links_done")))
	if p.links.editing {
		t.Fatal("Done did not close the editor")
	}
	waitFor(t, "profile with saved link order", frame, func() bool { return slices.Equal(p.profile.Usernames, want) })
	profile, err := store.PeerProfile(t.Context(), 8)
	if err != nil || !slices.Equal(profile.Usernames, want) {
		t.Fatalf("stored links: %+v (%v)", profile.Usernames, err)
	}
}

// The main username already has its own profile card. The first collectible
// assigned on Fragment may still be inactive when its owner opens the info.
func TestLinksEditFirstInactiveCollectible(t *testing.T) {
	skipFrames(t)
	var images imageOps
	p := newChatInfo(mockstore.New(time.Now(), 0), &images, func() {})
	defer p.Destroy()
	p.Open(model.Chat{ID: 8, Title: "Material Design", Kind: model.KindChannel})
	var router input.Router
	var ops op.Ops
	l := localization.For("en")
	size := image.Pt(760, 660)
	now := time.Now()
	frame := func() {
		settleBubble()
		now = now.Add(frameStep)
		ops.Reset()
		gtx := sharedContext(&ops, size)
		gtx.Now, gtx.Source = now, router.Source()
		p.Layout(gtx, l, true)
		router.Frame(&ops)
	}
	waitFor(t, "channel profile", frame, func() bool {
		return p.profileResult == nil && p.linksShown() && p.modal.Entered()
	})
	p.profile.Usernames = []model.Username{
		{Name: p.chatUsername(), Active: true},
		{Name: "komaru_gram", Collectible: true},
	}
	frame()
	if dir := os.Getenv("PROFILE_PNG_DIR"); dir != "" {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		win, err := headless.NewWindow(size.X, size.Y)
		if err != nil {
			t.Fatal(err)
		}
		defer win.Release()
		saveInfoFrame(t, win, &ops, size, filepath.Join(dir, "profile-first-inactive.png"))
	}
	clickLabel(t, &router, l.T("info.links_edit"), 0)
	frame()
	if !p.links.editing || p.chips["komaru_gram"] == nil {
		t.Fatal("the edit button did not reveal the inactive collectible")
	}
}

// TestLinksEditIsNotOfferedForAnotherOneChannel keeps the edit of the
// links to the channels the account may edit: another one's collectible
// username cannot be turned off from its info.
func TestLinksEditIsNotOfferedForAnotherOneChannel(t *testing.T) {
	store := mockstore.New(time.Now(), 0)
	var images imageOps
	p := newChatInfo(store, &images, func() {})
	defer p.Destroy()
	p.Open(model.Chat{ID: 4, Title: "Новости Go", Kind: model.KindChannel, Members: 48210})
	until := time.Now().Add(3 * time.Second)
	for p.profileResult != nil && time.Now().Before(until) {
		p.drainProfile()
		time.Sleep(time.Millisecond)
	}
	if p.linksShown() {
		t.Fatal("the links of a channel of another one are offered for editing")
	}
}

// TestRenderProfileLinksEdit saves the channel's links in the edit, in a
// light theme and a dark one, for looking at them:
//
//	go run ./cmd/render-all -only profile-links
func TestRenderProfileLinksEdit(t *testing.T) { rendering(t, profileLinksEditRender) }

func profileLinksEditRender(t *testing.T) {
	dir := os.Getenv("PROFILE_PNG_DIR")
	if dir == "" {
		t.Skip("set PROFILE_PNG_DIR to a directory")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, dark := range []bool{false, true} {
		name := "profile-links-edit.png"
		if dark {
			name = "profile-links-edit-dark.png"
		}
		renderProfileLinksEdit(t, filepath.Join(dir, name), dark)
	}
}

func renderProfileLinksEdit(t *testing.T, name string, dark bool) {
	t.Helper()
	store := mockstore.New(time.Now(), 0)
	var images imageOps
	p := newChatInfo(store, &images, func() {})
	defer p.Destroy()
	p.drawAvatar = func(gtx layout.Context, _ int64, _ model.ChatKind, _ string, size unit.Dp) layout.Dimensions {
		side := image.Pt(gtx.Dp(size), gtx.Dp(size))
		paint.FillShape(gtx.Ops, scheme(gtx).Tertiary.Color.AsNRGBA(), clip.Ellipse{Max: side}.Op(gtx.Ops))
		return layout.Dimensions{Size: side}
	}
	p.Open(model.Chat{ID: 8, Title: "Material Design", Kind: model.KindChannel})
	awaitShared(t, p)
	until := time.Now().Add(3 * time.Second)
	for p.profileResult != nil && time.Now().Before(until) {
		p.drainProfile()
		time.Sleep(time.Millisecond)
	}
	if !p.linksShown() {
		t.Fatal("the links of a channel the account manages are not offered for editing")
	}
	p.beginLinks()
	l := localization.For("ru")
	renderInfoFrames(t, name, image.Pt(800, 1000), dark, &images, func(gtx layout.Context) {
		fillRect(gtx, scheme(gtx).Surface.Color, gtx.Constraints.Max)
		p.Layout(gtx, l, false)
	})
}
