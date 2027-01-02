// SPDX-License-Identifier: Unlicense OR MIT

// Package accountrun runs accounts: it connects a store to Telegram and
// keeps it connected, and opens the account manager and the proxies it
// connects through. The clients with windows (cmd/messenger) and in a
// terminal (cmd/cli) share it; what shows the account is theirs.
package accountrun

import (
	"context"
	"errors"
	"fmt"
	"log"
	"sync/atomic"

	"github.com/gotd/td/telegram"
	"github.com/gotd/td/telegram/updates"
	"github.com/gotd/td/telegram/updates/hook"
	"golang.org/x/sync/errgroup"

	"komarugram/internal/crash"
	"komarugram/internal/instance"
	"komarugram/internal/keylock"
	"komarugram/internal/messenger/account"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/preferences"
	"komarugram/internal/messenger/proxy"
	"komarugram/internal/messenger/secretchat"
	"komarugram/internal/messenger/security"
	"komarugram/internal/messenger/storage"
	"komarugram/internal/messenger/tgstore"
)

// Runner is what running an account needs besides it.
type Runner struct {
	Manager     *account.Manager
	Preferences *preferences.Store
	// Security unlocks the account's cache; nil when it is not protected.
	Security *security.Manager
	// Locks keep an account, by its id, from being opened, removed or
	// cleared at once by this process. They are taken before the account is
	// held (account.Manager.Hold).
	Locks *keylock.Locks
	// Card is what is known of an account before it connects, false when
	// it was not read.
	Card func(id string) (account.Card, bool)
	// ReadOnly has the secret chats exchange nothing with the other side
	// (-read-only).
	ReadOnly bool
	// Loaded, if set, is called each time the store has loaded what it
	// starts with; ctx ends with the connection.
	Loaded func(ctx context.Context, a *account.Account, store *tgstore.Store)
}

// Run keeps account a connected until ctx ends. A connection that stops is
// told by the store (model.ConnectionSource), for its client to offer to
// make it again, unless Telegram ended the session (model.SessionSource). So
// is an account that another process has, which is connected as soon as that
// one lets it go. The store holds the account from its
// first connection until it is closed, which is for whoever made it to do.
func (r Runner) Run(ctx context.Context, a *account.Account, store *tgstore.Store) {
	// The secret chats' database closes while the store still holds the
	// account: another process would go on from keys already used.
	defer store.UseSecretInbox(nil)
	keepConnected(ctx, func(ctx context.Context) error {
		err := r.runStore(ctx, a, store)
		if err != nil && ctx.Err() == nil && !errors.Is(err, tgstore.ErrSimConfirmed) {
			log.Printf("account %s: %v", a.ID, err)
		}
		return err
	}, store, r.Manager, func(ctx context.Context) error { return r.Manager.WaitFree(ctx, a) })
}

// connection is where keepConnected tells a failure and waits to be asked
// for the connection again.
type connection interface {
	FailConnection(error)
	Reconnects() <-chan struct{}
}

// proxyWatch tells when the proxy the connections are made through changes.
type proxyWatch interface {
	ProxyChanged() <-chan struct{}
}

