// SPDX-License-Identifier: Unlicense OR MIT

// Package appicon gives the application's icons at the sizes windows and the
// tray show them, and tells which of them is worn on a day.
package appicon

import (
	"bytes"
	"image"
	"image/draw"
	"image/png"
	"runtime"
	"slices"
	"time"

	"github.com/srwiley/oksvg"
	"github.com/srwiley/rasterx"

	"komarugram/assets"
	"komarugram/pkg/resample"
)

const (
	// Auto is Default, and NewYear from December 1 to January 1. It is a
	// choice of the user's, not an icon.
	Auto = ""
	// Default is logo_round.png, and NewYear the same in the snow.
	Default = "default"
	NewYear = "newyear"
)

// Choices are what the settings offer, in their order.
var Choices = []string{Auto, Default, NewYear}

// Offered reports whether the icon can be chosen here: where the window gives
// it, on X11, Wayland and Windows, and in Android's launcher.
func Offered() bool {
	switch runtime.GOOS {
	case "linux", "freebsd", "android", "windows":
		return true
	}
	return false
}

// Resolve is the icon of a choice at now.
func Resolve(choice string, now time.Time) string {
	switch choice {
	case Default, NewYear:
		return choice
	}
	if now.Month() == time.December || now.Month() == time.January && now.Day() == 1 {
		return NewYear
	}
	return Default
}

// WindowSizes are the sizes a window's icon is given in, from the taskbar's
// 16 pixels to a task switcher's large icons.
var WindowSizes = []int{16, 24, 32, 48, 64, 128, 256}

// Images returns the default icon at each size, square. What is built into a
// package has it in any month.
func Images(sizes ...int) []*image.NRGBA {
	return ImagesOf(Default, sizes...)
}

// ImagesOf returns the icon called name at each size, square. It is decoded
// once per call and not kept.
func ImagesOf(name string, sizes ...int) []*image.NRGBA {
	file := assets.LogoRound
	if name == NewYear {
		file = assets.LogoRoundNewYear
	}
	logo, err := png.Decode(bytes.NewReader(file))
	if err != nil {
		// The logo is built in: a test decodes it.
		panic(err)
	}
	out := make([]*image.NRGBA, len(sizes))
	// Each size is scaled from the smallest image made so far that is at
	// least twice as large, or from the logo: as sharp, and the large logo
	// is filtered once instead of for every size.
	order := make([]int, len(sizes))
	for i := range order {
		order[i] = i
	}
	slices.SortFunc(order, func(a, b int) int { return sizes[b] - sizes[a] })
	var made []*image.RGBA
	for _, i := range order {
		size := sizes[i]
		var src image.Image = logo
		for _, m := range made {
			if m.Rect.Dx() >= 2*size {
				src = m
			}
		}
		b := src.Bounds()
		fit := resample.Fit(b.Dx(), b.Dy(), image.Pt(size, size), false)
		scaled := resample.Resize(src, fit.X, fit.Y)
		made = append(made, scaled)
		im := image.NewNRGBA(image.Rect(0, 0, size, size))
		at := image.Pt((size-fit.X)/2, (size-fit.Y)/2)
		draw.Draw(im, scaled.Bounds().Add(at), scaled, image.Point{}, draw.Src)
		out[i] = im
	}
	return out
}

// Image returns the default icon size pixels square.
func Image(size int) *image.NRGBA {
	return Images(size)[0]
}

// Symbol draws tray_monochrome.svg, the lines of the logo in white on nothing,
// size pixels square, sharp up to the SVG's own 217. It is drawn at that size
// and scaled down: at another, oksvg keeps the width of the lines, and shifts
// them by the origin of the view box.
func Symbol(size int) *image.RGBA {
	icon, err := oksvg.ReadIconStream(bytes.NewReader(assets.TrayMonochrome))
	if err != nil {
		// Built in as well.
		panic(err)
	}
	w, h := icon.ViewBox.W, icon.ViewBox.H
	im := image.NewRGBA(image.Rect(0, 0, int(w), int(h)))
	icon.SetTarget(0, 0, w, h)
	icon.Draw(rasterx.NewDasher(im.Rect.Dx(), im.Rect.Dy(), rasterx.NewScannerGV(im.Rect.Dx(), im.Rect.Dy(), im, im.Rect)), 1)
	return resample.Resize(im, size, size)
}
