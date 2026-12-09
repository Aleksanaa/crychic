// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestWriteCallbackHTMLInjectedCopy(t *testing.T) {
	t.Run("uses injected copy and Accept-Language", func(t *testing.T) {
		req := httptest.NewRequest("GET", "/callback", nil)
		req.Header.Set("Accept-Language", "zh-CN,zh;q=0.9,en;q=0.8")
		var gotAccept string
		cb := resolveAuthCallbackCopy(func(acceptLang string) AuthCallbackCopy {
			gotAccept = acceptLang
			return AuthCallbackCopy{
				Lang:          "zh-Hans",
				SignedInTitle: "已登录",
				FailedTitle:   "登录失败",
				Success:       "可以关闭此标签页",
				StateMismatch: "状态校验不匹配",
			}
		}, req)
		if gotAccept != "zh-CN" {
			t.Fatalf("acceptLang = %q, want zh-CN", gotAccept)
		}
		rec := httptest.NewRecorder()
		writeCallbackHTML(rec, cb, true, cb.Success)
		body := rec.Body.String()
		if !strings.Contains(body, `lang="zh-Hans"`) || !strings.Contains(body, "已登录") || !strings.Contains(body, "可以关闭此标签页") {
			t.Fatalf("expected injected Chinese callback HTML, got %q", body[:min(len(body), 240)])
		}
	})

	t.Run("falls back to English defaults when copyFn is nil", func(t *testing.T) {
		req := httptest.NewRequest("GET", "/callback", nil)
		cb := resolveAuthCallbackCopy(nil, req)
		rec := httptest.NewRecorder()
		writeCallbackHTML(rec, cb, false, cb.StateMismatch)
		body := rec.Body.String()
		if !strings.Contains(body, `lang="en"`) || !strings.Contains(body, "Sign-in failed") || !strings.Contains(body, "Invalid login state") {
			t.Fatalf("expected English fallback HTML")
		}
	})
}
