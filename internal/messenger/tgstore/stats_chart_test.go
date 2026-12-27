// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"fmt"
	"strings"
	"testing"
)

const sampleChart = `{"columns":[["x",0,10,20],["a",0,1.6,-1],["b",0,0,0]],"hidden":["a"],"colors":{"a":"blue#112233","b":"unknown#123456"},"subchart":{"defaultZoom":[18,6]},"percentage":true,"xTooltipFormatter":"'week'"}`

func TestStatsChart(t *testing.T) {
	for _, bad := range []string{"{", "{}", `{"columns":[]}`, `{"columns":[[]]}`, `{"columns":[["a",1]]}`, `{"columns":[["x",1],["a",1,2]]}`, `{"columns":[["x",1],["a",null]]}`, `{"columns":[["x","1"],["a",0]]}`} {
		if _, err := parseChart(bad); err == nil {
			t.Errorf("accepted %s", bad)
		}
	}
	c, err := parseChart(sampleChart)
	if err != nil || len(c.Lines) != 2 || c.From != 1 || c.To != 2 || !c.Percentages || !c.Weeks || !c.Lines[0].Hidden || c.Lines[0].Y[1] != 2 || c.Lines[0].Color.R != 0x32 || c.Lines[1].Color.B != 0x56 {
		t.Fatal(c, err)
	}
	var columns strings.Builder
	for i := range 60 {
		fmt.Fprintf(&columns, `["y%d",0],`, i)
	}
	c, err = parseChart(`{"columns":[` + columns.String() + `["x",1]],"subchart":{"show":false}}`)
	if err != nil || len(c.Lines) != 50 || !c.NoRange || c.From != 0 || c.To != 0 {
		t.Fatal(c, err)
	}
}

func FuzzStatsChart(f *testing.F) {
	f.Add(sampleChart)
	f.Add(`{"columns":[["x",1],["a",0]]}`)
	f.Fuzz(func(t *testing.T, data string) {
		c, err := parseChart(data)
		if err != nil {
			return
		}
		if c.From < 0 || c.From > c.To || c.To >= len(c.X) || len(c.Lines) == 0 || len(c.Lines) > 50 {
			t.Fatal(c)
		}
		for _, l := range c.Lines {
			if len(l.Y) != len(c.X) {
				t.Fatal(l)
			}
		}
	})
}
