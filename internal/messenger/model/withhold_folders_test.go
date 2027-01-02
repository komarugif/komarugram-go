// SPDX-License-Identifier: Unlicense OR MIT

package model

import (
	"slices"
	"testing"
)

// A folder left out keeps its place in an order of the others.
func TestWithheldFolder(t *testing.T) {
	folders := []Folder{{}, {ID: 1}, {ID: 2}, {ID: 3}}
	var w Withholding
	release := w.Folder(2)
	if got := FolderIDs(w.Folders(folders)); !slices.Equal(got, []int64{0, 1, 3}) {
		t.Fatal("shown", got)
	}
	if got := w.FolderOrder(folders, []int64{0, 3, 1}); !slices.Equal(got, []int64{0, 3, 2, 1}) {
		t.Fatal("order", got)
	}
	// It is no chat, and no chat's history.
	chats := []Chat{{ID: 2}, {ID: 0}}
	if got := w.Chats(chats, nil); len(got) != 2 {
		t.Fatal("chats", got)
	}
	release()
	if got := w.Folders(folders); len(got) != 4 {
		t.Fatal("released", got)
	}
}
