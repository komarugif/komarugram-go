// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"slices"
	"sync"
	"time"

	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/model"
)

var _ model.GroupCalls = (*Store)(nil)

const (
	// callBarMembers are asked for with a call: the bar shows three.
	callBarMembers = 3
	callPage       = 50
	// callGap is how long an update that came too early waits for those
	// before it, until the call is read again.
	callGap = 3 * time.Second
	// callKept is how many members are kept of a call no room shows.
	callKept = 10
	// callQueueMost bounds the updates that wait.
	callQueueMost = 500
)

// groupCalls are the calls of the account's chats.
type groupCalls struct {
	mu    sync.Mutex
	marks map[int64]model.CallMark
	rooms map[int64]*callRoom
	// watches are who shows the calls of the chats.
	watches map[int64][]*callWatch
}

// callWatch is told of each change of a call.
type callWatch struct{ changed func() }

// callChanged tells the windows and the rooms that the call of chat changed.
// The caller holds no lock.
func (s *Store) callChanged(chat int64) {
	s.changed()
	g := &s.calls
	g.mu.Lock()
	watches := slices.Clone(g.watches[chat])
	g.mu.Unlock()
	for _, w := range watches {
		w.changed()
	}
}

// callRoom is a call, kept as Telegram's updates change it. Its version grows
// by one with an update that has a versioned member; one that comes before its
// turn waits, as in Telegram Desktop. groupCalls.mu guards it.
type callRoom struct {
	input   tg.InputGroupCall
	call    model.GroupCall // without Members
	version int
	members []callMember
	// count is Telegram's own number of members.
	count int
	next  string
	queue []callUpdate
	gap   *time.Timer
	// watchers are the rooms that show the call. reading is set while it is
	// read, and generation changes as it is read anew: a page asked for before
	// is of a list that is no more.
	watchers   int
	reading    bool
	paging     bool
	generation int
	// snapshot is what was given last, nil once it is outdated.
	snapshot *model.GroupCall
}

type callMember struct {
	model.CallMember
	// min: no more than a min participant told of them.
	min bool
}

// callUpdate is one that waits: of the call, or of members.
type callUpdate struct {
	version   int
	call      *tg.GroupCall
	members   []tg.GroupCallParticipant
	versioned bool
}

// rank orders the updates of one version: the call, then members who do not
// change it, then those who do.
func (u callUpdate) rank() int {
	switch {
	case u.call != nil:
		return 0
	case !u.versioned:
		return 1
	}
	return 2
}

// from is the version the update may be applied to.
func (u callUpdate) from() int {
	if u.versioned {
		return u.version - 1
	}
	return u.version
}

// peerCallMark is what the flags of a chat tell of its call.
func peerCallMark(active, notEmpty bool) model.CallMark {
	switch {
	case active && notEmpty:
		return model.CallActive
	case active:
		return model.CallEmpty
	}
	return model.CallNone
}

// noteCallMarks keeps the flags of chats an answer or an update told of.
func (s *Store) noteCallMarks(chats []tg.ChatClass) {
	g := &s.calls
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, c := range chats {
		switch c := c.(type) {
		case *tg.Chat:
			g.setMark(peerID(&tg.PeerChat{ChatID: c.ID}), peerCallMark(c.CallActive, c.CallNotEmpty))
		case *tg.Channel:
			if !c.Min {
				g.setMark(peerID(&tg.PeerChannel{ChannelID: c.ID}), peerCallMark(c.CallActive, c.CallNotEmpty))
			}
		}
	}
}

func (g *groupCalls) setMark(chat int64, m model.CallMark) {
	if m == model.CallNone {
		delete(g.marks, chat)
		return
	}
	if g.marks == nil {
		g.marks = map[int64]model.CallMark{}
	}
	g.marks[chat] = m
}

func (s *Store) CallMark(chat int64) model.CallMark {
	g := &s.calls
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.marks[chat]
}

