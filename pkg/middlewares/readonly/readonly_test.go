// SPDX-License-Identifier: Unlicense OR MIT

package readonly

import (
	"context"
	"errors"
	"testing"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/telegram"
	"github.com/gotd/td/tg"
)

func TestReadOnlySecretSlice(t *testing.T) {
	invoke := Middleware().Handle(telegram.InvokeFunc(func(_ context.Context, in bin.Encoder, out bin.Decoder) error {
		r := in.(*tg.UpdatesGetDifferenceRequest)
		out.(*tg.UpdatesDifferenceBox).Difference = &tg.UpdatesDifferenceSlice{
			IntermediateState: tg.UpdatesState{Pts: r.Pts, Date: r.Date, Qts: 10},
		}
		return nil
	}))
	if _, err := tg.NewClient(invoke).UpdatesGetDifference(t.Context(), &tg.UpdatesGetDifferenceRequest{Pts: 1, Date: 2}); !errors.Is(err, Err) {
		t.Fatalf("would repeat a slice that needs a queue acknowledgement: %v", err)
	}
}

func TestNothingIsChanged(t *testing.T) {
	var sent []bin.Encoder
	invoke := Middleware().Handle(telegram.InvokeFunc(func(_ context.Context, in bin.Encoder, _ bin.Decoder) error {
		sent = append(sent, in)
		return nil
	}))
	for _, in := range []bin.Encoder{
		&tg.MessagesReadHistoryRequest{}, &tg.ChannelsReadHistoryRequest{}, &tg.AccountUpdateStatusRequest{},
		&tg.MessagesSendMessageRequest{}, &tg.MessagesDeleteMessagesRequest{}, &tg.MessagesSaveDraftRequest{},
		&tg.AuthLogOutRequest{}, &tg.PaymentsSendStarsFormRequest{}, &tg.PaymentsGetPaymentFormRequest{},
		&tg.MessagesGetBotCallbackAnswerRequest{}, &tg.EphemeralGetCallbackAnswerRequest{}, &tg.ChannelsSearchPostsRequest{}, &tg.UploadSaveFilePartRequest{},
		&tg.InvokeWithTakeoutRequest{}, &tg.MessagesReceivedQueueRequest{MaxQts: 42},
	} {
		if err := invoke.Invoke(context.Background(), in, nil); !errors.Is(err, Err) {
			t.Errorf("%T: %v, want it refused", in, err)
		}
	}
	if len(sent) != 0 {
		t.Fatalf("sent %T", sent)
	}
	for _, in := range []bin.Encoder{
		&tg.ChannelsGetAdminLogRequest{}, &tg.MessagesGetHistoryRequest{}, &tg.UpdatesGetDifferenceRequest{}, &tg.UploadGetFileRequest{},
		&tg.MessagesSearchRequest{}, &tg.ContactsResolveUsernameRequest{}, &tg.AuthExportAuthorizationRequest{},
	} {
		if err := invoke.Invoke(context.Background(), in, nil); err != nil {
			t.Errorf("%T: %v, want it sent", in, err)
		}
	}
	views := &tg.MessagesGetMessagesViewsRequest{Increment: true}
	if err := invoke.Invoke(context.Background(), views, nil); err != nil || sent[len(sent)-1].(*tg.MessagesGetMessagesViewsRequest).Increment || !views.Increment {
		t.Errorf("the views of posts seen are counted: %v", err)
	}
	diff := &tg.UpdatesGetDifferenceRequest{Pts: 7, Date: 9, Qts: 42}
	if err := invoke.Invoke(context.Background(), diff, nil); err != nil {
		t.Fatal(err)
	}
	got := sent[len(sent)-1].(*tg.UpdatesGetDifferenceRequest)
	if got.Qts != 0 || got.Pts != 7 || got.Date != 9 || diff.Qts != 42 {
		t.Fatal("getDifference acknowledged the secret queue or changed the caller's state")
	}
}
