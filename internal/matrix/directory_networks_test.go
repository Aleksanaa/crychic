// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"io"
	"net/http"
	"slices"
	"testing"
)

func TestDirectoryNetworks(t *testing.T) {
	svc := newMutualRoomsTestService(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/_matrix/client/v3/thirdparty/protocols" {
			t.Errorf("request = %s %s", r.Method, r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{
			"irc": {"icon": "mxc://x/irc", "user_fields": [], "location_fields": [], "field_types": {}, "instances": [
				{"desc": "OFTC", "instance_id": "irc-oftc", "network_id": "oftc", "fields": {}},
				{"desc": "Libera", "icon": "mxc://x/libera", "instance_id": "irc-libera", "network_id": "libera", "fields": {}},
				{"desc": "Broken", "network_id": "x", "fields": {}}
			]},
			"gitter": {"icon": "", "user_fields": [], "location_fields": [], "field_types": {}, "instances": [
				{"instance_id": "gitter", "network_id": "gitter", "fields": {}}
			]}
		}`)
	}, nil, nil)

	got, err := svc.DirectoryNetworks(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := []DirectoryNetwork{
		{Protocol: "gitter", InstanceID: "gitter", Desc: "gitter"},
		{Protocol: "irc", InstanceID: "irc-libera", Desc: "Libera", IconMXC: "mxc://x/libera"},
		{Protocol: "irc", InstanceID: "irc-oftc", Desc: "OFTC", IconMXC: "mxc://x/irc"},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("networks = %+v, want %+v", got, want)
	}
}

func TestDirectoryNetworksUnsupported(t *testing.T) {
	for name, body := range map[string]string{
		"M_UNRECOGNIZED": `{"errcode":"M_UNRECOGNIZED","error":"Unrecognized request"}`,
		"bare 404":       "404 page not found",
	} {
		t.Run(name, func(t *testing.T) {
			svc := newMutualRoomsTestService(t, func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusNotFound)
				_, _ = io.WriteString(w, body)
			}, nil, nil)
			got, err := svc.DirectoryNetworks(context.Background())
			if err != nil || len(got) != 0 {
				t.Fatalf("got %+v, err %v; want none", got, err)
			}
		})
	}

	svc := newMutualRoomsTestService(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = io.WriteString(w, `{"errcode":"M_UNKNOWN","error":"boom"}`)
	}, nil, nil)
	if _, err := svc.DirectoryNetworks(context.Background()); err == nil {
		t.Fatal("a server error must be returned")
	}
}
