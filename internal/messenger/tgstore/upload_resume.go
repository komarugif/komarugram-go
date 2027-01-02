// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"time"

	"github.com/gotd/td/telegram/uploader"
	"github.com/gotd/td/tg"
)

// The outbox persists this on a failed attempt. Parts can complete out
// of order. An edited source must never inherit an old part's bytes.
type uploadCheckpoint struct {
	ID      int64
	Started time.Time
	Parts   map[int][]byte
}

type resumingUpload struct {
	uploader.Client
	store *Store
	entry *outgoingEntry
	place int
	state *uploadCheckpoint
}

func (s *Store) resumeUpload(api uploader.Client, e *outgoingEntry, place int) *resumingUpload {
	s.outbox.mu.Lock()
	defer s.outbox.mu.Unlock()
	if e.Uploads == nil {
		e.Uploads = map[int]*uploadCheckpoint{}
	}
	st := e.Uploads[place]
	if st == nil || st.ID == 0 || st.Parts == nil || time.Since(st.Started) > time.Hour {
		var id [8]byte
		rand.Read(id[:])
		st = &uploadCheckpoint{ID: int64(binary.LittleEndian.Uint64(id[:])), Started: time.Now(), Parts: map[int][]byte{}}
		e.Uploads[place] = st
	}
	return &resumingUpload{api, s, e, place, st}
}

func (r *resumingUpload) uploader() *uploader.Uploader {
	return uploader.NewUploader(r).WithIDGenerator(func() (int64, error) { return r.state.ID, nil })
}

func (r *resumingUpload) part(ctx context.Context, index int, data []byte, send func() (bool, error)) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	hash := sha256.Sum256(data)
	mu := &r.store.outbox.mu
	mu.Lock()
	same := bytes.Equal(r.state.Parts[index], hash[:])
	mu.Unlock()
	if same {
		return true, nil
	}
	ok, err := send()
	if ok && err == nil {
		mu.Lock()
		r.state.Parts[index] = hash[:]
		mu.Unlock()
	}
	return ok, err
}

func (r *resumingUpload) UploadSaveFilePart(ctx context.Context, q *tg.UploadSaveFilePartRequest) (bool, error) {
	return r.part(ctx, q.FilePart, q.Bytes, func() (bool, error) { return r.Client.UploadSaveFilePart(ctx, q) })
}

func (r *resumingUpload) UploadSaveBigFilePart(ctx context.Context, q *tg.UploadSaveBigFilePartRequest) (bool, error) {
	return r.part(ctx, q.FilePart, q.Bytes, func() (bool, error) { return r.Client.UploadSaveBigFilePart(ctx, q) })
}

// Once all bytes arrived the upload can be consumed by sendMedia. A later
// failure may need a fresh input file even for an identical message.
func (r *resumingUpload) complete() {
	r.store.outbox.mu.Lock()
	defer r.store.outbox.mu.Unlock()
	if r.entry.Uploads[r.place] == r.state {
		delete(r.entry.Uploads, r.place)
	}
}
