// SPDX-License-Identifier: Unlicense OR MIT

//go:build !js

package speech

import (
	"encoding/binary"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"komarugram/internal/testenv"
	"komarugram/pkg/asr"
	"komarugram/pkg/audio"
)

// sounds is a source of samples.
type sounds struct {
	pcm []int16
	at  int
}

func (s *sounds) Read(out []audio.Frame) (int, error) {
	n := min(len(out), len(s.pcm)-s.at)
	if n == 0 {
		return 0, io.EOF
	}
	for i, v := range s.pcm[s.at : s.at+n] {
		out[i] = audio.Dual(v)
	}
	s.at += n
	return n, nil
}
func (s *sounds) SeekSample(pos int64) error { s.at = int(pos); return nil }
func (s *sounds) Position() int64            { return int64(s.at) }

// TestLiveModel downloads the model KOMARUGRAM_SPEECH_MODEL names, en-ru-uk
// by default, into the directory KOMARUGRAM_SPEECH_DIR unless it is there, and
// writes what it recognizes in the WAV files of that directory, mono, 16 bits at
// 48 kHz: as recordings, and as they would be said.
//
//	KOMARUGRAM_SPEECH_DIR=/tmp/speech go test -v -run LiveModel ./internal/messenger/speech
func TestLiveModel(t *testing.T) {
	dir := os.Getenv("KOMARUGRAM_SPEECH_DIR")
	if dir == "" {
		t.Skip("set KOMARUGRAM_SPEECH_DIR to a directory with WAV files")
	}
	id := os.Getenv("KOMARUGRAM_SPEECH_MODEL")
	if id == "" {
		id = "en-ru-uk"
	}
	s := Open(dir)
	m, ok := s.Catalog().Model(id)
	if !ok {
		t.Fatalf("no model %q", id)
	}
	if !s.State(m).Installed {
		began, size := time.Now(), s.DownloadSize(m)
		if err := s.Install(t.Context(), m, nil); err != nil {
			t.Fatal(err)
		}
		t.Logf("downloaded %d bytes in %v", size, time.Since(began))
	}
	if st := s.State(m); !st.Installed || st.Outdated || s.DownloadSize(m) != 0 {
		t.Fatalf("after the download: %+v, %d to go", st, s.DownloadSize(m))
	}
	defer testenv.Stops(t)()
	files, _ := filepath.Glob(filepath.Join(dir, "*.wav"))
	for _, path := range files {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		_, data, _ := strings.Cut(string(b), "data")
		pcm := make([]int16, (len(data)-4)/2)
		for i := range pcm {
			pcm[i] = int16(binary.LittleEndian.Uint16([]byte(data[4+2*i : 6+2*i])))
		}
		long := time.Duration(len(pcm)) * time.Second / asr.InputRate
		c := Choice{Model: id}
		began, first := time.Now(), time.Duration(0)
		words, err := s.Transcribe(t.Context(), c, "", &sounds{pcm: pcm}, func([]asr.Word) {
			if first == 0 {
				first = time.Since(began)
			}
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("%s, %v, read in %v, the first words after %v:\n%s", filepath.Base(path), long, time.Since(began), first, asr.Text(words, nil))
		d, err := s.Dictate(t.Context(), c, "")
		if err != nil {
			t.Fatal(err)
		}
		// Each fifth of a second is there once it was said, or once what was
		// before it is done with.
		var clock, worst time.Duration
		const step = asr.InputRate / 5
		for i := 0; i < len(pcm); i += step {
			clock = max(clock, time.Duration(i+step)*time.Second/asr.InputRate)
			at := time.Now()
			if err := d.Push(t.Context(), pcm[i:min(i+step, len(pcm))]); err != nil {
				t.Fatal(err)
			}
			clock += time.Since(at)
			worst = max(worst, clock-time.Duration(i+step)*time.Second/asr.InputRate)
		}
		at := time.Now()
		if err := d.Finish(t.Context()); err != nil {
			t.Fatal(err)
		}
		t.Logf("dictated in %s, %v behind at most, ended in %v:\n%s", d.language, worst, time.Since(at), d.Text())
		d.Close()
	}
}
