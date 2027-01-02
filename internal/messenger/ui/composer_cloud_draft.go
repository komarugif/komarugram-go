// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"slices"
	"strings"
	"time"

	"komarugram/internal/messenger/model"
)

// The field of a chat begins with the chat's draft, which Telegram keeps
// for all of the account's devices, and what it holds when the chat is
// left becomes the draft, as Telegram Desktop saves it: the list shows it,
// and the other devices have it.

// cloudDraft is chat's draft as the store has it, nil for none.
func (c *messageComposer) cloudDraft(chat int64) *model.Draft {
	store, ok := c.source.(model.Store)
	if !ok {
		return nil
	}
	for _, ch := range store.Chats() {
		if ch.ID == chat {
			return ch.Draft
		}
	}
	return nil
}

// takeDraft puts chat's draft in its field, when the field is empty and
// the draft is not the one taken already: cleared here, a draft is not
// put back.
func (c *messageComposer) takeDraft(chat int64) {
	cloud := c.cloudDraft(chat)
	if cloud == nil {
		return
	}
	d := c.draft(chat)
	if d.editing != nil || d.sending || strings.TrimSpace(d.editor.Text()) != "" || cloud.Date.Equal(d.cloud) {
		return
	}
	d.cloud = cloud.Date
	fillField(&d.editor, cloud.Text)
	// As the field had it already: putting it there is not typing.
	d.text, d.entities = cloud.Text, slices.Clone(cloud.Entities)
	if cloud.ReplyTo > 0 && !model.IsSecretDialog(chat) {
		d.reply = &model.Message{Key: model.MessageKey{ChatID: chat, MessageID: cloud.ReplyTo}}
		d.restoring = true
	}
}

// keepDraft makes what chat's field holds its draft, and no text none; the
// store asks nothing of Telegram when that is the draft it has. A message
// being edited is not a draft.
func (c *messageComposer) keepDraft(chat int64) {
	store, ok := c.source.(model.DraftStore)
	d := c.drafts[chat]
	if !ok || chat == 0 || d == nil || d.editing != nil || d.sending {
		return
	}
	var draft *model.Draft
	text, entities, reply := d.editor.Text(), d.entities, d.reply
	if before := d.inlineBefore; before != nil {
		text, entities, reply = before.text, before.entities, before.reply
	}
	if c.privateText(chat, text, reply) {
		return
	}
	if strings.TrimSpace(text) != "" || reply != nil {
		draft = &model.Draft{Text: text, Entities: slices.Clone(entities)}
		if reply != nil {
			draft.ReplyTo = reply.Key.MessageID
		}
	}
	store.SaveDraft(chat, draft)
	if draft != nil {
		// Taken as it is, it is not put back in the field again.
		d.cloud = time.Time{}
		if kept := c.cloudDraft(chat); kept != nil {
			d.cloud = kept.Date
		}
	}
}

// Preserve text typed since the last cloud draft. A supergroup's own
// draft always wins, and a reply to the old history cannot follow it.
func (c *messageComposer) moveGroupDraft(from int64, to model.Chat) {
	d := c.drafts[from]
	if d == nil || d.sending || d.editing != nil || c.drafts[to.ID] != nil || to.Draft != nil && (d.cloud.IsZero() || !to.Draft.Date.Equal(d.cloud)) {
		return
	}
	text, entities := d.editor.Text(), d.entities
	if before := d.inlineBefore; before != nil {
		text, entities = before.text, before.entities
	}
	next := c.draft(to.ID)
	fillField(&next.editor, text)
	next.text, next.entities, next.cloud = text, slices.Clone(entities), d.cloud
	c.dropDraft(from)
}

// dropDraft empties chat's field, whose chat is gone: what was begun in it is
// not kept.
func (c *messageComposer) dropDraft(chat int64) { c.liftDraft(chat) }

// liftDraft is dropDraft that hands over what was in the field, nil for
// nothing: putDraft puts it back when the chat is there again.
func (c *messageComposer) liftDraft(chat int64) *messageDraft {
	d := c.drafts[chat]
	if d != nil && d.sending {
		d = nil
	}
	if d != nil {
		delete(c.drafts, chat)
	}
	if c.chat == chat {
		// The next chat's field is taken without keeping this one's.
		c.chat = 0
	}
	return d
}

func (c *messageComposer) putDraft(chat int64, d *messageDraft) {
	if c.drafts[chat] == nil {
		c.drafts[chat] = d
	}
}
