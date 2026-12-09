// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"errors"
	"fmt"
	"html"
	"net"
	"net/http"
	"net/url"
	"slices"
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
	// SupportsDeviceCode reports whether the user can approve this login from
	// another device with the OAuth 2.0 device authorization grant.
	SupportsDeviceCode bool
}

// SupportsBrowser reports whether the server supports OAuth 2.0 or SSO browser login.
func (l *LoginInfo) SupportsBrowser() bool {
	return l != nil && (l.SupportsOAuth || l.SupportsSSO)
}

func (l *LoginInfo) userIDHint() id.UserID {
	if l.PrefillUser == "" {
		return ""
	}
	return id.NewUserID(l.PrefillUser, l.ServerName)
}

func supportsDeviceCode(meta *oauth.ServerMetadata) bool {
	return meta != nil && meta.DeviceAuthorizationEndpoint != "" &&
		slices.Contains(meta.GrantTypesSupported, oauth.GrantTypeDeviceCode)
}

// crychicClientMetadata describes Crychic as a public native client; each
// login flow adds the grant types and redirects it uses. The server shows
// ClientURI on its consent page as the app's home page. The spec requires
// LogoURI to share ClientURI's host, so it uses GitHub's /raw/ path, which
// redirects to raw.githubusercontent.com.
func crychicClientMetadata() oauth.ClientMetadata {
	return oauth.ClientMetadata{
		ApplicationType:         oauth.ApplicationTypeNative,
		ClientName:              "Crychic",
		ClientURI:               "https://github.com/crychic-dev/crychic",
		LogoURI:                 "https://github.com/crychic-dev/crychic/raw/main/assets/logo/crychic.svg",
		TokenEndpointAuthMethod: oauth.AuthMethodNone,
	}
}

// newDeviceScopes requests full API access for a newly allocated device ID,
// which OAuth 2.0 clients choose themselves.
func newDeviceScopes() oauth.ScopeList {
	deviceID := id.DeviceID(random.StringCharset(10, "ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"))
	return oauth.ScopeList{oauth.ScopeClientAPI, oauth.ScopeDevice(deviceID)}
}

// finishLogin publishes the logged-in state after hicli stored a new session.
func (s *Service) finishLogin() {
	if s.onSessionState != nil {
		s.onSessionState(s.client.State())
	}
	if s.onSessionReload != nil {
		go s.onSessionReload(context.Background())
	}
}

// DiscoverAndGetFlows resolves a homeserver domain, URL, or Matrix ID (@user:server)
// and queries the server for supported login flows (OAuth 2.0, SSO, Password).
func (s *Service) DiscoverAndGetFlows(ctx context.Context, raw string) (*LoginInfo, error) {
	input := strings.TrimSpace(raw)
	if input == "" {
		return nil, ErrAuthEnterHomeserver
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
		return nil, &AuthServerError{Kind: AuthServerUnreachable, Server: serverName, Err: err}
	}

	info := &LoginInfo{
		HomeserverURL:      baseURL,
		ServerName:         serverName,
		PrefillUser:        prefillUser,
		SupportsOAuth:      resp.OAuth != nil,
		SupportsDeviceCode: supportsDeviceCode(resp.OAuth),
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
		return nil, &AuthServerError{Kind: AuthServerNoLoginMethod, Server: serverName}
	}
	return info, nil
}

// AuthCallbackCopy holds localized copy for the localhost OAuth/SSO callback page.
type AuthCallbackCopy struct {
	Lang          string
	SignedInTitle string
	FailedTitle   string
	Success       string
	Cancelled     func(reason string) string
	StateMismatch string
	MissingCode   string
	MissingToken  string
}

