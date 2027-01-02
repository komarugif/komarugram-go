// SPDX-License-Identifier: Unlicense OR MIT

package mockstore

import (
	"slices"
	"time"

	"komarugram/internal/messenger/model"
)

var _ model.Withholder = (*Store)(nil)

// WithholdRemoval implements model.Withholder.
func (s *Store) WithholdRemoval(plan model.RemovalPlan) (model.RemovalPlan, func()) {
	if !plan.Clear {
		return plan, s.withholding(s.withheld.Chat(plan.ChatID))
	}
	if messages := s.history(plan.ChatID).Messages; len(messages) > 0 {
		plan.UpTo = messages[len(messages)-1].Key.MessageID
	}
	return plan, s.withholding(s.withheld.Through(plan.ChatID, plan.UpTo))
}

// WithholdMessages implements model.Withholder.
func (s *Store) WithholdMessages(chat int64, ids []model.MessageID) func() {
	return s.withholding(s.withheld.Messages(s.realChat(chat), ids))
}

// WithholdFolder implements model.FolderWithholder.
func (s *Store) WithholdFolder(folder int64) func() { return s.withholding(s.withheld.Folder(folder)) }

func (s *Store) withholding(release func()) func() {
	s.tellChanged()
	return func() {
		release()
		s.tellChanged()
	}
}

// lastNotWithheld is the preview of the newest message of chat left.
func (s *Store) lastNotWithheld(chat int64) (model.Preview, time.Time, bool) {
	c, _ := s.chatOf(chat)
	messages := slices.DeleteFunc(slices.Clone(s.history(chat).Messages), func(m model.Message) bool { return s.withheld.Hides(m.Key) })
	if len(messages) == 0 {
		return model.Preview{}, time.Time{}, true
	}
	return lastPreview(messages, c.Kind == model.KindGroup), messages[len(messages)-1].Date, true
}
