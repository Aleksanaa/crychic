// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"go.mau.fi/util/random"
	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/id"
	"maunium.net/go/mautrix/oauth"

	"go.mau.fi/gomuks/pkg/hicli/jsoncmd"
)

// LoginInfo describes the resolved homeserver and its supported authentication methods.
type LoginInfo struct {
	HomeserverURL    string
	ServerName       string
	PrefillUser      string
	SupportsOAuth    bool
	SupportsSSO      bool
	SupportsPassword bool
}

// SupportsBrowser reports whether the server supports OAuth 2.0 or SSO browser login.
func (l *LoginInfo) SupportsBrowser() bool {
	return l != nil && (l.SupportsOAuth || l.SupportsSSO)
}

// DiscoverAndGetFlows resolves a homeserver domain, URL, or Matrix ID (@user:server)
// and queries the server for supported login flows (OAuth 2.0, SSO, Password).
func (s *Service) DiscoverAndGetFlows(ctx context.Context, raw string) (*LoginInfo, error) {
	input := strings.TrimSpace(raw)
	if input == "" {
		return nil, errors.New("enter a homeserver address")
	}

	var prefillUser string
	serverName := input

	// Support full Matrix IDs like @alice:matrix.org or alice:matrix.org
	if !strings.HasPrefix(input, "http://") && !strings.HasPrefix(input, "https://") {
		if strings.HasPrefix(input, "@") {
			local, domain, err := id.UserID(input).Parse()
			if err == nil && domain != "" {
				prefillUser = local
				serverName = domain
			}
		} else if idx := strings.Index(input, ":"); idx > 0 && !strings.Contains(input[idx+1:], "/") {
			// Distinguish user:server from host:port
			rhs := input[idx+1:]
			if strings.Contains(rhs, ".") {
				prefillUser = input[:idx]
				serverName = rhs
			}
		}
	}

	baseURL := serverName
	if !strings.HasPrefix(baseURL, "http://") && !strings.HasPrefix(baseURL, "https://") {
		if wk, err := mautrix.DiscoverClientAPI(ctx, serverName); err == nil && wk != nil && wk.Homeserver.BaseURL != "" {
			baseURL = strings.TrimRight(wk.Homeserver.BaseURL, "/")
		} else {
			baseURL = "https://" + strings.TrimRight(serverName, "/")
		}
	} else {
		baseURL = strings.TrimRight(baseURL, "/")
		if u, err := url.Parse(baseURL); err == nil && u.Host != "" {
			serverName = u.Host
		}
	}

	resp, err := s.client.API.GetLoginFlows(ctx, &jsoncmd.GetLoginFlowsParams{
		HomeserverURL: baseURL,
	})
	if err != nil {
		return nil, fmt.Errorf("could not reach %s: %w", serverName, err)
	}

	info := &LoginInfo{
		HomeserverURL: baseURL,
		ServerName:    serverName,
		PrefillUser:   prefillUser,
		SupportsOAuth: resp.OAuth != nil,
	}
	if resp.RespLoginFlows != nil {
		for _, f := range resp.Flows {
			switch f.Type {
			case mautrix.AuthTypeOAuth:
				info.SupportsOAuth = true
			case mautrix.AuthTypeSSO:
				info.SupportsSSO = true
			case mautrix.AuthTypePassword:
				info.SupportsPassword = true
			}
		}
	}
	if !info.SupportsOAuth && !info.SupportsSSO && !info.SupportsPassword {
		return nil, fmt.Errorf("%s does not advertise any supported login method", serverName)
	}
	return info, nil
}

// LoginBrowser performs browser-based authentication (preferring OAuth 2.0, falling back to SSO).
func (s *Service) LoginBrowser(ctx context.Context, info *LoginInfo, openURL func(string)) error {
	if info == nil {
		return errors.New("missing homeserver info")
	}
	if info.SupportsOAuth {
		return s.loginOAuthBrowser(ctx, info, openURL)
	}
	if info.SupportsSSO {
		return s.loginSSOBrowser(ctx, info, openURL)
	}
	return errors.New("homeserver does not support browser login")
}

