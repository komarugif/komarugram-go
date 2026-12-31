// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import "github.com/gotd/td/tgerr"

func (r peerRights) slowModeApplies() bool {
	return r.Megagroup && !r.Gigagroup && !r.Creator && !r.Admin && !r.Unrestricted
}

// slowModeSent also covers messages sent from another session. Dates are
// in Telegram time and all topics share the parent group's deadline.
// The caller holds c.mu.
func (c *conversation) slowModeSent(id, at int64) {
	p := c.peers[id]
	r := &p.Rights
	if !r.slowModeApplies() || r.SlowModeSeconds <= 0 {
		return
	}
	if until := at + int64(r.SlowModeSeconds); until > r.SlowModeUntil {
		r.SlowModeUntil = until
		c.setPeer(id, p)
	}
}

// Some successful sends only return a short acknowledgement. A server
// refusal supplies the actual remaining time even before a full refresh.
func (s *Store) slowModeResult(id int64, err error) {
	wait, refused := tgerr.AsType(err, "SLOWMODE_WAIT")
	if err != nil && !refused {
		return
	}
	// An answer of before the send tells of the deadline before it.
	s.fullChannels.drop(id)
	now := s.serverNow().Unix()
	c := s.history
	c.mu.Lock()
	defer c.mu.Unlock()
	if err == nil {
		// A message update may already have supplied the delivery time.
		// Completing the same request later must not extend that deadline.
		if c.peers[id].Rights.SlowModeUntil <= now {
			c.slowModeSent(id, now)
		}
		return
	}
	p := c.peers[id]
	if wait.Argument > 0 && p.Rights.slowModeApplies() {
		p.Rights.SlowModeUntil = now + int64(wait.Argument)
		p.Rights.SlowModeSeconds = max(p.Rights.SlowModeSeconds, wait.Argument)
		c.setPeer(id, p)
	}
}
