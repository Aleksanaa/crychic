// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/matrix"
)

// serverInfoView holds the server page state. The expanded flags outlive a
// refresh, so reloading never collapses a list the user opened.
type serverInfoView struct {
	// serverName is the server shown, or "" for the account's own.
	serverName       string
	info             *core.Signal[*matrix.ServerInfo]
	loading          *core.Signal[bool]
	err              *core.Signal[string]
	specExpanded     *core.Signal[bool]
	featuresExpanded *core.Signal[bool]
}

func newServerInfoView(cx *core.Scope) *serverInfoView {
	return &serverInfoView{
		info:             core.NewSignal[*matrix.ServerInfo](cx, nil),
		loading:          core.NewSignal(cx, false),
		err:              core.NewSignal(cx, ""),
		specExpanded:     core.NewSignal(cx, false),
		featuresExpanded: core.NewSignal(cx, false),
	}
}

// reset points the view at another server and forgets the previous one.
func (v *serverInfoView) reset(serverName string) {
	v.serverName = serverName
	v.info.Set(nil)
	v.err.Set("")
	v.loading.Set(false)
	v.specExpanded.Set(false)
	v.featuresExpanded.Set(false)
}

func (a *App) fetchServerInfo(ctx context.Context, serverName string) (matrix.ServerInfo, error) {
	if a.fetchServerInfoFn != nil {
		return a.fetchServerInfoFn(ctx, serverName)
	}
	if a.matrix == nil {
		return matrix.ServerInfo{}, matrix.ErrClientUnavailable
	}
	if serverName == "" {
		return a.matrix.FetchServerInfo(ctx)
	}
	return a.matrix.FetchRemoteServerInfo(ctx, serverName)
}

// refreshServerInfo reloads the page in the background and keeps the
// previous details on screen until the new ones arrive.
func (a *App) refreshServerInfo(cx *core.Scope, v *serverInfoView) {
	if v.loading.GetUntracked() {
		return
	}
	v.loading.Set(true)
	serverName := v.serverName
	go func() {
		info, err := a.fetchServerInfo(context.Background(), serverName)
		cx.Post(func() {
			if v.serverName != serverName {
				return
			}
			v.loading.Set(false)
			if err != nil {
				v.err.Set(formatMatrixError(locales.For(cx), err))
				return
			}
			v.err.Set("")
			v.info.Set(&info)
		})
	}()
}

func (a *App) serverInfoPage(cx *core.Scope, v *serverInfoView) core.Node {
	return core.View{
		Style: core.Style{Padding: core.Edges{Left: 20, Top: 4, Right: 20, Bottom: 20}},
		Children: []core.Node{
			core.Dynamic(func(cx *core.Scope) core.Node {
				info := v.info.Get()
				if info == nil {
					if errStr := v.err.Get(); errStr != "" {
						return core.Text{
							Content: errStr,
							StyleFunc: func() core.Style {
								return core.Style{FontSize: 13, Color: a.palette().Red}
							},
						}
					}
					return core.View{
						Style: core.Style{Padding: core.All(32), AlignItems: core.AlignCenter},
						Children: []core.Node{
							nsui.Spinner{Size: 22, LineWidth: 2.5, Tint: func() core.Color { return a.palette().Blue }},
						},
					}
				}
				return core.View{
					Style: core.Style{Gap: 18},
					Children: []core.Node{
						a.serverOverviewGroup(cx, info),
						core.Dynamic(func(cx *core.Scope) core.Node { return a.serverProtocolGroup(cx, info.Versions, v) }),
						a.serverCapabilitiesGroup(cx, info),
						a.serverAuthGroup(cx, info.Auth),
						a.serverSupportGroup(cx, info.Support),
						a.serverEndpointsGroup(cx, info.Endpoints),
					},
				}
			}),
		},
	}
}