func (s *Store) GroupCall(chat int64) *model.GroupCall {
	g := &s.calls
	g.mu.Lock()
	defer g.mu.Unlock()
	r := g.rooms[chat]
	if r == nil {
		return nil
	}
	return r.shown()
}

func (r *callRoom) shown() *model.GroupCall {
	if r.snapshot == nil {
		c := r.call
		c.All = c.Loaded && r.all()
		c.Count = max(r.count, len(r.members))
		if c.All && !c.ListenersHidden {
			c.Count = len(r.members)
		}
		c.Members = make([]model.CallMember, len(r.members))
		for i, m := range r.members {
			c.Members[i] = m.CallMember
		}
		r.snapshot = &c
	}
	return r.snapshot
}

// all tells whether every member is known.
func (r *callRoom) all() bool { return r.next == "" && len(r.members) >= r.count }

// put makes r the call of chat, in place of another one.
func (g *groupCalls) put(chat int64, input tg.InputGroupCall) *callRoom {
	r := g.rooms[chat]
	if r != nil && r.input.ID == input.ID {
		r.input = input
		return r
	}
	if r != nil {
		r.stop()
	}
	if g.rooms == nil {
		g.rooms = map[int64]*callRoom{}
	}
	r = &callRoom{input: input, call: model.GroupCall{Chat: chat, ID: input.ID}, watchers: len(g.watches[chat])}
	g.rooms[chat] = r
	return r
}

func (g *groupCalls) drop(chat int64) {
	if r := g.rooms[chat]; r != nil {
		r.stop()
		delete(g.rooms, chat)
	}
	delete(g.marks, chat)
}

func (r *callRoom) stop() {
	r.generation++
	if r.gap != nil {
		r.gap.Stop()
		r.gap = nil
	}
}

// byID is the call with the id, and its chat.
func (g *groupCalls) byID(id int64) (int64, *callRoom) {
	for chat, r := range g.rooms {
		if r.input.ID == id {
			return chat, r
		}
	}
	return 0, nil
}

// noteFullCall keeps the call of a chat read whole, nil for none.
func (s *Store) noteFullCall(chat int64, call tg.InputGroupCallClass) {
	g := &s.calls
	g.mu.Lock()
	defer g.mu.Unlock()
	input, ok := call.(*tg.InputGroupCall)
	if !ok {
		g.drop(chat)
		return
	}
	g.put(chat, *input)
	if g.marks[chat] == model.CallNone {
		g.setMark(chat, model.CallEmpty)
	}
}

// applyGroupCall takes updateGroupCall.
func (s *Store) applyGroupCall(u *tg.UpdateGroupCall) {
	if u.LiveStory {
		return // A story of a chat, not a call of it.
	}
	var chat int64
	defer func() { s.callChanged(chat) }()
	g := &s.calls
	g.mu.Lock()
	defer g.mu.Unlock()
	switch c := u.Call.(type) {
	case *tg.GroupCallDiscarded:
		of, r := g.byID(c.ID)
		if r != nil {
			chat = of
			g.drop(chat)
		}
	case *tg.GroupCall:
		if c.Conference {
			return
		}
		of, r := g.byID(c.ID)
		chat = of
		if r == nil {
			peer, ok := u.GetPeer()
			if !ok {
				return
			}
			chat = peerID(peer)
			r = g.put(chat, tg.InputGroupCall{ID: c.ID, AccessHash: c.AccessHash})
		}
		s.receive(chat, r, callUpdate{version: c.Version, call: c})
		g.noteCount(chat, r)
	}
}

// applyCallMembers takes updateGroupCallParticipants.
func (s *Store) applyCallMembers(u *tg.UpdateGroupCallParticipants) {
	input, ok := u.Call.(*tg.InputGroupCall)
	if !ok {
		return
	}
	var chat int64
	defer func() { s.callChanged(chat) }()
	g := &s.calls
	g.mu.Lock()
	defer g.mu.Unlock()
	of, r := g.byID(input.ID)
	if r == nil {
		return
	}
	chat = of
	s.receive(chat, r, callUpdate{version: u.Version, members: u.Participants,
		versioned: slices.ContainsFunc(u.Participants, func(p tg.GroupCallParticipant) bool { return p.Versioned })})
	g.noteCount(chat, r)
}

