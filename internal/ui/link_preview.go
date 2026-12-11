// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"net/url"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/state"
)

const (
	// linkPreviewCardHeight is fixed so a card never changes its row's
	// height once shown: long titles and descriptions truncate instead.
	linkPreviewCardHeight  = core.Points(64)
	linkPreviewMarginTop   = core.Points(4)
	linkPreviewMarginBelow = core.Points(2)
	linkPreviewRowHeight   = linkPreviewCardHeight + linkPreviewMarginTop + linkPreviewMarginBelow
	linkPreviewThumbSize   = core.Points(48)
)

// linkPreviewOf returns the preview the sender bundled with m. It is known
// before m is laid out, unlike one fetched from the homeserver.
func linkPreviewOf(m *state.Message) *state.LinkPreview {
	if m == nil || m.IsRedacted {
		return nil
	}
	return m.LinkPreview
}

func linkPreviewHost(p *state.LinkPreview) string {
	if u, err := url.Parse(p.URL); err == nil {
		return u.Host
	}
	return ""
}

type urlPreviewKey struct {
	room id.RoomID
	url  string
}

// urlPreviewKey names the homeserver preview to fetch for m, if any.
func (a *App) urlPreviewKey(m *state.Message) (urlPreviewKey, bool) {
	_ = a.rev.Get()
	if m == nil || m.IsRedacted || m.LinkPreview != nil || m.PreviewURL == "" || a.matrix == nil {
		return urlPreviewKey{}, false
	}
	if !a.matrix.URLPreviewsAllowed(m.RoomID) {
		return urlPreviewKey{}, false
	}
	return urlPreviewKey{room: m.RoomID, url: m.PreviewURL}, true
}

// stablePreviewKey memoizes key, so a resource loading from it restarts
// only when the link changes. Without it every store revision or keystroke
// would cancel the fetch in flight, image upload included.
func stablePreviewKey(cx *core.Scope, key func() (urlPreviewKey, bool)) func() (urlPreviewKey, bool) {
	type keyed struct {
		key urlPreviewKey
		ok  bool
	}
	memo := core.NewMemo(cx, func() keyed {
		k, ok := key()
		return keyed{k, ok}
	})
	return func() (urlPreviewKey, bool) {
		v := memo.Get()
		return v.key, v.ok
	}
}

// linkPreviewCard shows a message's link preview under its body: the one
// the sender bundled, else one fetched from the homeserver. The second line
// is the description, else the site name; the last line is the host the
// card opens, which a preview cannot fake.
func (a *App) linkPreviewCard(cx *core.Scope, msgAt func() *state.Message) core.Node {
	fetched := core.NewResource(cx,
		stablePreviewKey(cx, func() (urlPreviewKey, bool) { return a.urlPreviewKey(msgAt()) }),
		func(ctx context.Context, k urlPreviewKey, _ core.ResourceInfo) (*state.LinkPreview, error) {
			return a.matrix.URLPreview(ctx, k.room, k.url)
		},
	)
	previewAt := func() *state.LinkPreview {
		m := msgAt()
		if p := linkPreviewOf(m); p != nil {
			return p
		}
		k, ok := a.urlPreviewKey(m)
		if !ok {
			return nil
		}
		if p, ok := fetched.Get(); ok {
			if p != nil && p.URL == k.url {
				return p
			}
			return nil
		}
		// The fetch has not reported yet; a cached preview shows on the first
		// frame instead of growing the row a frame later.
		return a.matrix.PeekURLPreview(m)
	}
	return core.Show{
		When: func() bool { return previewAt() != nil },
		Then: func(cx *core.Scope) core.Node {
			target := func() string {
				if p := previewAt(); p != nil {
					return p.URL
				}
				return ""
			}
			return core.View{
				TestID:    "link-preview",
				LabelFunc: func() string { return linkPreviewTitle(previewAt()) },
				Tooltip:   a.tooltipFunc(func() string { return formatLinkHoverTooltip(locales.For(cx), target()) }),
				OnPress: func(core.PressEvent) {
					if u := target(); u != "" {
						cx.OpenURL(u, nil)
					}
				},
				StyleFunc: func() core.Style {
					p := a.palette()
					return core.Style{
						Width:        core.Pct(100),
						MaxWidth:     core.Pt(360),
						Height:       core.Pt(linkPreviewCardHeight),
						Direction:    core.Row,
						AlignItems:   core.AlignCenter,
						Gap:          10,
						Padding:      edgesXY(8, 7),
						Margin:       core.Edges{Top: linkPreviewMarginTop, Bottom: linkPreviewMarginBelow},
						CornerRadius: 10,
						Overflow:     core.Hidden,
						Cursor:       core.CursorPointer,
						Background:   p.CardBG,
						BorderWidth:  1,
						BorderColor:  p.CardBorder,
						Hover:        &core.Style{Background: p.HoverBG},
					}
				},
				Children: a.linkPreviewSummary(previewAt, func() bool { return a.mediaShown(msgAt()) }),
			}
		},
	}
}

