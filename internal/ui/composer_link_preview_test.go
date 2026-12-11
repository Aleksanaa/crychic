// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"sync/atomic"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/event"

	"crychic/internal/matrix"
)

func TestTakeLinkPreviewsMatchesDraftLink(t *testing.T) {
	var cs *composerState
	nsgotest.Start(t, func(cx *core.Scope) core.Node {
		cs = newComposerState(cx)
		return core.View{}
	})
	ready := &event.BeeperLinkPreview{MatchedURL: "https://example.org/a"}
	cs.linkPreview = func() *event.BeeperLinkPreview { return ready }
	cs.dismissedPreview.Set("https://example.org/b")

	if got := cs.takeLinkPreviews("see https://example.org/a"); len(got) != 1 || got[0] != ready {
		t.Fatalf("takeLinkPreviews = %v, want the loaded preview", got)
	}
	if cs.dismissedPreview.Get() != "" {
		t.Fatal("sending kept the dismissed link")
	}
	if got := cs.takeLinkPreviews("now https://example.org/c"); got != nil {
		t.Fatalf("takeLinkPreviews = %v, want none for a preview of a link no longer in the draft", got)
	}
}

func TestStablePreviewKeyKeepsLoadAcrossEqualKeys(t *testing.T) {
	var text *core.Signal[string]
	var loads atomic.Int32
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		text = core.NewSignal(cx, "see https://example.org/a")
		key := stablePreviewKey(cx, func() (urlPreviewKey, bool) {
			return urlPreviewKey{url: matrix.LinkPreviewCandidate(text.Get())}, true
		})
		core.NewResource(cx, key, func(context.Context, urlPreviewKey, core.ResourceInfo) (int, error) {
			loads.Add(1)
			return 0, nil
		})
		return core.View{}
	})
	waitUntil(t, app, "first load", func() bool { return loads.Load() == 1 })
	text.Set("see https://example.org/a and more")
	app.Settle()
	if n := loads.Load(); n != 1 {
		t.Fatalf("loads = %d after typing past the link, want 1", n)
	}
	text.Set("see https://example.org/b")
	waitUntil(t, app, "reload for the new link", func() bool { return loads.Load() == 2 })
}
