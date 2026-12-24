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
		{line: "-demo -profile-dir /sdcard", demo: true},
		{line: "-profile-capture cpu"},
		{line: "-demo -tdata /sdcard/tdata.zip", demo: true},
		{line: "-proxy=socks5://host:1"},
		{line: "--tdata x"},
		{line: "demo"},
		// A flag this build does not know, or a wrong value: the demo opens
		// with the flags before it.
		{line: "-demo -demo-open sticker -demo-dri /data/local/tmp/demo", demo: true, open: "sticker"},
		{line: "-demo-dri x -demo", demo: true},
		{line: "-demo -demo-chats many", demo: true},
		{line: "-demo -demo-open", demo: true},
	} {
		// As the program's own, which ends the process at an error.
		flags := flag.NewFlagSet("messenger", flag.ExitOnError)
		flags.SetOutput(io.Discard)
		demo := flags.Bool("demo", false, "")
		open := flags.String("demo-open", "", "")
		flags.Int("demo-chats", 0, "")
		flags.String("profile-capture", "", "")
		flags.String("profile-dir", "", "")
		tdata := flags.String("tdata", "", "")
		proxy := flags.String("proxy", "", "")
		err := parseDemoArgs(flags, c.line)
		if (err == nil) != c.ok || *demo != c.demo || *open != c.open || *tdata != "" || *proxy != "" {
			t.Errorf("%q: demo %v, open %q, tdata %q, proxy %q, %v", c.line, *demo, *open, *tdata, *proxy, err)
		}
		if flags.ErrorHandling() != flag.ExitOnError {
			t.Errorf("%q: the flags' own handling of errors is not back", c.line)
		}
	}
}
