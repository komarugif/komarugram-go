// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"encoding/json"
	"errors"
	"image/color"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/gotd/td/tg"
	"komarugram/internal/messenger/model"
)

func statsGraph(raw tg.StatsGraphClass) model.StatsGraph {
	switch g := raw.(type) {
	case *tg.StatsGraphAsync:
		return model.StatsGraph{Token: g.Token}
	case *tg.StatsGraphError:
		return model.StatsGraph{Error: g.Error}
	case *tg.StatsGraph:
		c, err := parseChart(g.JSON.Data)
		if err == nil {
			return model.StatsGraph{Chart: c, ZoomToken: g.ZoomToken}
		}
	}
	return model.StatsGraph{}
}

var chartPalette = [...]struct {
	name string
	rgb  uint32
}{
	{"BLUE", 0x327fe5}, {"GREEN", 0x61c752}, {"RED", 0xe05356}, {"GOLDEN", 0xeba52d}, {"LIGHTBLUE", 0x58a8ed},
	{"LIGHTGREEN", 0x8fcf39}, {"ORANGE", 0xf28c39}, {"INDIGO", 0x7f79f3}, {"PURPLE", 0x9f79e8}, {"CYAN", 0x40d0ca},
}

func chartColor(s string, index int) (string, color.NRGBA) {
	key, hex, _ := strings.Cut(s, "#")
	key = strings.ToUpper(key)
	rgb := chartPalette[index%len(chartPalette)].rgb
	if n, err := strconv.ParseUint(hex, 16, 24); err == nil && len(hex) == 6 {
		rgb = uint32(n)
	}
	for _, entry := range chartPalette {
		if entry.name == key {
			rgb = entry.rgb
			break
		}
	}
	return key, color.NRGBA{R: uint8(rgb >> 16), G: uint8(rgb >> 8), B: uint8(rgb), A: 255}
}

var errChart = errors.New("invalid chart columns")

func parseChart(data string) (model.Chart, error) {
	var raw struct {
		Columns              [][]any
		Names, Colors, Types map[string]string
		Hidden               []string
		Subchart             struct {
			Show        *bool
			DefaultZoom []int64
		}
		Percentage        bool
		XTooltipFormatter string
	}
	if err := json.Unmarshal([]byte(data), &raw); err != nil {
		return model.Chart{}, err
	}
	c := model.Chart{NoRange: raw.Subchart.Show != nil && !*raw.Subchart.Show, Percentages: raw.Percentage, Weeks: strings.Contains(raw.XTooltipFormatter, "'week'")}
	for _, column := range raw.Columns {
		if len(column) < 2 {
			return model.Chart{}, errChart
		}
		id, ok := column[0].(string)
		if !ok || id == "" {
			return model.Chart{}, errChart
		}
		axis := id == "x" || raw.Types[id] == "x"
		if !axis && len(c.Lines) >= 50 {
			continue
		}
		values := make([]int64, len(column)-1)
		for i, v := range column[1:] {
			n, ok := v.(float64)
			if !ok || n >= 1<<63 || n < -1<<63 {
				return model.Chart{}, errChart
			}
			values[i] = int64(math.Round(n))
		}
		if axis {
			if c.X != nil || !slices.IsSorted(values) {
				return model.Chart{}, errChart
			}
			c.X = values
			continue
		}
		key, col := chartColor(raw.Colors[id], len(c.Lines))
		name := raw.Names[id]
		if name == "" {
			name = id
		}
		c.Lines = append(c.Lines, model.ChartLine{ID: id, Name: name, ColorKey: key, Color: col, Y: values, Hidden: slices.Contains(raw.Hidden, id)})
	}
	if len(c.X) == 0 || len(c.Lines) == 0 {
		return model.Chart{}, errChart
	}
	for _, line := range c.Lines {
		if len(line.Y) != len(c.X) {
			return model.Chart{}, errChart
		}
	}
	c.To = len(c.X) - 1
	if z := raw.Subchart.DefaultZoom; len(z) == 2 && !c.NoRange {
		nearest := func(v int64) int {
			i, _ := slices.BinarySearch(c.X, v)
			if i == len(c.X) || i > 0 && uint64(v-c.X[i-1]) <= uint64(c.X[i]-v) {
				return i - 1
			}
			return i
		}
		c.From, c.To = nearest(min(z[0], z[1])), nearest(max(z[0], z[1]))
	}
	return c, nil
}
