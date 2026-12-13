// SPDX-License-Identifier: Unlicense OR MIT

package main

import (
	"context"
	"encoding/hex"
	"errors"
	"net"
	"path/filepath"
	"testing"
	"time"

	"komarugram/internal/appwindow"
	"komarugram/internal/messenger/account"
	"komarugram/internal/messenger/preferences"
	"komarugram/internal/messenger/proxy"
	"komarugram/internal/messenger/ui"
	"komarugram/pkg/tdata"
)

// waiting is a sign-in nobody answers: it shows its QR code until it is
// given up.
type waiting struct{}

func (waiting) QR(ctx context.Context, link string, more <-chan string) error {
	<-ctx.Done()
	return ctx.Err()
}
func (waiting) Phone(ctx context.Context, problem error) (string, error) {
	<-ctx.Done()
	return "", ctx.Err()
}
func (waiting) Code(ctx context.Context, sent account.CodeInfo, problem error) (string, error) {
	<-ctx.Done()
	return "", ctx.Err()
}
func (waiting) Password(ctx context.Context, hint string, problem error) (string, error) {
	<-ctx.Done()
	return "", ctx.Err()
}

// An archive added from the sign-in's corner while it waits for a QR code
// gives up that sign-in, and its account is the window's; the same archive
// again adds nothing, and says so.
func TestImportTDataTakesOverTheSignIn(t *testing.T) {
	root := testEnvironment(t)
	manager, err := account.NewManager(account.TDesktop(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer manager.Close()
	// The sign-in reaches no one: its connections go to a port nothing
	// listens on.
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	l.Close()
	if err := manager.UseProxy(&proxy.Proxy{Kind: proxy.SOCKS5, Host: "127.0.0.1", Port: port}); err != nil {
		t.Fatal(err)
	}
	settings, err := preferences.OpenPath(filepath.Join(root, "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	windows := newAccountWindows(nil, appwindow.Options{}, manager, nil, nil, settings, nil, nil)
	if _, err := windows.start(context.Background(), nil); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	imported := make(chan *account.Account, 1)
	type result struct {
		a   *account.Account
		err error
	}
	signedIn := make(chan result, 1)
	go func() {
		a, err := windows.addOrImported(ctx, waiting{}, imported)
		signedIn <- result{a, err}
	}()
	time.Sleep(200 * time.Millisecond)

	key := make([]byte, 256)
	for i := range key {
		key[i] = byte(i * 7)
	}
	archive, err := tdata.CreateZipBytes([]tdata.TDataSession{{AuthKey: hex.EncodeToString(key), UserID: 42, DC: 2}})
	if err != nil {
		t.Fatal(err)
	}
	if err := windows.importTData(ctx, archive, imported); err != nil {
		t.Fatalf("import: %v", err)
	}
	select {
	case r := <-signedIn:
		if r.err != nil || r.a == nil || r.a.ID != "42" {
			t.Fatalf("the sign-in ended with %+v, %v", r.a, r.err)
		}
	case <-ctx.Done():
		t.Fatal("the sign-in did not give way to the import")
	}
	if err := windows.importTData(ctx, archive, imported); !errors.Is(err, ui.ErrNothingImported) {
		t.Fatalf("the same archive again: %v", err)
	}
	if all := windows.All(); len(all) != 1 || all[0].ID != "42" {
		t.Fatalf("listed %+v", all)
	}
}
