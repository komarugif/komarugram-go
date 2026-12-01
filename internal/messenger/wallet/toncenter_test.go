// SPDX-License-Identifier: Unlicense OR MIT

package wallet

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/telegram"
	"github.com/gotd/td/tg"
)

func TestToncenterProvider(t *testing.T) {
	const payload = `{"boc":"AA=="}`
	const response = `{"ok":true,"result":{}}`
	provider := ToncenterProvider{API: tg.NewClient(telegram.InvokeFunc(func(ctx context.Context, in bin.Encoder, out bin.Decoder) error {
		req, ok := in.(*tg.ToncenterPerformAPIRequestRequest)
		if !ok || !req.Post || req.Endpoint != "/api/v2/sendBoc" || req.Query != "q=a%2Bb&n=2" || req.Payload != payload {
			t.Fatalf("unexpected Toncenter request: %v", in)
		}
		if deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) > time.Second {
			t.Fatal("engine's timeout did not reach MTProto")
		}
		b := new(bin.Buffer)
		result := tg.ToncenterAPIResponse{Response: tg.DataJSON{Data: response}}
		if err := result.Encode(b); err != nil {
			return err
		}
		return out.Decode(b)
	}))}
	got, err := provider.Perform(t.Context(), Request{
		Post: true, URL: "https://toncenter.com/api/v2/sendBoc?q=a%2Bb&n=2", Body: []byte(payload), Timeout: time.Second,
	})
	if err != nil || string(got) != response {
		t.Fatalf("provider response = %q, %v", got, err)
	}
	for _, invalid := range []string{
		"http://toncenter.com/api/v2/getAddressInformation",
		"https://toncenter.com.example.org/api/v2/getAddressInformation",
		"https://toncenter.com/api/../other",
		"https://toncenter.com/api/v2/getAddressInformation#fragment",
	} {
		_, err := provider.Perform(t.Context(), Request{URL: invalid})
		var failure *HostError
		if !errors.As(err, &failure) || failure.Kind != PolicyViolation {
			t.Fatalf("invalid URL %q returned %v", invalid, err)
		}
	}
}

func TestToncenterProviderClassifiesContextErrors(t *testing.T) {
	provider := ToncenterProvider{API: tg.NewClient(telegram.InvokeFunc(func(ctx context.Context, _ bin.Encoder, _ bin.Decoder) error {
		return ctx.Err()
	}))}
	req := Request{URL: "https://toncenter.com/api/v3/nft/items"}
	for _, want := range []HostErrorKind{TimeoutKind, Cancelled} {
		ctx, cancel := context.WithCancel(t.Context())
		if want == TimeoutKind {
			cancel()
			ctx, cancel = context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
		} else {
			cancel()
		}
		_, err := provider.Perform(ctx, req)
		cancel()
		var failure *HostError
		if !errors.As(err, &failure) || failure.Kind != want {
			t.Fatalf("context error %v = %v, want %v", ctx.Err(), err, want)
		}
	}
}