func defaultAuthCallbackCopy() AuthCallbackCopy {
	return AuthCallbackCopy{
		Lang:          "en",
		SignedInTitle: "Signed in",
		FailedTitle:   "Sign-in failed",
		Success:       "You can close this tab and return to Crychic.",
		Cancelled: func(reason string) string {
			return fmt.Sprintf("Sign-in cancelled: %s", reason)
		},
		StateMismatch: "Invalid login state. Please try again.",
		MissingCode:   "Missing authorization code.",
		MissingToken:  "Missing login token.",
	}
}

func resolveAuthCallbackCopy(copyFn func(acceptLang string) AuthCallbackCopy, r *http.Request) AuthCallbackCopy {
	def := defaultAuthCallbackCopy()
	if copyFn == nil {
		return def
	}
	c := copyFn(acceptLanguageTag(r))
	if c.Lang == "" {
		c.Lang = def.Lang
	}
	if c.SignedInTitle == "" {
		c.SignedInTitle = def.SignedInTitle
	}
	if c.FailedTitle == "" {
		c.FailedTitle = def.FailedTitle
	}
	if c.Success == "" {
		c.Success = def.Success
	}
	if c.Cancelled == nil {
		c.Cancelled = def.Cancelled
	}
	if c.StateMismatch == "" {
		c.StateMismatch = def.StateMismatch
	}
	if c.MissingCode == "" {
		c.MissingCode = def.MissingCode
	}
	if c.MissingToken == "" {
		c.MissingToken = def.MissingToken
	}
	return c
}

// LoginBrowser performs browser-based authentication (preferring OAuth 2.0, falling back to SSO).
func (s *Service) LoginBrowser(ctx context.Context, info *LoginInfo, copyFn func(acceptLang string) AuthCallbackCopy, openURL func(string)) error {
	if info == nil {
		return errors.New("missing homeserver info")
	}
	if info.SupportsOAuth {
		return s.loginOAuthBrowser(ctx, info, copyFn, openURL)
	}
	if info.SupportsSSO {
		return s.loginSSOBrowser(ctx, info, copyFn, openURL)
	}
	return ErrAuthBrowserUnsupported
}

func (s *Service) loginOAuthBrowser(ctx context.Context, info *LoginInfo, copyFn func(acceptLang string) AuthCallbackCopy, openURL func(string)) error {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return fmt.Errorf("start local callback server: %w", err)
	}
	defer func() { _ = ln.Close() }()

	port := ln.Addr().(*net.TCPAddr).Port
	redirectURI := fmt.Sprintf("http://127.0.0.1:%d/callback", port)
	// RFC 8252 section 7.3: a loopback redirect URI is registered without a port and the
	// server accepts any port at authorization time. Some servers reject a registered port.
	registeredRedirectURI := "http://127.0.0.1/callback"

	clientMetadata := crychicClientMetadata()
	clientMetadata.RedirectURIs = []string{registeredRedirectURI}
	clientMetadata.GrantTypes = []oauth.GrantType{oauth.GrantTypeAuthorizationCode, oauth.GrantTypeRefreshToken}
	clientMetadata.ResponseTypes = []oauth.ResponseType{oauth.ResponseTypeCode}
	clientMeta, err := s.client.API.OAuthRegisterClient(ctx, &jsoncmd.OAuthRegisterClientParams{
		HomeserverURL:  info.HomeserverURL,
		ClientMetadata: clientMetadata,
	})
	if err != nil {
		return fmt.Errorf("register client: %w", err)
	}

	authResp, err := s.client.API.OAuthGetAuthorizationURL(ctx, &jsoncmd.OAuthGetAuthorizationURLParams{
		HomeserverURL: info.HomeserverURL,
		GetAuthorizationURLParams: oauth.GetAuthorizationURLParams{
			RedirectURI:  redirectURI,
			Scopes:       newDeviceScopes(),
			UserIDHint:   info.userIDHint(),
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
		cb := resolveAuthCallbackCopy(copyFn, r)
		q := r.URL.Query()
		if errStr := q.Get("error"); errStr != "" {
			desc := q.Get("error_description")
			if desc == "" {
				desc = errStr
			}
			writeCallbackHTML(w, cb, false, cb.Cancelled(desc))
			select {
			case resCh <- callbackResult{err: errors.New(desc)}:
			default:
			}
			return
		}
		if q.Get("state") != authResp.State {
			writeCallbackHTML(w, cb, false, cb.StateMismatch)
			select {
			case resCh <- callbackResult{err: errors.New("state mismatch")}:
			default:
			}
			return
		}
		code := q.Get("code")
		if code == "" {
			writeCallbackHTML(w, cb, false, cb.MissingCode)
			select {
			case resCh <- callbackResult{err: errors.New("missing authorization code")}:
			default:
			}
			return
		}
		writeCallbackHTML(w, cb, true, cb.Success)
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
		s.finishLogin()
		return nil
	}
}

func (s *Service) loginSSOBrowser(ctx context.Context, info *LoginInfo, copyFn func(acceptLang string) AuthCallbackCopy, openURL func(string)) error {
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
		cb := resolveAuthCallbackCopy(copyFn, r)
		token := r.URL.Query().Get("loginToken")
		if token == "" {
			writeCallbackHTML(w, cb, false, cb.MissingToken)
			select {
			case resCh <- callbackResult{err: errors.New("missing login token")}:
			default:
			}
			return
		}
		writeCallbackHTML(w, cb, true, cb.Success)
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
			s.log.Error().Err(res.err).Msg("SSO browser callback error")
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
			s.log.Error().Err(err).Msg("SSO login failed")
			return fmt.Errorf("complete SSO login: %w", err)
		}
		s.log.Info().Bool("logged_in", s.client.IsLoggedIn()).Bool("verified", s.client.VerificationState.IsVerified).Msg("SSO login completed")
		s.finishLogin()
		return nil
	}
}

