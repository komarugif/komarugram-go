// SPDX-License-Identifier: Unlicense OR MIT

package mockstore

import (
	"context"
	"slices"
	"time"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/model"
)

var (
	_ model.GroupCalls  = (*Store)(nil)
	_ model.CallSession = demoSession{}
)

// The chats of the demo with a call: a video chat the account manages, a big
// one where who joins may only listen, a live stream from a program, and one
// that is scheduled.
const (
	demoCallManaged   = 14
	demoCallBig       = 7
	demoCallStream    = 4
	demoCallScheduled = 13
)

const (
	demoCallPage = 20
	// demoCallJoin is how long the demo takes to enter a call.
	demoCallJoin = 900 * time.Millisecond
)

// demoCalls are the calls of the demo's chats and the account's presence in
// one of them.
type demoCalls struct {
	rooms    map[int64]*demoCall
	watches  map[int64][]*demoCallWatch
	presence model.CallPresence
	// joining is the entering that goes on: one begun after it ends it.
	joining int
}

type demoCall struct {
	model.GroupCall
	// rest are the members of the pages not read yet.
	rest []model.CallMember
	// limited: who joins may only listen until allowed to speak.
	limited bool
}

type demoCallWatch struct{ changed func() }

// calling are the calls, made when first asked for. The caller holds the lock.
func (s *Store) calling() *demoCalls {
	if s.calls != nil {
		return s.calls
	}
	now := s.created
	member := func(id int64, name string, joined time.Duration, heard time.Duration) model.CallMember {
		m := model.CallMember{
			Chat: model.Chat{ID: id, Kind: model.KindUser, Title: name}, Source: uint32(id),
			Muted: true, CanUnmute: true, Volume: model.CallVolumeFull, Joined: now.Add(-joined),
		}
		if heard >= 0 {
			m.Active = now.Add(-heard)
			m.Muted = heard > 5*time.Second
		}
		return m
	}
	const never = -1
	managed := []model.CallMember{
		member(104, "Павел", 41*time.Minute, 0),
		member(2, "Анна Смирнова", 38*time.Minute, time.Second),
		member(101, "Игорь", 36*time.Minute, 20*time.Second),
		member(102, "Ольга", 30*time.Minute, never),
		member(103, "Константин Константинопольский-Преображенский", 22*time.Minute, never),
		member(105, "Елизавета", 15*time.Minute, never),
		member(106, "Mark", 9*time.Minute, never),
		member(107, "Марина", 4*time.Minute, never),
	}
	managed[1].Camera = true
	managed[3].Muted, managed[3].CanUnmute, managed[3].Hand = true, false, 2
	managed[5].MutedHere = true
	managed[6].CanUnmute = false
	managed[7].About = "Староста, пишите по любым вопросам"

	var big []model.CallMember
	names := []string{"Ольга", "Сергей", "Наталья", "Виктор", "Fiona", "Олег Громов", "Мария Орлова", "Денис", "Mia", "Михаил Петров", "Sam", "Марта", "Ксения", "Victor", "Марат"}
	for i := range 42 {
		m := member(int64(700+i), names[i%len(names)], time.Duration(50-i)*time.Minute, never)
		if i > 3 {
			m.CanUnmute = false
		}
		big = append(big, m)
	}
	big[0].Muted, big[0].Active = false, now
	big[1].Active = now.Add(-40 * time.Second)

	stream := member(demoCallStream, "Новости Go", 95*time.Minute, 0)
	stream.Chat.Kind = model.KindChannel
	y, m, d := now.AddDate(0, 0, 1).Date()
	s.calls = &demoCalls{
		rooms: map[int64]*demoCall{
			demoCallManaged: {GroupCall: model.GroupCall{Chat: demoCallManaged, ID: 1, Count: len(managed), CanManage: true, CanChangeJoinMuted: true, Loaded: true, All: true, Members: managed}},
			demoCallBig: {limited: true, rest: big[demoCallPage:], GroupCall: model.GroupCall{
				Chat: demoCallBig, ID: 2, Title: "Собрание жильцов", Count: len(big), JoinMuted: true, Loaded: true, Members: big[:demoCallPage:demoCallPage],
			}},
			demoCallStream:    {limited: true, GroupCall: model.GroupCall{Chat: demoCallStream, ID: 3, Channel: true, RTMP: true, ListenersHidden: true, Count: 1284, Loaded: true, All: true, Members: []model.CallMember{stream}}},
			demoCallScheduled: {GroupCall: model.GroupCall{Chat: demoCallScheduled, ID: 4, Channel: true, Title: "Рассвет в прямом эфире", Start: time.Date(y, m, d, 6, 30, 0, 0, now.Location()), Loaded: true, All: true}},
		},
		watches: map[int64][]*demoCallWatch{},
	}
	return s.calls
}

