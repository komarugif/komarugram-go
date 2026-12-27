// Package retry asks Telegram again for what its servers failed at.
package retry

import (
	"context"
	"time"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/telegram"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"
	"go.uber.org/zap"

	"komarugram/pkg/logctx"
)

// failures are the errors of Telegram's own, of code 500, that pass: "Telegram
// is having internal issues, please try again later".
var failures = []string{"RPC_CALL_FAIL", "RPC_MCGET_FAIL"}

const (
	// first is how long the first wait is, and longer how much longer each
	// one after it is. Telegram names none, as it does with FLOOD_WAIT.
	first  = 5 * time.Second
	longer = 2 * time.Second
	// attempts is how many times a request is sent at most: over 21 seconds.
	attempts = 4
)

// waiting marks the context of a request this package already sends again: a
// pool of the account's own data center may send it through the client, whose
// middleware is this one too.
type waiting struct{}

// Middleware sends a request again while Telegram fails at it, as Telegram
// Desktop does on any error of code 500, waiting longer each time. The last
// failure is returned as it came. A request whose context ends before the next
// attempt is not waited with: it fails at once, by what Telegram said.
func Middleware() telegram.Middleware {
	return telegram.MiddlewareFunc(func(next tg.Invoker) telegram.InvokeFunc {
		return func(ctx context.Context, in bin.Encoder, out bin.Decoder) error {
			if ctx.Value(waiting{}) != nil || momentary(in) {
				return next.Invoke(ctx, in, out)
			}
			ctx = context.WithValue(ctx, waiting{}, true)
			wait := first
			for attempt := 1; ; attempt++ {
				err := next.Invoke(ctx, in, out)
				if attempt == attempts || !tgerr.Is(err, failures...) {
					return err
				}
				if deadline, ok := ctx.Deadline(); ok && time.Until(deadline) <= wait {
					return err
				}
				logctx.From(ctx).Debug("telegram failed, asking again", zap.Int("attempt", attempt), zap.Duration("wait", wait), zap.Error(err))
				timer := time.NewTimer(wait)
				select {
				case <-timer.C:
				case <-ctx.Done():
					timer.Stop()
					return ctx.Err()
				}
				wait += longer
			}
		}
	})
}

// momentary tells the requests that say what is so now: said later, it may be
// so no more.
func momentary(in bin.Encoder) bool {
	switch in.(type) {
	case *tg.AccountUpdateStatusRequest, *tg.MessagesSetTypingRequest:
		return true
	}
	return false
}