func acceptLanguageTag(r *http.Request) string {
	if r == nil {
		return ""
	}
	raw := strings.TrimSpace(r.Header.Get("Accept-Language"))
	if raw == "" {
		return ""
	}
	first, _, _ := strings.Cut(raw, ",")
	tag, _, _ := strings.Cut(first, ";")
	return strings.TrimSpace(tag)
}

func writeCallbackHTML(w http.ResponseWriter, cb AuthCallbackCopy, ok bool, message string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Connection", "close")
	title := cb.FailedTitle
	statusIcon := `<svg viewBox="0 0 24 24" width="26" height="26" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><circle cx="12" cy="12" r="9.5"/><line x1="12" y1="8" x2="12" y2="12.5"/><circle cx="12" cy="16" r="0.6" fill="currentColor"/></svg>`
	if ok {
		title = cb.SignedInTitle
		statusIcon = `<svg viewBox="0 0 24 24" width="26" height="26" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><polyline points="20 6 9 17 4 12"/></svg>`
	}
	htmlLang := cb.Lang
	if htmlLang == "" {
		htmlLang = "en"
	}

	backdrop := callbackBackdropHTML()
	escapedMsg := html.EscapeString(message)
	escapedTitle := html.EscapeString(title)

	_, _ = fmt.Fprintf(w, `<!DOCTYPE html>
<html lang="%s"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<title>%s - Crychic</title>
<style>
:root{
  --view-bg:#1e1e2e;
  --card-bg:#242536;
  --card-border:rgba(205,214,244,0.095);
  --surface-icon:rgba(205,214,244,0.065);
  --text:#cdd6f4;
  --subtext:#a6adc8;
  --shadow:0 8px 28px rgba(0,0,0,0.28);
  --stroke:#7f849c;
  --stroke-op:0.22;
  --fill-op:0.13;
  --c0:#89b4fa;--c1:#b4befe;--c2:#94e2d5;--c3:#cba6f7;--c4:#74c7ec;--c5:#89dceb;
}
@media (prefers-color-scheme: light){
  :root{
    --view-bg:#eff1f5;
    --card-bg:#ffffff;
    --card-border:rgba(76,79,105,0.14);
    --surface-icon:rgba(76,79,105,0.06);
    --text:#4c4f69;
    --subtext:#6c6f85;
    --shadow:0 8px 28px rgba(0,0,0,0.08);
    --stroke:#8c8fa1;
    --stroke-op:0.26;
    --fill-op:0.14;
    --c0:#1e66f5;--c1:#7287fd;--c2:#179299;--c3:#8839ef;--c4:#209fb5;--c5:#04a5e5;
  }
}
*{box-sizing:border-box;}
body{
  margin:0;min-height:100vh;padding:24px;
  display:flex;align-items:center;justify-content:center;
  background:var(--view-bg);color:var(--text);
  font-family:Cantarell,-apple-system,BlinkMacSystemFont,"Segoe UI",Inter,sans-serif;
  position:relative;overflow:hidden;
}
.backdrop{position:fixed;inset:0;pointer-events:none;overflow:hidden;}
.bg-icon{position:absolute;display:block;}
.card{
  position:relative;z-index:1;
  width:100%%;max-width:380px;
  padding:32px 28px 28px;
  border-radius:12px;
  background:var(--card-bg);
  border:1px solid var(--card-border);
  box-shadow:var(--shadow);
  text-align:center;
}
.glyph{
  width:52px;height:52px;margin:0 auto 18px;
  border-radius:999px;
  background:var(--surface-icon);
  color:var(--text);
  display:flex;align-items:center;justify-content:center;
}
h1{font-size:22px;font-weight:700;letter-spacing:-0.01em;margin:0 0 8px;color:var(--text);}
p{font-size:14px;margin:0;color:var(--subtext);line-height:1.5;}
</style></head>
<body>
<div class="backdrop" aria-hidden="true">%s</div>
<main class="card">
  <div class="glyph">%s</div>
  <h1>%s</h1>
  <p>%s</p>
</main>
</body></html>`, html.EscapeString(htmlLang), escapedTitle, backdrop, statusIcon, escapedTitle, escapedMsg)
}

