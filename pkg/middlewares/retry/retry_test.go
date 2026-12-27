package retry

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/telegram"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"
)

// server fails at its first requests with err, and keeps when each came.
type server struct {
	fails int
	err   error
	start time.Time
	at    []time.Duration
}

func (s *server) Invoke(context.Context, bin.Encoder, bin.Decoder) error {
	s.at = append(s.at, time.Since(s.start))
	if len(s.at) <= s.fails {
		return s.err
	}
	return nil
}

func TestMiddleware(t *testing.T) {
	failed := tgerr.New(500, "RPC_CALL_FAIL")
	for _, c := range []struct {
		name    string
		fails   int
		err     error
		in      bin.Encoder
		timeout time.Duration
		cancel  time.Duration
		at      []time.Duration
		want    error
	}{
		{name: "none", at: []time.Duration{0}},
		{name: "one", fails: 1, err: failed, at: []time.Duration{0, 5 * time.Second}},
		{name: "all", fails: 9, err: failed, at: []time.Duration{0, 5 * time.Second, 12 * time.Second, 21 * time.Second}, want: failed},
		{name: "refused", fails: 9, err: tgerr.New(400, "PEER_ID_INVALID"), at: []time.Duration{0}, want: tgerr.New(400, "PEER_ID_INVALID")},
		{name: "no time left", fails: 9, err: failed, timeout: 12 * time.Second, at: []time.Duration{0, 5 * time.Second}, want: failed},
		{name: "cancelled", fails: 9, err: failed, cancel: 7 * time.Second, at: []time.Duration{0, 5 * time.Second}, want: context.Canceled},
		{name: "typing", fails: 9, err: failed, in: &tg.MessagesSetTypingRequest{}, at: []time.Duration{0}, want: failed},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				if c.timeout > 0 {
					ctx, cancel = context.WithTimeout(ctx, c.timeout)
					defer cancel()
				}
				if c.cancel > 0 {
					stop := time.AfterFunc(c.cancel, cancel)
					defer stop.Stop()
				}
				if c.in == nil {
					c.in = &tg.HelpGetConfigRequest{}
				}
				s := &server{fails: c.fails, err: c.err, start: time.Now()}
				// Twice, as through a pool of the account's own data center.
				var next tg.Invoker = Middleware().Handle(s)
				err := Middleware().Handle(next).Invoke(ctx, c.in, nil)
				if !same(err, c.want) {
					t.Errorf("error %v, want %v", err, c.want)
				}
				if len(s.at) != len(c.at) {
					t.Fatalf("asked at %v, want %v", s.at, c.at)
				}
				for i := range s.at {
					if s.at[i] != c.at[i] {
						t.Fatalf("asked at %v, want %v", s.at, c.at)
					}
				}
			})
		})
	}
}

func same(err, want error) bool {
	if rpc, ok := tgerr.As(want); ok {
		return tgerr.Is(err, rpc.Type)
	}
	return errors.Is(err, want)
}

var _ telegram.Middleware = Middleware()
