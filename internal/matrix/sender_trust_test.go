// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"slices"
	"testing"

	"go.mau.fi/gomuks/pkg/hicli/database"
	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/crypto"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

func TestSendKeysMinTrustExcludesNonCrossSignedDevices(t *testing.T) {
	cases := []struct {
		state id.TrustState
		send  bool
	}{
		{id.TrustStateBlacklisted, false},
		{id.TrustStateDeviceKeyMismatch, false},
		{id.TrustStateUnset, false},
		{id.TrustStateUnknownDevice, false},
		{id.TrustStateCrossSignedUntrusted, true},
		{id.TrustStateCrossSignedTOFU, true},
		{id.TrustStateCrossSignedVerified, true},
		{id.TrustStateVerified, true},
	}
	for _, tc := range cases {
		if got := tc.state >= sendKeysMinTrust; got != tc.send {
			t.Errorf("%s: send=%v, want %v", tc.state, got, tc.send)
		}
	}
}

func TestInsecureSenderTrust(t *testing.T) {
	cases := []struct {
		state    id.TrustState
		insecure bool
	}{
		{id.TrustStateBlacklisted, true},
		{id.TrustStateDeviceKeyMismatch, true},
		{id.TrustStateUnset, true},
		{id.TrustStateBackup, false},
		{id.TrustStateCrossSignedUntrusted, false},
		{id.TrustStateCrossSignedTOFU, false},
		{id.TrustStateVerified, false},
	}
	for _, tc := range cases {
		if got := insecureSenderTrust(tc.state); got != tc.insecure {
			t.Errorf("%s: insecure=%v, want %v", tc.state, got, tc.insecure)
		}
	}
}

func TestSenderTrustCacheInvalidatesOnlyChangedUsers(t *testing.T) {
	c := make(senderTrustCache)
	c.put("@alice:example.org", "s1", true)
	c.put("@alice:example.org", "s2", false)
	c.put("@bob:example.org", "s3", true)

	c.invalidate([]id.UserID{"@alice:example.org"})

	for _, sid := range []id.SessionID{"s1", "s2"} {
		if _, ok := c.get("@alice:example.org", sid); ok {
			t.Errorf("alice %s still cached", sid)
		}
	}
	if v, ok := c.get("@bob:example.org", "s3"); !ok || !v {
		t.Errorf("bob s3 = (%v, %v), want (true, true)", v, ok)
	}
}

func TestPresenceSyncerReportsChangedDeviceLists(t *testing.T) {
	var got []id.UserID
	p := &presenceSyncer{
		inner:            mautrix.NewDefaultSyncer(),
		onDevicesChanged: func(users []id.UserID) { got = users },
	}
	resp := &mautrix.RespSync{}
	resp.DeviceLists.Changed = []id.UserID{"@alice:example.org"}
	if err := p.ProcessResponse(context.Background(), resp, ""); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got, []id.UserID{"@alice:example.org"}) {
		t.Errorf("changed users = %v", got)
	}
}

func TestApplySenderInsecureUpdatesOnlyChangedRows(t *testing.T) {
	msgs := []*state.Message{
		{RowID: 1, SenderDeviceInsecure: true},
		{RowID: 2, SenderDeviceInsecure: true},
		{RowID: 3},
	}
	next := map[database.EventRowID]bool{1: false, 2: true}
	if !applySenderInsecure(msgs, next) {
		t.Fatal("expected a change")
	}
	if msgs[0].SenderDeviceInsecure || !msgs[1].SenderDeviceInsecure || msgs[2].SenderDeviceInsecure {
		t.Errorf("unexpected flags: %v %v %v", msgs[0].SenderDeviceInsecure, msgs[1].SenderDeviceInsecure, msgs[2].SenderDeviceInsecure)
	}
	if applySenderInsecure(msgs, next) {
		t.Error("second apply reported a change")
	}
}

func TestSessionOriginKey(t *testing.T) {
	cases := []struct {
		name      string
		chain     []string
		want      id.SenderKey
		forwarded bool
	}{
		{"direct", nil, "origin", false},
		{"self chain", []string{"origin"}, "origin", false},
		{"forwarded", []string{"a", "b"}, "b", true},
	}
	for _, tc := range cases {
		sess := &crypto.InboundGroupSession{SenderKey: "origin", ForwardingChains: tc.chain}
		got, forwarded := sessionOriginKey(sess)
		if got != tc.want || forwarded != tc.forwarded {
			t.Errorf("%s: got (%s, %v), want (%s, %v)", tc.name, got, forwarded, tc.want, tc.forwarded)
		}
	}
}
