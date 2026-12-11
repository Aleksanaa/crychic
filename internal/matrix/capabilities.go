// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"encoding/json"
	"slices"
	"strconv"
	"time"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/id"
)

const serverCapabilitiesTimeout = 30 * time.Second

// ServerCapabilities summarizes what the homeserver lets this account do,
// from /capabilities and the media /config endpoint.
type ServerCapabilities struct {
	Loaded            bool
	CanSetDisplayName bool
	CanSetAvatar      bool
	CanSetTimeZone    bool
	// DefaultRoomVersion is empty when the server does not advertise
	// m.room_versions. The spec fallback ("1" as the only stable version)
	// would turn every upgrade offer into a downgrade, so none is offered.
	DefaultRoomVersion id.RoomVersion
	StableRoomVersions []id.RoomVersion
	// UploadSizeLimit is the server's m.upload.size in bytes, or 0 when unknown.
	UploadSizeLimit int64
	// PreviewURLEnabled is MSC4452's m.preview_url; servers that do not
	// advertise it are assumed to serve previews.
	PreviewURLEnabled bool
}

func defaultServerCapabilities() ServerCapabilities {
	return ServerCapabilities{CanSetDisplayName: true, CanSetAvatar: true, PreviewURLEnabled: true}
}

// RoomUpgradeTarget returns the room version to offer when upgrading a room
// currently at version current, following the m.room_versions rules.
func (c ServerCapabilities) RoomUpgradeTarget(current string) (id.RoomVersion, bool) {
	if current == "" {
		current = "1"
	}
	def := c.DefaultRoomVersion
	if def == "" || string(def) == current {
		return "", false
	}
	if !slices.Contains(c.StableRoomVersions, id.RoomVersion(current)) {
		return def, true
	}
	// A stable room is only offered the default when it is a newer numbered version.
	cur, curErr := strconv.Atoi(current)
	next, nextErr := strconv.Atoi(string(def))
	return def, curErr == nil && nextErr == nil && next > cur
}

type capProfileFields struct {
	Enabled    bool     `json:"enabled"`
	Allowed    []string `json:"allowed"`
	Disallowed []string `json:"disallowed"`
}

func (p *capProfileFields) canSet(field string) bool {
	if !p.Enabled {
		return false
	}
	if p.Allowed != nil {
		return slices.Contains(p.Allowed, field)
	}
	return !slices.Contains(p.Disallowed, field)
}

func parseServerCapabilities(caps *mautrix.RespCapabilities, media *mautrix.RespMediaConfig, versions *mautrix.RespVersions) ServerCapabilities {
	out := defaultServerCapabilities()
	out.Loaded = true
	if media != nil && media.UploadSize > 0 {
		out.UploadSizeLimit = media.UploadSize
	}
	if caps == nil || caps.Capabilities == nil {
		return out
	}
	c := caps.Capabilities
	// m.profile_fields supersedes the deprecated m.set_displayname and m.set_avatar_url.
	rawPF := c.Custom["m.profile_fields"]
	if rawPF == nil {
		rawPF = c.Custom["uk.tcpip.msc4133.profile_fields"]
	}
	if pf, ok := parseProfileFields(rawPF); ok {
		out.CanSetDisplayName = pf.canSet("displayname")
		out.CanSetAvatar = pf.canSet("avatar_url")
		out.CanSetTimeZone = pf.canSet(profileFieldTimeZone)
	} else {
		out.CanSetDisplayName = c.SetDisplayname.IsEnabled()
		out.CanSetAvatar = c.SetAvatarURL.IsEnabled()
		// Per Matrix v1.16, when m.profile_fields is absent, custom profile fields are
		// supported if /versions advertises v1.16+ or MSC4133.
		out.CanSetTimeZone = versions.Supports(mautrix.FeatureArbitraryProfileFields) ||
			versions.Supports(mautrix.FeatureUnstableProfileFields)
	}
	rawPreview := c.Custom["m.preview_url"]
	if rawPreview == nil {
		rawPreview = c.Custom["io.element.msc4452.preview_url"]
	}
	if preview, ok := rawPreview.(map[string]any); ok {
		if enabled, ok := preview["enabled"].(bool); ok {
			out.PreviewURLEnabled = enabled
		}
	}
	if rv := c.RoomVersions; rv != nil && rv.Default != "" {
		out.DefaultRoomVersion = id.RoomVersion(rv.Default)
		out.StableRoomVersions = append(out.StableRoomVersions, out.DefaultRoomVersion)
		for v, stability := range rv.Available {
			if stability == mautrix.CapRoomVersionStable && v != rv.Default {
				out.StableRoomVersions = append(out.StableRoomVersions, id.RoomVersion(v))
			}
		}
	}
	return out
}

func parseProfileFields(raw any) (capProfileFields, bool) {
	var pf capProfileFields
	if raw == nil {
		return pf, false
	}
	data, err := json.Marshal(raw)
	if err != nil || json.Unmarshal(data, &pf) != nil {
		return pf, false
	}
	return pf, true
}

// ServerCapabilities returns the homeserver capabilities for the current
// account, or permissive defaults before they have been fetched.
func (s *Service) ServerCapabilities() ServerCapabilities {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.serverCaps
}

func (s *Service) fetchServerCapabilities(ctx context.Context) {
	if !s.client.IsLoggedIn() || s.ServerCapabilities().Loaded {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), serverCapabilitiesTimeout)
	defer cancel()
	caps, err := s.client.Client.Capabilities(ctx)
	if err != nil {
		s.log.Warn().Err(err).Msg("Failed to fetch server capabilities")
		return
	}
	if s.client.Client.SpecVersions == nil {
		if err := s.client.CheckServerVersions(ctx); err != nil {
			s.log.Warn().Err(err).Msg("Failed to fetch server versions")
		}
	}
	media, err := s.client.Client.GetMediaConfig(ctx)
	if err != nil {
		s.log.Warn().Err(err).Msg("Failed to fetch media config, upload limit unknown")
	}
	sc := parseServerCapabilities(caps, media, s.client.Client.SpecVersions)
	s.mu.Lock()
	s.serverCaps = sc
	s.mu.Unlock()
	s.media.setUploadSizeLimit(sc.UploadSizeLimit)
	s.notify()
}

func (s *Service) resetServerCapabilities() {
	s.mu.Lock()
	s.serverCaps = defaultServerCapabilities()
	s.mu.Unlock()
	s.media.setUploadSizeLimit(0)
}
