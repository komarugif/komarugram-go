// SPDX-License-Identifier: Unlicense OR MIT

package main

import (
	"fmt"
	"image"
	"image/png"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
)

// difference is how a render differs from the one of the same name in
// another directory: the pixels that differ, and the box around them.
type difference struct {
	name   string
	pixels int
	box    image.Rectangle
	// note tells a render that is in one directory alone, or of another
	// size.
	note string
}

// compareRenders compares the PNGs of out with those of the same paths in
// base, pixel by pixel, and reports the ones that differ. The render
// tests draw on a clock of their own (rendering in internal/messenger/ui),
// so that a render differs only where what it draws changed.
func compareRenders(out, base string) ([]difference, error) {
	names := map[string]bool{}
	for _, dir := range []string{out, base} {
		pngs, err := listPNGs(dir)
		if err != nil {
			return nil, err
		}
		for _, p := range pngs {
			rel, err := filepath.Rel(dir, p)
			if err != nil {
				return nil, err
			}
			names[rel] = true
		}
	}
	sorted := make([]string, 0, len(names))
	for n := range names {
		sorted = append(sorted, n)
	}
	sort.Strings(sorted)
	var diffs []difference
	for _, n := range sorted {
		a, errA := readPNG(filepath.Join(base, n))
		b, errB := readPNG(filepath.Join(out, n))
		switch {
		case os.IsNotExist(errA) && errB == nil:
			diffs = append(diffs, difference{name: n, note: "new"})
			continue
		case os.IsNotExist(errB) && errA == nil:
			diffs = append(diffs, difference{name: n, note: "gone"})
			continue
		case errA != nil:
			return nil, errA
		case errB != nil:
			return nil, errB
		}
		if d := differ(a, b); d.pixels > 0 || d.note != "" {
			d.name = n
			diffs = append(diffs, d)
		}
	}
	return diffs, nil
}

// listPNGs lists the PNGs of dir and of the directories in it, where
// some tests put theirs (inline/, gifts/).
func listPNGs(dir string) ([]string, error) {
	var pngs []string
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() && filepath.Ext(path) == ".png" {
			pngs = append(pngs, path)
		}
		return nil
	})
	return pngs, err
}

func readPNG(path string) (image.Image, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	img, err := png.Decode(f)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return img, nil
}

// differ counts the pixels of a and b that differ, and the box they are in.
func differ(a, b image.Image) difference {
	if a.Bounds().Size() != b.Bounds().Size() {
		return difference{note: fmt.Sprintf("%v, was %v", b.Bounds().Size(), a.Bounds().Size())}
	}
	var d difference
	oa, ob := a.Bounds().Min, b.Bounds().Min
	size := a.Bounds().Size()
	for y := range size.Y {
		for x := range size.X {
			r1, g1, b1, a1 := a.At(oa.X+x, oa.Y+y).RGBA()
			r2, g2, b2, a2 := b.At(ob.X+x, ob.Y+y).RGBA()
			if r1 == r2 && g1 == g2 && b1 == b2 && a1 == a2 {
				continue
			}
			d.pixels++
			d.box = d.box.Union(image.Rect(x, y, x+1, y+1))
		}
	}
	return d
}

func (d difference) String() string {
	if d.note != "" {
		return fmt.Sprintf("%-44s %s", d.name, d.note)
	}
	return fmt.Sprintf("%-44s %d px in %dx%d at %d,%d", d.name, d.pixels, d.box.Dx(), d.box.Dy(), d.box.Min.X, d.box.Min.Y)
}
