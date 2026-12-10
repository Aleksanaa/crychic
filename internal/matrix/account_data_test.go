// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"go.mau.fi/gomuks/pkg/hicli"
	"maunium.net/go/mautrix"
)

func TestUpdateAccountData(t *testing.T) {
	var getStatus int
	var getBody, putBody string
	puts := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			w.WriteHeader(getStatus)
			_, _ = io.WriteString(w, getBody)
		case http.MethodPut:
			body, _ := io.ReadAll(r.Body)
			putBody = string(body)
			puts++
			_, _ = io.WriteString(w, "{}")
		}
	}))
	t.Cleanup(srv.Close)
	cli, err := mautrix.NewClient(srv.URL, "@me:example.org", "token")
	if err != nil {
		t.Fatal(err)
	}
	svc := &Service{client: &hicli.HiClient{Client: cli}}
	ctx := context.Background()

	getStatus, getBody = http.StatusNotFound, `{"errcode":"M_NOT_FOUND"}`
	var seen json.RawMessage
	err = svc.updateAccountData(ctx, "x.test", func(existing json.RawMessage) (any, bool, error) {
		seen = existing
		return map[string]int{"n": 1}, true, nil
	})
	if err != nil || seen != nil || puts != 1 || putBody != `{"n":1}` {
		t.Fatalf("missing event: err=%v seen=%q puts=%d body=%q", err, seen, puts, putBody)
	}

	getStatus, getBody = http.StatusOK, `{"n":1}`
	err = svc.updateAccountData(ctx, "x.test", func(existing json.RawMessage) (any, bool, error) {
		seen = existing
		return nil, false, nil
	})
	if err != nil || string(seen) != `{"n":1}` || puts != 1 {
		t.Fatalf("skip write: err=%v seen=%q puts=%d", err, seen, puts)
	}

	getStatus, getBody = http.StatusForbidden, `{"errcode":"M_FORBIDDEN"}`
	called := false
	err = svc.updateAccountData(ctx, "x.test", func(json.RawMessage) (any, bool, error) {
		called = true
		return nil, true, nil
	})
	if err == nil || called || puts != 1 {
		t.Fatalf("get error: err=%v called=%v puts=%d", err, called, puts)
	}
}
