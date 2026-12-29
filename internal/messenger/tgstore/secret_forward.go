// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"encoding/binary"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/historycache"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/secretchat"
	"komarugram/internal/messenger/sendfiles"
)

// secretForwardTime is how long the files of one forward may take to come.
const secretForwardTime = 2 * time.Hour

// secretForwards keeps the forwards into secret chats in their order: one
// begins once the one before has all its files.
type secretForwards struct {
	mu   sync.Mutex
	last chan struct{}
}

// SecretRecipients implements model.SecretForwarder.
func (s *Store) SecretRecipients(ctx context.Context) []model.Chat {
	i := s.secretInbox.Load()
	if ok, _, _ := s.SecretStatus(); !ok || i == nil {
		return nil
	}
	// One chat that cannot be read leaves the others.
	chats, _ := i.Handshake(nil).Chats(ctx)
	var out []model.Chat
	for _, c := range chats {
		id := model.SecretDialogID(c.ID)
		if id == 0 || !c.Ready || c.Kept || c.Unsupported || c.State != secretchat.Established {
			continue
		}
		chat := model.Chat{ID: id, Kind: model.KindSecret, SecretPeer: c.Peer, Title: s.SecretPeerName(c.Peer), Pinned: c.Pinned}
		if c.LastDate > 0 {
			chat.LastTime = time.Unix(c.LastDate, 0)
		}
		out = append(out, chat)
	}
	slices.SortStableFunc(out, func(a, b model.Chat) int {
		if a.Pinned != b.Pinned {
			if a.Pinned {
				return -1
			}
			return 1
		}
		return b.LastTime.Compare(a.LastTime)
	})
	return out
}

// ForwardToSecret implements model.SecretForwarder.
func (s *Store) ForwardToSecret(ctx context.Context, msgs []model.Message, to int64, options model.ForwardOptions) error {
	if !options.Schedule.IsZero() || !slices.ContainsFunc(s.SecretRecipients(ctx), func(c model.Chat) bool { return c.ID == to }) {
		return secretchat.ErrOperation
	}
	return s.forwardSecret(ctx, msgs, options, func(ctx context.Context, op secretchat.Operation) error {
		_, err := s.SecretMessages(ctx, to, op)
		return err
	})
}

// forwardSecret gives perform what sends copies of msgs.
func (s *Store) forwardSecret(ctx context.Context, msgs []model.Message, options model.ForwardOptions, perform func(context.Context, secretchat.Operation) error) error {
	files := false
	for _, m := range msgs {
		if !model.SecretForwardable(m) || !m.Playlist && !s.MessageRights(m.Key.ChatID, []model.Message{m}).Forward {
			return model.ErrSecretForward
		}
		if model.SecretFile(m) {
			files = true
			if m.Media.Size > secretchat.MaxFileSize {
				return model.ErrMediaTooLarge
			}
		}
	}
	msgs = slices.Clone(msgs)
	groups := secretGroups(msgs)
	send := func(ctx context.Context) (failed error) {
		for _, m := range msgs {
			op, err := s.secretCopy(ctx, m, options, groups[m.GroupedID])
			if err == nil {
				err = perform(ctx, op)
			}
			// The others go all the same.
			failed = cmp.Or(failed, err)
		}
		return failed
	}

	q := &s.secretForwards
	q.mu.Lock()
	before, done := q.last, make(chan struct{})
	q.last = done
	q.mu.Unlock()
	if before != nil {
		select {
		case <-before:
			before = nil
		default:
		}
	}
	if !files && before == nil {
		defer close(done)
		return send(ctx)
	}
	go func() {
		defer s.changed()
		defer close(done)
		fail := func(err error) {
			s.sendFailure.Store(&model.SendFailure{Secret: true, Text: err.Error()})
		}
		defer crash.Recover("forward to a secret chat", func(e *crash.Panic) { fail(e) })
		if before != nil {
			<-before
		}
		// The chat the messages are from may be left meanwhile.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), secretForwardTime)
		defer cancel()
		if err := send(ctx); err != nil {
			fail(err)
		}
	}()
	return nil
}

// secretGroups are the albums msgs make in a secret chat, by those they were
// in: of photos and videos, two at least.
func secretGroups(msgs []model.Message) map[int64]int64 {
	count, groups := map[int64]int{}, map[int64]int64{}
	for _, m := range msgs {
		if m.GroupedID == 0 || m.Kind != model.MessagePhoto && m.Kind != model.MessageVideo {
			continue
		}
		if count[m.GroupedID]++; count[m.GroupedID] == 2 {
			var b [8]byte
			rand.Read(b[:])
			groups[m.GroupedID] = int64(binary.LittleEndian.Uint64(b[:]))
		}
	}
	return groups
}

