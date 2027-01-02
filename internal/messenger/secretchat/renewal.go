// SPDX-License-Identifier: Unlicense OR MIT

package secretchat

import (
	mt "github.com/gotd/td/crypto"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/tg/e2e"
)

// A proposal has a private exponent. Its recipient instead holds the
// candidate key. Once committed, only the previous receive key remains.
type renewal struct {
	ID        int64
	Proposal  *offer
	Candidate []byte
}

func (s *stream) abandon() {
	if r := s.Renewal; r != nil {
		if r.Proposal != nil {
			clear(r.Proposal.Private)
		}
		clear(r.Candidate)
	}
	s.Renewal = nil
}

func (s *stream) erase() {
	s.abandon()
	clear(s.Previous)
	for _, p := range s.Gaps {
		clear(p.Layer)
	}
}

func (m *mutation) proposal() (offer, error) {
	// Reuse the validated group, never the original exponent. No server
	// contribution is required for subsequent exchanges.
	return makeOffer(&tg.MessagesDhConfig{G: m.G, P: m.Prime, Random: make([]byte, 256)})
}

func (m *mutation) maybeRenew() error {
	s := &m.Stream
	if !m.ReceivedNotify || m.PeerLayer < minimumLayer || s.Renewal != nil || s.Previous != nil || len(s.Gaps) > 0 {
		return nil
	}
	if s.Sent+s.Received >= 100 || s.Sent > 0 && m.now-s.Created >= 7*24*60*60 {
		return m.beginRenewal()
	}
	return nil
}

func (m *mutation) beginRenewal() error {
	s := &m.Stream
	if s.Renewal != nil || s.Previous != nil || len(s.Gaps) > 0 {
		return ErrOperation
	}
	o, err := m.proposal()
	if err != nil {
		return err
	}
	s.Renewal = &renewal{ID: randomID(), Proposal: &o}
	return m.service(&e2e.DecryptedMessageActionRequestKey{ExchangeID: s.Renewal.ID, GA: o.Public})
}

func (m *mutation) install(key []byte) {
	s := &m.Stream
	s.Previous = m.Key
	m.Key = key
	s.Sent, s.Received, s.Created = 0, 0, m.now
}

func (m *mutation) retirePrevious() {
	clear(m.Stream.Previous)
	m.Stream.Previous = nil
}

// A new-key packet can arrive ahead of CommitKey. Switch the sending
// key then, retaining the old receive key only until the gap closes.
func (m *mutation) useCandidate() {
	r := m.Stream.Renewal
	m.install(r.Candidate)
	r.Candidate = nil
}

func (m *mutation) confirm() error {
	s := &m.Stream
	m.retirePrevious()
	if s.Renewal != nil && s.Renewal.Proposal == nil {
		s.abandon()
		return m.service(&e2e.DecryptedMessageActionNoop{})
	}
	return nil
}

func (m *mutation) rekey(action e2e.DecryptedMessageActionClass) error {
	s := &m.Stream
	r := s.Renewal
	reject := func(id int64) error { return m.service(&e2e.DecryptedMessageActionAbortKey{ExchangeID: id}) }
	switch a := action.(type) {
	case *e2e.DecryptedMessageActionRequestKey:
		if a.ExchangeID == 0 {
			return ErrExchange
		}
		if s.Previous != nil || r != nil && r.Proposal == nil {
			return reject(a.ExchangeID)
		}
		if r != nil {
			// Signed 64-bit comparison, identical on both clients.
			if r.ID > a.ExchangeID {
				return nil
			}
			s.abandon()
			if r.ID == a.ExchangeID {
				return nil
			}
		}
		o, err := m.proposal()
		if err != nil {
			return err
		}
		defer clear(o.Private)
		key, err := o.shared(a.GA)
		if err != nil {
			return reject(a.ExchangeID)
		}
		s.Renewal = &renewal{ID: a.ExchangeID, Candidate: key[:]}
		return m.service(&e2e.DecryptedMessageActionAcceptKey{ExchangeID: a.ExchangeID, GB: o.Public, KeyFingerprint: fingerprint(key)})
	case *e2e.DecryptedMessageActionAcceptKey:
		if r == nil || r.ID != a.ExchangeID || r.Proposal == nil {
			return reject(a.ExchangeID)
		}
		key, err := r.Proposal.shared(a.GB)
		s.abandon()
		if err != nil || fingerprint(key) != a.KeyFingerprint {
			clear(key[:])
			return reject(a.ExchangeID)
		}
		// The commit is the last packet encrypted under the previous key.
		if err := m.service(&e2e.DecryptedMessageActionCommitKey{ExchangeID: a.ExchangeID, KeyFingerprint: a.KeyFingerprint}); err != nil {
			return err
		}
		m.install(key[:])
		return nil
	case *e2e.DecryptedMessageActionCommitKey:
		if r == nil || r.ID != a.ExchangeID || r.Proposal != nil {
			return ErrExchange
		}
		if r.Candidate != nil {
			m.useCandidate()
		}
		if len(m.Key) != 256 || fingerprint(mt.Key(m.Key)) != a.KeyFingerprint {
			return ErrExchange
		}
		// The initiator may still send under the old key: Android does
		// until a packet under the new one reaches it. Keep the old one for
		// receiving until its first packet under the new, in ordered.
		s.abandon()
		return m.service(&e2e.DecryptedMessageActionNoop{})
	case *e2e.DecryptedMessageActionAbortKey:
		if r != nil && r.ID == a.ExchangeID {
			if s.Previous != nil {
				return ErrExchange
			}
			s.abandon()
			// Not again at the next packet: a peer that always aborts would
			// be asked for ever.
			s.Sent, s.Received, s.Created = 0, 0, m.now
		}
		return nil
	}
	return ErrUnsupported
}
