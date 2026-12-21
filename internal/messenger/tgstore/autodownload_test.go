// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/telegram"
	"github.com/gotd/td/tg"

	"komarugram/internal/messenger/model"
)

// autoNetwork serves files, counting what is asked of each, by its id; with
// hold set, a request waits until its context ends.
type autoNetwork struct {
	mu    sync.Mutex
	asked map[int64]int
	hold  bool
}

func (n *autoNetwork) count(id int64) int {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.asked[id]
}

func (n *autoNetwork) holding(hold bool) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.hold = hold
}

func (n *autoNetwork) invoke(ctx context.Context, in bin.Encoder, out bin.Decoder) error {
	req, ok := in.(*tg.UploadGetFileRequest)
	if !ok {
		return fmt.Errorf("unexpected %T", in)
	}
	n.mu.Lock()
	n.asked[req.Location.(*tg.InputDocumentFileLocation).ID]++
	hold := n.hold
	n.mu.Unlock()
	if hold {
		<-ctx.Done()
		return ctx.Err()
	}
	b := new(bin.Buffer)
	if err := (&tg.UploadFile{Type: &tg.StorageFileMp4{}, Bytes: make([]byte, streamPartSize)}).Encode(b); err != nil {
		return err
	}
	return out.Decode(b)
}

const (
	autoUser    = int64(5)
	autoGroup   = int64(-1000000000007)
	autoChannel = int64(-1000000000008)
)

func autoStore(t *testing.T) (*Store, *autoNetwork) {
	s := testStore(t)
	n := &autoNetwork{asked: map[int64]int{}}
	s.history.pool = testMediaPool{tg.NewClient(telegram.InvokeFunc(n.invoke))}
	s.history.peers[autoGroup] = peerRecord{ID: 7, Kind: "channel"}
	s.history.peers[autoChannel] = peerRecord{ID: 8, Kind: "channel", Rights: peerRights{Broadcast: true}}
	return s, n
}

// autoMessage is message id of chat, a file of parts parts.
func autoMessage(s *Store, chat, id int64, kind model.MessageKind, parts int64) model.Message {
	key := fmt.Sprintf("document/%d", id)
	s.history.mu.Lock()
	s.history.refs[key] = fileLocation{ID: id, DC: 2}
	s.history.mu.Unlock()
	return model.Message{Key: model.MessageKey{ChatID: chat, MessageID: model.MessageID(id)}, Kind: kind, Media: &model.MessageMedia{ID: key, Size: parts * streamPartSize}}
}

// What nobody asked for and the policy leaves out never reaches Telegram; the
// same asked for by the user does, and then the cache has it for anyone.
func TestAutomaticMediaRefused(t *testing.T) {
	s, n := autoStore(t)
	var p model.AutoPolicy
	p[model.AutoPrivate].Photos = true
	p[model.AutoChannels].GIFs = true
	s.SetAutoPolicy(p)
	automatic := model.AutomaticDownload(context.Background())
	for i, c := range []struct {
		chat    int64
		kind    model.MessageKind
		allowed bool
	}{
		{autoUser, model.MessagePhoto, true}, {autoUser, model.MessageGIF, false},
		{autoGroup, model.MessagePhoto, false}, {autoChannel, model.MessagePhoto, false},
		{autoChannel, model.MessageGIF, true}, {autoGroup, model.MessageSticker, true},
		// Of no chat, as a profile's.
		{0, model.MessagePhoto, true},
	} {
		id := int64(i + 1)
		m := autoMessage(s, c.chat, id, c.kind, 1)
		_, err := s.Media(automatic, m)
		if allowed := err == nil; allowed != c.allowed || !allowed && !errors.Is(err, model.ErrNotAutomatic) {
			t.Fatalf("%+v: %v", c, err)
		}
		if !c.allowed {
			if n.count(id) != 0 {
				t.Fatalf("%+v: refused, and asked of Telegram", c)
			}
			if _, err := s.Media(context.Background(), m); err != nil || n.count(id) == 0 {
				t.Fatalf("%+v: asked for by the user: %v", c, err)
			}
			if _, err := s.Media(automatic, m); err != nil {
				t.Fatalf("%+v: in the cache: %v", c, err)
			}
		}
	}
}

