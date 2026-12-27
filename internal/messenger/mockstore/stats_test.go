// SPDX-License-Identifier: Unlicense OR MIT

package mockstore

import (
	"testing"
	"time"

	"komarugram/internal/messenger/model"
)

func TestDemoStats(t *testing.T) {
	s := New(time.Unix(1700000000, 0), 0)
	stats, err := s.ChatStats(t.Context(), 8)
	if err != nil || len(stats.Graphs) != 12 || len(stats.Posts) <= 10 {
		t.Fatal(err, len(stats.Graphs), len(stats.Posts))
	}
	posts, err := s.StatsPosts(t.Context(), 8, stats.Posts)
	if err != nil || len(posts) != len(stats.Posts) {
		t.Fatal(err, len(posts))
	}
	kinds := map[model.MessageKind]bool{}
	for _, p := range posts {
		kinds[p.Message.Kind] = true
	}
	if !posts[0].Story || !kinds[model.MessagePhoto] || !kinds[model.MessageVideo] || !kinds[model.MessagePoll] {
		t.Fatal(kinds)
	}
	group, err := s.ChatStats(t.Context(), 3)
	if err != nil || group.Group == nil || len(group.Graphs) != 8 {
		t.Fatal(err, group.Group)
	}
}
