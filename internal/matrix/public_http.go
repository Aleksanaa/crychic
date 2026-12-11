// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"sync"
	"syscall"
	"time"

	"maunium.net/go/mautrix/federation"
)

// newPublicHTTPClient connects only to public addresses, checked on every
// connection so redirects and DNS answers cannot reach the local network.
// A proxy the user configured is trusted, and it makes the connections
// itself.
func newPublicHTTPClient(proxy func(*http.Request) (*url.URL, error)) *http.Client {
	var proxies sync.Map
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = func(req *http.Request) (*url.URL, error) {
		u, err := proxy(req)
		if u != nil {
			proxies.Store(proxyDialAddr(u), struct{}{})
		}
		return u, err
	}
	direct := &net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second}
	public := &net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second, Control: rejectNonPublicIP}
	transport.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		if _, ok := proxies.Load(addr); ok {
			return direct.DialContext(ctx, network, addr)
		}
		return public.DialContext(ctx, network, addr)
	}
	return &http.Client{Transport: transport}
}

func rejectNonPublicIP(_, address string, _ syscall.RawConn) error {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return err
	}
	if ip := net.ParseIP(host); ip == nil || !federation.DefaultAllowIP(ip) {
		return fmt.Errorf("%w to %s", federation.ErrIPFiltered, host)
	}
	return nil
}

// proxyDialAddr is the address http.Transport dials for proxy u.
func proxyDialAddr(u *url.URL) string {
	port := u.Port()
	if port == "" {
		switch u.Scheme {
		case "https":
			port = "443"
		case "socks5", "socks5h":
			port = "1080"
		default:
			port = "80"
		}
	}
	return net.JoinHostPort(u.Hostname(), port)
}
