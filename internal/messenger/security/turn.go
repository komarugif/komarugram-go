// SPDX-License-Identifier: Unlicense OR MIT

package security

import (
	"bytes"
	"context"
	"errors"
	"log"
	"time"
)

// Two processes may share the local data: the client with windows and the
// one in a terminal. What one of them switches the other has read before, and
// it must neither rewrite the same files at once nor write with a key that is
// gone. So a process takes its turn to switch or to unlock, reads the
// configuration anew then, and connects no account once it has Changed; and
// nothing is switched while another process has an account open
// (SetSwitchCheck).

// ErrTurnTaken is what SetTurn's function returns while another process has
// the turn.
var ErrTurnTaken = errors.New("security: another client is switching or unlocking the local data")

// turnPoll is how often a taken turn is asked for again.
const turnPoll = 100 * time.Millisecond

// SetTurn installs what one process at a time holds, failing at once with
// ErrTurnTaken while another one does.
func (m *Manager) SetTurn(turn func() (release func(), err error)) {
	m.mu.Lock()
	m.turn = turn
	m.mu.Unlock()
}

// takeTurn waits for the turn: another process may be encrypting all there is.
func (m *Manager) takeTurn(ctx context.Context) (release func(), err error) {
	m.mu.Lock()
	turn := m.turn
	m.mu.Unlock()
	if turn == nil {
		return func() {}, nil
	}
	for {
		release, err := turn()
		if !errors.Is(err, ErrTurnTaken) {
			return release, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(turnPoll):
		}
	}
}

// reread takes the configuration as it is now, nil when another process has
// turned the protection off meanwhile, and what unseals its key.
func (m *Manager) reread() (*config, TPM, error) {
	cfg, disabling, err := readConfig(m.path)
	if err != nil {
		return nil, nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.config, m.disabling = cfg, disabling
	if cfg == nil {
		m.ready = true
		m.signalLocked()
		return nil, nil, nil
	}
	sealer, usable := m.sealerLocked(cfg)
	if !usable {
		return nil, nil, ErrUnavailable
	}
	return cfg, sealer, nil
}

// Changed reports whether another process has switched the protection since
// this one read or switched it: what this one would write then, with a key
// that is gone or with none, nobody could read.
func (m *Manager) Changed() bool {
	// What this process switches itself is told by its state.
	return !m.State().Busy && m.switched() && !m.State().Busy
}

// switched is Changed, for a process that has the turn.
func (m *Manager) switched() bool {
	cfg, disabling, err := readConfig(m.path)
	if err != nil {
		log.Printf("local data protection: %v", err)
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if cfg == nil || m.config == nil {
		return cfg != m.config
	}
	return disabling != m.disabling || !bytes.Equal(cfg.Salt, m.config.Salt)
}
