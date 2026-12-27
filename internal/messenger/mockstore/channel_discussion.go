// SPDX-License-Identifier: Unlicense OR MIT

package mockstore

import (
	"context"
	"strconv"

	"komarugram/internal/messenger/model"
)

func (s *Store) DiscussionGroups(ctx context.Context, id int64) ([]model.DiscussionGroup, error) {
	groups := []model.DiscussionGroup{{Chat: model.Chat{ID: 3, Title: "Go Developers", Kind: model.KindGroup}, Username: "golang_chat", Hidden: true}, {Chat: model.Chat{ID: 9, Title: "Design team", Kind: model.KindGroup}, Basic: true}, {Chat: model.Chat{ID: 10, Title: "Design forum", Kind: model.KindGroup}, Forum: true}}
	for i := range 9 {
		groups = append(groups, model.DiscussionGroup{Chat: model.Chat{ID: int64(900 + i), Title: "Material Lab " + strconv.Itoa(i+1), Kind: model.KindGroup}})
	}
	return groups, ctx.Err()
}

func (s *Store) DiscussionDetails(ctx context.Context, id int64, g model.DiscussionGroup) (model.DiscussionGroup, error) {
	return g, ctx.Err()
}

func (s *Store) PrepareDiscussion(ctx context.Context, id int64, g model.DiscussionGroup) (model.DiscussionGroup, error) {
	g.Basic, g.Hidden = false, false
	return g, ctx.Err()
}
