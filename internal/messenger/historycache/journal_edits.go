// SPDX-License-Identifier: Unlicense OR MIT

package historycache

import (
	"context"
	"encoding/json"
	"time"

	"komarugram/internal/messenger/model"
)

// The next saved version started when this one was replaced. For the
// last version read the current message, including its hidden edit time.
// Negative row ids keep edits apart from events at the same second.
func (c *Cache) journalEdits(ctx context.Context, q model.JournalQuery) ([]model.JournalEvent, error) {
	const query = `WITH versions AS (
 SELECT -e.rowid AS key,e.payload AS old,e.replaced,
 coalesce((SELECT payload FROM edits n WHERE n.chat=e.chat AND n.id=e.id AND n.at>e.at ORDER BY n.at LIMIT 1),m.payload) AS next
 FROM edits e LEFT JOIN messages m ON m.chat=e.chat AND m.id=e.id WHERE e.chat=?
 ), changes AS (
 SELECT key,old,next,CASE WHEN replaced<>0 THEN replaced ELSE
 max(coalesce(unixepoch(json_extract(CAST(next AS TEXT),'$.EditedAt')),0),
 coalesce(unixepoch(json_extract(CAST(next AS TEXT),'$.HiddenEditAt')),0),
 coalesce(unixepoch(json_extract(CAST(next AS TEXT),'$.Date')),0)) END AS stamp
 FROM versions WHERE next IS NOT NULL)
 SELECT key,old,next,stamp FROM changes WHERE (stamp,key)<(?,?) ORDER BY stamp DESC,key DESC LIMIT ?`
	before := q.Before.At.Unix()
	if q.Before.At.IsZero() {
		before = 1 << 62
	}
	rows, err := c.db.QueryContext(ctx, query, q.ChatID, before, q.Before.ID, model.JournalPageSize)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.JournalEvent
	for rows.Next() {
		var id, at int64
		var a, b []byte
		if err = rows.Scan(&id, &a, &b, &at); err != nil {
			return nil, err
		}
		var old, next model.Message
		if err = json.Unmarshal(a, &old); err != nil {
			return nil, err
		}
		if err = json.Unmarshal(b, &next); err != nil {
			return nil, err
		}
		out = append(out, model.JournalEvent{ID: id, At: time.Unix(at, 0), Kind: model.JournalEdit, ChatID: q.ChatID, Before: &old, Message: &next})
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	for i, e := range out {
		if e.Before.GroupedID != 0 {
			if err = c.editAlbum(ctx, &out[i]); err != nil {
				return nil, err
			}
		}
	}
	return out, nil
}

// editAlbum reconstructs the other parts on either side of the edit.
// Album messages are adjacent in the chat but can have gaps in their ids.
func (c *Cache) editAlbum(ctx context.Context, e *model.JournalEvent) error {
	rows, err := c.db.QueryContext(ctx, `SELECT m.payload,v.payload FROM messages m LEFT JOIN edits v ON v.chat=m.chat AND v.id=m.id
 WHERE m.chat=? AND m.payload IS NOT NULL AND json_extract(CAST(m.payload AS TEXT),'$.GroupedID')=? ORDER BY m.id,v.at`, e.ChatID, e.Before.GroupedID)
	if err != nil {
		return err
	}
	defer rows.Close()
	var current []model.Message
	var kept []model.Message
	for rows.Next() {
		var a, b []byte
		if err = rows.Scan(&a, &b); err != nil {
			return err
		}
		var m model.Message
		if err = json.Unmarshal(a, &m); err != nil {
			return err
		}
		if len(current) == 0 || current[len(current)-1].Key != m.Key {
			current = append(current, m)
		}
		if len(b) > 0 {
			var old model.Message
			if err = json.Unmarshal(b, &old); err != nil {
				return err
			}
			kept = append(kept, old)
		}
	}
	if err = rows.Err(); err != nil {
		return err
	}
	if len(current) < 2 {
		return nil
	}
	versions := model.GroupAlbums(model.Versions(model.Message{Attachments: current}, kept))
	for i, v := range versions {
		if i == 0 || v.Date.Unix() != e.At.Unix() {
			continue
		}
		for j, m := range []*model.Message{e.Before, e.Message} {
			for _, part := range versions[i-1+j].Attachments {
				m.Attachments = append(m.Attachments, part.Original())
			}
		}
		break
	}
	return nil
}
