// SPDX-License-Identifier: Unlicense OR MIT

// Command launcher-icons draws the layers of Android's launcher icons, as
// vector drawables, from assets/tray_monochrome.svg (the cat) and
// assets/logo_newyear.svg (the snow), and the picture that stands for them on
// Android 7. Run it from the repository's root when
// one of them changes.
package main

import (
	"encoding/xml"
	"fmt"
	"image/png"
	"log"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"komarugram/internal/appicon"
)

const (
	resources = "internal/appicon/android_res"
	out       = resources + "/drawable"
	// before is the icon Android 7 shows, a picture: it has no layers.
	before = resources + "/mipmap-xxxhdpi/ic_launcher_newyear.png"

	// The logo's own square, which is the 72 dp Android shows of a layer's
	// 108: the rest is seen when a launcher moves the layers.
	logo   = 270.93329
	layer  = logo * 108 / 72
	margin = (layer - logo) / 2

	catColor = "#ffad32"
	white    = "#ffffff"
)

// The cat's place in the logo, as assets/logo_round.svg has it.
const (
	catScale = 0.87143 * 1.0297805
	catX     = 17.41636 - 0.87143*4.035338
	catY     = 17.41636 - 0.87143*4.0409431
)

type element struct {
	XMLName  xml.Name
	Attrs    []xml.Attr `xml:",any,attr"`
	Children []element  `xml:",any"`
}

func (e element) attr(name string) string {
	for _, a := range e.Attrs {
		if a.Name.Local == name {
			return a.Value
		}
	}
	return ""
}

