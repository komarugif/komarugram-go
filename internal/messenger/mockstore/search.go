package mockstore

import (
	"slices"
	"strings"

	"komarugram/internal/messenger/model"
)

const (
	// searchedChats is how many of the demo's chats have their messages looked
	// through, and foundMessages how many are found at most.
	searchedChats, foundMessages = 40, 40
)

// Search implements model.Searcher over the demo's chats, their names and what
// is written in them: there is no Telegram to ask, so both tabs find the same.
func (s *Store) Search(q model.SearchQuery) {
	s.mu.Lock()
	same := s.query == q
	s.query = q
	s.mu.Unlock()
	if same {
		return
	}
	found := s.searchMessages(q)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.query == q {
		s.found = found
	}
}

// searchMessages are the messages with the words of q, the last first.
func (s *Store) searchMessages(q model.SearchQuery) (out []model.FoundMessage) {
	text := strings.ToLower(strings.TrimSpace(q.Text))
	if text == "" || q.Section != model.SearchChats && q.Section != model.SearchChannels {
		return nil
	}
	chats := s.Chats()
	for _, c := range chats[:min(len(chats), searchedChats)] {
		if q.Section == model.SearchChannels && c.Kind != model.KindChannel {
			continue
		}
		for _, m := range s.History(c.ID).Messages {
			if m.Kind != model.MessageService && strings.Contains(strings.ToLower(m.Text), text) {
				out = append(out, model.FoundMessage{Message: m, Chat: c})
			}
		}
	}
	slices.SortStableFunc(out, func(a, b model.FoundMessage) int { return b.Message.Date.Compare(a.Message.Date) })
	return out[:min(len(out), foundMessages)]
}

func (s *Store) SearchMore()       {}
func (s *Store) SpendPostsSearch() {}

func (s *Store) SearchResults() model.SearchResults {
	s.mu.Lock()
	q := s.query
	r := model.SearchResults{Query: q, Messages: slices.Clone(s.found)}
	s.mu.Unlock()
	text := strings.ToLower(strings.TrimSpace(q.Text))
	if text == "" || (q.Section != model.SearchChats && q.Section != model.SearchChannels) {
		return r
	}
	for _, c := range s.Chats() {
		if q.Section == model.SearchChannels && c.Kind != model.KindChannel {
			continue
		}
		if strings.Contains(strings.ToLower(c.Title), text) {
			r.Chats = append(r.Chats, c)
		}
	}
	return r
}