// ShowCall makes c the call of its chat in the demo, nil for none: tests draw
// the states of a room with it.
func (s *Store) ShowCall(chat int64, c *model.GroupCall) {
	s.editCalls(chat, func(d *demoCalls) error {
		if delete(d.rooms, chat); c != nil {
			d.rooms[chat] = &demoCall{GroupCall: *c}
		}
		return nil
	})
}

// ShowPresence puts the account in a call as p tells, for tests.
func (s *Store) ShowPresence(p model.CallPresence) {
	s.editCalls(p.Chat, func(d *demoCalls) error { d.presence = p; return nil })
}

// editCalls changes the calls with do, and tells of it whom the call of chat
// is shown to.
func (s *Store) editCalls(chat int64, do func(*demoCalls) error) error {
	s.mu.Lock()
	d := s.calling()
	err := do(d)
	changed, watches := s.changed, slices.Clone(d.watches[chat])
	s.mu.Unlock()
	if changed != nil {
		changed()
	}
	for _, w := range watches {
		w.changed()
	}
	return err
}

// editCall is editCalls for the call chat has. Its members are a copy, which
// do may change: those given before are read by others.
func (s *Store) editCall(ctx context.Context, chat int64, do func(*demoCalls, *demoCall)) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return s.editCalls(chat, func(d *demoCalls) error {
		c := d.rooms[chat]
		if c == nil {
			return model.ErrNoCall
		}
		c.Members = slices.Clone(c.Members)
		do(d, c)
		return nil
	})
}

func (s *Store) CallMark(chat int64) model.CallMark {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch c := s.calling().rooms[chat]; {
	case c == nil:
		return model.CallNone
	case c.Count == 0:
		return model.CallEmpty
	}
	return model.CallActive
}

func (s *Store) GroupCall(chat int64) *model.GroupCall {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.calling().rooms[chat]
	if c == nil {
		return nil
	}
	out := c.GroupCall
	return &out
}

func (s *Store) LoadGroupCall(ctx context.Context, chat int64) error { return ctx.Err() }

func (s *Store) WatchGroupCall(chat int64, changed func()) func() {
	s.mu.Lock()
	defer s.mu.Unlock()
	d, w := s.calling(), &demoCallWatch{changed}
	d.watches[chat] = append(d.watches[chat], w)
	return func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		d.watches[chat] = slices.DeleteFunc(slices.Clone(d.watches[chat]), func(o *demoCallWatch) bool { return o == w })
	}
}

func (s *Store) MoreCallMembers(ctx context.Context, chat int64) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(400 * time.Millisecond): // As long as a round trip.
	}
	return s.editCall(ctx, chat, func(_ *demoCalls, c *demoCall) {
		n := min(demoCallPage, len(c.rest))
		c.Members, c.rest = append(c.Members, c.rest[:n]...), c.rest[n:]
		c.All = len(c.rest) == 0
	})
}

func (s *Store) RemindOfCall(ctx context.Context, chat int64, on bool) error {
	return s.editCall(ctx, chat, func(_ *demoCalls, c *demoCall) { c.Reminder = on })
}

func (s *Store) EditCallMember(ctx context.Context, chat, member int64, edit model.CallEdit) error {
	return s.editCall(ctx, chat, func(_ *demoCalls, c *demoCall) {
		i := slices.IndexFunc(c.Members, func(m model.CallMember) bool { return m.Chat.ID == member })
		if i < 0 {
			return
		}
		m := &c.Members[i]
		if edit.Muted != nil {
			switch {
			case !c.CanManage:
				m.MutedHere = *edit.Muted
			case *edit.Muted:
				m.Muted, m.CanUnmute, m.Active = true, false, time.Time{}
			default:
				m.CanUnmute, m.Hand = true, 0
			}
		}
		if edit.Volume != nil {
			m.Volume = *edit.Volume
		}
		if edit.Hand != nil {
			if m.Hand = 0; *edit.Hand {
				m.Hand = 1
			}
		}
	})
}

func (s *Store) RemoveCallMember(ctx context.Context, chat, member int64) error {
	return s.editCall(ctx, chat, func(_ *demoCalls, c *demoCall) { c.leave(member) })
}

func (s *Store) EndCall(ctx context.Context, chat int64) error {
	return s.editCall(ctx, chat, func(d *demoCalls, _ *demoCall) {
		delete(d.rooms, chat)
		if d.presence.Chat == chat {
			d.presence = model.CallPresence{}
		}
	})
}

// leave takes a member out of the call.
func (c *demoCall) leave(member int64) {
	before := len(c.Members)
	c.Members = slices.DeleteFunc(c.Members, func(m model.CallMember) bool { return m.Chat.ID == member })
	c.Count -= before - len(c.Members)
}

// CallSession implements model.GroupCalls: the demo enters its calls, where
// nothing is heard.
func (s *Store) CallSession() model.CallSession { return demoSession{s} }

type demoSession struct{ s *Store }

func (d demoSession) Presence() model.CallPresence {
	d.s.mu.Lock()
	defer d.s.mu.Unlock()
	return d.s.calling().presence
}