// style is a property of the element's style.
func (e element) style(name string) string {
	for _, p := range strings.Split(e.attr("style"), ";") {
		if k, v, _ := strings.Cut(p, ":"); strings.TrimSpace(k) == name {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func (e element) find(id string) (element, bool) {
	if e.attr("id") == id {
		return e, true
	}
	for _, c := range e.Children {
		if found, ok := c.find(id); ok {
			return found, true
		}
	}
	return element{}, false
}

func read(path string) (element, error) {
	var root element
	b, err := os.ReadFile(path)
	if err != nil {
		return root, err
	}
	return root, xml.Unmarshal(b, &root)
}

func path(data, fill, stroke, width string, alpha float64) string {
	var b strings.Builder
	fmt.Fprintf(&b, "\t\t<path android:pathData=\"%s\"", data)
	if fill != "" {
		fmt.Fprintf(&b, "\n\t\t\tandroid:fillColor=\"%s\"", fill)
	}
	if stroke != "" {
		fmt.Fprintf(&b, "\n\t\t\tandroid:strokeColor=\"%s\" android:strokeWidth=\"%s\"\n\t\t\tandroid:strokeLineCap=\"round\" android:strokeLineJoin=\"round\"", stroke, width)
		if alpha < 1 {
			fmt.Fprintf(&b, " android:strokeAlpha=\"%s\"", number(alpha))
		}
	}
	b.WriteString(" />\n")
	return b.String()
}

func number(v float64) string { return strconv.FormatFloat(math.Round(v*1e4)/1e4, 'f', -1, 64) }

// cat is the lines of the cat in color.
func cat(color string) (string, error) {
	root, err := read("assets/tray_monochrome.svg")
	if err != nil {
		return "", err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "\t<group android:translateX=\"%s\" android:translateY=\"%s\" android:scaleX=\"%s\" android:scaleY=\"%[3]s\">\n",
		number(margin+catX), number(margin+catY), number(catScale))
	for _, p := range root.Children {
		if p.attr("stroke") == "none" {
			b.WriteString(path(p.attr("d"), color, "", "", 1))
		} else {
			b.WriteString(path(p.attr("d"), "", color, p.attr("stroke-width"), 1))
		}
	}
	b.WriteString("\t</group>\n")
	return b.String(), nil
}

var (
	numbers = regexp.MustCompile(`-?[0-9.]+(?:e-?[0-9]+)?`)
	// start is the first point of a path: "m x,y", and lines from it.
	start = regexp.MustCompile(`^m\s*(\S+?),(\S+)\s+`)
)

func floats(s string) []float64 {
	var out []float64
	for _, n := range numbers.FindAllString(s, -1) {
		v, _ := strconv.ParseFloat(n, 64)
		out = append(out, v)
	}
	return out
}

// snow is the snowflakes, without those fainter than least.
func snow(least float64) (string, error) {
	root, err := read("assets/logo_newyear.svg")
	if err != nil {
		return "", err
	}
	flakes, ok := root.find("layer4")
	if !ok {
		return "", fmt.Errorf("assets/logo_newyear.svg has no snow (layer4)")
	}
	var b strings.Builder
	for _, flake := range flakes.Children {
		alpha, err := strconv.ParseFloat(flake.style("opacity"), 64)
		if err != nil {
			return "", fmt.Errorf("%s: %w", flake.attr("id"), err)
		}
		if alpha < least {
			continue
		}
		// Turned, scaled alike and moved: a group can do no more.
		m := floats(strings.TrimPrefix(flake.attr("transform"), "matrix"))
		if len(m) != 6 || math.Abs(m[0]-m[3]) > 1e-6 || math.Abs(m[1]+m[2]) > 1e-6 {
			return "", fmt.Errorf("%s: transform %s", flake.attr("id"), flake.attr("transform"))
		}
		// One path, for its lines not to show through where they cross.
		var data []string
		for _, p := range flake.Children {
			d := p.attr("d")
			at := start.FindStringSubmatch(d)
			if at == nil || strings.ContainsAny(d[1:], "MLHVCSQTAZlhvcsqtaz") {
				return "", fmt.Errorf("%s: its lines are not told apart", p.attr("id"))
			}
			x, _ := strconv.ParseFloat(at[1], 64)
			y, _ := strconv.ParseFloat(at[2], 64)
			if t := p.attr("transform"); t != "" {
				by := floats(strings.TrimPrefix(t, "translate"))
				if len(by) != 2 {
					return "", fmt.Errorf("%s: transform %s", p.attr("id"), t)
				}
				x, y = x+by[0], y+by[1]
			}
			data = append(data, "M "+number(x)+","+number(y)+" l "+d[len(at[0]):])
		}
		fmt.Fprintf(&b, "\t<group android:translateX=\"%s\" android:translateY=\"%s\" android:scaleX=\"%s\" android:scaleY=\"%[3]s\" android:rotation=\"%[4]s\">\n",
			number(margin+m[4]), number(margin+m[5]), number(math.Hypot(m[0], m[1])), number(math.Atan2(m[1], m[0])*180/math.Pi))
		b.WriteString(path(strings.Join(data, " "), "", white, flake.style("stroke-width"), alpha))
		b.WriteString("\t</group>\n")
	}
	return b.String(), nil
}

func write(name, body string) error {
	text := fmt.Sprintf(`<?xml version="1.0" encoding="utf-8"?>
<!-- Made by cmd/launcher-icons. -->
<vector xmlns:android="http://schemas.android.com/apk/res/android"
	xmlns:aapt="http://schemas.android.com/aapt"
	android:width="108dp" android:height="108dp"
	android:viewportWidth="%s" android:viewportHeight="%[1]s">
%[2]s</vector>
`, number(layer), body)
	return os.WriteFile(filepath.Join(out, name+".xml"), []byte(text), 0o644)
}

func run() error {
	if err := os.MkdirAll(out, 0o755); err != nil {
		return err
	}
	background := fmt.Sprintf(`	<path android:pathData="M 0,0 H %s V %[1]s H 0 Z">
		<aapt:attr name="android:fillColor">
			<gradient android:type="linear" android:startX="%[2]s" android:startY="%[2]s"
				android:endX="%[3]s" android:endY="%[3]s"
				android:startColor="#294677" android:endColor="#001837" />
		</aapt:attr>
	</path>
`, number(layer), number(margin), number(margin+logo))
	if err := write("launcher_background", background); err != nil {
		return err
	}
	for _, l := range []struct {
		suffix, color string
		least         float64
	}{{"", catColor, 0}, {"_symbol", white, 0.3}} {
		c, err := cat(l.color)
		if err != nil {
			return err
		}
		s, err := snow(l.least)
		if err != nil {
			return err
		}
		if err := write("launcher_cat"+l.suffix, c); err != nil {
			return err
		}
		if err := write("launcher_newyear"+l.suffix, s+c); err != nil {
			return err
		}
	}
	if err := os.MkdirAll(filepath.Dir(before), 0o755); err != nil {
		return err
	}
	f, err := os.Create(before)
	if err != nil {
		return err
	}
	if err := png.Encode(f, appicon.ImagesOf(appicon.NewYear, 192)[0]); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

func main() {
	log.SetFlags(0)
	if err := run(); err != nil {
		log.Fatal(err)
	}
}
