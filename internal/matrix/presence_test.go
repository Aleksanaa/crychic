// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"go.mau.fi/gomuks/pkg/hicli"
	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/state"
)

func TestPresenceStatusRequestAlwaysSendsStatusMsg(t *testing.T) {
	for _, tc := range []struct {
		req  presenceStatusRequest
		want string
	}{
		{presenceStatusRequest{Presence: event.PresenceUnavailable}, `{"presence":"unavailable","status_msg":""}`},
		{presenceStatusRequest{Presence: event.PresenceOnline, StatusMsg: "lunch"}, `{"presence":"online","status_msg":"lunch"}`},
	} {
		got, err := json.Marshal(tc.req)
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != tc.want {
			t.Errorf("got %s, want %s", got, tc.want)
		}
	}
}

func TestPresenceFor(t *testing.T) {
	for _, tc := range []struct {
		mode config.PresenceMode
		idle bool
		want event.Presence
	}{
		{config.PresenceAutomatic, false, event.PresenceOnline},
		{config.PresenceAutomatic, true, event.PresenceUnavailable},
		{config.PresenceOnline, true, event.PresenceOnline},
		{config.PresenceAway, false, event.PresenceUnavailable},
		{config.PresenceOffline, false, event.PresenceOffline},
	} {
		if got := presenceFor(tc.mode, tc.idle); got != tc.want {
			t.Errorf("presenceFor(%q, %v) = %q, want %q", tc.mode, tc.idle, got, tc.want)
		}
	}
}

func TestApplyPresenceLocked(t *testing.T) {
	const alice = id.UserID("@alice:example.org")
	st := state.NewStore()

	if !applyPresenceLocked(st, alice, event.PresenceUnavailable, "away for lunch") {
		t.Fatal("first update reported no change")
	}
	if st.Presence[alice] != state.PresenceUnavailable || st.StatusMessages[alice] != "away for lunch" {
		t.Fatalf("got %v %q", st.Presence[alice], st.StatusMessages[alice])
	}
	if applyPresenceLocked(st, alice, event.PresenceUnavailable, "away for lunch") {
		t.Error("identical update reported a change")
	}
	if !applyPresenceLocked(st, alice, event.PresenceOnline, "") {
		t.Fatal("clearing update reported no change")
	}
	if _, ok := st.StatusMessages[alice]; ok || st.Presence[alice] != state.PresenceOnline {
		t.Errorf("status not cleared: %v %q", st.Presence[alice], st.StatusMessages[alice])
	}
	if applyPresenceLocked(st, alice, event.Presence("busy"), "meeting") {
		t.Error("unknown presence value applied")
	}
	if st.StatusMessages[alice] != "" {
		t.Error("status from unknown presence value stored")
	}
}

type nopSyncer struct{}

func (nopSyncer) ProcessResponse(context.Context, *mautrix.RespSync, string) error { return nil }
func (nopSyncer) OnFailedSync(*mautrix.RespSync, error) (time.Duration, error)     { return 0, nil }
func (nopSyncer) GetFilterJSON(id.UserID) *mautrix.Filter                          { return nil }

func TestPresenceSyncerAppliesIdleToNextSync(t *testing.T) {
	s := &Service{}
	cli := &mautrix.Client{SyncPresence: event.PresenceOnline}
	p := &presenceSyncer{inner: nopSyncer{}, client: cli, desired: s.desiredPresence}

	s.idle.Store(true)
	if err := p.ProcessResponse(context.Background(), &mautrix.RespSync{}, ""); err != nil {
		t.Fatal(err)
	}
	if cli.SyncPresence != event.PresenceUnavailable {
		t.Errorf("idle: SyncPresence = %q", cli.SyncPresence)
	}
	s.idle.Store(false)
	_, _ = p.OnFailedSync(nil, nil)
	if cli.SyncPresence != event.PresenceOnline {
		t.Errorf("active: SyncPresence = %q", cli.SyncPresence)
	}
}

func TestSetPrefsStoreSeedsInitialSyncPresence(t *testing.T) {
	cli := &mautrix.Client{SyncPresence: event.PresenceOnline}
	s := &Service{client: &hicli.HiClient{Client: cli}}
	prefs := config.DefaultPreferences()
	prefs.PresenceMode = config.PresenceAway
	ps := config.NewPrefsStore(t.TempDir(), prefs)

	s.SetPrefsStore(ps)
	if cli.SyncPresence != event.PresenceUnavailable {
		t.Fatalf("SyncPresence = %q, want unavailable", cli.SyncPresence)
	}
	if got, _ := s.lastPresence.Load().(event.Presence); got != event.PresenceUnavailable {
		t.Fatalf("lastPresence = %q, want unavailable", got)
	}
}
