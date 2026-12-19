// SPDX-License-Identifier: Unlicense OR MIT

package miniapps

import (
	"context"
	"encoding/json"
	"unicode/utf16"

	"komarugram/internal/messenger/model"
	"komarugram/pkg/miniapp"
)

// InlineRequest is bound to the bot and chat of the launch, never to ids
// supplied by JavaScript. Only a prepared message expects an answer.
type InlineRequest struct {
	Launch    model.WebViewRequest
	Switch    model.InlineQueryButton
	MessageID string
	Context   context.Context
	Result    chan<- string // empty on success, otherwise a Telegram error code
}

func (a *run) inlineRequest(e miniapp.Event) bool {
	req := a.launch.Request
	if req.Bot == 0 || e.Origin != "" && e.Origin != a.app.PageOrigin() {
		return false
	}
	var data struct {
		Query string   `json:"query"`
		Chats []string `json:"chat_types"`
		ID    string   `json:"id"`
	}
	err := json.Unmarshal([]byte(e.Data), &data)
	hook := a.r.hooks.Inline
	if e.Type == "web_app_switch_inline_query" {
		if hook == nil || err != nil || len(utf16.Encode([]rune(data.Query))) > 256 || a.prepared != nil {
			return false
		}
		sw := model.InlineQueryButton{SamePeer: len(data.Chats) == 0, Query: data.Query}
		for _, kind := range data.Chats {
			switch kind {
			case "users":
				sw.Peers |= model.InlinePM
			case "bots":
				sw.Peers |= model.InlineBotPM
			case "groups":
				sw.Peers |= model.InlineChat | model.InlineMegagroup
			case "channels":
				sw.Peers |= model.InlineBroadcast
			default:
				return false
			}
		}
		hook(InlineRequest{Launch: req, Switch: sw})
		return true
	}
	if a.prepared != nil {
		return false
	}
	if err != nil || data.ID == "" || hook == nil {
		a.preparedResult("MESSAGE_EXPIRED")
		return false
	}
	// Stay responsive to window closure while the user is deciding.
	result := make(chan string, 1)
	a.prepared = result
	hook(InlineRequest{Launch: req, MessageID: data.ID, Context: a.ctx, Result: result})
	return false
}

func (a *run) preparedResult(code string) {
	if code == "" {
		a.send("prepared_message_sent", "{}")
		return
	}
	a.send("prepared_message_failed", `{"error":`+jsonString(code)+`}`)
}
