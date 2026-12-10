// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"errors"
	"net/http"
	"testing"

	"maunium.net/go/mautrix"
)

func TestIsEndpointUnsupported(t *testing.T) {
	httpErr := func(status int, code string) error {
		e := mautrix.HTTPError{Response: &http.Response{StatusCode: status}}
		if code != "" {
			e.RespError = &mautrix.RespError{ErrCode: code}
		}
		return e
	}
	cases := []struct {
		name  string
		err   error
		extra []int
		want  bool
	}{
		{"nil", nil, nil, false},
		{"unrecognized", httpErr(http.StatusBadRequest, "M_UNRECOGNIZED"), nil, true},
		{"bare 404", httpErr(http.StatusNotFound, ""), nil, true},
		{"404 not found", httpErr(http.StatusNotFound, "M_NOT_FOUND"), nil, false},
		{"bare 405 without extra", httpErr(http.StatusMethodNotAllowed, ""), nil, false},
		{"bare 405 with extra", httpErr(http.StatusMethodNotAllowed, ""), []int{http.StatusMethodNotAllowed}, true},
		{"405 forbidden with extra", httpErr(http.StatusMethodNotAllowed, "M_FORBIDDEN"), []int{http.StatusMethodNotAllowed}, false},
		{"other error", errors.New("boom"), nil, false},
	}
	for _, tc := range cases {
		if got := isEndpointUnsupported(tc.err, tc.extra...); got != tc.want {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
}