func linkPreviewTitle(p *state.LinkPreview) string {
	if p == nil {
		return ""
	}
	if p.Title != "" {
		return p.Title
	}
	return p.Description
}

// linkPreviewSummary is a preview's thumbnail, when it has one and
// showImage allows it, beside its title, detail and host lines. The detail
// is the description, else the site name; the host is the one the link
// opens, which a preview cannot fake.
func (a *App) linkPreviewSummary(previewAt func() *state.LinkPreview, showImage func() bool) []core.Node {
	field := func(get func(*state.LinkPreview) string) func() string {
		return func() string {
			if p := previewAt(); p != nil {
				return get(p)
			}
			return ""
		}
	}
	title := field(linkPreviewTitle)
	detail := field(func(p *state.LinkPreview) string {
		if p.Title != "" && p.Description != "" {
			return p.Description
		}
		return p.SiteName
	})
	host := field(linkPreviewHost)
	imageRef := func() matrix.MediaRef {
		p := previewAt()
		if p == nil || p.ImageMXC == "" || !showImage() {
			return matrix.MediaRef{}
		}
		return matrix.MediaRef{MXC: p.ImageMXC, File: p.ImageFile, MIME: p.ImageMime, Use: matrix.MediaInline, Size: int(linkPreviewThumbSize) * 2}
	}
	text := func(content func() string, style func() core.Style) core.Node {
		return core.Text{ContentFunc: content, MaxLines: 1, StyleFunc: style}
	}
	return []core.Node{
		core.Show{
			When: func() bool { return imageRef().MXC != "" },
			Then: func(cx *core.Scope) core.Node {
				picture := a.trackMedia(cx, imageRef, nil)
				return core.View{
					StyleFunc: func() core.Style {
						return core.Style{
							Width:          core.Pt(linkPreviewThumbSize),
							Height:         core.Pt(linkPreviewThumbSize),
							FlexShrink:     core.NoShrink,
							CornerRadius:   6,
							Overflow:       core.Hidden,
							Background:     a.palette().HoverBG,
							AlignItems:     core.AlignCenter,
							JustifyContent: core.JustifyCenter,
						}
					},
					Children: []core.Node{
						picture.View(mediaViewSpec{
							Fit:   core.Cover,
							Style: fillBox,
							Placeholder: func(*core.Scope) core.Node {
								return core.Icon{
									SVG: lucide.Link(),
									StyleFunc: func() core.Style {
										return core.Style{FontSize: 18, Color: a.palette().Overlay0}
									},
								}
							},
						}),
					},
				}
			},
		},
		core.View{
			Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Gap: 1},
			Children: []core.Node{
				text(title, func() core.Style {
					return core.Style{FontSize: 13.5, FontWeight: core.FontWeightSemibold, Color: a.palette().Text}
				}),
				core.Show{
					When: func() bool { return detail() != "" },
					Then: func(*core.Scope) core.Node {
						return text(detail, func() core.Style {
							return core.Style{FontSize: 12.5, Color: a.palette().Subtext1}
						})
					},
				},
				text(host, func() core.Style {
					return core.Style{FontSize: 12, Color: a.palette().Subtext0}
				}),
			},
		},
	}
}