// noteCount has the mark of the chat follow the number of members.
func (g *groupCalls) noteCount(chat int64, r *callRoom) {
	g.setMark(chat, peerCallMark(true, max(r.count, len(r.members)) > 0))
}

// receive applies u, or has it wait for its turn, and then all that waited for
// it. The caller holds the lock.
func (s *Store) receive(chat int64, r *callRoom, u callUpdate) {
	switch {
	case r.version == 0 && u.call != nil, r.version != 0 && u.from() == r.version:
		s.applyCallUpdate(r, u)
	case r.version != 0 && u.from() < r.version:
		return // Of the past.
	default:
		if len(r.queue) >= callQueueMost {
			r.queue = nil
			s.rereadCall(chat, r)
			return
		}
		r.queue = append(r.queue, u)
	}
	s.drainCall(chat, r)
}

// drainCall applies what waited and may be applied now, and lets the past go.
func (s *Store) drainCall(chat int64, r *callRoom) {
	slices.SortStableFunc(r.queue, func(a, b callUpdate) int {
		if a.version != b.version {
			return a.version - b.version
		}
		return a.rank() - b.rank()
	})
	before := len(r.queue)
	for r.version != 0 && len(r.queue) > 0 && r.queue[0].from() <= r.version {
		u := r.queue[0]
		r.queue = r.queue[1:]
		if u.from() == r.version {
			s.applyCallUpdate(r, u)
		}
	}
	switch {
	case len(r.queue) == 0:
		r.queue = nil
		if r.gap != nil {
			r.gap.Stop()
			r.gap = nil
		}
	case r.gap == nil || len(r.queue) != before:
		if r.gap != nil {
			r.gap.Stop()
		}
		id := r.input.ID
		r.gap = time.AfterFunc(callGap, func() {
			defer crash.Recover("read a call again", nil)
			g := &s.calls
			g.mu.Lock()
			defer g.mu.Unlock()
			if r := g.rooms[chat]; r != nil && r.input.ID == id && len(r.queue) > 0 {
				r.gap = nil
				s.rereadCall(chat, r)
			}
		})
	}
}

// rereadCall reads the call again, in the background.
func (s *Store) rereadCall(chat int64, r *callRoom) {
	if r.reading {
		return
	}
	go func() {
		defer crash.Recover("read a call again", nil)
		_ = s.LoadGroupCall(s.history.ctx, chat)
	}()
}

func (s *Store) applyCallUpdate(r *callRoom, u callUpdate) {
	if u.call != nil {
		r.setCall(u.call)
		return
	}
	r.version = max(u.version, 1)
	for _, p := range u.members {
		s.setCallMember(r, p, true)
	}
	r.trim()
	r.snapshot = nil
}

// setCall takes the fields of the call; a min one lacks what the account may
// do with it.
func (r *callRoom) setCall(c *tg.GroupCall) {
	r.version = max(c.Version, 1)
	r.count = max(c.ParticipantsCount, 0)
	m := &r.call
	m.Title = c.Title
	m.RTMP, m.ListenersHidden, m.OldestFirst, m.JoinMuted = c.RtmpStream, c.ListenersHidden, c.JoinDateAsc, c.JoinMuted
	m.Start = time.Time{}
	if date, ok := c.GetScheduleDate(); ok && date > 0 {
		m.Start = time.Unix(int64(date), 0)
	}
	if !c.Min {
		m.CanChangeJoinMuted, m.Reminder = c.CanChangeJoinMuted, c.ScheduleStartSubscribed
	}
	r.snapshot = nil
}

