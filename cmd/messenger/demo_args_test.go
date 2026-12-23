// SPDX-License-Identifier: Unlicense OR MIT

package main

import (
	"flag"
	"io"
	"testing"
)

func TestDemoArgsTakeOnlyTheDemosFlags(t *testing.T) {
	for _, c := range []struct {
		line, open string
		demo, ok   bool
	}{
		{line: "", ok: true},
		{line: "-demo", demo: true, ok: true},
		{line: " -demo  -demo-open sticker ", demo: true, open: "sticker", ok: true},
		{line: "-demo -profile-capture cpu,trace", demo: true, ok: true},
		{line: "-demo -profile-dir /sdcard"},
		{line: "-profile-capture cpu"},
		{line: "-demo -tdata /sdcard/tdata.zip"},
		{line: "-proxy=socks5://host:1"},
		{line: "--tdata x"},
		{line: "demo"},
	} {
		flags := flag.NewFlagSet("messenger", flag.ContinueOnError)
		flags.SetOutput(io.Discard)
		demo := flags.Bool("demo", false, "")
		open := flags.String("demo-open", "", "")
		flags.String("profile-capture", "", "")
		flags.String("profile-dir", "", "")
		tdata := flags.String("tdata", "", "")
		proxy := flags.String("proxy", "", "")
		err := parseDemoArgs(flags, c.line)
		if (err == nil) != c.ok || *demo != c.demo || *open != c.open || *tdata != "" || *proxy != "" {
			t.Errorf("%q: demo %v, open %q, tdata %q, proxy %q, %v", c.line, *demo, *open, *tdata, *proxy, err)
		}
	}
}
