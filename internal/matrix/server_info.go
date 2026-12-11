// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"go.mau.fi/util/exhttp"
	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/federation"
	"maunium.net/go/mautrix/id"
)

const serverInfoPartTimeout = 10 * time.Second

// ServerInfo describes the account's homeserver. A nil part means the server
// did not answer that query, which the UI shows as unknown rather than absent.
type ServerInfo struct {
	ServerName    string
	HomeserverURL string
	Discovery     *ServerDiscovery
	Software      *ServerSoftware
	Versions      *ServerVersions
	Capabilities  *ServerCapabilityInfo
	Auth          *ServerAuth
	Support       *ServerSupport
	// Endpoints lists every response the parts above came from, in a fixed order.
	Endpoints []ServerEndpoint
}

// ServerEndpoint is one response behind ServerInfo, kept as the server sent it.
type ServerEndpoint struct {
	Path string
	// Status is the HTTP status, or 0 when the request got no response.
	Status int
	// Body is the response body, indented when it is JSON.
	Body string
	Err  string
}

func newServerEndpoint(rawURL string) *ServerEndpoint {
	e := &ServerEndpoint{Path: rawURL}
	if u, err := url.Parse(rawURL); err == nil {
		e.Path = u.Path
	}
	return e
}

func (e *ServerEndpoint) record(resp *http.Response, body []byte, err error) {
	if resp != nil {
		e.Status = resp.StatusCode
	}
	var httpErr mautrix.HTTPError
	if len(body) == 0 && errors.As(err, &httpErr) {
		body = []byte(httpErr.ResponseBody)
	}
	body = bytes.TrimSpace(body)
	var buf bytes.Buffer
	if json.Indent(&buf, body, "", "  ") == nil {
		e.Body = buf.String()
	} else {
		e.Body = string(body)
	}
	if err != nil {
		e.Err = err.Error()
	}
}

// ServerDiscovery is the server name's .well-known/matrix/client document.
type ServerDiscovery struct {
	IdentityServer string
}

// ServerSoftware is the implementation reported by the federation API.
type ServerSoftware struct {
	Name    string
	Version string
}

// ServerVersions lists the spec versions, newest first, and the enabled
// unstable features, sorted by name.
type ServerVersions struct {
	Spec             []string
	UnstableFeatures []string
}

type ServerRoomVersion struct {
	Version string
	Stable  bool
}

// ServerCapabilityInfo is what /capabilities and the media config allow this account.
type ServerCapabilityInfo struct {
	DefaultRoomVersion string
	// RoomVersions is sorted with numbered versions first, in numeric order.
	RoomVersions    []ServerRoomVersion
	ChangePassword  bool
	SetDisplayName  bool
	SetAvatar       bool
	ThreePIDChanges bool
	// UploadSizeLimit is in bytes, or 0 when unknown.
	UploadSizeLimit int64
}

type ServerAuth struct {
	OAuth    bool
	SSO      bool
	Password bool
	// AccountManagementURL is the OAuth 2.0 server's account page, if any.
	AccountManagementURL string
}

// ServerSupport is the server name's .well-known/matrix/support document.
type ServerSupport struct {
	Contacts    []ServerContact
	SupportPage string
}

type ServerContact struct {
	MatrixID id.UserID
	Email    string
	// Role is m.role.admin, m.role.security, or a custom namespaced role.
	Role string
}

const (
	ServerContactRoleAdmin    = "m.role.admin"
	ServerContactRoleSecurity = "m.role.security"
)

// serverInfoEndpoints reaches the endpoints addressed by server name rather
// than homeserver URL, so tests can point them at a local server.
type serverInfoEndpoints struct {
	httpClient    *http.Client
	wellKnownURL  func(serverName, name string) string
	federationGet func(ctx context.Context, serverName string, path mautrix.PrefixableURLPath, dst any) ([]byte, *http.Response, error)
}

var defaultServerInfoEndpoints = serverInfoEndpoints{
	httpClient: http.DefaultClient,
	wellKnownURL: func(serverName, name string) string {
		return "https://" + serverName + "/.well-known/matrix/" + name
	},
	federationGet: federationGet,
}

func federationGet(ctx context.Context, serverName string, path mautrix.PrefixableURLPath, dst any) ([]byte, *http.Response, error) {
	cli := federation.NewClient("", nil, nil, exhttp.SensibleClientSettings)
	defer cli.HTTP.CloseIdleConnections()
	// The target is the user's own homeserver, which may live on a private network.
	cli.AllowIP = func(net.IP) bool { return true }
	return cli.MakeFullRequest(ctx, federation.RequestParams{ServerName: serverName, Method: http.MethodGet, Path: path, ResponseJSON: dst})
}

// pendingEndpoint is a reserved ServerEndpoint slot and the URL that fills it.
type pendingEndpoint struct {
	*ServerEndpoint
	url string
}

func getClientJSON(ctx context.Context, cli *mautrix.Client, p pendingEndpoint, dst any) error {
	body, resp, err := cli.MakeFullRequestWithResp(ctx, mautrix.FullRequest{Method: http.MethodGet, URL: p.url, ResponseJSON: dst})
	p.record(resp, body, err)
	return err
}

