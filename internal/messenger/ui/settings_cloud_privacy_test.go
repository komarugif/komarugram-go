// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"image"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"gioui.org/layout"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/settingrules"
)

type livePrivacyStore struct {
	model.PrivacyStore
	revision uint64
	audience model.PrivacyAudience
}

func (s *livePrivacyStore) PrivacyChanges(since uint64) (uint64, []model.PrivacyKey) {
	if since == s.revision {
		return since, nil
	}
	return s.revision, []model.PrivacyKey{model.PrivacyPhone}
}

func (s *livePrivacyStore) RefreshGlobalPrivacy(context.Context) error { return nil }

func (s *livePrivacyStore) ReadPrivacySummary(context.Context, model.PrivacyKey) (model.PrivacyRule, error) {
	return model.PrivacyRule{Audience: s.audience}, nil
}

func (s *livePrivacyStore) ReadPrivacy(ctx context.Context, key model.PrivacyKey) (model.PrivacySettings, error) {
	rule, err := s.ReadPrivacySummary(ctx, key)
	return model.PrivacySettings{Rule: rule, Discovery: model.PrivacyContacts}, err
}

func TestPrivacyUpdatesRefreshOpenSettings(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := &livePrivacyStore{audience: model.PrivacyEveryone}
		v := newPrivacySettings(s, func() {})
		defer v.leave()
		v.refresh()
		v.dialog = v.open(model.PrivacyPhone)
		d := v.dialog
		l := localization.For("en")
		update := func() {
			gtx := layout.Context{}
			v.update(gtx)
			synctest.Wait()
			v.update(gtx)
			d.update(gtx, v, l, model.PrivacyCapabilities{})
		}
		update()
		s.revision++
		s.audience = model.PrivacyContacts
		update()
		if got := v.summaries[model.PrivacyPhone].Audience; got != s.audience || d.audience.GetValue() != s.audience {
			t.Fatalf("update not shown in list and dialog: %q, %q", got, d.audience.GetValue())
		}
		d.draft.Rule.Audience = model.PrivacyEveryone
		d.audience.SetValue(model.PrivacyEveryone)
		s.revision++
		s.audience = model.PrivacyNobody
		update()
		if got := v.summaries[model.PrivacyPhone].Audience; got != s.audience || d.audience.GetValue() != model.PrivacyEveryone {
			t.Fatalf("expected the new summary and the preserved draft, got %q, %q", got, d.audience.GetValue())
		}
	})
}

type slowPhonePrivacyStore struct {
	model.PrivacyStore
	phoneReady <-chan struct{}
}

func (s slowPhonePrivacyStore) ReadPrivacySummary(ctx context.Context, key model.PrivacyKey) (model.PrivacyRule, error) {
	if key == model.PrivacyPhone {
		select {
		case <-s.phoneReady:
		case <-ctx.Done():
			return model.PrivacyRule{}, ctx.Err()
		}
	}
	return model.PrivacyRule{Audience: model.PrivacyContacts}, nil
}

func TestPrivacySummariesShowWhileFirstRowIsLoading(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		phoneReady := make(chan struct{})
		v := newPrivacySettings(slowPhonePrivacyStore{phoneReady: phoneReady}, func() {})
		defer v.leave()
		v.refresh()
		synctest.Wait()
		v.update(layout.Context{})
		if n := len(v.summaries); n != len(settingrules.PrivacyKeys)-1 {
			t.Fatalf("got %d summaries while waiting for the phone, want %d", n, len(settingrules.PrivacyKeys)-1)
		}
		if _, ok := v.summaries[model.PrivacyPhone]; ok {
			t.Fatal("phone summary appeared before its request completed")
		}
		v.setSummaryFromDialog(model.PrivacyPhone, model.PrivacyRule{Audience: model.PrivacyNobody})
		close(phoneReady)
		synctest.Wait()
		v.update(layout.Context{})
		if got := v.summaries[model.PrivacyPhone].Audience; got != model.PrivacyNobody {
			t.Fatalf("late summary replaced the dialog's audience with %q", got)
		}
	})
}