func (s *Service) loginOAuthBrowser(ctx context.Context, info *LoginInfo, openURL func(string)) error {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return fmt.Errorf("start local callback server: %w", err)
	}
	defer func() { _ = ln.Close() }()

	port := ln.Addr().(*net.TCPAddr).Port
	redirectURI := fmt.Sprintf("http://127.0.0.1:%d/callback", port)

	clientMeta, err := s.client.API.OAuthRegisterClient(ctx, &jsoncmd.OAuthRegisterClientParams{
		HomeserverURL: info.HomeserverURL,
		ClientMetadata: oauth.ClientMetadata{
			ApplicationType:         oauth.ApplicationTypeNative,
			ClientName:              "Crychic",
			ClientURI:               "https://matrix.org/",
			RedirectURIs:            []string{redirectURI},
			GrantTypes:              []oauth.GrantType{oauth.GrantTypeAuthorizationCode, oauth.GrantTypeRefreshToken},
			ResponseTypes:           []oauth.ResponseType{oauth.ResponseTypeCode},
			TokenEndpointAuthMethod: oauth.AuthMethodNone,
		},
	})
	if err != nil {
		return fmt.Errorf("register client: %w", err)
	}

	deviceID := id.DeviceID(random.StringCharset(10, "ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"))
	var userHint id.UserID
	if info.PrefillUser != "" {
		userHint = id.NewUserID(info.PrefillUser, info.ServerName)
	}

	authResp, err := s.client.API.OAuthGetAuthorizationURL(ctx, &jsoncmd.OAuthGetAuthorizationURLParams{
		HomeserverURL: info.HomeserverURL,
		GetAuthorizationURLParams: oauth.GetAuthorizationURLParams{
			RedirectURI:  redirectURI,
			Scopes:       oauth.ScopeList{oauth.ScopeClientAPI, oauth.ScopeDevice(deviceID)},
			UserIDHint:   userHint,
			ClientID:     clientMeta.ClientID,
			ResponseMode: oauth.ResponseModeQuery,
		},
	})
	if err != nil {
		return fmt.Errorf("get authorization URL: %w", err)
	}

	type callbackResult struct {
		code string
		err  error
	}
	resCh := make(chan callbackResult, 1)

	mux := http.NewServeMux()
	mux.HandleFunc("/callback", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if errStr := q.Get("error"); errStr != "" {
			desc := q.Get("error_description")
			if desc == "" {
				desc = errStr
			}
			writeCallbackHTML(w, false, "Authentication cancelled: "+desc)
			select {
			case resCh <- callbackResult{err: errors.New(desc)}:
			default:
			}
			return
		}
		if q.Get("state") != authResp.State {
			writeCallbackHTML(w, false, "State mismatch. Please try again.")
			select {
			case resCh <- callbackResult{err: errors.New("state mismatch")}:
			default:
			}
			return
		}
		code := q.Get("code")
		if code == "" {
			writeCallbackHTML(w, false, "Missing authorization code.")
			select {
			case resCh <- callbackResult{err: errors.New("missing authorization code")}:
			default:
			}
			return
		}
		writeCallbackHTML(w, true, "You are signed in to Crychic. You can close this tab.")
		select {
		case resCh <- callbackResult{code: code}:
		default:
		}
	})

	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = srv.Serve(ln) }()
	defer func() { _ = srv.Close() }()

	s.log.Info().Str("server", info.ServerName).Msg("Opening browser for OAuth login")
	openURL(authResp.URL)

	select {
	case <-ctx.Done():
		return ctx.Err()
	case res := <-resCh:
		if res.err != nil {
			s.log.Error().Err(res.err).Msg("OAuth browser callback error")
			return res.err
		}
		s.log.Info().Msg("OAuth callback received, exchanging authorization code")
		// Give the browser a moment to finish reading the HTML response, then close listener.
		go func() {
			time.Sleep(150 * time.Millisecond)
			_ = srv.Close()
		}()

		exCtx, exCancel := context.WithTimeout(s.log.WithContext(ctx), 30*time.Second)
		defer exCancel()
		if err := s.client.API.OAuthExchangeToken(exCtx, &jsoncmd.OAuthExchangeTokenParams{
			HomeserverURL: info.HomeserverURL,
			ExchangeTokenParams: oauth.ExchangeTokenParams{
				CodeVerifier:     authResp.CodeVerifier,
				RedirectURI:      redirectURI,
				Code:             res.code,
				ClientID:         clientMeta.ClientID,
				StoreCredentials: true,
			},
		}); err != nil {
			s.log.Error().Err(err).Msg("OAuth token exchange failed")
			return fmt.Errorf("exchange token: %w", err)
		}
		s.log.Info().Bool("logged_in", s.client.IsLoggedIn()).Bool("verified", s.client.VerificationState.IsVerified).Msg("OAuth login completed")
		s.handleEvent(s.client.State())
		go s.loadInitialFromDB(context.Background())
		return nil
	}
}

