// SPDX-License-Identifier: Unlicense OR MIT

package secretchat

import (
	"bytes"
	"testing"

	"github.com/gotd/td/tg/e2e"
)

func (e *endpoint) snapshot(t *testing.T, id int) exchange {
	t.Helper()
	x, err := e.h.load(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	return x
}

func checkRenewed(t *testing.T, a, b *endpoint, id int, initial exchange) {
	t.Helper()
	x, y := a.snapshot(t, id), b.snapshot(t, id)
	if len(x.Key) != 256 || !bytes.Equal(x.Key, y.Key) || bytes.Equal(x.Key, initial.Key) {
		t.Fatal("key not replaced on both sides")
	}
	for _, v := range []exchange{x, y} {
		if v.Verification != initial.Verification || v.Stream.Renewal != nil || v.Stream.Previous != nil || len(v.Stream.Gaps) > 0 {
			t.Fatal("unfinished exchange or changed verification")
		}
	}
}

func TestRenewalAfterRestart(t *testing.T) {
	a, b, id := conversation(t)
	initial := a.snapshot(t, id)
	a.op(t, id, Operation{Kind: RenewKey})
	a.restart(t)
	b.sync(t, Established)
	b.restart(t)
	a.sync(t, Established)
	a.restart(t)
	x := a.snapshot(t, id)
	if !bytes.Equal(x.Stream.Previous, initial.Key) || bytes.Equal(x.Key, initial.Key) {
		t.Fatal("commit did not retain previous receive key")
	}
	b.sync(t, Established)
	b.restart(t)
	a.sync(t, Established)
	// The side that committed may still have been sending under the old
	// key: it goes at the first message under the new.
	if y := b.snapshot(t, id); !bytes.Equal(y.Stream.Previous, initial.Key) {
		t.Fatal("old key dropped before the initiator switched")
	}
	a.send(t, id, "new key")
	b.sync(t, Established)
	b.want(t, id, "new key")
	checkRenewed(t, a, b, id, initial)
}

func TestSimultaneousRenewal(t *testing.T) {
	a, b, id := conversation(t)
	initial := a.snapshot(t, id)
	a.op(t, id, Operation{Kind: RenewKey})
	b.op(t, id, Operation{Kind: RenewKey})
	for range 3 {
		a.sync(t, Established)
		b.sync(t, Established)
	}
	a.send(t, id, "from a")
	b.send(t, id, "from b")
	a.sync(t, Established)
	b.sync(t, Established)
	checkRenewed(t, a, b, id, initial)
}

func TestMissingCommit(t *testing.T) {
	a, b, id := conversation(t)
	initial := a.snapshot(t, id)
	a.op(t, id, Operation{Kind: RenewKey})
	b.sync(t, Established)
	a.hold = true
	a.sync(t, Established)
	a.hold = false
	a.send(t, id, "after commit")
	b.sync(t, Established)
	b.want(t, id)
	b.restart(t)
	a.sync(t, Established)
	if len(a.wire) != 4 || !bytes.Equal(a.wire[1].GetBytes(), a.wire[3].GetBytes()) {
		t.Fatal("wrong commit resent")
	}
	b.sync(t, Established)
	a.sync(t, Established)
	checkRenewed(t, a, b, id, initial)
	b.want(t, id, "after commit")
}

func TestAbortedRenewal(t *testing.T) {
	a, b, id := conversation(t)
	initial := a.snapshot(t, id)
	a.op(t, id, Operation{Kind: RenewKey})
	r := a.snapshot(t, id).Stream.Renewal
	b.inject(t, id, 2, &e2e.DecryptedMessageService{RandomID: 44, Action: &e2e.DecryptedMessageActionAbortKey{ExchangeID: r.ID}})
	a.sync(t, Established)
	x := a.snapshot(t, id)
	if !bytes.Equal(x.Key, initial.Key) || x.Stream.Renewal != nil {
		t.Fatal("aborted candidate retained")
	}
}

func TestRenewalThresholds(t *testing.T) {
	for _, age := range []bool{false, true} {
		a, _, id := conversation(t)
		x := a.snapshot(t, id)
		if age {
			a.clock(epoch + 7*24*60*60 - 1)
		} else {
			// Seed the two persisted counters just below the threshold.
			x.Stream.Sent, x.Stream.Received = 48, 50
			if err := a.h.save(t.Context(), &x, 0); err != nil {
				t.Fatal(err)
			}
		}
		a.send(t, id, "before")
		if a.snapshot(t, id).Stream.Renewal != nil {
			t.Fatal("early renewal")
		}
		if age {
			a.clock(a.date + 1)
		}
		a.send(t, id, "at threshold")
		if a.snapshot(t, id).Stream.Renewal == nil {
			t.Fatal("missing renewal")
		}
		a.send(t, id, "pending")
		if len(a.wire) != 4 {
			t.Fatal("started multiple exchanges")
		}
	}
}