func (a *App) serverOverviewGroup(cx *core.Scope, info *matrix.ServerInfo) core.Node {
	serverName, homeserver := info.ServerName, info.HomeserverURL
	software := func() string {
		if info.Software == nil {
			return locales.SettingsServerUnknown(cx)
		}
		return strings.TrimSpace(info.Software.Name + " " + info.Software.Version)
	}
	federationHost := func() string {
		if info.FederationHost == "" {
			return locales.SettingsServerUnknown(cx)
		}
		return info.FederationHost
	}
	identityServer := func() string {
		switch {
		case info.Discovery == nil:
			return locales.SettingsServerUnknown(cx)
		case info.Discovery.IdentityServer == "":
			return locales.SettingsServerNone(cx)
		}
		return info.Discovery.IdentityServer
	}
	rows := []core.Node{
		a.adwMonoActionRowFunc(cx,
			func() string { return locales.SettingsServerName(cx) },
			func() string { return serverName },
			a.adwIconButtonFunc(cx, lucide.Copy, func() string { return locales.SettingsServerCopyName(cx) }, nil, func() {
				cx.SetClipboard(serverName)
				a.showToast(locales.SettingsServerCopiedName(cx))
			}),
			nil,
		),
		a.adwMonoActionRowFunc(cx,
			func() string { return locales.SettingsHomeserver(cx) },
			func() string { return homeserver },
			a.adwIconButtonFunc(cx, lucide.Copy, func() string { return locales.SettingsCopyHomeserver(cx) }, nil, func() {
				cx.SetClipboard(homeserver)
				a.showToast(locales.SettingsCopiedHomeserver(cx))
			}),
			nil,
		),
	}
	if !info.Remote {
		rows = append(rows, a.adwActionRowFunc(cx, func() string { return locales.SettingsServerConnection(cx) }, func() string {
			_ = a.rev.Get()
			switch a.matrix.HomeserverConnectionStatus(homeserver) {
			case matrix.HomeserverPlainHTTP:
				return locales.SettingsServerConnectionPlain(cx)
			case matrix.HomeserverTLSUnconfirmed:
				return locales.SettingsServerCertificatePending(cx)
			case matrix.HomeserverTLSVerified:
				return locales.SettingsServerConnectionEncrypted(cx)
			case matrix.HomeserverTLSCertificateError:
				return locales.SettingsServerCertificateError(cx)
			default:
				return locales.SettingsServerUnknown(cx)
			}
		}, nil, nil))
	}
	rows = append(rows,
		a.adwMonoActionRowFunc(cx, func() string { return locales.SettingsServerFederationHost(cx) }, federationHost, nil, nil),
		a.adwMonoActionRowFunc(cx, func() string { return locales.SettingsServerSoftware(cx) }, software, nil, nil),
		a.adwMonoActionRowFunc(cx, func() string { return locales.SettingsServerIdentityServer(cx) }, identityServer, nil, nil),
	)
	return a.adwPreferencesGroupFunc(cx, func() string { return locales.SettingsServerGroupOverview(cx) }, nil, rows...)
}

func (a *App) serverProtocolGroup(cx *core.Scope, versions *matrix.ServerVersions, v *serverInfoView) core.Node {
	var spec, features []string
	if versions != nil {
		spec, features = versions.Spec, versions.UnstableFeatures
	}
	specSummary := func() string {
		if versions == nil {
			return locales.SettingsServerUnknown(cx)
		}
		if len(spec) == 0 {
			return locales.SettingsServerNone(cx)
		}
		return spec[0]
	}
	featureSummary := func() string {
		if versions == nil {
			return locales.SettingsServerUnknown(cx)
		}
		return locales.SettingsServerFeatureCount(cx, len(features))
	}
	rows := a.serverExpanderRows(cx, func() string { return locales.SettingsServerSpecVersions(cx) }, specSummary, strings.Join(spec, ", "), len(spec) > 1, v.specExpanded)
	rows = append(rows, a.serverExpanderRows(cx, func() string { return locales.SettingsServerUnstableFeatures(cx) }, featureSummary, strings.Join(features, "\n"), len(features) > 0, v.featuresExpanded)...)
	return a.adwPreferencesGroupFunc(cx, func() string { return locales.SettingsServerGroupProtocol(cx) }, nil, rows...)
}

// serverExpanderRows renders a summary row that reveals the full list below
// it. Lists with nothing more to show stay a plain row.
func (a *App) serverExpanderRows(cx *core.Scope, title, summary func() string, body string, expandable bool, expanded *core.Signal[bool]) []core.Node {
	if !expandable {
		return []core.Node{a.adwActionRowFunc(cx, title, summary, nil, nil)}
	}
	open := expanded.Get()
	chevron := lucide.ChevronDown()
	if open {
		chevron = lucide.ChevronUp()
	}
	rows := []core.Node{a.adwActionRowFunc(cx, title, summary,
		adwRowTrailingIcon(core.Icon{
			SVG: chevron,
			StyleFunc: func() core.Style {
				return core.Style{FontSize: 16, Color: a.palette().Subtext0}
			},
		}),
		func() { expanded.Set(!expanded.GetUntracked()) },
	)}
	if open {
		rows = append(rows, core.View{
			Style: core.Style{Padding: edgesXY(14, 10)},
			Children: []core.Node{
				core.Text{
					Content:    body,
					Selectable: core.SelectableOn,
					StyleFunc: func() core.Style {
						return core.Style{FontFamily: core.FontMonospace, FontSize: 12, Color: a.palette().Subtext0}
					},
				},
			},
		})
	}
	return rows
}

