// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"bytes"
	"errors"
	"image"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"komarugram/internal/messenger/model"
)

func TestSecretUpload(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "source.png")
	var source bytes.Buffer
	if err := png.Encode(&source, image.NewRGBA(image.Rect(0, 0, 96, 64))); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, source.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	files := &model.OutgoingFiles{Paths: []string{path}, TTLs: []int{10}}
	msg := model.OutgoingMessage{Files: files}
	u, err := secretUpload(t.Context(), path, msg, files, 0, model.MaxMediaBytes)
	if err != nil || u.TTL != 10 || u.Kind != model.MessagePhoto || u.Media.FileName != "photo.jpg" || u.Media.Size != int64(len(u.Data)) || u.ThumbW != 90 || u.ThumbH <= 0 || len(u.Media.Preview) == 0 {
		t.Fatal("photo", err)
	}
	if img, err := jpeg.DecodeConfig(bytes.NewReader(u.Data)); err != nil || img.Width != 96 || img.Height != 64 {
		t.Fatal("JPEG dimensions", img, err)
	}
	files.Documents = true
	u, err = secretUpload(t.Context(), path, msg, files, 0, model.MaxMediaBytes)
	if err != nil || u.TTL != 10 || u.Kind != model.MessageFile || u.Media.FileName != "source.png" || !bytes.Equal(u.Data, source.Bytes()) {
		t.Fatal("original document", err)
	}
	if _, err := secretUpload(t.Context(), path, msg, files, 0, 1); !errors.Is(err, model.ErrMediaTooLarge) {
		t.Fatal("batch size", err)
	}
	files.TTLs = []int{10, 5}
	if _, err := secretUpload(t.Context(), path, msg, files, 0, model.MaxMediaBytes); err == nil {
		t.Fatal("mismatched attachment timers accepted")
	}
	files.TTLs = nil
	path = filepath.Join(dir, "private-recording.ogg")
	if err := os.WriteFile(path, []byte("sample"), 0600); err != nil {
		t.Fatal(err)
	}
	msg = model.OutgoingMessage{Path: path, Voice: &model.VoiceNote{Duration: time.Second, Waveform: []byte{7}}}
	u, err = secretUpload(t.Context(), path, msg, files, 0, model.MaxMediaBytes)
	if err != nil || u.Kind != model.MessageVoice || u.Media.FileName != "voice.ogg" || !bytes.Equal(u.Media.Waveform, msg.Voice.Waveform) {
		t.Fatal("voice note", err)
	}
}