// keepConnected calls connect until ctx ends or Telegram ends the session;
// after any other failure it waits to be asked for the connection again.
// A change of the proxy, which watch tells of unless it is nil, makes the
// connection again at once, whether it is running or was told as failed:
// what it was ended for is what the user has just changed. So does the SIM
// card of a paused account being confirmed, and free, which waits until no
// other process has the account, after account.ErrInUse.
func keepConnected(ctx context.Context, connect func(context.Context) error, c connection, watch proxyWatch, free func(context.Context) error) {
	changed := func() <-chan struct{} {
		if watch == nil {
			return nil
		}
		return watch.ProxyChanged()
	}
	for {
		attempt, cancel := context.WithCancel(ctx)
		var proxyChanged atomic.Bool
		go func(changed <-chan struct{}) {
			select {
			case <-changed:
				proxyChanged.Store(true)
				cancel()
			case <-attempt.Done():
			}
		}(changed())
		err := connect(attempt)
		cancel()
		if ctx.Err() != nil {
			return
		}
		if proxyChanged.Load() || errors.Is(err, tgstore.ErrSimConfirmed) {
			continue
		}
		if err == nil || tgstore.SessionEnd(err) != model.SessionAlive {
			return
		}
		c.FailConnection(err)
		waiting, stop := context.WithCancel(ctx)
		var freed chan struct{}
		if free != nil && errors.Is(err, account.ErrInUse) {
			freed = make(chan struct{})
			go func() {
				defer crash.Recover("wait for the account", nil)
				if free(waiting) == nil {
					close(freed)
				}
			}()
		}
		// again is for what the user did not ask for: the failure told is not
		// the connection's any more.
		again := func() {
			if r, ok := c.(interface{ Reconnect() }); ok {
				r.Reconnect()
				select {
				case <-c.Reconnects():
				default:
				}
			}
		}
		ended := false
		select {
		case <-c.Reconnects():
		case <-changed():
			again()
		case <-freed:
			again()
		case <-ctx.Done():
			ended = true
		}
		stop()
		if ended {
			return
		}
	}
}

// Profile is what card tells of the user of a.
func Profile(a *account.Account, card account.Card) model.Profile {
	return model.Profile{ID: a.UserID, FirstName: card.FirstName, LastName: card.LastName,
		Username: card.Username, Phone: card.Phone, Badges: model.Badges{Premium: card.Premium}, DC: a.DC}
}

func (r Runner) runStore(ctx context.Context, a *account.Account, store *tgstore.Store) error {
	if card, ok := r.Card(a.ID); ok {
		store.Remember(Profile(a, card))
	}
	var err error
	defer func() { store.Secrets.Stop(errors.Join(err, context.Canceled)) }()
	for {
		err = r.runClient(ctx, a, store)
		if !errors.Is(err, secretchat.ErrSwitch) || ctx.Err() != nil {
			break
		}
		if err = store.UseSecretInbox(nil); err != nil {
			break
		}
		store.Secrets.Switch(ctx, func(ctx context.Context) error {
			i, err := r.Manager.SecretInbox(ctx, a, true)
			if err != nil {
				return err
			}
			return i.Close()
		}, func(ctx context.Context) error {
			return r.Manager.RetireSecretInbox(ctx, a)
		})
	}
	if why := tgstore.SessionEnd(err); why != model.SessionAlive {
		// The window asks whether to log out; the account stays until then.
		store.EndSession(why)
	}
	return err
}

