// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"slices"
	"strings"
	"time"

	"gioui.org/layout"
	"gioui.org/op"
	"komarugram/internal/crash"
	"komarugram/internal/messenger/model"
)

// Private matches are rendered directly. They never enter search results,
// recent peers or the cloud chat picker.
func (p *secretPage) matching(query string) []*secretDialog {
	query = strings.ToLower(strings.TrimSpace(query))
	if query == "" {
		return nil
	}
	var result []*secretDialog
	for _, d := range p.dialogs {
		if d.state.Readable && strings.Contains(strings.ToLower(d.Title), query) {
			result = append(result, d)
		}
	}
	return result
}

// counted adds the unread secret chats to those the folders' counters are
// made of: the folder of all chats lists them.
func (p *secretPage) counted(chats []model.Chat) []model.Chat {
	for _, d := range p.dialogs {
		if d.Unread > 0 {
			chats = append(chats[:len(chats):len(chats)], d.Chat)
		}
	}
	return chats
}

func (s *secretConversation) Activities(id int64) []model.Activity {
	if src, ok := s.store.(model.ActivitySource); ok && id == s.id {
		return src.Activities(id)
	}
	return nil
}

type privateDraftStore interface {
	SecretDraft(context.Context, int64) (*model.Draft, error)
	SaveSecretDraft(context.Context, int64, *model.Draft) error
}

func (p *secretPage) restoreDraft(messages []model.Message) {
	if !p.draftLoaded || p.data.restored {
		return
	}
	p.data.restored = true
	saved := p.keptDraft
	if saved == nil {
		return
	}
	d := p.page.composer.draft(p.chat.ID)
	if d.editor.Len() != 0 || d.reply != nil || d.sending {
		return
	}
	fillField(&d.editor, saved.Text)
	d.text, d.entities = saved.Text, slices.Clone(saved.Entities)
	for _, m := range messages {
		if m.Key.MessageID == saved.ReplyTo {
			d.reply = &m
			break
		}
	}
}

// Save after a short pause and on leaving, including a lock or shutdown.
// Persist just the local slot, never a copy of the quoted message.
func (p *secretPage) saveDraft(gtx layout.Context, leaving bool) {
	store, ok := p.store.(privateDraftStore)
	if !ok || !p.draftLoaded || p.page.composer == nil || !p.state.Ready {
		return
	}
	if p.saving != nil {
		// The one before, on its way: this frame does not wait for a
		// database busy with a large file, the last one does.
		if leaving {
			p.savedDraft(<-p.saving)
		} else {
			select {
			case r := <-p.saving:
				p.savedDraft(r)
			default:
				return
			}
		}
	}
	d := p.page.composer.drafts[p.chat.ID]
	if d == nil || d.sending {
		return
	}
	var next *model.Draft
	if d.editor.Len() != 0 || d.reply != nil {
		next = &model.Draft{Text: d.editor.Text(), Entities: d.entities}
		if d.reply != nil {
			next.ReplyTo = d.reply.Key.MessageID
		}
	}
	if next.Equal(p.keptDraft) {
		p.saveAt = time.Time{}
		return
	}
	if !leaving {
		if p.saveAt.IsZero() {
			p.saveAt = gtx.Now.Add(650 * time.Millisecond)
		}
		if gtx.Now.Before(p.saveAt) {
			gtx.Execute(op.InvalidateCmd{At: p.saveAt})
			return
		}
	}
	if next != nil {
		next.Entities = slices.Clone(next.Entities)
	}
	save := func(chat int64, wait time.Duration) (r draftSaved) {
		ctx, cancel := context.WithTimeout(context.Background(), wait)
		defer cancel()
		return draftSaved{next, store.SaveSecretDraft(ctx, chat, next)}
	}
	if leaving {
		p.savedDraft(save(p.chat.ID, time.Second))
		return
	}
	saving, chat, invalidate := make(chan draftSaved, 1), p.chat.ID, p.invalidate
	p.saving = saving
	p.saveAt = gtx.Now.Add(2 * time.Second)
	go func() {
		defer invalidate()
		defer crash.Recover("save private draft", func(e *crash.Panic) { saving <- draftSaved{err: e} })
		saving <- save(chat, time.Minute)
	}()
}

type draftSaved struct {
	draft *model.Draft
	err   error
}

func (p *secretPage) savedDraft(r draftSaved) {
	p.saving = nil
	if r.err != nil {
		p.problem = "draft_failed"
		return
	}
	if p.problem == "draft_failed" {
		p.problem = ""
	}
	p.keptDraft, p.saveAt = r.draft, time.Time{}
}
