// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestWriteCallbackHTMLLocalized(t *testing.T) {
	t.Run("explicit zh-Hans", func(t *testing.T) {
		req := httptest.NewRequest("GET", "/callback", nil)
		msgs, lang := callbackLocale("zh-Hans", req)
		rec := httptest.NewRecorder()
		writeCallbackHTML(rec, lang, msgs, true, msgs.AuthCallbackSuccess())
		body := rec.Body.String()
		if !strings.Contains(body, `lang="zh-Hans"`) {
			t.Fatalf("expected zh-Hans lang attr, got %q", body[:min(len(body), 160)])
		}
		if !strings.Contains(body, "已登录") || !strings.Contains(body, "可以关闭此标签页") {
			t.Fatalf("expected Chinese callback copy in HTML body")
		}
	})

	t.Run("Accept-Language fallback", func(t *testing.T) {
		req := httptest.NewRequest("GET", "/callback", nil)
		req.Header.Set("Accept-Language", "zh-CN,zh;q=0.9,en;q=0.8")
		msgs, lang := callbackLocale("", req)
		rec := httptest.NewRecorder()
		writeCallbackHTML(rec, lang, msgs, false, msgs.AuthCallbackStateMismatch())
		body := rec.Body.String()
		if !strings.Contains(body, "登录失败") || !strings.Contains(body, "状态校验不匹配") {
			t.Fatalf("expected Chinese error copy via Accept-Language fallback")
		}
	})
}
