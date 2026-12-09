// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"time"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/oauth"

	"go.mau.fi/gomuks/pkg/hicli/jsoncmd"
)

// RFC 8628 section 3.2 and 3.5: poll every 5 seconds unless the server says
// otherwise, and wait 5 seconds longer after each slow_down response.
const (
	deviceCodeDefaultInterval = 5 * time.Second
	deviceCodeSlowDownStep    = 5 * time.Second
)

var (
	ErrDeviceCodeExpired = errors.New("the code expired")
	ErrDeviceCodeDenied  = errors.New("the login was declined")
)

// DeviceCode is what the user needs to approve a login from another device.
type DeviceCode struct {
	UserCode        string
	VerificationURI string
	// ApprovalURL opens the approval page with the code already filled in when
	// the server offers such a link, and the plain verification page otherwise.
	ApprovalURL string
}

// LoginDeviceCode logs in with the OAuth 2.0 device authorization grant. It
// calls onCode once the code is ready and returns when the user approved,
// declined, or the code expired.
func (s *Service) LoginDeviceCode(ctx context.Context, info *LoginInfo, onCode func(DeviceCode)) error {
	if info == nil || !info.SupportsDeviceCode {
		return ErrAuthDeviceUnsupported
	}
	clientMetadata := crychicClientMetadata()
	clientMetadata.GrantTypes = []oauth.GrantType{oauth.GrantTypeDeviceCode, oauth.GrantTypeRefreshToken}
	clientMeta, err := s.client.API.OAuthRegisterClient(ctx, &jsoncmd.OAuthRegisterClientParams{
		HomeserverURL:  info.HomeserverURL,
		ClientMetadata: clientMetadata,
	})
	if err != nil {
		return fmt.Errorf("register client: %w", err)
	}

	issuedAt := time.Now()
	codeResp, err := s.client.API.OAuthGenerateDeviceCode(ctx, &jsoncmd.OAuthGenerateDeviceCodeParams{
		HomeserverURL: info.HomeserverURL,
		GenerateDeviceCodeParams: oauth.GenerateDeviceCodeParams{
			Scopes:     newDeviceScopes(),
			UserIDHint: info.userIDHint(),
			ClientID:   clientMeta.ClientID,
		},
	})
	if err != nil {
		return fmt.Errorf("request device code: %w", err)
	}
	onCode(DeviceCode{
		UserCode:        codeResp.UserCode,
		VerificationURI: codeResp.VerificationURI,
		ApprovalURL:     cmp.Or(codeResp.VerificationURIComplete, codeResp.VerificationURI),
	})

	s.log.Info().Str("server", info.ServerName).Msg("Waiting for device code approval")
	err = pollDeviceCode(ctx, codeResp.Interval.Duration, issuedAt.Add(codeResp.ExpiresIn.Duration), waitContext,
		func(ctx context.Context) error {
			return s.client.API.OAuthPollDeviceCode(s.log.WithContext(ctx), &jsoncmd.OAuthPollDeviceCodeParams{
				HomeserverURL: info.HomeserverURL,
				PollDeviceCodeParams: oauth.PollDeviceCodeParams{
					DeviceCode:       codeResp.DeviceCode,
					ClientID:         clientMeta.ClientID,
					StoreCredentials: true,
				},
			})
		})
	if err != nil {
		if !errors.Is(err, context.Canceled) {
			s.log.Warn().Err(err).Str("server", info.ServerName).Msg("Device code login failed")
		}
		return err
	}
	s.log.Info().Bool("verified", s.client.VerificationState.IsVerified).Msg("Device code login completed")
	s.finishLogin()
	return nil
}

// pollDeviceCode polls until the user decides, the code expires, or ctx ends.
func pollDeviceCode(
	ctx context.Context,
	interval time.Duration,
	expiresAt time.Time,
	wait func(context.Context, time.Duration) error,
	poll func(context.Context) error,
) error {
	if interval <= 0 {
		interval = deviceCodeDefaultInterval
	}
	for {
		if err := wait(ctx, interval); err != nil {
			return err
		}
		if !time.Now().Before(expiresAt) {
			return ErrDeviceCodeExpired
		}
		err := poll(ctx)
		switch {
		case err == nil:
			return nil
		case errors.Is(err, mautrix.ErrOAuthAuthorizationPending):
		case errors.Is(err, mautrix.ErrOAuthSlowDown):
			interval += deviceCodeSlowDownStep
		case errors.Is(err, mautrix.ErrOAuthExpiredToken):
			return ErrDeviceCodeExpired
		case errors.Is(err, mautrix.ErrOAuthAccessDenied):
			return ErrDeviceCodeDenied
		default:
			return err
		}
	}
}

func waitContext(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
