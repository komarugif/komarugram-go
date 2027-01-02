// SPDX-License-Identifier: Unlicense OR MIT

// Package readonly lets nothing through to Telegram but requests that read.
package readonly

import (
	"context"
	"errors"
	"fmt"
	"log"
	"reflect"
	"strings"
	"sync"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/telegram"
	"github.com/gotd/td/tg"
)

// Err is what a request that would change something at Telegram gets
// from a client that only reads.
var Err = errors.New("the client only reads")

// reads are the methods let through besides those Reads knows by name:
// including the availability check when opening the chat type editor.
var reads = map[string]bool{
	"auth.exportAuthorization": true,
	"auth.importAuthorization": true,
	"upload.reuploadCdnFile":   true,
	"stats.loadAsyncGraph":     true,
	"channels.checkUsername":   true,
}

// changes are methods named as reads that are not only that: they press a
// button of a bot or ask it something, start a payment, or spend one of the
// day's free searches.
var changes = map[string]bool{
	"messages.getBotCallbackAnswer": true,
	"ephemeral.getCallbackAnswer":   true,
	"messages.getInlineBotResults":  true,
	"payments.getPaymentForm":       true,
	"channels.searchPosts":          true,
}

// Reads reports whether a method of Telegram, by its name in the schema,
// only reads. What it does not know changes something.
func Reads(method string) bool {
	if reads[method] {
		return true
	}
	if changes[method] {
		return false
	}
	_, name, _ := strings.Cut(method, ".")
	for _, verb := range []string{"get", "search", "resolve"} {
		// The verb is a whole word of the name.
		if rest, ok := strings.CutPrefix(name, verb); ok && (rest == "" || rest[0] >= 'A' && rest[0] <= 'Z') {
			return true
		}
	}
	return false
}

// Middleware refuses, before it leaves, every request Reads does not know,
// and logs each method refused once. It goes before the middlewares that
// wrap requests, which hide what they are. Asked for how often posts were seen, Telegram is
// not told that they were seen now.
func Middleware() telegram.Middleware {
	var refused sync.Map
	return telegram.MiddlewareFunc(func(next tg.Invoker) telegram.InvokeFunc {
		return func(ctx context.Context, in bin.Encoder, out bin.Decoder) error {
			method := reflect.TypeOf(in).String()
			if named, ok := in.(interface{ TypeName() string }); ok {
				method = named.TypeName()
			}
			if !Reads(method) {
				if _, told := refused.LoadOrStore(method, true); !told {
					log.Printf("read-only: %s is not sent", method)
				}
				return fmt.Errorf("%s: %w", method, Err)
			}
			if views, ok := in.(*tg.MessagesGetMessagesViewsRequest); ok && views.Increment {
				quiet := *views
				quiet.Increment = false
				in = &quiet
			}
			// A positive input qts acknowledges the secret queue, even
			// without an explicit messages.receivedQueue.
			if diff, ok := in.(*tg.UpdatesGetDifferenceRequest); ok {
				quiet := *diff
				quiet.Qts = 0
				if err := next.Invoke(ctx, &quiet, out); err != nil {
					return err
				}
				// Continuing a slice that advances only qts would issue
				// the same request forever with the acknowledgement removed.
				if box, ok := out.(*tg.UpdatesDifferenceBox); ok {
					if slice, ok := box.Difference.(*tg.UpdatesDifferenceSlice); ok {
						st := slice.IntermediateState
						if st.Pts == quiet.Pts && st.Date == quiet.Date && st.Qts > 0 {
							return fmt.Errorf("continuing the secret queue: %w", Err)
						}
					}
				}
				return nil
			}
			return next.Invoke(ctx, in, out)
		}
	})
}
