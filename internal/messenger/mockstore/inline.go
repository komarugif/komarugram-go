// SPDX-License-Identifier: Unlicense OR MIT

package mockstore

import (
	"context"
	"fmt"
	"strings"
	"time"

	"komarugram/internal/messenger/model"
)

var _ model.InlineBotSource = (*Store)(nil)

// DemoInlineBot is the demo's bot of inline mode, @demo_bot: it is no chat
// of the list, as most bots one asks inline are not.
const DemoInlineBot = 900100

// demoGIFSearchBot is the bot of the demo's GIF search, @gif as Telegram's.
const demoGIFSearchBot = 900101

// demoInlineBot is DemoInlineBot as InlineBot finds it.
var demoInlineBot = model.InlineBot{ID: DemoInlineBot, Username: "demo_bot", Placeholder: "Поиск…"}

// InlineBot implements model.InlineBotSource: @demo_bot alone.
func (s *Store) InlineBot(ctx context.Context, chat int64, username string) (model.InlineBot, error) {
	if err := ctx.Err(); err != nil {
		return model.InlineBot{}, err
	}
	if strings.EqualFold(strings.TrimPrefix(username, "@"), demoInlineBot.Username) {
		return demoInlineBot, nil
	}
	return model.InlineBot{}, model.ErrNotInlineBot
}

// InlineResults implements model.InlineBotSource: @demo_bot answers with
// articles that send the query back, three to a page, in two pages.
func (s *Store) InlineResults(ctx context.Context, q model.InlineQuery) (model.InlineAnswer, error) {
	if err := ctx.Err(); err != nil {
		return model.InlineAnswer{}, err
	}
	if q.Bot != DemoInlineBot {
		return model.InlineAnswer{}, model.ErrNotInlineBot
	}
	a := model.InlineAnswer{QueryID: 1, Bot: DemoInlineBot, Until: time.Now().Add(time.Minute)}
	first := 0
	if q.Offset != "" {
		first = 3
	} else {
		a.Next = "3"
	}
	for i := first; i < first+3; i++ {
		text := fmt.Sprintf("%s — %d", q.Query, i+1)
		a.Results = append(a.Results, model.InlineResult{
			ID: fmt.Sprint(i), Kind: model.InlineArticle,
			Title: fmt.Sprintf("Ответ %d", i+1), Description: text,
			Message: model.Message{Text: text},
		})
	}
	return a, nil
}