func callbackBackdropHTML() string {
	templates := []string{
		`<path d="M21 11.5a8.38 8.38 0 0 1-.9 3.8 8.5 8.5 0 0 1-7.6 4.7 8.38 8.38 0 0 1-3.8-.9L3 21l1.9-5.7a8.38 8.38 0 0 1-.9-3.8 8.5 8.5 0 0 1 4.7-7.6 8.38 8.38 0 0 1 3.8-.9h.5a8.48 8.48 0 0 1 8 8v.5z" fill="var(%s)" fill-opacity="var(--fill-op)" stroke="var(--stroke)" stroke-opacity="var(--stroke-op)"/><circle cx="9" cy="12" r="0.9" fill="var(--stroke)" fill-opacity="var(--stroke-op)"/><circle cx="12" cy="12" r="0.9" fill="var(--stroke)" fill-opacity="var(--stroke-op)"/><circle cx="15" cy="12" r="0.9" fill="var(--stroke)" fill-opacity="var(--stroke-op)"/>`,
		`<polygon points="22 2 15 22 11 13 2 9 22 2" fill="var(%s)" fill-opacity="var(--fill-op)" stroke="var(--stroke)" stroke-opacity="var(--stroke-op)"/><line x1="22" y1="2" x2="11" y2="13" stroke="var(--stroke)" stroke-opacity="var(--stroke-op)"/>`,
		`<rect x="2" y="4" width="20" height="16" rx="3" fill="var(%s)" fill-opacity="var(--fill-op)" stroke="var(--stroke)" stroke-opacity="var(--stroke-op)"/><path d="m22 7-8.97 5.7a1.94 1.94 0 0 1-2.06 0L2 7" stroke="var(--stroke)" stroke-opacity="var(--stroke-op)"/>`,
		`<path d="M12 22s8-4 8-10V5l-8-3-8 3v7c0 6 8 10 8 10z" fill="var(%s)" fill-opacity="var(--fill-op)" stroke="var(--stroke)" stroke-opacity="var(--stroke-op)"/><path d="m9 12 2 2 4-4" stroke="var(--stroke)" stroke-opacity="var(--stroke-op)"/>`,
		`<circle cx="12" cy="12" r="4" fill="var(%s)" fill-opacity="var(--fill-op)" stroke="var(--stroke)" stroke-opacity="var(--stroke-op)"/><path d="M16 8v5a3 3 0 0 0 6 0v-1a10 10 0 1 0-4 8" stroke="var(--stroke)" stroke-opacity="var(--stroke-op)"/>`,
		`<rect x="7" y="7" width="10" height="10" rx="2" fill="var(%s)" fill-opacity="var(--fill-op)"/><line x1="4" y1="9" x2="20" y2="9" stroke="var(--stroke)" stroke-opacity="var(--stroke-op)"/><line x1="4" y1="15" x2="20" y2="15" stroke="var(--stroke)" stroke-opacity="var(--stroke-op)"/><line x1="10" y1="3" x2="8" y2="21" stroke="var(--stroke)" stroke-opacity="var(--stroke-op)"/><line x1="16" y1="3" x2="14" y2="21" stroke="var(--stroke)" stroke-opacity="var(--stroke-op)"/>`,
		`<path d="M6 8a6 6 0 0 1 12 0c0 7 3 9 3 9H3s3-2 3-9" fill="var(%s)" fill-opacity="var(--fill-op)" stroke="var(--stroke)" stroke-opacity="var(--stroke-op)"/><path d="M10.3 21a1.94 1.94 0 0 0 3.4 0" stroke="var(--stroke)" stroke-opacity="var(--stroke-op)"/>`,
		`<circle cx="12" cy="12" r="9.5" fill="var(%s)" fill-opacity="var(--fill-op)" stroke="var(--stroke)" stroke-opacity="var(--stroke-op)"/><ellipse cx="12" cy="12" rx="4.2" ry="9.5" stroke="var(--stroke)" stroke-opacity="var(--stroke-op)"/><line x1="2.5" y1="12" x2="21.5" y2="12" stroke="var(--stroke)" stroke-opacity="var(--stroke-op)"/>`,
	}
	slots := []struct {
		icon, accent, left, top, size, rot int
	}{
		{0, 0, 6, 10, 36, -14},
		{1, 2, 22, 7, 28, 18},
		{4, 3, 76, 8, 32, -12},
		{7, 4, 90, 14, 38, 10},
		{2, 1, 14, 27, 30, 12},
		{5, 5, 83, 29, 30, -16},
		{3, 2, 5, 48, 34, -10},
		{6, 0, 19, 53, 26, 20},
		{0, 3, 79, 50, 34, -18},
		{1, 4, 92, 44, 28, 14},
		{5, 1, 11, 72, 32, -20},
		{7, 0, 25, 82, 30, 12},
		{2, 2, 74, 78, 32, -10},
		{3, 5, 88, 70, 36, 16},
		{6, 3, 6, 89, 28, 15},
		{4, 4, 46, 90, 26, -8},
		{1, 1, 60, 6, 26, 14},
		{0, 2, 91, 89, 30, -14},
	}

	var b strings.Builder
	for _, s := range slots {
		accentVar := fmt.Sprintf("--c%d", s.accent%6)
		inner := fmt.Sprintf(templates[s.icon%len(templates)], accentVar)
		fmt.Fprintf(&b,
			`<svg class="bg-icon" viewBox="0 0 24 24" width="%d" height="%d" fill="none" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round" style="left:%d%%;top:%d%%;transform:rotate(%ddeg)">%s</svg>`,
			s.size, s.size, s.left, s.top, s.rot, inner,
		)
	}
	return b.String()
}
