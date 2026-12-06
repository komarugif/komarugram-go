// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"image"
	"slices"
	"testing"
	"testing/synctest"

	"gioui.org/layout"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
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
		if n := len(v.summaries); n != len(privacyKeys)-1 {
			t.Fatalf("got %d summaries while waiting for the phone, want %d", n, len(privacyKeys)-1)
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