// A video on the screen downloads whole into the cache where the policy says,
// once, telling how far it went; one too large, of another type of chats or of
// a kind left out does not.
func TestAutoDownload(t *testing.T) {
	s, n := autoStore(t)
	var p model.AutoPolicy
	p[model.AutoGroups] = model.AutoRule{Videos: true, Limit: 4 * streamPartSize}
	s.SetAutoPolicy(p)
	video := autoMessage(s, autoGroup, 1, model.MessageVideo, 4)
	refused := []model.Message{
		autoMessage(s, autoGroup, 2, model.MessageVideo, 5),
		autoMessage(s, autoGroup, 3, model.MessageFile, 1),
		autoMessage(s, autoChannel, 4, model.MessageVideo, 1),
		autoMessage(s, autoGroup, 5, model.MessageMusic, 1),
	}
	whole := func() bool {
		ok, err := s.Cache().MediaWhole(context.Background(), video.Media.ID)
		if err != nil {
			t.Fatal(err)
		}
		return ok
	}
	if _, _, ok := s.AutoDownload(video, false); ok || n.count(1) != 0 {
		t.Fatal("started while the history scrolls by")
	}
	for deadline := time.Now().Add(5 * time.Second); !whole(); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("not downloaded")
		}
		s.AutoDownload(video, true)
		for _, m := range refused {
			if _, _, ok := s.AutoDownload(m, true); ok {
				t.Fatalf("message %d is on its way", m.Key.MessageID)
			}
		}
	}
	for _, m := range refused {
		if id := int64(m.Key.MessageID); n.count(id) != 0 {
			t.Fatalf("message %d was asked of Telegram", id)
		}
	}
	if n.count(1) != 4 {
		t.Fatalf("%d requests for 4 parts", n.count(1))
	}
	// Played, it needs no connection.
	s.history.pool = nil
	if b, err := s.Media(context.Background(), video); err != nil || int64(len(b)) != video.Media.Size {
		t.Fatal("not in the cache whole:", len(b), err)
	}
}

// One cancelled stays so; one whose rule is taken back stops, and starts once
// it is given again; one that waits for its turn is dropped when it is off
// the screen, and what the user removed is not brought back.
func TestAutoDownloadStops(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, n := autoStore(t)
		defer func() {
			s.stopAuto()
			synctest.Wait()
		}()
		n.holding(true)
		var on model.AutoPolicy
		on[model.AutoPrivate] = model.AutoRule{Videos: true, Limit: 1 << 30}
		s.SetAutoPolicy(on)
		var videos []model.Message
		for id := range int64(4) {
			videos = append(videos, autoMessage(s, autoUser, id+1, model.MessageVideo, 2))
		}
		show := func(ms ...model.Message) (going []bool) {
			for _, m := range ms {
				_, _, ok := s.AutoDownload(m, true)
				going = append(going, ok)
			}
			synctest.Wait()
			return going
		}
		// They wait in the order they came.
		for i := range videos {
			show(videos[:i+1]...)
		}
		for i, ok := range show(videos...) {
			if !ok {
				t.Fatalf("video %d is not on its way", i)
			}
		}
		if n.count(3)+n.count(4) != 0 {
			t.Fatal("more than two at once")
		}
		// The first is cancelled; the third takes its turn, still shown, and
		// the fourth is not when the second's comes.
		s.CancelAutoDownload(videos[0])
		synctest.Wait()
		if n.count(3) == 0 || show(videos[0])[0] {
			t.Fatal("cancelled, and it goes on, or lets no other go")
		}
		time.Sleep(2 * autoUnseen)
		s.CancelAutoDownload(videos[1])
		synctest.Wait()
		if n.count(4) != 0 {
			t.Fatal("one off the screen downloads")
		}
		s.SetAutoPolicy(model.AutoPolicy{})
		synctest.Wait()
		if show(videos[2])[0] {
			t.Fatal("on its way against the policy")
		}
		n.holding(false)
		s.SetAutoPolicy(on)
		show(videos[2], videos[3], videos[0])
		show()
		for i, want := range []bool{false, false, true, true} {
			if whole, _ := s.Cache().MediaWhole(context.Background(), videos[i].Media.ID); whole != want {
				t.Fatalf("video %d in the cache: %v", i, whole)
			}
		}
	})
}
