// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"komarugram/internal/messenger/account"
	"komarugram/internal/messenger/localization"
)

// The corner's import hands the host the bytes of the archive chosen, does
// nothing when the chooser is cancelled, and tells in its toast why an
// import failed.
func TestTDataImport(t *testing.T) {
	l := localization.For("ru")
	archive := filepath.Join(t.TempDir(), "tdata.zip")
	want := []byte("PK\x03\x04 the archive")
	if err := os.WriteFile(archive, want, 0o600); err != nil {
		t.Fatal(err)
	}
	run := func(choice fileChoice, result error) (got []byte, added bool, toast string) {
		t.Helper()
		opened := make(chan struct{}, 1)
		imp := newTDataImport(func(ctx context.Context, b []byte) error {
			got, added = b, true
			return result
		}, func() {})
		imp.choose = func(ctx context.Context, filter *fileFilter) fileChoice {
			if filter != &tdataFilter {
				t.Errorf("the chooser was given %v, want the tdata filter", filter)
			}
			opened <- struct{}{}
			return choice
		}
		imp.start()
		<-opened
		for deadline := time.Now().Add(5 * time.Second); imp.busy.Load(); {
			if time.Now().After(deadline) {
				t.Fatal("the import did not end")
			}
			time.Sleep(time.Millisecond)
		}
		imp.update(l)
		return got, added, imp.toast.Text()
	}

	if got, added, toast := run(fileChoice{path: archive}, nil); !added || !bytes.Equal(got, want) || toast != "" {
		t.Errorf("chosen: added %v, %q, toast %q", added, got, toast)
	}
	if _, added, toast := run(fileChoice{}, nil); added || toast != "" {
		t.Errorf("cancelled: added %v, toast %q", added, toast)
	}
	for _, c := range []struct {
		choice fileChoice
		result error
		want   string
	}{
		{fileChoice{path: archive}, ErrNothingImported, l.T("login.tdata_known")},
		{fileChoice{path: archive}, account.ErrAccountExists, l.T("login.account_exists")},
		{fileChoice{err: errNoChooser}, nil, l.T("login.tdata_no_chooser")},
		{fileChoice{path: archive}, errors.New("account: no session in tdata"), "no session in tdata"},
		{fileChoice{path: filepath.Join(t.TempDir(), "gone.zip")}, nil, "gone.zip"},
	} {
		if _, _, toast := run(c.choice, c.result); !strings.Contains(toast, c.want) {
			t.Errorf("%v / %v: toast %q, want %q in it", c.choice, c.result, toast, c.want)
		}
	}
}

// A second click while an import is under way starts none.
func TestTDataImportOnceAtATime(t *testing.T) {
	release := make(chan struct{})
	chosen := make(chan struct{}, 2)
	imp := newTDataImport(func(context.Context, []byte) error { return nil }, func() {})
	imp.choose = func(ctx context.Context, filter *fileFilter) fileChoice {
		chosen <- struct{}{}
		<-release
		return fileChoice{}
	}
	imp.start()
	<-chosen
	imp.start()
	close(release)
	for imp.busy.Load() {
		time.Sleep(time.Millisecond)
	}
	if len(chosen) != 0 {
		t.Error("a second chooser opened while the first was open")
	}
}
