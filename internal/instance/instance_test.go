// SPDX-License-Identifier: Unlicense OR MIT

package instance

import (
	"context"
	"errors"
	"net"
	"os"
	"strings"
	"testing"
	"time"
)

// A test's full temporary path can exceed the Unix socket path limit.
// Keep the socket and the loopback port file relative to a private directory.
func isolateInstance(t *testing.T) {
	t.Helper()
	t.Chdir(t.TempDir())
	t.Setenv("XDG_RUNTIME_DIR", ".")
}

// Asking whether the messenger runs neither shows its windows nor takes its
// place.
func TestRunning(t *testing.T) {
	isolateInstance(t)
	if Running() {
		t.Fatal("an instance runs before any was started")
	}
	told := make(chan string, 1)
	release, err := Claim("", func(string) { told <- "activated" }, func(string) { told <- "opened" }, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if !Running() {
		t.Fatal("the running instance was not found")
	}
	// The next message is the first one the instance hears of.
	if _, err := Claim("chat", nil, nil, nil); !errors.Is(err, ErrRunning) {
		t.Fatalf("claim: %v, want ErrRunning", err)
	}
	if got := <-told; got != "opened" {
		t.Fatalf("asking told the instance: %s", got)
	}
	release()
	if Running() {
		t.Fatal("an instance runs after the last one ended")
	}
}

func TestSecondInstanceActivatesFirst(t *testing.T) {
	isolateInstance(t)
	tokens := make(chan string, 1)
	release, err := Claim("", func(token string) { tokens <- token }, func(string) { t.Error("notice opened") }, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	t.Setenv("XDG_ACTIVATION_TOKEN", "token-1")
	if _, err := Claim("", func(string) { t.Error("second instance activated") }, nil, nil); !errors.Is(err, ErrRunning) {
		t.Fatalf("second claim: %v, want ErrRunning", err)
	}
	select {
	case token := <-tokens:
		if token != "token-1" {
			t.Fatalf("activated with %q", token)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("first instance not activated")
	}
	// A socket left by an instance that is gone is taken over.
	release()
	again, err := Claim("", func(string) {}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	again()
}

// TestSecondInstanceOpensNotice checks that a start for a clicked
// notification, as Haiku's notify makes, hands its tag to the running
// instance rather than only showing its windows.
func TestSecondInstanceOpensNotice(t *testing.T) {
	isolateInstance(t)
	tags := make(chan string, 1)
	release, err := Claim("", func(string) { t.Error("activated instead") }, func(tag string) { tags <- tag }, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	tag := "komarugram/1234/-1009876543210"
	if _, err := Claim(tag, nil, nil, nil); !errors.Is(err, ErrRunning) {
		t.Fatalf("second claim: %v, want ErrRunning", err)
	}
	select {
	case got := <-tags:
		if got != tag {
			t.Fatalf("opened %q, want %q", got, tag)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("notice not handed over")
	}
}

// TestInstanceOverLoopback checks the instance where Unix sockets cannot be
// made, as on Windows 7: a second start reaches the first on the loopback,
// and a message without the token of the port file is not taken.
func TestInstanceOverLoopback(t *testing.T) {
	isolateInstance(t)
	noUnixSockets = true
	defer func() { noUnixSockets = false }()
	tags := make(chan string, 2)
	release, err := Claim("", func(string) { tags <- "activated" }, func(tag string) { tags <- tag }, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if _, err := Claim("chat", nil, nil, nil); !errors.Is(err, ErrRunning) {
		t.Fatalf("second claim: %v, want ErrRunning", err)
	}
	select {
	case got := <-tags:
		if got != "chat" {
			t.Fatalf("opened %q", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("notice not handed over")
	}
	path, _ := instanceSocket()
	data, err := os.ReadFile(instancePort(path))
	if err != nil {
		t.Fatal(err)
	}
	addr, _, _ := strings.Cut(string(data), " ")
	conn, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	conn.Write([]byte("activate\n"))
	conn.Close()
	select {
	case got := <-tags:
		t.Fatalf("a message without the token was taken: %q", got)
	case <-time.After(300 * time.Millisecond):
	}
}

// An account is lent until the client's connection ends, whatever ended it,
// and can be asked for before.
func TestLendsAnAccount(t *testing.T) {
	isolateInstance(t)
	for _, loopback := range []bool{false, true} {
		noUnixSockets = loopback
		defer func() { noUnixSockets = false }()
		if _, err := Take(t.Context(), "42"); !errors.Is(err, ErrNotRunning) {
			t.Fatalf("take from nobody: %v", err)
		}
		loans, free := make(chan *Loan, 1), make(chan struct{})
		release, err := Claim("", nil, nil, func(l *Loan) {
			if l.Account == "other" {
				return
			}
			loans <- l
			<-free
			l.Grant()
			<-l.Over()
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := Take(t.Context(), "other"); !errors.Is(err, ErrRefused) {
			t.Fatalf("take what is not lent: %v", err)
		}
		// Whoever stops waiting has no account.
		ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
		if _, err := Take(ctx, "42"); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("take what is not let go of yet: %v", err)
		}
		cancel()
		<-(<-loans).Over()
		close(free)
		lease, err := Take(t.Context(), "42")
		if err != nil {
			t.Fatal(err)
		}
		loan := <-loans
		if loan.Account != "42" {
			t.Errorf("lent %q", loan.Account)
		}
		loan.TakeBack()
		loan.TakeBack()
		<-lease.Asked()
		select {
		case <-loan.Over():
			t.Fatal("the loan is over before the client let go")
		case <-lease.Gone():
			t.Fatal("the messenger is gone")
		default:
		}
		lease.Close()
		<-loan.Over()
		release()
	}
}

// The client learns that the messenger has ended.
func TestLeaseOutlivesTheMessenger(t *testing.T) {
	isolateInstance(t)
	release, err := Claim("", nil, nil, func(l *Loan) { l.Grant() })
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	lease, err := Take(t.Context(), "42")
	if err != nil {
		t.Fatal(err)
	}
	<-lease.Gone()
	lease.Close()
}
