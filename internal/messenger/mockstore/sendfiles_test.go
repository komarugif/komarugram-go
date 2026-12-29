// SPDX-License-Identifier: Unlicense OR MIT

package mockstore

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"komarugram/internal/messenger/model"
)

// A file sent in the demo opens: a Markdown one in the client.
func TestSentFileOpens(t *testing.T) {
	file := filepath.Join(t.TempDir(), "note.md")
	if err := os.WriteFile(file, []byte("# Title\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	s := New(time.Unix(1_900_000_000, 0), 0)
	out := model.OutgoingMessage{RandomID: 1, Files: &model.OutgoingFiles{Paths: []string{file}}}
	if err := s.Send(t.Context(), 2, out); err != nil {
		t.Fatal(err)
	}
	h := s.History(2)
	m := h.Messages[len(h.Messages)-1]
	if m.Media == nil || m.Media.FileName != "note.md" {
		t.Fatalf("the last message is %+v", m)
	}
	if data, err := s.Media(t.Context(), m); err != nil || string(data) != "# Title\n" {
		t.Fatalf("the file sent reads %q, %v", data, err)
	}
}
