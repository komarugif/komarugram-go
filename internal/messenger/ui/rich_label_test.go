// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"reflect"
	"testing"

	"komarugram/internal/messenger/model"
)

func TestLineRuns(t *testing.T) {
	emoji := model.TextRun{Text: "👋🏽", Emoji: 7}
	runs := []model.TextRun{{Text: "пять "}, emoji, {Text: "ещё слова", Bold: true}}
	for limit, want := range map[int][]model.TextRun{
		3:   {{Text: "пят"}},
		5:   {{Text: "пять "}},
		6:   {{Text: "пять "}, emoji},
		9:   {{Text: "пять "}, emoji, {Text: "ещ", Bold: true}},
		16:  runs,
		100: runs,
	} {
		if got := lineRuns(runs, limit); !reflect.DeepEqual(got, want) {
			t.Errorf("%d: %+v, want %+v", limit, got, want)
		}
	}
	if len(runs) != 3 || runs[0].Text != "пять " || runs[2].Text != "ещё слова" {
		t.Errorf("the runs given were changed: %+v", runs)
	}
}
