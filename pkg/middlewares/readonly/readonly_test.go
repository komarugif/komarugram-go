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
		&tg.MessagesGetBotCallbackAnswerRequest{}, &tg.ChannelsSearchPostsRequest{}, &tg.UploadSaveFilePartRequest{},
		&tg.InvokeWithTakeoutRequest{},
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
}
