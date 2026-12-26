// SPDX-License-Identifier: Unlicense OR MIT

package model

import (
	"context"
	"time"
)

// JournalKind is stored on disk. Append kinds, never renumber them.
type JournalKind uint8

const (
	JournalOnline JournalKind = 1 + iota
	JournalMention
	JournalChatNew
	JournalChatDeleted
	JournalChatCleared
	JournalEdit
	JournalAdmin
)

// VisitPart tells what of the sessions of a user an event is drawn as.
type VisitPart uint8

const (
	// VisitWhole is who was online, and each session.
	VisitWhole VisitPart = iota
	// VisitName is who was online, over the sessions.
	VisitName
	// VisitTime is a session under that.
	VisitTime
)

type JournalEvent struct {
	ID        int64
	Kind      JournalKind
	At, Until time.Time
	ChatID    int64
	Name      string
	ChatKind  ChatKind
	Message   *Message `json:",omitempty"`
	Own       bool
	// Expected is the expiry Telegram gave an online status.
	Expected time.Time `json:",omitzero"`
	// Visits are the sessions a list shows as one event, newest first, its
	// own among them; none for a single one. Part is what of them it says.
	Visits []JournalEvent `json:"-"`
	Part   VisitPart      `json:"-"`
	Before *Message       `json:",omitempty"`
	Admin  *AdminEvent    `json:",omitempty"`
}

// AdminKind groups actions by the filters channels.getAdminLog accepts.
type AdminKind uint8

const (
	AdminUnknown AdminKind = iota
	AdminDelete
	AdminEdit
	AdminPin
	AdminJoin
	AdminLeave
	AdminBan
	AdminPromote
	AdminSettings
	AdminInvite
	AdminCall
	AdminTopic
	AdminSend
)

type AdminEvent struct {
	ChatID, ID, ActorID     int64
	At                      time.Time
	Kind                    AdminKind
	Actor, Target, Old, New string
	Action                  string
	Before, After           *Message
}

func (e AdminEvent) Event() JournalEvent {
	return JournalEvent{Kind: JournalAdmin, ChatID: e.ChatID, ID: e.ID, At: e.At, Admin: &e}
}

const JournalPageSize = 100

// JournalCursor is exclusive. A zero time starts at the newest event.
type JournalCursor struct {
	At time.Time
	ID int64
}

func (e JournalEvent) Cursor() JournalCursor { return JournalCursor{e.At, e.ID} }

func (c JournalCursor) Includes(e JournalEvent) bool {
	return c.At.IsZero() || e.At.Before(c.At) || e.At.Equal(c.At) && e.ID < c.ID
}

type JournalQuery struct {
	ChatID int64
	Before JournalCursor
	Kinds  []JournalKind
	Edits  bool
}

type JournalStore interface {
	SetJournal(on bool, days int)
	Journal(context.Context, JournalQuery) ([]JournalEvent, error)
	JournalRevision(chat int64) uint64
}

type AdminQuery struct {
	ChatID, MaxID, MinID int64
	Kinds                []AdminKind
	Disk                 bool
}

type AdminLogStore interface {
	AdminLogAvailable(chat int64) bool
	AdminLog(context.Context, AdminQuery) ([]AdminEvent, error)
	AdminRevision(chat int64) uint64
}