// FetchServerInfo queries the account's homeserver. Each part is fetched
// independently, so a failing endpoint only leaves its own part unknown.
func (s *Service) FetchServerInfo(ctx context.Context) (ServerInfo, error) {
	return s.fetchServerInfo(ctx, defaultServerInfoEndpoints)
}

func (s *Service) fetchServerInfo(ctx context.Context, ep serverInfoEndpoints) (ServerInfo, error) {
	if s.client == nil || s.client.Client == nil || s.client.Client.HomeserverURL == nil {
		return ServerInfo{}, ErrClientUnavailable
	}
	cli := s.client.Client
	info := ServerInfo{
		ServerName:    cli.UserID.Homeserver(),
		HomeserverURL: strings.TrimRight(cli.HomeserverURL.String(), "/"),
	}
	var (
		wg         sync.WaitGroup
		endpoints  []*ServerEndpoint
		versions   *mautrix.RespVersions
		caps       *mautrix.RespCapabilities
		media      *mautrix.RespMediaConfig
		fedVersion *federation.RespServerVersion
		wkClient   mautrix.ClientWellKnown
		wkSupport  wellKnownSupport
	)
	// endpoint reserves the next slot in call order, so the list stays stable
	// although the requests finish in any order.
	endpoint := func(rawURL string) pendingEndpoint {
		p := pendingEndpoint{ServerEndpoint: newServerEndpoint(rawURL), url: rawURL}
		endpoints = append(endpoints, p.ServerEndpoint)
		return p
	}
	run := func(part string, fn func(context.Context) error) {
		wg.Go(func() {
			partCtx, cancel := context.WithTimeout(ctx, serverInfoPartTimeout)
			defer cancel()
			if err := fn(partCtx); err != nil {
				s.log.Debug().Err(err).Str("part", part).Msg("Failed to fetch server info")
			}
		})
	}
	clientPart := func(part string, dst any, path ...any) {
		p := endpoint(cli.BuildClientURL(path...))
		run(part, func(ctx context.Context) error { return getClientJSON(ctx, cli, p, dst) })
	}
	clientPart("versions", &versions, "versions")
	clientPart("capabilities", &caps, "v3", "capabilities")
	clientPart("media_config", &media, "v1", "media", "config")
	login, oauth := endpoint(cli.BuildClientURL("v3", "login")), endpoint(cli.BuildClientURL("v1", "auth_metadata"))
	run("auth", func(ctx context.Context) (err error) {
		info.Auth, err = fetchServerAuth(ctx, cli, login, oauth)
		return err
	})
	if info.ServerName != "" {
		wellKnownPart := func(part, name string, dst any, parsed func()) {
			p := endpoint(ep.wellKnownURL(info.ServerName, name))
			run(part, func(ctx context.Context) error {
				err := getWellKnown(ctx, ep, p, dst)
				if err == nil && parsed != nil {
					parsed()
				}
				return err
			})
		}
		wellKnownPart("well_known_client", "client", &wkClient, func() {
			info.Discovery = &ServerDiscovery{IdentityServer: strings.TrimRight(wkClient.IdentityServer.BaseURL, "/")}
		})
		wellKnownPart("well_known_support", "support", &wkSupport, func() {
			info.Support = serverSupportFrom(&wkSupport)
		})
		wellKnownPart("well_known_server", "server", nil, nil)
		federationPart := func(part string, path mautrix.PrefixableURLPath, dst any) {
			p := endpoint(mautrix.BuildURL(&url.URL{}, path.FullPath()...).String())
			run(part, func(ctx context.Context) error {
				body, resp, err := ep.federationGet(ctx, info.ServerName, path, dst)
				p.record(resp, body, err)
				return err
			})
		}
		federationPart("federation_version", federation.URLPath{"v1", "version"}, &fedVersion)
		federationPart("server_keys", federation.KeyURLPath{"v2", "server"}, nil)
	}
	wg.Wait()
	if versions != nil {
		// Keep the client's view current, as mautrix's Versions call does.
		cli.SpecVersions = versions
		info.Versions = serverVersionsFrom(versions)
	}
	if caps != nil {
		info.Capabilities = serverCapabilityInfoFrom(caps, media, versions)
	}
	if fedVersion != nil && fedVersion.Server.Name != "" {
		info.Software = &ServerSoftware{Name: fedVersion.Server.Name, Version: fedVersion.Server.Version}
	}
	info.Endpoints = make([]ServerEndpoint, len(endpoints))
	for i, e := range endpoints {
		info.Endpoints[i] = *e
	}
	return info, nil
}

func serverVersionsFrom(resp *mautrix.RespVersions) *ServerVersions {
	spec := slices.Clone(resp.Versions)
	slices.SortFunc(spec, func(a, b mautrix.SpecVersion) int {
		switch {
		case a.GreaterThan(b):
			return -1
		case b.GreaterThan(a):
			return 1
		}
		return 0
	})
	out := &ServerVersions{Spec: make([]string, 0, len(spec))}
	for _, v := range spec {
		out.Spec = append(out.Spec, v.String())
	}
	for feature, enabled := range resp.UnstableFeatures {
		if enabled {
			out.UnstableFeatures = append(out.UnstableFeatures, feature)
		}
	}
	slices.Sort(out.UnstableFeatures)
	return out
}