// setCallMember takes what p tells of a member. live is for an update, whose
// comings and goings change the number of members; a list has them counted.
func (s *Store) setCallMember(r *callRoom, p tg.GroupCallParticipant, live bool) {
	id := peerID(p.Peer)
	i := slices.IndexFunc(r.members, func(m callMember) bool { return m.Chat.ID == id })
	if p.Left {
		if i >= 0 {
			r.members = slices.Delete(r.members, i, i+1)
		}
		if live && r.count > 0 {
			r.count--
		}
		return
	}
	m := callMember{min: p.Min, CallMember: model.CallMember{
		Chat: s.personChat(id), Self: p.Self, Source: uint32(p.Source),
		Muted: p.Muted, CanUnmute: !p.Muted || p.CanSelfUnmute, MutedHere: p.MutedByYou,
		Volume: model.CallVolumeFull, Hand: p.RaiseHandRating, Joined: time.Unix(int64(p.Date), 0), About: p.About,
	}}
	if v, ok := p.GetVolume(); ok {
		m.Volume = min(max(v, 1), model.CallVolumeMost)
	}
	if date, ok := p.GetActiveDate(); ok && date > 0 {
		m.Active = time.Unix(int64(date), 0)
	}
	if v, ok := p.GetVideo(); ok {
		m.Camera, m.CameraPaused = true, v.Paused
	}
	_, m.Screen = p.GetPresentation()
	if i < 0 {
		r.members = append(r.members, m)
	} else {
		old := r.members[i]
		if p.Min {
			// A min one does not tell what is the account's own.
			m.Self = m.Self || old.Self
			if !old.min {
				m.MutedHere, m.Volume, m.min = old.MutedHere, old.Volume, false
			}
		}
		if old.Active.After(m.Active) {
			m.Active = old.Active
		}
		r.members[i] = m
	}
	if live && p.JustJoined {
		r.count++
	}
}

// trim lets go of members no room shows: the bar needs a few.
func (r *callRoom) trim() {
	if r.watchers == 0 && len(r.members) > callKept {
		r.count = max(r.count, len(r.members))
		r.members = slices.Clone(r.members[:callKept])
		r.next = ""
		r.snapshot = nil
	}
}

func (s *Store) WatchGroupCall(chat int64, changed func()) func() {
	g := &s.calls
	g.mu.Lock()
	defer g.mu.Unlock()
	w := &callWatch{changed: changed}
	if g.watches == nil {
		g.watches = map[int64][]*callWatch{}
	}
	g.watches[chat] = append(g.watches[chat], w)
	if r := g.rooms[chat]; r != nil {
		r.watchers = len(g.watches[chat])
	}
	return func() {
		g.mu.Lock()
		defer g.mu.Unlock()
		left := slices.DeleteFunc(g.watches[chat], func(o *callWatch) bool { return o == w })
		if g.watches[chat] = left; len(left) == 0 {
			delete(g.watches, chat)
		}
		if r := g.rooms[chat]; r != nil {
			r.watchers = len(left)
			r.trim()
		}
	}
}

// callOperation begins a request about the call of chat.
func (s *Store) callOperation(ctx context.Context, chat int64) (context.Context, *tg.Client, tg.InputGroupCall, func(), error) {
	ctx, api, _, _, done, err := s.peerOperation(ctx, chat)
	if err != nil {
		return nil, nil, tg.InputGroupCall{}, nil, err
	}
	s.calls.mu.Lock()
	r := s.calls.rooms[chat]
	s.calls.mu.Unlock()
	if r == nil {
		done()
		return nil, nil, tg.InputGroupCall{}, nil, model.ErrNoCall
	}
	return ctx, api, r.input, done, nil
}

// callError forgets a call Telegram says there is none of.
func (s *Store) callError(chat, id int64, err error) error {
	if !tgerr.Is(err, "GROUPCALL_INVALID", "GROUPCALL_FORBIDDEN", "GROUPCALL_ALREADY_DISCARDED") {
		return err
	}
	g := &s.calls
	g.mu.Lock()
	if r := g.rooms[chat]; r != nil && r.input.ID == id {
		g.drop(chat)
	}
	g.mu.Unlock()
	s.callChanged(chat)
	return model.ErrNoCall
}

