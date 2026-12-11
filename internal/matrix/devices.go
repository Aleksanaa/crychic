// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"slices"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/id"
	"maunium.net/go/mautrix/oauth"
)

// AccountManagement is the OAuth 2.0 account management page of a homeserver.
// Servers that support the OAuth 2.0 API sign devices out there, because
// clients must not delete devices through the client-server API.
type AccountManagement struct {
	// URI is empty when the server supports OAuth 2.0 but names no page.
	URI     string
	Actions []oauth.AccountManagementAction
}

// AccountManagement returns the server's account management page, or nil
// when the server does not support the OAuth 2.0 API.
func (s *Service) AccountManagement(ctx context.Context) (*AccountManagement, error) {
	if s.client == nil || s.client.Client == nil {
		return nil, ErrClientUnavailable
	}
	return accountManagement(ctx, s.client.Client)
}

func accountManagement(ctx context.Context, cli *mautrix.Client) (*AccountManagement, error) {
	meta, err := cli.OAuthGetServerMetadata(ctx)
	if isEndpointUnsupported(err) {
		return nil, nil
	} else if err != nil {
		return nil, err
	} else if meta == nil {
		return nil, nil
	}
	return &AccountManagement{URI: meta.AccountManagementURI, Actions: meta.AccountManagementActionsSupported}, nil
}

// DeviceURL returns the page that signs out deviceID, or the device list
// when deviceID is empty. It returns "" when the server names no page.
func (m *AccountManagement) DeviceURL(deviceID id.DeviceID) string {
	if m == nil || m.URI == "" {
		return ""
	}
	u, err := url.Parse(m.URI)
	if err != nil {
		return ""
	}
	var action oauth.AccountManagementAction
	switch {
	case deviceID == "" && slices.Contains(m.Actions, oauth.AccountManagementActionDeviceList):
		action = oauth.AccountManagementActionDeviceList
	case deviceID != "" && slices.Contains(m.Actions, oauth.AccountManagementActionDeviceDelete):
		action = oauth.AccountManagementActionDeviceDelete
	case deviceID != "" && slices.Contains(m.Actions, oauth.AccountManagementActionDeviceView):
		action = oauth.AccountManagementActionDeviceView
	}
	if action != "" {
		q := u.Query()
		q.Set("action", string(action))
		if deviceID != "" {
			q.Set("device_id", string(deviceID))
		}
		u.RawQuery = q.Encode()
	}
	return u.String()
}

// DeviceAuth answers the server's user-interactive authentication when
// signing devices out. Password is empty after the user completed a stage
// in the browser, which leaves only the session to send.
type DeviceAuth struct {
	Session  string
	Password string
}

// UIARequiredError means the server wants the user to authenticate before
// signing devices out.
type UIARequiredError struct {
	Session string
	// PasswordFlow is true when a password alone completes authentication.
	PasswordFlow bool
	// NextStage is the first incomplete stage of the first flow, which the
	// browser fallback completes when PasswordFlow is false.
	NextStage mautrix.AuthType
	// Rejected is true when the server refused the previous attempt, such as
	// a wrong password.
	Rejected bool
}

// uiaPasswordAuth is the m.login.password stage. mautrix.ReqUIAuthLogin only
// has the deprecated top-level user field, so the spec's identifier is sent here.
type uiaPasswordAuth struct {
	mautrix.BaseAuthData
	Identifier mautrix.UserIdentifier `json:"identifier"`
	Password   string                 `json:"password"`
}

func (e *UIARequiredError) Error() string { return "authentication required" }

// DeleteOwnDevices signs out the given devices of the current account.
// Without auth, or when auth is not enough, it returns a *UIARequiredError.
func (s *Service) DeleteOwnDevices(ctx context.Context, deviceIDs []id.DeviceID, auth *DeviceAuth) error {
	if s.client == nil || s.client.Client == nil || s.client.Account == nil {
		return ErrClientUnavailable
	}
	return deleteDevices(ctx, s.client.Client, s.client.Account.UserID, deviceIDs, auth)
}

func deleteDevices(ctx context.Context, cli *mautrix.Client, userID id.UserID, deviceIDs []id.DeviceID, auth *DeviceAuth) error {
	req := &mautrix.ReqDeleteDevices[any]{Devices: deviceIDs}
	if auth != nil {
		if auth.Password != "" {
			req.Auth = &uiaPasswordAuth{
				BaseAuthData: mautrix.BaseAuthData{Type: mautrix.AuthTypePassword, Session: auth.Session},
				Identifier:   mautrix.UserIdentifier{Type: mautrix.IdentifierTypeUser, User: string(userID)},
				Password:     auth.Password,
			}
		} else {
			req.Auth = &mautrix.BaseAuthData{Session: auth.Session}
		}
	}
	// Client.DeleteDevices drops the 401 body, which holds the UIA flows.
	content, err := cli.MakeFullRequest(ctx, mautrix.FullRequest{
		Method:           http.MethodPost,
		URL:              cli.BuildClientURL("v3", "delete_devices"),
		RequestJSON:      req,
		SensitiveContent: auth != nil,
	})
	var httpErr mautrix.HTTPError
	if !errors.As(err, &httpErr) || !httpErr.IsStatus(http.StatusUnauthorized) {
		return err
	}
	var uia mautrix.RespUserInteractive
	if json.Unmarshal(content, &uia) != nil || len(uia.Flows) == 0 {
		return err
	}
	return newUIARequiredError(&uia, auth != nil)
}

func newUIARequiredError(uia *mautrix.RespUserInteractive, retried bool) *UIARequiredError {
	out := &UIARequiredError{Session: uia.Session, Rejected: retried && uia.ErrCode != ""}
	for _, flow := range uia.Flows {
		if len(flow.Stages) == 1 && flow.Stages[0] == mautrix.AuthTypePassword {
			out.PasswordFlow = true
		}
	}
	for _, stage := range uia.Flows[0].Stages {
		if !slices.Contains(uia.Completed, string(stage)) {
			out.NextStage = stage
			break
		}
	}
	return out
}

// UIAFallbackURL returns the browser page that completes one authentication
// stage for session.
func (s *Service) UIAFallbackURL(stage mautrix.AuthType, session string) string {
	if s.client == nil || s.client.Client == nil {
		return ""
	}
	return s.client.Client.BuildURLWithQuery(mautrix.ClientURLPath{"v3", "auth", stage, "fallback", "web"}, map[string]string{"session": session})
}