type slowPrivacyContactsStore struct {
	model.PrivacyStore
	contacts <-chan []model.Chat
}

func (s slowPrivacyContactsStore) PrivacyContacts(ctx context.Context) ([]model.Chat, error) {
	select {
	case contacts := <-s.contacts:
		return contacts, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func TestPrivacyPickerKeepsRowsWhileLoadingContacts(t *testing.T) {
	h := newSettingsApp(t, newSettingsPrefs(t), Services{}, false, image.Pt(650, 760))
	v := h.app.settings.cloudPrivacy
	defer v.leave()
	contacts := make(chan []model.Chat, 1)
	v.source = slowPrivacyContactsStore{PrivacyStore: v.source, contacts: contacts}
	chats := []model.Chat{
		{ID: 100, Kind: model.KindUser, Title: "Ada"},
		{ID: 200, Kind: model.KindUser, Title: "Grace"},
	}
	v.dialogs = func() []model.Chat { return chats }
	h.show(settingsPrivacy)
	v.rows[0].click.Click()
	h.frame(nil)
	h.until("phone privacy", func() bool { return v.dialog != nil && v.dialog.loaded })
	d := v.dialog
	d.allow.click.Click()
	h.frame(nil)
	p := d.picker
	l := h.app.catalog()
	checkRows := func(want ...int64) {
		t.Helper()
		var ids []int64
		for _, c := range p.chats(d, v, l) {
			ids = append(ids, c.ID)
		}
		if !slices.Equal(ids, want) {
			t.Fatalf("picker rows %v, want %v", ids, want)
		}
	}
	checkRows(100, 200)
	contacts <- []model.Chat{{ID: 300, Kind: model.KindUser, Title: "Katherine"}, chats[1]}
	h.until("contacts loaded", func() bool { return p.load == nil })
	checkRows(100, 200, 300)
	p.cancel.click.Click()
	h.frame(nil)
	h.until("exception picker closed", func() bool { return d.picker == nil })
	d.allow.click.Click()
	h.frame(nil)
	p = d.picker
	checkRows(100, 200, 300)
}

func TestPrivacyExceptionIsSavedFromSettings(t *testing.T) {
	h := newSettingsApp(t, newSettingsPrefs(t), Services{}, false, image.Pt(650, 760))
	p := h.app.settings
	p.items[settingsPrivacy].click.Click()
	h.frame(nil)
	if p.section != settingsPrivacy {
		t.Fatal("privacy settings did not open")
	}
	v := p.cloudPrivacy
	v.rows[0].click.Click()
	h.frame(nil)
	h.until("phone privacy", func() bool { return v.dialog != nil && v.dialog.loaded })
	d := v.dialog
	if d.key != model.PrivacyPhone || d.draft.Rule.Audience != model.PrivacyNobody || d.discovery.GetValue() != model.PrivacyContacts {
		t.Fatalf("incorrect phone rules: %+v", d.draft)
	}
	d.allow.click.Click()
	h.frame(nil)
	const groupID = 3
	h.until("group in exception picker", func() bool { return d.picker != nil && d.picker.rows[groupID] != nil })
	d.picker.rows[groupID].click.Click()
	h.frame(nil)
	d.picker.apply.click.Click()
	h.frame(nil)
	h.until("exception picker closed", func() bool { return d.picker == nil })
	before, err := h.store.ReadPrivacy(t.Context(), model.PrivacyPhone)
	if err != nil || len(before.Rule.Allow) != 0 {
		t.Fatalf("exception reached the store before Save: %+v, %v", before, err)
	}
	d.apply.click.Click()
	h.frame(nil)
	h.until("privacy dialog closed", func() bool { return v.dialog == nil })
	after, err := h.store.ReadPrivacy(t.Context(), model.PrivacyPhone)
	if err != nil || !slices.Equal(after.Rule.Allow, []int64{groupID}) {
		t.Fatalf("exception was not saved: %+v, %v", after, err)
	}
}

// heldPrivacyStore answers a read of the settings of held once let.
type heldPrivacyStore struct {
	model.PrivacyStore
	held model.PrivacyKey
	let  chan struct{}
}

func (s heldPrivacyStore) ReadPrivacy(ctx context.Context, key model.PrivacyKey) (model.PrivacySettings, error) {
	if key == s.held {
		select {
		case <-s.let:
		case <-ctx.Done():
			return model.PrivacySettings{}, ctx.Err()
		}
	}
	return s.PrivacyStore.ReadPrivacy(ctx, key)
}

// TestPrivacyAnswerWhileDialogTakesNoInput has Telegram's answer come while
// the dialog takes no clicks: as it closes, as Cancel is clicked, and under
// the dialog of peer-to-peer calls. The choices made of the answer had not
// been updated then, and drawing them panicked.
func TestPrivacyAnswerWhileDialogTakesNoInput(t *testing.T) {
	open := func(t *testing.T, key model.PrivacyKey) (*settingsApp, *privacySettings, func()) {
		h := newSettingsApp(t, newSettingsPrefs(t), Services{}, false, image.Pt(650, 760))
		v := h.app.settings.cloudPrivacy
		t.Cleanup(v.leave)
		store := heldPrivacyStore{PrivacyStore: v.source, held: key, let: make(chan struct{})}
		v.source = store
		h.show(settingsPrivacy)
		v.rows[slices.Index(settingrules.PrivacyKeys[:], key)].click.Click()
		h.frame(nil)
		if v.dialog == nil || v.dialog.loaded {
			t.Fatal("the dialog does not wait for its settings")
		}
		// answer lets one read through, and returns once its result is there.
		answer := func() {
			t.Helper()
			store.let <- struct{}{}
			for deadline := time.Now().Add(10 * time.Second); len(v.dialog.load) == 0; time.Sleep(time.Millisecond) {
				if time.Now().After(deadline) {
					t.Fatal("the settings were not read")
				}
			}
		}
		return h, v, answer
	}
	t.Run("closing", func(t *testing.T) {
		h, v, answer := open(t, model.PrivacyPhone)
		h.until("the dialog in sight", func() bool { return v.dialog.modal.Entered() })
		v.dialog.modal.Close()
		answer()
		h.frame(nil)
		h.until("the dialog closed", func() bool { return v.dialog == nil })
	})
	t.Run("cancel", func(t *testing.T) {
		h, v, answer := open(t, model.PrivacyPhone)
		h.until("the dialog in sight", func() bool { return v.dialog.modal.Entered() })
		v.dialog.cancel.click.Click()
		answer()
		h.frame(nil)
		h.until("the dialog closed", func() bool { return v.dialog == nil })
	})
	t.Run("under another", func(t *testing.T) {
		h, v, answer := open(t, model.PrivacyCalls)
		answer()
		h.until("the calls' privacy", func() bool { return v.dialog.loaded })
		v.dialog.p2p.click.Click()
		h.frame(nil)
		h.until("the peer-to-peer dialog", func() bool { return v.p2p != nil && v.p2p.loaded })
		// Another session changes the calls' rule meanwhile.
		if err := h.store.SavePrivacy(t.Context(), model.PrivacyCalls, model.PrivacySettings{},
			model.PrivacySettings{Rule: model.PrivacyRule{Audience: model.PrivacyNobody}}); err != nil {
			t.Fatal(err)
		}
		v.load(v.dialog)
		answer()
		h.frame(nil)
		v.p2p.modal.Close()
		h.until("the peer-to-peer dialog closed", func() bool { return v.p2p == nil })
		h.until("the rule changed", func() bool { return v.dialog.audience.GetValue() == model.PrivacyNobody })
	})
}