// secretCopy is what sends m anew, in the album group, if any.
func (s *Store) secretCopy(ctx context.Context, m model.Message, options model.ForwardOptions, group int64) (secretchat.Operation, error) {
	op := secretchat.Operation{Kind: secretchat.SendText, Silent: options.Silent, Text: m.Text}
	for _, e := range model.EditableEntities(m) {
		// The protocol takes no more than that. Custom emoji go whoever sends
		// them, as Telegram for Android forwards them.
		if len(op.Entities) < 256 {
			op.Entities = append(op.Entities, e)
		}
	}
	if _, drop := options.Drops(m.Key.MessageID); drop && m.Media != nil {
		op.Text, op.Entities = "", nil
	}
	alone := func(u secretchat.Upload) (secretchat.Operation, error) {
		op.Kind, op.Text, op.Entities, op.Files = secretchat.SendFiles, "", nil, []secretchat.Upload{u}
		return op, nil
	}
	switch {
	case m.Contact != nil:
		return alone(secretchat.Upload{Attachment: secretchat.Attachment{Contact: m.Contact}})
	case m.Place != nil:
		place := *m.Place
		place.Live = 0
		return alone(secretchat.Upload{Attachment: secretchat.Attachment{Place: &place}})
	case m.Kind == model.MessageSticker:
		media := *m.Media
		u, err := s.secretItem(ctx, model.PickerItem{Emoji: media.Emoji, Media: model.Message{Kind: m.Kind, Media: &media}})
		if err != nil {
			return op, err
		}
		return alone(u)
	case model.SecretFile(m):
		op.Kind = secretchat.SendFiles
		op.Files = []secretchat.Upload{{Prepare: func() (secretchat.Upload, error) {
			u, err := s.secretCopyFile(ctx, m)
			if err != nil && u.Media != nil && u.Media.FileName != "" {
				err = fmt.Errorf("%s: %w", u.Media.FileName, err)
			}
			if u.Kind == model.MessagePhoto || u.Kind == model.MessageVideo {
				u.Group = group
			}
			return u, err
		}}}
	default:
		if w := m.WebPage; w != nil && w.URL != "" && len(w.URL) <= 2048 {
			// Telegram told the page already: nothing is asked of it, and the
			// other side finds it by the address.
			op.WebPage = &model.WebPreview{URL: w.URL, DisplayURL: w.DisplayURL, Site: w.Site, Title: w.Title, Description: w.Description}
		}
	}
	return op, nil
}

// secretCopyFile is the file of m, read as it is encrypted, from what the
// account keeps or from Telegram.
func (s *Store) secretCopyFile(ctx context.Context, m model.Message) (u secretchat.Upload, err error) {
	f := m.Media
	meta := &model.MessageMedia{MIMEType: f.MIMEType, Size: f.Size, Width: f.Width, Height: f.Height, Duration: f.Duration, Title: f.Title, Performer: f.Performer, Waveform: f.Waveform}
	u.Kind, u.Media = m.Kind, meta
	if f.FileName != "" {
		meta.FileName = filepath.Base(f.FileName)
	}
	if m.Kind == model.MessagePhoto {
		data, err := s.Media(ctx, m)
		if err != nil {
			return u, err
		}
		// It is wiped once encrypted, and others may be drawing this one.
		u.Data = bytes.Clone(data)
		meta.FileName, meta.MIMEType, meta.Size = "photo.jpg", "image/jpeg", int64(len(u.Data))
		if thumb, err := sendfiles.CoverThumbnail(u.Data, 90); err == nil {
			secretThumbnail(&u, thumb)
		}
		return u, nil
	}
	name, mime := "file", "application/octet-stream"
	switch m.Kind {
	case model.MessageVoice:
		name, mime = "voice.ogg", "audio/ogg"
	case model.MessageMusic:
		name, mime = "audio.mp3", "audio/mpeg"
	case model.MessageVideo, model.MessageGIF, model.MessageRound:
		name, mime = "video.mp4", "video/mp4"
	}
	meta.FileName, meta.MIMEType = cmp.Or(meta.FileName, name), cmp.Or(meta.MIMEType, mime)
	if f.Thumbnail != nil && !strings.HasSuffix(f.Thumbnail.ID, "/inline") {
		s.secretCopyThumbnail(ctx, m, &u)
	}
	u.Open = func() (io.ReadCloser, error) {
		r, size, release, err := s.MediaStream(ctx, m)
		if err != nil {
			return nil, err
		}
		return struct {
			io.Reader
			io.Closer
		}{bufio.NewReaderSize(io.NewSectionReader(r, 0, size), historycache.MediaChunk), closer(release)}, nil
	}
	return u, nil
}

// secretCopyThumbnail gives u the thumbnail of m's file, if it comes: the file
// goes without it too.
func (s *Store) secretCopyThumbnail(ctx context.Context, m model.Message, u *secretchat.Upload) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	m.Media = m.Media.Thumbnail
	data, err := s.Media(ctx, m)
	if err != nil {
		return
	}
	if thumb, err := sendfiles.CoverThumbnail(data, 90); err == nil {
		secretThumbnail(u, thumb)
	}
}

type closer func()

func (c closer) Close() error { c(); return nil }
