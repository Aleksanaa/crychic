// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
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
	httpClient        *http.Client
	wellKnownURL      func(serverName, name string) string
	federationVersion func(ctx context.Context, serverName string) (*federation.RespServerVersion, error)
}

var defaultServerInfoEndpoints = serverInfoEndpoints{
	httpClient: http.DefaultClient,
	wellKnownURL: func(serverName, name string) string {
		return "https://" + serverName + "/.well-known/matrix/" + name
	},
	federationVersion: fetchFederationVersion,
}

func fetchFederationVersion(ctx context.Context, serverName string) (*federation.RespServerVersion, error) {
	cli := federation.NewClient("", nil, nil, exhttp.SensibleClientSettings)
	defer cli.HTTP.CloseIdleConnections()
	// The target is the user's own homeserver, which may live on a private network.
	cli.AllowIP = func(net.IP) bool { return true }
	return cli.Version(ctx, serverName)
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
		wg       sync.WaitGroup
		versions *mautrix.RespVersions
		caps     *mautrix.RespCapabilities
		media    *mautrix.RespMediaConfig
	)
	run := func(part string, fn func(context.Context) error) {
		wg.Go(func() {
			partCtx, cancel := context.WithTimeout(ctx, serverInfoPartTimeout)
			defer cancel()
			if err := fn(partCtx); err != nil {
				s.log.Debug().Err(err).Str("part", part).Msg("Failed to fetch server info")
			}
		})
	}
	run("versions", func(ctx context.Context) (err error) {
		versions, err = cli.Versions(ctx)
		return err
	})
	run("capabilities", func(ctx context.Context) (err error) {
		caps, err = cli.Capabilities(ctx)
		return err
	})
	run("media_config", func(ctx context.Context) (err error) {
		media, err = cli.GetMediaConfig(ctx)
		return err
	})
	run("auth", func(ctx context.Context) (err error) {
		info.Auth, err = fetchServerAuth(ctx, cli)
		return err
	})
	if info.ServerName != "" {
		run("well_known_client", func(ctx context.Context) (err error) {
			info.Discovery, err = fetchServerDiscovery(ctx, ep, info.ServerName)
			return err
		})
		run("well_known_support", func(ctx context.Context) (err error) {
			info.Support, err = fetchServerSupport(ctx, ep, info.ServerName)
			return err
		})
		run("federation_version", func(ctx context.Context) error {
			resp, err := ep.federationVersion(ctx, info.ServerName)
			if err != nil {
				return err
			}
			if resp.Server.Name != "" {
				info.Software = &ServerSoftware{Name: resp.Server.Name, Version: resp.Server.Version}
			}
			return nil
		})
	}
	wg.Wait()
	if versions != nil {
		info.Versions = serverVersionsFrom(versions)
	}
	if caps != nil {
		info.Capabilities = serverCapabilityInfoFrom(caps, media, versions)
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
func fetchServerAuth(ctx context.Context, cli *mautrix.Client) (*ServerAuth, error) {
	var (
		wg       sync.WaitGroup
		flows    *mautrix.RespLoginFlows
		flowsErr error
		oauthURL string
		oauthOK  bool
	)
	wg.Go(func() { flows, flowsErr = cli.GetLoginFlows(ctx) })
	wg.Go(func() {
		meta, err := cli.OAuthGetServerMetadata(ctx)
		if err == nil && meta != nil {
			oauthOK = true
			oauthURL = meta.AccountManagementURI
		}
	})
	wg.Wait()
	if flowsErr != nil && !oauthOK {
		return nil, flowsErr
	}
	out := &ServerAuth{OAuth: oauthOK, AccountManagementURL: oauthURL}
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

// getWellKnown decodes a .well-known/matrix document into dst. It reports
// false without error when the server has none.
func getWellKnown(ctx context.Context, ep serverInfoEndpoints, serverName, name string, dst any) (bool, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, ep.wellKnownURL(serverName, name), nil)
	if err != nil {
		return false, err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := ep.httpClient.Do(req)
	if err != nil {
		return false, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return false, nil
	}
	if resp.StatusCode != http.StatusOK {
		return false, fmt.Errorf("unexpected status %d", resp.StatusCode)
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, mautrix.WellKnownMaxSize)).Decode(dst); err != nil {
		return false, err
	}
	return true, nil
}

func fetchServerDiscovery(ctx context.Context, ep serverInfoEndpoints, serverName string) (*ServerDiscovery, error) {
	var wk mautrix.ClientWellKnown
	if _, err := getWellKnown(ctx, ep, serverName, "client", &wk); err != nil {
		return nil, err
	}
	return &ServerDiscovery{IdentityServer: strings.TrimRight(wk.IdentityServer.BaseURL, "/")}, nil
}

type wellKnownSupport struct {
	Contacts []struct {
		MatrixID id.UserID `json:"matrix_id"`
		Email    string    `json:"email_address"`
		Role     string    `json:"role"`
	} `json:"contacts"`
	SupportPage string `json:"support_page"`
}

func fetchServerSupport(ctx context.Context, ep serverInfoEndpoints, serverName string) (*ServerSupport, error) {
	var wk wellKnownSupport
	if _, err := getWellKnown(ctx, ep, serverName, "support", &wk); err != nil {
		return nil, err
	}
	out := &ServerSupport{SupportPage: strings.TrimSpace(wk.SupportPage)}
	for _, c := range wk.Contacts {
		// The spec requires at least one way to reach each contact.
		if c.MatrixID == "" && c.Email == "" {
			continue
		}
		out.Contacts = append(out.Contacts, ServerContact{MatrixID: c.MatrixID, Email: c.Email, Role: c.Role})
	}
	return out, nil
}