func (s *Service) loginSSOBrowser(ctx context.Context, info *LoginInfo, openURL func(string)) error {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return fmt.Errorf("start local callback server: %w", err)
	}
	defer func() { _ = ln.Close() }()

	port := ln.Addr().(*net.TCPAddr).Port
	redirectURI := fmt.Sprintf("http://127.0.0.1:%d/callback", port)
	ssoURL := fmt.Sprintf("%s/_matrix/client/v3/login/sso/redirect?redirectUrl=%s",
		strings.TrimRight(info.HomeserverURL, "/"),
		url.QueryEscape(redirectURI),
	)

	type callbackResult struct {
		token string
		err   error
	}
	resCh := make(chan callbackResult, 1)

	mux := http.NewServeMux()
	mux.HandleFunc("/callback", func(w http.ResponseWriter, r *http.Request) {
		token := r.URL.Query().Get("loginToken")
		if token == "" {
			writeCallbackHTML(w, false, "Missing login token.")
			select {
			case resCh <- callbackResult{err: errors.New("missing login token")}:
			default:
			}
			return
		}
		writeCallbackHTML(w, true, "You are signed in to Crychic. You can close this tab.")
		select {
		case resCh <- callbackResult{token: token}:
		default:
		}
	})

	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = srv.Serve(ln) }()
	defer func() { _ = srv.Close() }()

	s.log.Info().Str("server", info.ServerName).Msg("Opening browser for SSO login")
	openURL(ssoURL)

	select {
	case <-ctx.Done():
		return ctx.Err()
	case res := <-resCh:
		if res.err != nil {
			return res.err
		}
		go func() {
			time.Sleep(150 * time.Millisecond)
			_ = srv.Close()
		}()
		exCtx, exCancel := context.WithTimeout(s.log.WithContext(ctx), 30*time.Second)
		defer exCancel()
		if err := s.client.API.LoginCustom(exCtx, &jsoncmd.LoginCustomParams{
			HomeserverURL: info.HomeserverURL,
			Request: &mautrix.ReqLogin{
				Type:  mautrix.AuthTypeToken,
				Token: res.token,
			},
		}); err != nil {
			return fmt.Errorf("complete SSO login: %w", err)
		}
		s.handleEvent(s.client.State())
		go s.loadInitialFromDB(context.Background())
		return nil
	}
}

func writeCallbackHTML(w http.ResponseWriter, ok bool, message string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Connection", "close")
	title := "Sign In Failed"
	accent := "#f38ba8"
	if ok {
		title = "Signed In"
		accent = "#a6e3a1"
	}
	_, _ = fmt.Fprintf(w, `<!DOCTYPE html>
<html lang="en"><head><meta charset="utf-8"><title>%s - Crychic</title>
<style>
body{margin:0;min-height:100vh;display:flex;align-items:center;justify-content:center;
background:#1e1e2e;color:#cdd6f4;font-family:-apple-system,BlinkMacSystemFont,Cantarell,Inter,sans-serif;}
.box{text-align:center;max-width:360px;padding:24px;}
h1{font-size:20px;margin:0 0 8px;color:%s;}
p{font-size:14px;margin:0;color:#a6adc8;line-height:1.5;}
</style></head>
<body><div class="box"><h1>%s</h1><p>%s</p></div></body></html>`, title, accent, title, message)
}
