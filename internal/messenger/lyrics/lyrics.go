// SPDX-License-Identifier: Unlicense OR MIT

// Package lyrics reads line-timed lyrics and looks up recordings on LRC.RED.
package lyrics

import (
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

const MaxText = 128 << 10

type Line struct {
	At   time.Duration
	Text string
}
type Song struct {
	Lines []Line
	Timed bool
}

var stamp = regexp.MustCompile(`^\[(\d{1,4}):([0-5]\d)(?:[.:](\d{1,3}))?\]`)

// Parse accepts LRC or plain text. A positive offset advances the lyrics.
func Parse(text string) Song {
	if len(text) > MaxText {
		return Song{}
	}
	var timed, plain []Line
	var offset time.Duration
	for _, raw := range strings.Split(strings.TrimPrefix(text, "\uFEFF"), "\n") {
		row := strings.TrimSpace(raw)
		if row == "" {
			continue
		}
		if strings.HasPrefix(strings.ToLower(row), "[offset:") && strings.HasSuffix(row, "]") {
			if ms, e := strconv.ParseInt(strings.TrimSpace(row[8:len(row)-1]), 10, 32); e == nil {
				offset = time.Duration(ms) * time.Millisecond
			}
			continue
		}
		var times []time.Duration
		for {
			match := stamp.FindStringSubmatch(row)
			if match == nil {
				break
			}
			min, _ := strconv.Atoi(match[1])
			sec, _ := strconv.Atoi(match[2])
			ms, _ := strconv.Atoi((match[3] + "000")[:3])
			times = append(times, time.Duration((min*60+sec)*1000+ms)*time.Millisecond)
			row = strings.TrimSpace(row[len(match[0]):])
		}
		if len(times) > 0 {
			for _, at := range times {
				timed = append(timed, Line{at, row})
			}
		} else if !strings.HasPrefix(row, "[") || !strings.Contains(row, ":") {
			plain = append(plain, Line{Text: row})
		}
	}
	if len(timed) == 0 {
		return Song{Lines: plain}
	}
	sort.SliceStable(timed, func(i, j int) bool { return timed[i].At < timed[j].At })
	for i := range timed {
		timed[i].At = max(0, timed[i].At-offset)
	}
	return Song{Lines: timed, Timed: true}
}

// Active returns -1 before the first timestamp or for plain lyrics.
func (s Song) Active(at time.Duration) int {
	if !s.Timed {
		return -1
	}
	return sort.Search(len(s.Lines), func(i int) bool { return s.Lines[i].At > at }) - 1
}

func (s Song) hasText() bool {
	return slices.ContainsFunc(s.Lines, func(l Line) bool { return l.Text != "" })
}
