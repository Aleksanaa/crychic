// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"cmp"
	"context"
	"net/http"
	"slices"

	"maunium.net/go/mautrix/id"
)

// DirectoryNetwork is one network bridged into the homeserver, whose rooms
// its room directory can list.
type DirectoryNetwork struct {
	Protocol   string
	InstanceID string
	Desc       string
	IconMXC    id.ContentURIString
}

// DirectoryNetworkFilter picks the networks a room directory search lists:
// Matrix rooms alone when zero, every network with All, or the one bridged
// network InstanceID names.
type DirectoryNetworkFilter struct {
	All        bool
	InstanceID string
}

type thirdPartyInstance struct {
	Desc       string              `json:"desc"`
	Icon       id.ContentURIString `json:"icon"`
	InstanceID string              `json:"instance_id"`
}

type thirdPartyProtocol struct {
	Icon      id.ContentURIString  `json:"icon"`
	Instances []thirdPartyInstance `json:"instances"`
}

// DirectoryNetworks lists the networks bridged into the user's homeserver,
// or none when it bridges none or does not offer the list.
func (s *Service) DirectoryNetworks(ctx context.Context) ([]DirectoryNetwork, error) {
	if s.client == nil || s.client.Client == nil {
		return nil, ErrClientUnavailable
	}
	cli := s.client.Client
	var resp map[string]thirdPartyProtocol
	if _, err := cli.MakeRequest(ctx, http.MethodGet, cli.BuildClientURL("v3", "thirdparty", "protocols"), nil, &resp); err != nil {
		if isEndpointUnsupported(err) {
			return nil, nil
		}
		return nil, err
	}
	var out []DirectoryNetwork
	for protocol, p := range resp {
		for _, in := range p.Instances {
			if in.InstanceID == "" {
				continue
			}
			n := DirectoryNetwork{Protocol: protocol, InstanceID: in.InstanceID, Desc: in.Desc, IconMXC: in.Icon}
			if n.Desc == "" {
				n.Desc = protocol
			}
			if n.IconMXC == "" {
				n.IconMXC = p.Icon
			}
			out = append(out, n)
		}
	}
	slices.SortFunc(out, func(a, b DirectoryNetwork) int {
		return cmp.Or(cmp.Compare(a.Protocol, b.Protocol), cmp.Compare(a.Desc, b.Desc), cmp.Compare(a.InstanceID, b.InstanceID))
	})
	return out, nil
}