// serverValueRow renders a row with a short value trailing the title.
func (a *App) serverValueRow(cx *core.Scope, title, value func() string) core.Node {
	return a.adwActionRowFunc(cx, title, nil, core.Text{
		ContentFunc: value,
		MaxLines:    1,
		StyleFunc: func() core.Style {
			return core.Style{FontSize: 13, Color: a.palette().Subtext1, FlexShrink: core.NoShrink}
		},
	}, nil)
}

// serverCapabilitiesGroup is empty for a remote server, which only tells
// its own accounts what they may do.
func (a *App) serverCapabilitiesGroup(cx *core.Scope, info *matrix.ServerInfo) core.Node {
	if info.Remote {
		return core.Group{}
	}
	caps := info.Capabilities
	unknown := func() string { return locales.SettingsServerUnknown(cx) }
	allowed := func(get func(*matrix.ServerCapabilityInfo) bool) func() string {
		if caps == nil {
			return unknown
		}
		return func() string {
			if get(caps) {
				return locales.SettingsServerAllowed(cx)
			}
			return locales.SettingsServerNotAllowed(cx)
		}
	}
	defaultVersion, uploadLimit := unknown, unknown
	stableVersions, unstableVersions := unknown, func() string { return "" }
	if caps != nil {
		var stable, unstable []string
		for _, rv := range caps.RoomVersions {
			if rv.Stable {
				stable = append(stable, rv.Version)
			} else {
				unstable = append(unstable, rv.Version)
			}
		}
		orNone := func(s string) func() string {
			return func() string {
				if s == "" {
					return locales.SettingsServerNone(cx)
				}
				return s
			}
		}
		defaultVersion = orNone(caps.DefaultRoomVersion)
		stableVersions = orNone(strings.Join(stable, ", "))
		unstableVersions = func() string { return strings.Join(unstable, ", ") }
		if caps.UploadSizeLimit > 0 {
			limit := formatByteSize(caps.UploadSizeLimit)
			uploadLimit = func() string { return limit }
		}
	}
	var unstableRow core.Node
	if unstableVersions() != "" {
		unstableRow = a.adwActionRowFunc(cx, func() string { return locales.SettingsServerUnstableRoomVersions(cx) }, unstableVersions, nil, nil)
	}
	return a.adwPreferencesGroupFunc(cx, func() string { return locales.SettingsServerGroupCapabilities(cx) }, nil,
		a.serverValueRow(cx, func() string { return locales.SettingsServerDefaultRoomVersion(cx) }, defaultVersion),
		a.adwActionRowFunc(cx, func() string { return locales.SettingsServerStableRoomVersions(cx) }, stableVersions, nil, nil),
		unstableRow,
		a.serverValueRow(cx, func() string { return locales.SettingsServerUploadLimit(cx) }, uploadLimit),
		a.serverValueRow(cx, func() string { return locales.SettingsServerChangePassword(cx) }, allowed(func(c *matrix.ServerCapabilityInfo) bool { return c.ChangePassword })),
		a.serverValueRow(cx, func() string { return locales.SettingsServerChangeDisplayName(cx) }, allowed(func(c *matrix.ServerCapabilityInfo) bool { return c.SetDisplayName })),
		a.serverValueRow(cx, func() string { return locales.SettingsServerChangeAvatar(cx) }, allowed(func(c *matrix.ServerCapabilityInfo) bool { return c.SetAvatar })),
		a.serverValueRow(cx, func() string { return locales.SettingsServerChangeThreePID(cx) }, allowed(func(c *matrix.ServerCapabilityInfo) bool { return c.ThreePIDChanges })),
	)
}

