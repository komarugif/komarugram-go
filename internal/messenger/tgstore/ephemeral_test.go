// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/tg"
	"komarugram/internal/messenger/model"
)

func privateUpdate(id int, text string) tg.EphemeralMessage {
	return tg.EphemeralMessage{ID: id, Date: int(time.Now().Unix()), PeerID: &tg.PeerChannel{ChannelID: 33}, FromID: &tg.PeerUser{UserID: 5}, ReceiverID: 9, Message: text}
}

func TestEphemeralCommandChanges(t *testing.T) {
	s, id := managedStore(t, &tg.Channel{ID: 33, Megagroup: true}, func(_ context.Context, in bin.Encoder, _ bin.Decoder) error {
		if _, ok := in.(*tg.ChannelsGetFullChannelRequest); !ok {
			t.Fatalf("public request %T", in)
		}
		return errors.New("offline")
	})
	msg := model.OutgoingMessage{RandomID: 111, Text: "/secret"}
	if err := s.QueueMessage(t.Context(), id, msg); !errors.Is(err, model.ErrEphemeralUnknown) {
		t.Fatal(err)
	}
	s.rememberPeers([]tg.UserClass{&tg.User{ID: 5, Bot: true, Username: "testbot"}}, nil)
	s.rememberCommands(id, nil)
	update := &tg.UpdateBotCommands{Peer: &tg.PeerChannel{ChannelID: 33}, BotID: 5, Commands: []tg.BotCommand{{Command: "secret", Ephemeral: true}}}
	if err := s.Handle(t.Context(), &tg.UpdateShort{Update: update}); err != nil {
		t.Fatal(err)
	}
	if private, known := s.PrivateCommand(id, msg.Text); !known || !private {
		t.Fatal("new private command")
	}
	msg.Private = true
	update.Commands = nil
	s.updateCommands(update)
	if err := s.QueueMessage(t.Context(), id, msg); !errors.Is(err, model.ErrEphemeralUnknown) {
		t.Fatal("changed visibility", err)
	}
	if len(s.outbox.entries) != 0 {
		t.Fatal("public fallback")
	}
}

func TestEphemeralHistory(t *testing.T) {
	s := testStore(t)
	s.me.ID = 9
	id := superChat(33)
	c := s.history
	original := model.Message{Key: model.MessageKey{ChatID: id, MessageID: 7}, Text: "public", Date: time.Now().Add(-time.Hour)}
	c.histories[id] = &model.History{Revision: 1, Messages: []model.Message{original}}
	apply := func(u tg.UpdateClass) {
		t.Helper()
		if err := s.Handle(t.Context(), &tg.UpdateShort{Update: u}); err != nil {
			t.Fatal(err)
		}
	}
	other := privateUpdate(7, "someone else's")
	other.ReceiverID = 10
	apply(&tg.UpdateNewEphemeralMessage{Message: other})
	other.ReceiverID = 9
	other.WelcomeTemplate = true
	apply(&tg.UpdateNewEphemeralMessage{Message: other})
	if h := s.History(id); len(h.Messages) != 1 || h.Revision != 1 {
		t.Fatal("wrong recipient or template")
	}
	d := privateUpdate(7, "private")
	d.Entities = []tg.MessageEntityClass{&tg.MessageEntityBold{Length: 7}}
	d.ReplyMarkup = &tg.ReplyInlineMarkup{Rows: []tg.KeyboardInlineButtonRow{{Buttons: []tg.KeyboardInlineButton{{Text: "go", Type: &tg.InlineButtonTypeCallback{Data: []byte("go")}}}}}}
	d.Noforwards = true
	for range 2 {
		apply(&tg.UpdateNewEphemeralMessage{Message: d})
	}
	h, changed := s.HistorySince(id, 1)
	if !changed || len(h.Messages) != 2 || len(c.histories[id].Messages) != 1 {
		t.Fatal("private message in server history or duplicate")
	}
	row := h.Messages[1]
	if !row.Local() || row.Ephemeral == nil || row.Key.MessageID >= 0 || !row.NoForwards || len(row.Buttons) != 1 || len(row.Entities) != 1 {
		t.Fatal(row)
	}
	if s.MessageRights(id, []model.Message{row}).Forward {
		t.Fatal("protected message")
	}
	d.Message = "edited"
	apply(&tg.UpdateEditEphemeralMessage{Message: d})
	h, changed = s.HistorySince(id, h.Revision)
	if !changed || h.Messages[1].Key != row.Key || h.Messages[1].Text != "edited" || row.Text != "private" {
		t.Fatal("edited wrong row")
	}
	apply(&tg.UpdateDeleteEphemeralMessages{Peer: d.PeerID, IDs: []int{7}})
	if h := s.History(id); len(h.Messages) != 1 || h.Messages[0].Text != "public" {
		t.Fatal("lost public message")
	}
	d.AnchorMsgID = 7
	apply(&tg.UpdateNewEphemeralMessage{Message: d})
	if h := s.History(id); len(h.Messages) != 1 || !h.Messages[0].Ephemeral.Anchored || h.Messages[0].Text != "edited" || c.histories[id].Messages[0].Text != "public" {
		t.Fatal("incorrect overlay")
	}
	apply(&tg.UpdateDeleteEphemeralMessages{Peer: d.PeerID, IDs: []int{7}})
	if h := s.History(id); len(h.Messages) != 1 || h.Messages[0].Text != "public" {
		t.Fatal("restore")
	}
}