func serverCapabilityInfoFrom(caps *mautrix.RespCapabilities, media *mautrix.RespMediaConfig, versions *mautrix.RespVersions) *ServerCapabilityInfo {
	parsed := parseServerCapabilities(caps, media, versions)
	var c mautrix.Capabilities
	if caps != nil && caps.Capabilities != nil {
		c = *caps.Capabilities
	}
	out := &ServerCapabilityInfo{
		ChangePassword:  c.ChangePassword.IsEnabled(),
		SetDisplayName:  parsed.CanSetDisplayName,
		SetAvatar:       parsed.CanSetAvatar,
		ThreePIDChanges: c.ThreePIDChanges.IsEnabled(),
		UploadSizeLimit: parsed.UploadSizeLimit,
	}
	if rv := c.RoomVersions; rv != nil {
		out.DefaultRoomVersion = rv.Default
		for v, stability := range rv.Available {
			out.RoomVersions = append(out.RoomVersions, ServerRoomVersion{Version: v, Stable: stability == mautrix.CapRoomVersionStable})
		}
		slices.SortFunc(out.RoomVersions, func(a, b ServerRoomVersion) int {
			return compareRoomVersions(a.Version, b.Version)
		})
	}
	return out
}

// compareRoomVersions orders numbered versions numerically before the
// namespaced experimental ones, which sort by name.
func compareRoomVersions(a, b string) int {
	an, aNum := roomVersionNumber(a)
	bn, bNum := roomVersionNumber(b)
	switch {
	case aNum && bNum:
		return cmp.Compare(an, bn)
	case aNum:
		return -1
	case bNum:
		return 1
	}
	return strings.Compare(a, b)
}

func roomVersionNumber(v string) (int, bool) {
	var n int
	if _, err := fmt.Sscanf(v, "%d", &n); err != nil || fmt.Sprint(n) != v {
		return 0, false
	}
	return n, true
}

// fetchServerAuth reports the login methods. The OAuth 2.0 metadata endpoint
// answering at all means the server delegates authentication to it.
func fetchServerAuth(ctx context.Context, cli *mautrix.Client, login, oauth pendingEndpoint) (*ServerAuth, error) {
	var (
		wg       sync.WaitGroup
		flows    *mautrix.RespLoginFlows
		flowsErr error
		meta     struct {
			AccountManagementURI string `json:"account_management_uri"`
		}
		oauthErr error
	)
	wg.Go(func() { flowsErr = getClientJSON(ctx, cli, login, &flows) })
	wg.Go(func() { oauthErr = getClientJSON(ctx, cli, oauth, &meta) })
	wg.Wait()
	oauthOK := oauthErr == nil
	if flowsErr != nil && !oauthOK {
		return nil, flowsErr
	}
	out := &ServerAuth{OAuth: oauthOK}
	if oauthOK {
		out.AccountManagementURL = meta.AccountManagementURI
	}
	if flows != nil {
		for _, f := range flows.Flows {
			switch f.Type {
			case mautrix.AuthTypeOAuth:
				out.OAuth = true
			case mautrix.AuthTypeSSO:
				out.SSO = true
			case mautrix.AuthTypePassword:
				out.Password = true
			}
		}
	}
	return out, nil
}

// getWellKnown decodes a .well-known/matrix document into dst, or only
// records it when dst is nil. A server without one answers 404, which leaves
// dst untouched without error.
func getWellKnown(ctx context.Context, ep serverInfoEndpoints, p pendingEndpoint, dst any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.url, nil)
	if err != nil {
		p.record(nil, nil, err)
		return err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := ep.httpClient.Do(req)
	if err != nil {
		p.record(nil, nil, err)
		return err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, mautrix.WellKnownMaxSize))
	switch {
	case err != nil:
	case resp.StatusCode == http.StatusNotFound:
	case resp.StatusCode != http.StatusOK:
		err = fmt.Errorf("unexpected status %d", resp.StatusCode)
	case dst != nil:
		err = json.Unmarshal(body, dst)
	}
	p.record(resp, body, err)
	return err
}

type wellKnownSupport struct {
	Contacts []struct {
		MatrixID id.UserID `json:"matrix_id"`
		Email    string    `json:"email_address"`
		Role     string    `json:"role"`
	} `json:"contacts"`
	SupportPage string `json:"support_page"`
}

func serverSupportFrom(wk *wellKnownSupport) *ServerSupport {
	out := &ServerSupport{SupportPage: strings.TrimSpace(wk.SupportPage)}
	for _, c := range wk.Contacts {
		// The spec requires at least one way to reach each contact.
		if c.MatrixID == "" && c.Email == "" {
			continue
		}
		out.Contacts = append(out.Contacts, ServerContact{MatrixID: c.MatrixID, Email: c.Email, Role: c.Role})
	}
	return out
}