func (a *App) serverAuthGroup(cx *core.Scope, auth *matrix.ServerAuth) core.Node {
	methods := func() string {
		if auth == nil {
			return locales.SettingsServerUnknown(cx)
		}
		var names []string
		if auth.OAuth {
			names = append(names, locales.SettingsServerLoginOAuth(cx))
		}
		if auth.SSO {
			names = append(names, locales.SettingsServerLoginSSO(cx))
		}
		if auth.Password {
			names = append(names, locales.SettingsServerLoginPassword(cx))
		}
		if len(names) == 0 {
			return locales.SettingsServerNone(cx)
		}
		return strings.Join(names, " · ")
	}
	var manageRow core.Node
	if auth != nil && auth.AccountManagementURL != "" {
		u := auth.AccountManagementURL
		manageRow = a.adwMonoActionRowFunc(cx,
			func() string { return locales.SettingsServerManageAccount(cx) },
			func() string { return u },
			a.adwExternalLinkIcon(),
			func() { cx.OpenURL(u, nil) },
		)
	}
	return a.adwPreferencesGroupFunc(cx, func() string { return locales.SettingsServerGroupAuth(cx) }, nil,
		a.adwActionRowFunc(cx, func() string { return locales.SettingsServerLoginMethods(cx) }, methods, nil, nil),
		manageRow,
	)
}

func serverContactRoleLabel(cx *core.Scope, role string) string {
	switch role {
	case matrix.ServerContactRoleAdmin:
		return locales.SettingsServerRoleAdmin(cx)
	case matrix.ServerContactRoleSecurity:
		return locales.SettingsServerRoleSecurity(cx)
	}
	return role
}

func (a *App) serverSupportGroup(cx *core.Scope, support *matrix.ServerSupport) core.Node {
	title := func() string { return locales.SettingsServerGroupSupport(cx) }
	if support == nil || (len(support.Contacts) == 0 && support.SupportPage == "") {
		value := func() string { return locales.SettingsServerNone(cx) }
		if support == nil {
			value = func() string { return locales.SettingsServerUnknown(cx) }
		}
		return a.adwPreferencesGroupFunc(cx, title, nil, a.serverValueRow(cx, func() string { return locales.SettingsServerContacts(cx) }, value))
	}
	var rows []core.Node
	for _, c := range support.Contacts {
		role := c.Role
		label := func() string { return serverContactRoleLabel(cx, role) }
		if c.MatrixID != "" {
			uid := c.MatrixID
			rows = append(rows, a.adwActionRowFunc(cx, label, nil,
				a.adwUserPill(cx, adwUserPillOptions{
					UserID: func() id.UserID { return uid },
					RoomID: func() id.RoomID { return "" },
					TestID: "server-contact-pill",
				}),
				nil,
			))
		}
		if c.Email != "" {
			email := c.Email
			rows = append(rows, a.adwMonoActionRowFunc(cx, label, func() string { return email },
				adwRowTrailingIcon(core.Icon{
					SVG: lucide.Mail(),
					StyleFunc: func() core.Style {
						return core.Style{FontSize: 15, Color: a.palette().Subtext1}
					},
				}),
				func() { cx.OpenURL("mailto:"+email, nil) },
			))
		}
	}
	if page := support.SupportPage; page != "" {
		rows = append(rows, a.adwMonoActionRowFunc(cx,
			func() string { return locales.SettingsServerSupportPage(cx) },
			func() string { return page },
			a.adwExternalLinkIcon(),
			func() { cx.OpenURL(page, nil) },
		))
	}
	return a.adwPreferencesGroupFunc(cx, title, nil, rows...)
}

// serverEndpointsGroup lists the responses behind the page. Each row opens
// the body as received, or the error when nothing came back.
func (a *App) serverEndpointsGroup(cx *core.Scope, endpoints []matrix.ServerEndpoint) core.Node {
	rows := make([]core.Node, 0, len(endpoints))
	for _, e := range endpoints {
		status := serverEndpointStatus(e)
		source := e.Body
		if source == "" {
			source = e.Err
		}
		var suffix core.Node
		var onPress func()
		if source != "" {
			suffix = adwRowTrailingIcon(core.Icon{
				SVG: lucide.ChevronRight(),
				StyleFunc: func() core.Style {
					return core.Style{FontSize: 15, Color: a.palette().Subtext1}
				},
			})
			onPress = func() { a.openSource(e.Path, source) }
		}
		rows = append(rows, a.adwMonoActionRowFunc(cx, func() string { return e.Path }, func() string { return status }, suffix, onPress))
	}
	return a.adwPreferencesGroupFunc(cx, func() string { return locales.SettingsServerGroupEndpoints(cx) }, nil, rows...)
}

func serverEndpointStatus(e matrix.ServerEndpoint) string {
	switch {
	case e.Status == 0:
		return e.Err
	case e.Err == "":
		return strconv.Itoa(e.Status)
	}
	return strconv.Itoa(e.Status) + " · " + e.Err
}
