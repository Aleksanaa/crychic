// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"go.mau.fi/gomuks/pkg/hicli"
	"maunium.net/go/mautrix"
)

type reportCall struct {
	path, body string
}

func reportTestService(t *testing.T, status int, respBody string) (*Service, *reportCall) {
	t.Helper()
	call := &reportCall{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		call.path = r.Method + " " + r.URL.EscapedPath()
		call.body = string(body)
		w.WriteHeader(status)
		_, _ = io.WriteString(w, respBody)
	}))
	t.Cleanup(srv.Close)
	cli, err := mautrix.NewClient(srv.URL, "@me:example.org", "token")
	if err != nil {
		t.Fatal(err)
	}
	return &Service{client: &hicli.HiClient{Client: cli}}, call
}

func TestReportRequests(t *testing.T) {
	tests := []struct {
		name     string
		run      func(*Service) error
		wantPath string
		wantBody string
	}{
		{
			name:     "event",
			run:      func(s *Service) error { return s.ReportEvent(context.Background(), "!r:ex", "$e", " spam ") },
			wantPath: "POST /_matrix/client/v3/rooms/%21r:ex/report/$e",
			wantBody: `{"reason":"spam"}`,
		},
		{
			name:     "room with blank reason",
			run:      func(s *Service) error { return s.ReportRoom(context.Background(), "!r:ex", "") },
			wantPath: "POST /_matrix/client/v3/rooms/%21r:ex/report",
			wantBody: `{"reason":""}`,
		},
		{
			name:     "user",
			run:      func(s *Service) error { return s.ReportUser(context.Background(), "@bad:ex", "abuse") },
			wantPath: "POST /_matrix/client/v3/users/@bad:ex/report",
			wantBody: `{"reason":"abuse"}`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc, call := reportTestService(t, http.StatusOK, "{}")
			if err := tt.run(svc); err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if call.path != tt.wantPath || call.body != tt.wantBody {
				t.Fatalf("request = %q %s, want %q %s", call.path, call.body, tt.wantPath, tt.wantBody)
			}
		})
	}
}

func TestReportErrorClassification(t *testing.T) {
	tests := []struct {
		name        string
		status      int
		body        string
		unsupported bool
	}{
		{"unrecognized", http.StatusNotFound, `{"errcode":"M_UNRECOGNIZED","error":"Unrecognized request"}`, true},
		{"unrecognized 405", http.StatusMethodNotAllowed, `{"errcode":"M_UNRECOGNIZED","error":"Unrecognized request"}`, true},
		{"bare 404", http.StatusNotFound, "Not Found", true},
		{"target not found", http.StatusNotFound, `{"errcode":"M_NOT_FOUND","error":"Room does not exist"}`, false},
		{"rate limited", http.StatusTooManyRequests, `{"errcode":"M_LIMIT_EXCEEDED","error":"Too many requests"}`, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc, _ := reportTestService(t, tt.status, tt.body)
			err := svc.ReportUser(context.Background(), "@bad:ex", "")
			if got := errors.Is(err, ErrReportUnsupported); got != tt.unsupported {
				t.Fatalf("unsupported = %v (err %v), want %v", got, err, tt.unsupported)
			}
			if !tt.unsupported && err == nil {
				t.Fatal("expected homeserver error to pass through")
			}
		})
	}
}
