// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"errors"
	"testing"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"

	"komarugram/internal/messenger/model"
)

// What a Mini App asks of Telegram is asked for its bot: a refusal has the
// name the app is told, and the contact sent is the account's own.
func TestWebAppStore(t *testing.T) {
	s := testStore(t)
	s.history.peers[5] = peerRecord{Kind: "user", ID: 5, Hash: 55}
	var asked bin.Encoder
	var answer bin.Encoder
	var fail error
	s.history.api = composerAPI(func(in bin.Encoder) (bin.Encoder, error) {
		asked = in
		return answer, fail
	})
	ctx := context.Background()
	isBot := func(u tg.InputUserClass) bool {
		user, ok := u.(*tg.InputUser)
		return ok && user.UserID == 5 && user.AccessHash == 55
	}

	answer = &tg.DataJSON{Data: `{"a":"1"}`}
	got, err := s.InvokeWebAppMethod(ctx, 5, "getStorageValues", `{"keys":["a"]}`)
	if err != nil || got != `{"a":"1"}` {
		t.Fatalf("answered %q, %v", got, err)
	}
	if r := asked.(*tg.BotsInvokeWebViewCustomMethodRequest); !isBot(r.Bot) || r.CustomMethod != "getStorageValues" || r.Params.Data != `{"keys":["a"]}` {
		t.Errorf("asked %+v", r)
	}
	fail = tgerr.New(400, "DATA_JSON_INVALID")
	var refused model.WebAppError
	if _, err := s.InvokeWebAppMethod(ctx, 5, "x", "{}"); !errors.As(err, &refused) || refused != "DATA_JSON_INVALID" {
		t.Errorf("refused with %v", err)
	}
	fail = tgerr.New(400, "BOT_INVALID")
	if in, err := s.BotInMenu(ctx, 5); in || err != nil {
		t.Errorf("a bot of no menu: %v, %v", in, err)
	}
	fail = nil

	answer = &tg.BoolTrue{}
	if ok, err := s.BotMayWrite(ctx, 5); !ok || err != nil {
		t.Errorf("may write: %v, %v", ok, err)
	}
	answer = &tg.Updates{}
	if err := s.LetBotWrite(ctx, 5); err != nil {
		t.Error(err)
	}
	if r := asked.(*tg.BotsAllowSendMessageRequest); !isBot(r.Bot) {
		t.Errorf("asked %+v", r)
	}

	asked = nil
	if err := s.SharePhone(ctx, 5); err == nil || asked != nil {
		t.Errorf("shared a number that is not known: %v, %+v", err, asked)
	}
	s.me = model.Profile{FirstName: "A", LastName: "B", Phone: "79001234567"}
	if err := s.SharePhone(ctx, 5); err != nil {
		t.Fatal(err)
	}
	r := asked.(*tg.MessagesSendMediaRequest)
	peer, _ := r.Peer.(*tg.InputPeerUser)
	contact, _ := r.Media.(*tg.InputMediaContact)
	if peer == nil || peer.UserID != 5 || peer.AccessHash != 55 || r.RandomID == 0 ||
		contact == nil || contact.PhoneNumber != "79001234567" || contact.FirstName != "A" || contact.LastName != "B" {
		t.Errorf("sent %+v to %+v", contact, peer)
	}
}
