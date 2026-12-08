// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/oauth"
)

// oauthErrorPoller answers each token request with the next OAuth error code,
// or with a token once the codes run out, the way a real token endpoint does.
func oauthErrorPoller(t *testing.T, codes ...string) func(context.Context) error {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if len(codes) == 0 {
			_, _ = w.Write([]byte(`{"access_token":"a","token_type":"Bearer","expires_in":300,"refresh_token":"r"}`))
			return
		}
		code := codes[0]
		codes = codes[1:]
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":"` + code + `","error_description":"test"}`))
	}))
	t.Cleanup(srv.Close)

	cli, err := mautrix.NewClient(srv.URL, "", "")
	if err != nil {
		t.Fatalf("new client: %v", err)
	}
	cli.OAuthSetServerMetadata(&oauth.ServerMetadata{TokenEndpoint: srv.URL + "/token"})
	return func(ctx context.Context) error {
		_, err := cli.OAuthPollDeviceCode(ctx, oauth.PollDeviceCodeParams{DeviceCode: "d", ClientID: "c"})
		return err
	}
}

func TestPollDeviceCode(t *testing.T) {
	otherErr := errors.New("network down")
	tests := []struct {
		name      string
		interval  time.Duration
		codes     []string
		poll      func(context.Context) error
		expiresIn time.Duration
		waitErr   error
		wantErr   error
		wantWaits []time.Duration
	}{
		{
			name:      "pending until approved, default interval",
			codes:     []string{"authorization_pending", "authorization_pending"},
			wantWaits: []time.Duration{5 * time.Second, 5 * time.Second, 5 * time.Second},
		},
		{
			name:      "slow_down adds five seconds",
			interval:  2 * time.Second,
			codes:     []string{"slow_down", "authorization_pending"},
			wantWaits: []time.Duration{2 * time.Second, 7 * time.Second, 7 * time.Second},
		},
		{
			name:      "access_denied",
			interval:  time.Second,
			codes:     []string{"authorization_pending", "access_denied"},
			wantErr:   ErrDeviceCodeDenied,
			wantWaits: []time.Duration{time.Second, time.Second},
		},
		{
			name:      "expired_token",
			interval:  time.Second,
			codes:     []string{"expired_token"},
			wantErr:   ErrDeviceCodeExpired,
			wantWaits: []time.Duration{time.Second},
		},
		{
			name:      "unknown OAuth error ends the login",
			interval:  time.Second,
			codes:     []string{"invalid_grant"},
			wantErr:   mautrix.ErrOAuthInvalidGrant,
			wantWaits: []time.Duration{time.Second},
		},
		{
			name:      "transport error ends the login",
			interval:  time.Second,
			poll:      func(context.Context) error { return otherErr },
			wantErr:   otherErr,
			wantWaits: []time.Duration{time.Second},
		},
		{
			name:      "deadline passed before polling",
			interval:  time.Second,
			poll:      func(context.Context) error { t.Error("polled after the code expired"); return nil },
			expiresIn: -time.Second,
			wantErr:   ErrDeviceCodeExpired,
			wantWaits: []time.Duration{time.Second},
		},
		{
			name:      "cancel while waiting",
			interval:  time.Second,
			poll:      func(context.Context) error { t.Error("polled after cancel"); return nil },
			waitErr:   context.Canceled,
			wantErr:   context.Canceled,
			wantWaits: []time.Duration{time.Second},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			poll := tc.poll
			if poll == nil {
				poll = oauthErrorPoller(t, tc.codes...)
			}
			expiresIn := tc.expiresIn
			if expiresIn == 0 {
				expiresIn = time.Hour
			}
			var waits []time.Duration
			wait := func(_ context.Context, d time.Duration) error {
				waits = append(waits, d)
				return tc.waitErr
			}

			err := pollDeviceCode(context.Background(), tc.interval, time.Now().Add(expiresIn), wait, poll)
			if tc.wantErr == nil && err != nil || tc.wantErr != nil && !errors.Is(err, tc.wantErr) {
				t.Fatalf("err = %v, want %v", err, tc.wantErr)
			}
			if !slices.Equal(waits, tc.wantWaits) {
				t.Fatalf("waits = %v, want %v", waits, tc.wantWaits)
			}
		})
	}
}

func TestSupportsDeviceCode(t *testing.T) {
	full := &oauth.ServerMetadata{
		DeviceAuthorizationEndpoint: "https://auth.example.org/device",
		GrantTypesSupported:         []oauth.GrantType{oauth.GrantTypeAuthorizationCode, oauth.GrantTypeDeviceCode},
	}
	noGrant := *full
	noGrant.GrantTypesSupported = []oauth.GrantType{oauth.GrantTypeAuthorizationCode}
	noEndpoint := *full
	noEndpoint.DeviceAuthorizationEndpoint = ""

	for name, tc := range map[string]struct {
		meta *oauth.ServerMetadata
		want bool
	}{
		"supported":            {full, true},
		"grant not advertised": {&noGrant, false},
		"no endpoint":          {&noEndpoint, false},
		"no OAuth":             {nil, false},
	} {
		if got := supportsDeviceCode(tc.meta); got != tc.want {
			t.Errorf("%s: got %v, want %v", name, got, tc.want)
		}
	}
}
