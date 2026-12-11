// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"maunium.net/go/mautrix/event"

	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/state"
)

// composerLinkPreviewDelay lets typing settle before a draft's link goes to
// the homeserver, so half-typed URLs are not fetched.
const composerLinkPreviewDelay = 600 * time.Millisecond

// composerLinkPreview fetches the preview for the draft's first link and
// shows it above the input with a button to leave it out. A send bundles
// it only once it has loaded; a slow page never holds a message back.
func (a *App) composerLinkPreview(cx *core.Scope, cs *composerState) core.Node {
	key := stablePreviewKey(cx, func() (urlPreviewKey, bool) {
		_ = a.rev.Get()
		rid := a.selectedRoom.Get()
		u := matrix.LinkPreviewCandidate(cs.text.Get())
		if rid == "" || u == "" || u == cs.dismissedPreview.Get() || a.matrix == nil || !a.matrix.URLPreviewsAllowed(rid) {
			return urlPreviewKey{}, false
		}
		return urlPreviewKey{room: rid, url: u}, true
	})
	fetched := core.NewResource(cx, key, func(ctx context.Context, k urlPreviewKey, _ core.ResourceInfo) (*event.BeeperLinkPreview, error) {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(composerLinkPreviewDelay):
		}
		return a.matrix.LinkPreviewForSend(ctx, k.room, k.url)
	})
	cs.linkPreview = func() *event.BeeperLinkPreview {
		k, ok := key()
		if !ok {
			return nil
		}
		if p, ok := fetched.Get(); ok && p != nil && p.MatchedURL == k.url {
			return p
		}
		return nil
	}
	previewAt := func() *state.LinkPreview { return matrix.LinkPreviewState(cs.linkPreview()) }
	return core.Show{
		When: func() bool { return previewAt() != nil },
		Then: func(cx *core.Scope) core.Node {
			summary := a.linkPreviewSummary(previewAt, func() bool { return true })
			dismiss := core.View{
				LabelFunc: func() string { return locales.ChatRemoveLinkPreview(cx) },
				Tooltip:   a.tooltipFunc(func() string { return locales.ChatRemoveLinkPreview(cx) }),
				OnPress: func(core.PressEvent) {
					if p := previewAt(); p != nil {
						cs.dismissedPreview.Set(p.URL)
					}
				},
				StyleFunc: func() core.Style {
					return core.Style{
						Width:          core.Pt(24),
						Height:         core.Pt(24),
						FlexShrink:     core.NoShrink,
						CornerRadius:   999,
						AlignItems:     core.AlignCenter,
						JustifyContent: core.JustifyCenter,
						Cursor:         core.CursorPointer,
						Hover:          &core.Style{Background: a.palette().HoverBG},
					}
				},
				Children: []core.Node{
					core.Icon{
						SVG: lucide.X(),
						StyleFunc: func() core.Style {
							return core.Style{FontSize: 13, Color: a.palette().Subtext0}
						},
					},
				},
			}
			return core.View{
				TestID: "composer-link-preview",
				StyleFunc: func() core.Style {
					p := a.palette()
					return core.Style{
						Height:      core.Pt(linkPreviewCardHeight),
						Direction:   core.Row,
						AlignItems:  core.AlignCenter,
						Gap:         10,
						Padding:     edgesXY(12, 7),
						Background:  p.SidebarBG,
						Borders:     core.Edges{Bottom: 1},
						BorderColor: p.Hairline,
					}
				},
				Children: append(summary, dismiss),
			}
		},
	}
}
