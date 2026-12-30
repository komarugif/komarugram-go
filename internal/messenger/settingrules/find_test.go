// SPDX-License-Identifier: Unlicense OR MIT

package settingrules

import (
	"slices"
	"testing"
)

func TestMatching(t *testing.T) {
	all := [][2]string{{"Стикеров", "Настройки чатов Подтверждать отправку"}, {"Настройки чатов", "Настройки"}, {"Настройки", ""}, {"Очистить весь кеш", "Память"}, {"Объём", "Память"}}
	of := func(o [2]string) (string, string) { return o[0], o[1] }
	for query, want := range map[string][]string{
		"":                   {"Стикеров", "Настройки чатов", "Настройки", "Очистить весь кеш", "Объём"},
		"НАСТРОЙКИ":          {"Настройки", "Настройки чатов", "Стикеров"},
		" отправку  стикер ": {"Стикеров"},
		"кэш":                {"Очистить весь кеш"},
		"объем":              {"Объём"},
		"настройки чатов никаких": nil,
	} {
		var got []string
		for _, o := range Matching(all, query, of) {
			got = append(got, o[0])
		}
		if !slices.Equal(got, want) {
			t.Errorf("%q finds %q, want %q", query, got, want)
		}
	}
}