func TestEphemeralThread(t *testing.T) {
	s := testStore(t)
	id := superChat(33)
	c := s.history
	c.threads = map[int64]*thread{threadBase - 1: {group: id, top: 15, topic: true}, threadBase - 2: {group: id, top: 16, topic: true}}
	for chat := range c.threads {
		c.histories[chat] = &model.History{Revision: 1}
	}
	reply := privateUpdate(7, "response")
	reply.ReplyTo = &tg.MessageReplyHeader{ReplyToEphemeral: true, ReplyToMsgID: 8}
	s.applyEphemeral(reply, false)
	parent := privateUpdate(8, "command")
	parent.TopMsgID = 15
	parent.Date--
	s.applyEphemeral(parent, false)
	h, changed := s.HistorySince(threadBase-1, 1)
	if !changed || len(h.Messages) != 2 || h.Messages[1].ReplyToMessageID != h.Messages[0].Key.MessageID || h.Messages[1].Key.ChatID != threadBase-1 {
		t.Fatal("out of order reply")
	}
	if h := s.History(threadBase - 2); len(h.Messages) != 0 {
		t.Fatal("wrong topic")
	}
}

func TestEphemeralSession(t *testing.T) {
	ctx := t.Context()
	path := t.TempDir() + "/history"
	open := func() *Store {
		s := New(nil)
		if err := s.Configure(ctx, "same", path, nil); err != nil {
			t.Fatal(err)
		}
		return s
	}
	s := open()
	d := privateUpdate(77, "private text")
	d.Media = &tg.MessageMediaPhoto{Photo: &tg.Photo{ID: 981, AccessHash: 77, DCID: 2, Sizes: []tg.PhotoSizeClass{&tg.PhotoSize{Type: "x", W: 200, H: 100, Size: 32}}}}
	s.applyEphemeral(d, false)
	id := superChat(33)
	s.history.histories[id] = &model.History{}
	h := s.History(id)
	if len(h.Messages) != 1 || h.Messages[0].Media == nil || h.Messages[0].Kind != model.MessagePhoto {
		t.Fatal("missing photo")
	}
	if _, ok := s.history.refs[h.Messages[0].Media.ID]; !ok {
		t.Fatal("photo cannot load")
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	again := open()
	defer again.Close()
	for _, n := range []int{d.ID, int(h.Messages[0].Key.MessageID)} {
		if _, ok, err := again.Cache().Message(ctx, id, n); err != nil || ok {
			t.Fatal("persisted private message", n, err)
		}
	}
	if len(again.History(id).Messages) != 0 || len(again.history.ephemeral.byChat) != 0 {
		t.Fatal("private state survived restart")
	}
}

func TestEphemeralCallbackTopic(t *testing.T) {
	s, id := managedStore(t, &tg.Channel{ID: 33, Megagroup: true, Forum: true}, func(_ context.Context, in bin.Encoder, out bin.Decoder) error {
		if _, ok := in.(*tg.EphemeralGetCallbackAnswerRequest); !ok {
			t.Fatalf("unexpected %T", in)
		}
		out.(*tg.MessagesBotCallbackAnswer).SetMessage("ok")
		return nil
	})
	c := s.history
	threadID := int64(threadBase - 1)
	c.threads = map[int64]*thread{threadID: {group: id, top: 15, topic: true}}
	c.histories[threadID] = &model.History{}
	d := privateUpdate(30, "question")
	d.TopMsgID = 15
	s.applyEphemeral(d, false)
	if _, err := s.PressButton(t.Context(), s.History(threadID).Messages[0].Key, nil); err != nil {
		t.Fatal(err)
	}
	s.applyEphemeral(privateUpdate(31, "answer"), false)
	s.applyEphemeral(privateUpdate(32, "other"), false)
	if h := s.History(threadID); len(h.Messages) != 2 || h.Messages[1].Text != "answer" {
		t.Fatal("one-shot hint not respected")
	}
}

func TestEphemeralRPC(t *testing.T) {
	var sends, callbacks, deletes, forwards int
	s, id := managedStore(t, &tg.Channel{ID: 33, Megagroup: true, AccessHash: 77}, func(ctx context.Context, in bin.Encoder, out bin.Decoder) error {
		switch r := in.(type) {
		case *tg.EphemeralSendMessageRequest:
			sends++
			if r.ReceiverID.(*tg.InputUser).UserID != 5 || r.Peer.(*tg.InputPeerChannel).ChannelID != 33 || r.Welcome || r.RandomID == 0 {
				t.Fatal("wrong receiver", r)
			}
			if sends == 1 && r.ReplyTo.(*tg.InputReplyToEphemeralMessage).ID != 7 {
				t.Fatal("wrong reply")
			}
			d := privateUpdate(7+sends, r.Message)
			d.Out, d.FromID, d.ReceiverID = true, &tg.PeerUser{UserID: 9}, 5
			out.(*tg.UpdatesBox).Updates = &tg.Updates{Updates: []tg.UpdateClass{&tg.UpdateNewEphemeralMessage{Message: d}}}
		case *tg.EphemeralGetCallbackAnswerRequest:
			callbacks++
			if r.ID != 7 || string(r.Data) != "yes" {
				t.Fatal(r)
			}
			out.(*tg.MessagesBotCallbackAnswer).SetMessage("ok")
		case *tg.EphemeralReportMessageRequest:
			if r.ID != 7 || r.Peer.(*tg.InputPeerChannel).ChannelID != 33 {
				t.Fatal(r)
			}
			var step tg.ReportResultClass
			switch string(r.Option) {
			case "":
				step = &tg.ReportResultChooseOption{Title: "Choose", Options: []tg.MessageReportOption{{Text: "Spam", Option: []byte("spam")}}}
			case "spam":
				step = &tg.ReportResultAddComment{Option: []byte("comment"), Optional: true}
			case "comment":
				step = &tg.ReportResultReported{}
			}
			out.(*tg.ReportResultBox).ReportResult = step
		case *tg.EphemeralDeleteMessageRequest:
			deletes++
			if _, self := r.ReceiverID.(*tg.InputUserSelf); !self || r.ID != 7 {
				t.Fatal(r)
			}
			out.(*tg.BoolBox).Bool = &tg.BoolTrue{}
		case *tg.MessagesForwardMessagesRequest:
			forwards++
			if !r.FromEphemeral || len(r.ID) != 1 || r.ID[0] != 7 {
				t.Fatal(r)
			}
			out.(*tg.UpdatesBox).Updates = &tg.Updates{}
		default:
			t.Fatalf("unexpected public RPC %T", in)
		}
		return nil
	})
	s.me.ID = 9
	s.rememberPeers([]tg.UserClass{&tg.User{ID: 5, Bot: true, Username: "testbot", FirstName: "Helper", AccessHash: 55}}, nil)
	s.history.histories[id] = &model.History{}
	s.applyEphemeral(privateUpdate(7, "hello"), false)
	row := s.History(id).Messages[0]
	ctx := t.Context()
	if a, err := s.PressButton(ctx, row.Key, []byte("yes")); err != nil || a.Text != "ok" {
		t.Fatal(err, a)
	}
	reply := model.OutgoingMessage{RandomID: 111, Text: "private", ReplyTo: row.Key.MessageID}
	if err := s.QueueMessage(ctx, id, reply); err != nil {
		t.Fatal(err)
	}
	s.rememberCommands(id, []tg.BotInfo{{UserID: 5, Commands: []tg.BotCommand{{Command: "check", Ephemeral: true}, {Command: "start"}}}})
	private := func(text string) bool { ok, _ := s.PrivateCommand(id, text); return ok }
	if !private("/check") || private("/check@someone") || private("/start") {
		t.Fatal("command scope")
	}
	if err := s.Send(ctx, id, model.OutgoingMessage{RandomID: 112, Text: "/CHECK@TestBot abc"}); err != nil {
		t.Fatal(err)
	}
	if err := s.Send(ctx, id, model.OutgoingMessage{RandomID: 113, Text: "/check", Files: &model.OutgoingFiles{Paths: []string{"one", "two"}}}); !errors.Is(err, model.ErrEphemeralUnsupported) {
		t.Fatal(err)
	}
	if err := s.ForwardMessages(ctx, id, []model.MessageID{row.Key.MessageID}, 5); err != nil {
		t.Fatal(err)
	}
	step, err := s.ReportEphemeral(ctx, row.Key, nil, "")
	if err != nil || len(step.Options) != 1 {
		t.Fatal(step, err)
	}
	step, err = s.ReportEphemeral(ctx, row.Key, step.Options[0].Code, "")
	if err != nil || !step.Optional {
		t.Fatal(step, err)
	}
	step, err = s.ReportEphemeral(ctx, row.Key, step.Comment, "test")
	if err != nil || !step.Reported {
		t.Fatal(step, err)
	}
	if err := s.DeleteMessages(ctx, id, []model.MessageID{row.Key.MessageID}, false); err != nil {
		t.Fatal(err)
	}
	if err := s.QueueMessage(ctx, id, reply); !errors.Is(err, model.ErrEphemeralGone) {
		t.Fatal(err)
	}
	if _, err := s.PressButton(ctx, row.Key, nil); !errors.Is(err, model.ErrEphemeralGone) {
		t.Fatal(err)
	}
	h := s.History(id)
	if len(s.outbox.entries) != 0 || len(h.Messages) != 2 || !h.Messages[0].Outgoing || h.Messages[0].Ephemeral.Receiver != "Helper" || sends != 2 || callbacks != 1 || deletes != 1 || forwards != 1 {
		t.Fatal("delivery", len(h.Messages), sends, callbacks, deletes, forwards)
	}
}

// Which commands are private is unknown again once a bot may have joined, or
// when an older build kept the supergroup: neither may send one publicly.
func TestEphemeralCommandUnknown(t *testing.T) {
	for _, kind := range []string{"basic", "kept"} {
		t.Run(kind, func(t *testing.T) {
			var reads atomic.Int32
			s, id := managedStore(t, &tg.Channel{ID: 33, Megagroup: true}, func(_ context.Context, in bin.Encoder, _ bin.Decoder) error {
				switch in.(type) {
				case *tg.ChannelsGetFullChannelRequest, *tg.MessagesGetFullChatRequest:
					reads.Add(1)
				default:
					t.Errorf("public request %T", in)
				}
				return errors.New("offline")
			})
			if kind == "kept" {
				s.history.mu.Lock()
				p := s.history.peers[id]
				p.Rights.Megagroup = false
				s.history.setPeer(id, p)
				s.history.mu.Unlock()
			} else {
				id = basicChat(34)
				s.rememberPeers(nil, []tg.ChatClass{&tg.Chat{ID: 34, Title: "Club"}})
				s.rememberCommands(id, nil)
				if err := s.Handle(t.Context(), &tg.UpdateShort{Update: &tg.UpdateChatParticipantAdd{ChatID: 34, UserID: 5}}); err != nil {
					t.Fatal(err)
				}
			}
			if private, known := s.PrivateCommand(id, "/ticket"); private || known {
				t.Fatal("visibility taken as known", private, known)
			}
			if err := s.QueueMessage(t.Context(), id, model.OutgoingMessage{RandomID: 1, Text: "/ticket 17"}); !errors.Is(err, model.ErrEphemeralUnknown) {
				t.Fatal(err)
			}
			if len(s.outbox.entries) != 0 || reads.Load() == 0 {
				t.Fatal("queued for everyone", reads.Load())
			}
		})
	}
}

// An upload takes the time it takes: only the request after it is timed.
func TestEphemeralUploadHasNoRequestDeadline(t *testing.T) {
	path := filepath.Join(t.TempDir(), "notes.txt")
	if err := os.WriteFile(path, []byte("notes"), 0o600); err != nil {
		t.Fatal(err)
	}
	var uploads, sends int
	ch := &tg.Channel{ID: 33, Megagroup: true, Creator: true, AccessHash: 77}
	s, id := managedStore(t, ch, func(ctx context.Context, in bin.Encoder, out bin.Decoder) error {
		_, timed := ctx.Deadline()
		switch in.(type) {
		case *tg.UploadSaveFilePartRequest:
			uploads++
			if timed {
				t.Error("the upload has a deadline")
			}
			out.(*tg.BoolBox).Bool = &tg.BoolTrue{}
		case *tg.EphemeralSendMessageRequest:
			sends++
			if !timed {
				t.Error("the request has no deadline")
			}
			out.(*tg.UpdatesBox).Updates = &tg.Updates{}
		default:
			t.Errorf("unexpected %T", in)
		}
		return nil
	})
	s.me.ID = 9
	s.rememberPeers([]tg.UserClass{&tg.User{ID: 5, Bot: true, Username: "testbot", AccessHash: 55}}, nil)
	s.history.histories[id] = &model.History{}
	s.applyEphemeral(privateUpdate(7, "hello"), false)
	msg := model.OutgoingMessage{RandomID: 1, Files: &model.OutgoingFiles{Paths: []string{path}, Documents: true}}
	if err := s.SendWelcome(context.Background(), id, msg); err != nil {
		t.Fatal(err)
	}
	msg.RandomID, msg.ReplyTo = 2, s.History(id).Messages[0].Key.MessageID
	if err := s.QueueMessage(context.Background(), id, msg); err != nil {
		t.Fatal(err)
	}
	if uploads != 2 || sends != 2 {
		t.Fatal(uploads, sends)
	}
}