func (r Runner) runClient(ctx context.Context, a *account.Account, store *tgstore.Store) error {
	store.SetMediaDir(a.MediaPath())
	store.SetMediaLimit(storage.Policy(r.Preferences.Global().MediaRules).Limit)
	keep := r.Preferences.VisibilityOf(a.ID).Keep
	store.SetKeep(model.Keep{Deleted: keep.Deleted, Edits: keep.Edits})
	store.SetAutoPolicy(storage.AutoPolicy(r.Preferences.Global().AutoDownload))
	if err := r.open(ctx, a, store); err != nil {
		return err
	}
	defer store.Disconnect()
	store.SetLocalPremium(model.LocalPremium(r.Preferences.LocalPremiumOf(a.ID)))
	// A missing or locked provisioned inbox must stop the connection
	// before an ordinary getDifference can acknowledge its queue.
	// One opened before stays: two on one database would each write the
	// state of a chat over the other's.
	inbox := store.SecretInbox()
	if inbox == nil {
		var err error
		if inbox, err = r.Manager.SecretInbox(ctx, a, false); err != nil {
			return err
		}
	}
	var manager interface {
		telegram.UpdateHandler
		hook.AffectedHandler
	}
	var runUpdates func(context.Context, *telegram.Client) error
	ready := make(chan struct{})
	options := updates.AuthOptions{OnStart: func(context.Context) { close(ready) }}
	if inbox == nil {
		m := store.Updates()
		manager = m
		runUpdates = func(ctx context.Context, client *telegram.Client) error {
			return m.Run(ctx, client.API(), a.UserID, options)
		}
	} else {
		if err := store.UseSecretInbox(inbox); err != nil {
			return err
		}
		m := store.UpdatesWithInbox(inbox)
		manager = m
		runUpdates = func(ctx context.Context, client *telegram.Client) error {
			return m.Run(ctx, client.API(), a.UserID, options)
		}
	}
	watched := store.Watch(manager)
	return r.Manager.RunClient(ctx, a, watched, func(ctx context.Context, client *telegram.Client) error {
		store.Attach(client)
		return store.RunUnpaused(ctx, client.API(), func(ctx context.Context) error {
			group, runCtx := errgroup.WithContext(ctx)
			group.Go(func() error {
				return runUpdates(runCtx, client)
			})
			if !r.ReadOnly {
				group.Go(func() (err error) {
					defer crash.Recover("secret chat exchanges", func(p *crash.Panic) { err = p })
					select {
					case <-runCtx.Done():
						return runCtx.Err()
					case <-ready:
						return store.RunSecrets(runCtx, client.API(), inbox)
					}
				})
			}
			group.Go(func() error {
				if err := store.Load(runCtx, client.API()); err != nil {
					return err
				}
				if r.Loaded != nil {
					r.Loaded(runCtx, a, store)
				}
				<-runCtx.Done()
				return nil
			})
			return group.Wait()
		})
	},
		// Updates that come as replies to requests, and the pts of their
		// messages.affected* replies, go to the manager too: without them
		// its pts falls behind after each read, deletion or message sent,
		// and the next update waits for a getDifference.
		store.Middleware(), hook.UpdateHook(watched.Handle), hook.AffectedHook(manager))
}

// open has the store hold the account and open its cache, unless it has both
// from a connection before. While another process holds the account it is
// account.ErrInUse, and nothing of the cache is touched.
func (r Runner) open(ctx context.Context, a *account.Account, store *tgstore.Store) error {
	defer r.Locks.Lock(a.ID)()
	if err := store.Hold(func() (func(), error) { return r.Manager.Hold(ctx, a) }); err != nil {
		return err
	}
	// Without a cache, the account is not the store's to keep.
	defer store.LetGo()
	if r.Security != nil && r.Security.Changed() {
		return security.ErrChanged
	}
	return store.Configure(ctx, a.ID, a.HistoryPath(), r.Security)
}

// OpenManager returns an account manager that connects through the proxy the
// link names, or directly if it is empty.
func OpenManager(link string, protection *security.Manager) (*account.Manager, error) {
	manager, err := account.NewManager(account.TDesktop(), protection)
	if err != nil {
		return nil, err
	}
	if link == "" {
		return manager, nil
	}
	p, err := proxy.Parse(link)
	if err != nil {
		return nil, fmt.Errorf("-proxy: %w", err)
	}
	if err := manager.UseProxy(&p); err != nil {
		return nil, err
	}
	return manager, nil
}

// OpenProxies returns the proxies the user keeps, which the manager connects
// through, the one in use at any time. The link of the command line or of the
// environment is the one in use, over the list's, and is not kept in it.
func OpenProxies(manager *account.Manager, protection *security.Manager, link string) (*proxy.Store, error) {
	path, err := proxy.DefaultPath()
	if err != nil {
		return nil, err
	}
	store := proxy.NewStore(path, protection)
	if !instance.Alone() {
		store.Share()
	}
	if link != "" {
		p, err := proxy.Parse(link)
		if err != nil {
			return nil, fmt.Errorf("-proxy: %w", err)
		}
		if err := store.Force(&p); err != nil {
			return nil, err
		}
	}
	follow := func() {
		var use *proxy.Proxy
		if p, ok := store.Active(); ok {
			use = &p
		}
		if err := manager.UseProxy(use); err != nil {
			log.Printf("proxy: %v", err)
		}
	}
	follow()
	store.Subscribe(follow)
	// For as long as the process runs.
	store.Follow()
	return store, nil
}
