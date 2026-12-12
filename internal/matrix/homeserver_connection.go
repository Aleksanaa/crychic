// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"crypto/tls"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"time"

	"maunium.net/go/mautrix"

	"crychic/internal/state"
)

type HomeserverTLSStatus uint8

const (
	HomeserverTLSUnknown HomeserverTLSStatus = iota
	HomeserverPlainHTTP
	HomeserverTLSUnconfirmed
	HomeserverTLSVerified
	HomeserverTLSCertificateError
)

type HomeserverConnection struct {
	Host string
	TLS  HomeserverTLSStatus
}

type httpOrigin struct {
	scheme, host, port string
}

func originOf(address *url.URL) httpOrigin {
	port := address.Port()
	if port == "" {
		switch address.Scheme {
		case "https":
			port = "443"
		case "http":
			port = "80"
		}
	}
	return httpOrigin{address.Scheme, strings.ToLower(address.Hostname()), port}
}

type homeserverTLSObservation struct {
	origin httpOrigin
	status HomeserverTLSStatus
}

type homeserverTLSObserver struct {
	last atomic.Pointer[homeserverTLSObservation]
}

func (s *Service) observeHomeserverTLS(client *mautrix.Client) {
	observer := new(homeserverTLSObserver)
	s.homeserverTLS.Store(observer)
	client.ResponseHook = func(request *http.Request, response *http.Response, err error, _ time.Duration) {
		if request.URL.Scheme != "https" || !strings.Contains(request.URL.Path, "/_matrix/client/") {
			return
		}
		origin := originOf(request.URL)
		var homeserverURL string
		s.store.WithRLock(func(st *state.Store) { homeserverURL = st.Account.HomeserverURL })
		if homeserverURL != "" {
			homeserver, parseErr := url.Parse(homeserverURL)
			if parseErr != nil || originOf(homeserver) != origin {
				return
			}
		}
		status := HomeserverTLSUnconfirmed
		if err != nil {
			var certificateErr *tls.CertificateVerificationError
			var requestErr *url.Error
			if !errors.As(err, &certificateErr) || !errors.As(err, &requestErr) {
				return
			}
			failedURL, parseErr := url.Parse(requestErr.URL)
			if parseErr != nil || originOf(failedURL) != origin {
				return
			}
			status = HomeserverTLSCertificateError
		} else if verifiedTLSResponse(response, origin) {
			status = HomeserverTLSVerified
		}
		observation := homeserverTLSObservation{origin, status}
		for {
			previous := observer.last.Load()
			if previous != nil && *previous == observation {
				return
			}
			if observer.last.CompareAndSwap(previous, &observation) {
				if s.homeserverTLS.Load() == observer {
					s.notify()
				}
				return
			}
		}
	}
}

func verifiedTLSResponse(response *http.Response, origin httpOrigin) bool {
	for response != nil {
		if response.Request == nil || originOf(response.Request.URL) != origin ||
			response.TLS == nil || len(response.TLS.VerifiedChains) == 0 ||
			len(response.TLS.PeerCertificates) == 0 || response.TLS.PeerCertificates[0].VerifyHostname(origin.host) != nil {
			return false
		}
		if response.Request.Response == nil {
			return true
		}
		response = response.Request.Response
	}
	return false
}

// HomeserverConnection reports the configured host and the TLS observed on Matrix requests to it.
func (s *Service) HomeserverConnection(rawURL string) HomeserverConnection {
	address, err := url.Parse(rawURL)
	if err != nil || address.Hostname() == "" {
		return HomeserverConnection{}
	}
	connection := HomeserverConnection{Host: address.Host}
	switch address.Scheme {
	case "http":
		connection.TLS = HomeserverPlainHTTP
	case "https":
		connection.TLS = HomeserverTLSUnconfirmed
		if s != nil {
			if observer := s.homeserverTLS.Load(); observer != nil {
				if observation := observer.last.Load(); observation != nil && observation.origin == originOf(address) {
					connection.TLS = observation.status
				}
			}
		}
	}
	return connection
}
