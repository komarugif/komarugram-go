// SPDX-License-Identifier: Unlicense OR MIT

package miniapp

import (
	"context"
	"errors"
	"image"
	"image/color"
)

// ErrNoWebView means this platform has no web view to host a site in.
var ErrNoWebView = errors.New("no web view to host a site in")

// EmbedState is where the embedded webview's page is: its URL, and whether
// it can go back or forward in its history.
type EmbedState struct {
	URL                 string
	CanBack, CanForward bool
}

// Embed is a site shown inside a window of the application's own, hosted
// by WebView2 on Windows, WebKit on macOS, a browser on X11 or, for the
// pages of a Bridge (View), the WebView of Android. The caller places
// it over the window it is embedded in, in the coordinates of that
// window's client area, physical pixels, and hides it while it would draw
// something over it: nothing the window draws can cover the webview.
//
// The webview comes up on its own: OpenEmbedded returns before it is
// there, and what is asked of the Embed before it is — its bounds, its
// visibility, its page — is kept for when it is. The caller learns where
// that is by Ready, Err and Done.
type Embed struct {
	driver embedDriver
}

// embedDriver is the platform's own part of an embedded webview.
type embedDriver interface {
	setBounds(rect image.Rectangle)
	setVisible(on bool)
	navigate(url string)
	back()
	forward()
	reload()
	state() EmbedState
	ready() bool
	failure() error
	close()
	done() <-chan struct{}
}

// Embedded reports whether a site can be shown inside a window of the
// application's own on this platform. Whether the machine has the webview
// to run it is EmbeddedRuntime.
func Embedded() bool { return embeddedOK }

// EmbeddedRuntime reports whether this machine can host a site inside a
// window of the application's own, and known says whether that is known
// yet: the webview is looked for on its own, by EmbeddedRuntimeSearch,
// which does not wait. Where it is known and not there, sites open the way
// they do without the embedded webview.
func EmbeddedRuntime() (ok, known bool) { return embeddedRuntime() }

// EmbeddedRuntimeSearch starts looking for the webview that EmbeddedRuntime
// reports of, if it has not been looked for already. The answer comes to
// whoever asks next, once it is there.
func EmbeddedRuntimeSearch() { embeddedRuntimeSearch() }

// OpenEmbedded opens url, on the profile of sites kept in root (Sites),
// inside the window whose native handle is parent,
// over bounds, in that window's client area, telling onNavigated of every
// page the webview moves to, on the webview's own thread. The webview is
// brought up on that thread, which talks to the window's: the window's own
// thread must keep handling events while it comes up, and OpenEmbedded
// does not wait for it. It returns an error only where no webview could
// be started at all, and the caller opens the site the other way it does.
func OpenEmbedded(ctx context.Context, root, url string, parent uintptr, bounds image.Rectangle, onNavigated func(state EmbedState)) (*Embed, error) {
	if parent == 0 {
		return nil, errors.New("no native window to host a site in")
	}
	driver, err := openEmbedded(ctx, root, url, parent, bounds, onNavigated)
	if err != nil {
		return nil, err
	}
	return &Embed{driver: driver}, nil
}

// SetBounds moves and sizes the webview over rect, in the client area of
// the window it is embedded in.
func (e *Embed) SetBounds(rect image.Rectangle) { e.driver.setBounds(rect) }

// SetCorner rounds the bottom corners of a page that lies at the bottom of a
// card of the window's, where the platform can: on Android.
func (e *Embed) SetCorner(radius int) {
	if d, ok := e.driver.(interface{ setCorner(radius int) }); ok {
		d.setCorner(radius)
	}
}

// SetBackground is the color a page that has none is on, where the platform
// can: on Android.
func (e *Embed) SetBackground(c color.NRGBA) {
	if d, ok := e.driver.(interface{ setBackground(color.NRGBA) }); ok {
		d.setBackground(c)
	}
}

// SetVisible shows or hides the webview without closing its page: hidden,
// it lets the window draw where it was, covered by nothing.
func (e *Embed) SetVisible(on bool) { e.driver.setVisible(on) }

// Navigate opens url in the embedded webview.
func (e *Embed) Navigate(url string) { e.driver.navigate(url) }

// Back and Forward go one page back or forward in the webview's history,
// Reload loads the page it is on again. They do nothing while the webview
// is not up.
func (e *Embed) Back()    { e.driver.back() }
func (e *Embed) Forward() { e.driver.forward() }
func (e *Embed) Reload()  { e.driver.reload() }

// State is where the embedded webview's page is, as its last navigation
// told: what the panel of the site draws its controls by.
func (e *Embed) State() EmbedState { return e.driver.state() }

// Ready reports whether the webview is up and showing its page. What was
// asked of it before it was is kept and applied as it comes up.
func (e *Embed) Ready() bool { return e.driver.ready() }

// Err is why the webview never came up, or nil while it is coming or it
// is there.
func (e *Embed) Err() error { return e.driver.failure() }

// Close ends the webview: its window and its page go, also while it is
// still coming up.
func (e *Embed) Close() { e.driver.close() }

// Done is closed once the embedded webview has gone.
func (e *Embed) Done() <-chan struct{} { return e.driver.done() }