func (s *Store) LoadGroupCall(ctx context.Context, chat int64) error {
	if s.GroupCall(chat) == nil {
		// Only the chat read whole tells which call it has.
		if err := s.RefreshSendPermissions(ctx, chat); err != nil {
			return err
		}
	}
	ctx, api, input, done, err := s.callOperation(ctx, chat)
	if err != nil {
		return err
	}
	defer done()
	g := &s.calls
	g.mu.Lock()
	r := g.rooms[chat]
	if r == nil || r.reading {
		g.mu.Unlock()
		return nil
	}
	r.reading = true
	limit := callBarMembers
	if r.watchers > 0 {
		limit = callPage
	}
	g.mu.Unlock()
	defer func() {
		g.mu.Lock()
		r.reading = false
		g.mu.Unlock()
	}()
	res, err := api.PhoneGetGroupCall(ctx, &tg.PhoneGetGroupCallRequest{Call: &input, Limit: limit})
	if err != nil {
		return s.callError(chat, input.ID, err)
	}
	s.rememberPeers(res.Users, res.Chats)
	call, ok := res.Call.(*tg.GroupCall)
	if !ok {
		return s.callError(chat, input.ID, &tgerr.Error{Type: "GROUPCALL_INVALID"})
	}
	broadcast, manage := s.callRights(chat)
	defer s.callChanged(chat) // After the lock is let go.
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.rooms[chat] != r {
		return nil
	}
	r.generation++
	r.setCall(call)
	r.call.Channel, r.call.CanManage, r.call.Loaded = broadcast, manage, true
	r.members, r.next = nil, res.ParticipantsNextOffset
	for _, p := range res.Participants {
		s.setCallMember(r, p, false)
	}
	r.snapshot = nil
	// What waited may be of after this answer, or of before it.
	s.drainCall(chat, r)
	g.noteCount(chat, r)
	return nil
}

// callRights tells whether chat is a channel, and whether the account manages
// its calls.
func (s *Store) callRights(chat int64) (broadcast, manage bool) {
	_, p, _ := s.chatPeer(chat)
	return p.Rights.Broadcast, p.Rights.Creator || p.Rights.Management&model.AdminCalls != 0
}

func (s *Store) MoreCallMembers(ctx context.Context, chat int64) error {
	ctx, api, input, done, err := s.callOperation(ctx, chat)
	if err != nil {
		return err
	}
	defer done()
	g := &s.calls
	g.mu.Lock()
	r := g.rooms[chat]
	if r == nil || r.paging || r.reading || r.call.Loaded && r.all() {
		g.mu.Unlock()
		return nil
	}
	r.paging = true
	next, generation := r.next, r.generation
	g.mu.Unlock()
	defer func() {
		g.mu.Lock()
		r.paging = false
		g.mu.Unlock()
	}()
	res, err := api.PhoneGetGroupParticipants(ctx, &tg.PhoneGetGroupParticipantsRequest{Call: &input, Offset: next, Limit: callPage})
	if err != nil {
		return s.callError(chat, input.ID, err)
	}
	s.rememberPeers(res.Users, res.Chats)
	defer s.callChanged(chat) // After the lock is let go.
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.rooms[chat] != r || r.generation != generation {
		return nil
	}
	for _, p := range res.Participants {
		s.setCallMember(r, p, false)
	}
	r.next, r.count = res.NextOffset, max(res.Count, 0)
	if len(res.Participants) == 0 || r.next == "" {
		// The end, whatever the count says: it may be of a moment before.
		r.next, r.count = "", min(r.count, len(r.members))
		if r.call.ListenersHidden {
			r.count = max(res.Count, len(r.members))
		}
	}
	r.trim()
	r.snapshot = nil
	return nil
}