// CallAs are the account and, in the group it manages, its channel.
func (d demoSession) CallAs(ctx context.Context, chat int64) ([]model.Chat, error) {
	d.s.mu.Lock()
	defer d.s.mu.Unlock()
	out := []model.Chat{d.s.demoMe()}
	if chat == demoCallManaged {
		out = append(out, d.s.demoChat(8))
	}
	return out, ctx.Err()
}

// demoMe is the account as a member of a call. The caller holds the lock.
func (s *Store) demoMe() model.Chat {
	return model.Chat{ID: s.me.ID, Kind: model.KindUser, Title: s.me.Name()}
}

func (d demoSession) JoinCall(ctx context.Context, chat, as int64) error {
	if err := d.LeaveCall(ctx); err != nil {
		return err
	}
	var turn int
	err := d.s.editCall(ctx, chat, func(calls *demoCalls, c *demoCall) {
		calls.joining++
		turn = calls.joining
		if as == 0 {
			as = d.s.me.ID
		}
		calls.presence = model.CallPresence{Phase: model.CallJoining, Chat: chat, As: as}
	})
	if err != nil {
		return err
	}
	time.AfterFunc(demoCallJoin, func() {
		defer crash.Recover("join a demo call", nil)
		_ = d.s.editCall(context.Background(), chat, func(calls *demoCalls, c *demoCall) {
			if calls.joining != turn || calls.presence.Phase != model.CallJoining {
				return
			}
			calls.presence.Phase = model.CallIn
			me := d.s.demoMe()
			if as != me.ID {
				me = d.s.demoChat(as)
			}
			m := model.CallMember{Chat: me, Self: true, Muted: true, CanUnmute: !c.limited, Volume: model.CallVolumeFull, Joined: time.Now()}
			if c.limited {
				calls.presence.Microphone = model.MicrophoneSilenced
			}
			if !c.ListenersHidden {
				c.Members = append([]model.CallMember{m}, c.Members...)
			}
			c.Count++
		})
	})
	return nil
}

func (d demoSession) LeaveCall(ctx context.Context) error {
	was := d.Presence()
	if !was.In() {
		return ctx.Err()
	}
	err := d.s.editCall(ctx, was.Chat, func(calls *demoCalls, c *demoCall) {
		calls.presence = model.CallPresence{}
		if c.leave(was.As); c.ListenersHidden && was.Phase == model.CallIn {
			c.Count--
		}
	})
	if err == model.ErrNoCall {
		return nil
	}
	return err
}

func (d demoSession) SetMicrophone(on bool) error {
	was := d.Presence()
	if was.Phase != model.CallIn {
		return nil
	}
	return d.s.editCall(context.Background(), was.Chat, func(calls *demoCalls, c *demoCall) {
		p := &calls.presence
		silenced := p.Microphone == model.MicrophoneSilenced || p.Microphone == model.MicrophoneHand
		switch {
		case silenced && on:
			p.Microphone = model.MicrophoneHand
		case silenced:
			p.Microphone = model.MicrophoneSilenced
		case on:
			p.Microphone = model.MicrophoneOn
		default:
			p.Microphone = model.MicrophoneOff
		}
		for i := range c.Members {
			m := &c.Members[i]
			if !m.Self {
				continue
			}
			if m.Muted, m.Hand = p.Microphone != model.MicrophoneOn, 0; p.Microphone == model.MicrophoneHand {
				m.Hand = 1
			}
			if !m.Muted {
				m.Active = time.Now()
			}
		}
	})
}

func (d demoSession) SetCamera(on bool) error {
	was := d.Presence()
	if was.Phase != model.CallIn {
		return nil
	}
	return d.s.editCall(context.Background(), was.Chat, func(calls *demoCalls, c *demoCall) {
		calls.presence.Camera = on
		for i := range c.Members {
			if c.Members[i].Self {
				c.Members[i].Camera = on
			}
		}
	})
}

// playCalls has the members of the demo's calls speak in turn, one more each
// time it is called.
func (s *Store) playCalls(turn int) {
	for _, chat := range []int64{demoCallManaged, demoCallBig, demoCallStream} {
		_ = s.editCall(context.Background(), chat, func(_ *demoCalls, c *demoCall) {
			var able []int
			for i, m := range c.Members {
				if !m.Silenced() && !m.Self {
					able = append(able, i)
				}
			}
			for k, i := range able {
				m := &c.Members[i]
				// Two in three turns one speaks, and at times another with them.
				speaks := turn%3 != 2 && k == turn/3%len(able) || turn%5 == 0 && k == 1
				if m.Muted = !speaks && !c.RTMP; !m.Muted {
					m.Active = time.Now()
				}
			}
		})
	}
}

// StartCalls has the demo's calls go on until the process ends.
func (s *Store) StartCalls() {
	go func() {
		defer crash.Recover("demo calls", nil)
		for turn := 0; ; turn++ {
			time.Sleep(3 * time.Second)
			s.playCalls(turn)
		}
	}()
}
