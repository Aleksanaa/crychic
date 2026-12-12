// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/rs/zerolog"
	"maunium.net/go/mautrix"

	"crychic/internal/config"
	"crychic/internal/state"
)

func TestHomeserverConnectionObservesMatrixTLS(t *testing.T) {
	const versionsPath = "/_matrix/client/versions"
	for _, test := range []struct {
		name     string
		server   func(http.Handler) *httptest.Server
		trusted  bool
		redirect bool
		want     HomeserverTLSStatus
	}{
		{"TLS", httptest.NewTLSServer, true, false, HomeserverTLSVerified},
		{"certificate error", httptest.NewTLSServer, false, false, HomeserverTLSCertificateError},
		{"HTTP", httptest.NewServer, false, false, HomeserverPlainHTTP},
		{"cross-origin redirect", httptest.NewTLSServer, true, true, HomeserverTLSUnconfirmed},
	} {
		t.Run(test.name, func(t *testing.T) {
			versions := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, `{"versions":["v1.11"]}`)
			})
			var handler http.Handler = versions
			if test.redirect {
				target := httptest.NewServer(versions)
				t.Cleanup(target.Close)
				handler = http.RedirectHandler(target.URL+versionsPath, http.StatusFound)
			}
			server := test.server(handler)
			t.Cleanup(server.Close)
			service, err := NewService(config.Dirs{Data: t.TempDir()}, zerolog.Nop(), state.NewStore(), nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(service.Stop)
			address := server.URL
			if test.trusted {
				service.client.Client.Client = server.Client()
			}
			service.client.Client.HomeserverURL, err = url.Parse(address)
			if err != nil {
				t.Fatal(err)
			}
			if test.want != HomeserverPlainHTTP && service.HomeserverConnection(address).TLS != HomeserverTLSUnconfirmed {
				t.Fatal("HTTPS reported as confirmed without a request")
			}
			_, err = service.client.Client.Versions(mautrix.WithMaxRetries(context.Background(), 0))
			if (err != nil) != (test.want == HomeserverTLSCertificateError) {
				t.Fatalf("versions request: %v", err)
			}
			got := service.HomeserverConnection(address)
			if got.TLS != test.want || got.Host != service.client.Client.HomeserverURL.Host {
				t.Fatalf("connection = %+v, want TLS status %v", got, test.want)
			}
			if got := service.HomeserverConnection("https://other.example.org"); got.TLS != HomeserverTLSUnconfirmed {
				t.Fatalf("other homeserver status = %v, want unconfirmed", got.TLS)
			}
		})
	}
}
