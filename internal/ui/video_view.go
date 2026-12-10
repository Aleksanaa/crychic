// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"fmt"
	"runtime"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/matrix"
)

// formatVideoDuration writes d as a player does: m:ss, or h:mm:ss from an
// hour on.
func formatVideoDuration(d time.Duration) string {
	s := int64(d.Round(time.Second) / time.Second)
	if s >= 3600 {
		return fmt.Sprintf("%d:%02d:%02d", s/3600, s/60%60, s%60)
	}
	return fmt.Sprintf("%d:%02d", s/60, s%60)
}

// videoBadges marks a video's thumbnail with a play button in its middle
// and, when known, its length in a corner. Presses reach the thumbnail.
// The thumbnail's box must be positioned.
func (a *App) videoBadges(duration func() time.Duration, playSize core.Points) core.Node {
	return core.Group{
		core.View{
			PointerEvents: core.PointerEventsNone,
			Style: core.Style{
				Position:       core.Absolute,
				Top:            core.Pt(0),
				Left:           core.Pt(0),
				Width:          core.Pct(100),
				Height:         core.Pct(100),
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
			},
			Children: []core.Node{
				core.View{
					StyleFunc: func() core.Style {
						return core.Style{
							Width:          core.Pt(playSize),
							Height:         core.Pt(playSize),
							CornerRadius:   999,
							Background:     a.palette().PopoverBG,
							AlignItems:     core.AlignCenter,
							JustifyContent: core.JustifyCenter,
						}
					},
					Children: []core.Node{
						core.Icon{
							SVG: lucide.Play(),
							StyleFunc: func() core.Style {
								return core.Style{FontSize: playSize * 0.45, Color: a.palette().Text}
							},
						},
					},
				},
			},
		},
		core.Show{
			When: func() bool { return duration() > 0 },
			Then: func(*core.Scope) core.Node {
				return core.View{
					PointerEvents: core.PointerEventsNone,
					StyleFunc: func() core.Style {
						return core.Style{
							Position:     core.Absolute,
							Right:        core.Pt(6),
							Bottom:       core.Pt(6),
							Padding:      edgesXY(6, 2),
							CornerRadius: 6,
							Background:   a.palette().PopoverBG,
						}
					},
					Children: []core.Node{
						core.Text{
							ContentFunc: func() string { return formatVideoDuration(duration()) },
							StyleFunc: func() core.Style {
								return core.Style{
									FontSize:    11.5,
									FontWeight:  core.FontWeightMedium,
									FontVariant: core.FontTabularNums,
									Color:       a.palette().Text,
								}
							},
						},
					},
				}
			},
		},
	}
}

// videoHeadersSupported reports whether core.Video sends request headers
// here, which streaming from the homeserver needs.
var videoHeadersSupported = runtime.GOOS == "linux" || runtime.GOOS == "darwin" ||
	runtime.GOOS == "ios" || runtime.GOOS == "android"

// videoSource is where the player opens a video: its local copy, or a
// stream from the homeserver. It keeps the upload it answers, since a
// resource keeps its last value after its source changes.
type videoSource struct {
	mxc     id.ContentURIString
	path    string
	url     string
	headers map[string]string
}

// videoLoad is a video to open and whether it may stream.
type videoLoad struct {
	ref    matrix.FileRef
	stream bool
}

// videoDownload is how much of a video's local copy has arrived.
type videoDownload struct {
	mxc        id.ContentURIString
	downloaded int64
	total      int64
}

// videoStage plays the media viewer's video. An unencrypted video streams
// from the homeserver where the player can authenticate; otherwise, or when
// streaming fails, it plays from a local copy in the media cache, with its
// thumbnail and the copy's progress shown until the copy is whole.
// openExternally hands the video to another app when it cannot play.
func (a *App) videoStage(cx *core.Scope, onLayout func(core.Bounds), openExternally func()) core.Node {
	target := func() *lightboxTarget {
		if t := a.lightbox.Get(); t != nil && t.IsVideo && t.MXC != "" {
			return t
		}
		return nil
	}
	download := core.NewSignal(cx, videoDownload{})
	// streamFailed names the video the player could not stream, and
	// playFailed the one it refused to play from its local copy.
	streamFailed := core.NewSignal[id.ContentURIString](cx, "")
	playFailed := core.NewSignal[id.ContentURIString](cx, "")
	cx.Effect(func() {
		if target() == nil {
			streamFailed.Set("")
			playFailed.Set("")
		}
	})

	fileRes := core.NewResource(
		cx,
		func() (videoLoad, bool) {
			t := target()
			if t == nil || a.matrix == nil {
				return videoLoad{}, false
			}
			return videoLoad{
				ref:    matrix.FileRef{MXC: t.MXC, File: t.EncFile, Name: t.Filename, MIME: t.MIME, Size: t.Size},
				stream: videoHeadersSupported && streamFailed.Get() != t.MXC,
			}, true
		},
		func(ctx context.Context, load videoLoad, _ core.ResourceInfo) (videoSource, error) {
			media := a.matrix.Media()
			mxc := load.ref.MXC
			if path, ok := media.CachedMediaFile(ctx, mxc); ok {
				return videoSource{mxc: mxc, path: path}, nil
			}
			if load.stream {
				if url, headers, ok := media.StreamSource(ctx, load.ref); ok {
					return videoSource{mxc: mxc, url: url, headers: headers}, nil
				}
			}
			path, err := media.MediaFile(ctx, load.ref, func(downloaded, total int64) {
				cx.Post(func() { download.Set(videoDownload{mxc: mxc, downloaded: downloaded, total: total}) })
			})
			return videoSource{mxc: mxc, path: path}, err
		},
	)
	source := func() (videoSource, bool) {
		t := target()
		if src, ok := fileRes.Get(); ok && t != nil && src.mxc == t.MXC && (src.path != "" || src.url != "") {
			return src, true
		}
		return videoSource{}, false
	}
	streaming := func() bool {
		src, _ := source()
		return src.url != ""
	}
	downloadErr := func() error {
		if target() == nil || fileRes.Loading() {
			return nil
		}
		return fileRes.Err()
	}
	failed := func() bool {
		t := target()
		return t != nil && (playFailed.Get() == t.MXC || downloadErr() != nil)
	}
	progress := func() (float32, bool) {
		t := target()
		d := download.Get()
		if t == nil || d.mxc != t.MXC || d.total <= 0 {
			return 0, false
		}
		return min(float32(d.downloaded)*100/float32(d.total), 100), true
	}
	thumb := a.trackMedia(cx, func() matrix.MediaRef {
		if t := target(); t != nil {
			return t.Thumb
		}
		return matrix.MediaRef{}
	}, nil)

	return core.View{
		OnLayout: onLayout,
		StyleFunc: func() core.Style {
			return core.Style{
				Width:          core.Pct(100),
				Height:         core.Pct(100),
				Position:       core.Relative,
				Overflow:       core.Hidden,
				Background:     a.palette().RailBG,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
			}
		},
		Children: []core.Node{
			core.Show{
				When: func() bool {
					_, ok := source()
					return ok && !failed()
				},
				Then: func(*core.Scope) core.Node {
					// A stream and a local copy mount apart: a video copies its
					// headers when it mounts.
					return core.Show{
						When: streaming,
						Then: func(*core.Scope) core.Node {
							src, _ := source()
							return core.Video{
								SourceFunc: func() string { src, _ := source(); return src.url },
								Headers:    src.headers,
								Controls:   true,
								ResizeMode: core.Contain,
								Style:      fillBox,
								OnError: func(error) {
									if t := target(); t != nil {
										streamFailed.Set(t.MXC)
									}
								},
							}
						},
						Else: func(*core.Scope) core.Node {
							return core.Video{
								SourceFunc: func() string { src, _ := source(); return src.path },
								Controls:   true,
								ResizeMode: core.Contain,
								Style:      fillBox,
								OnError: func(error) {
									if t := target(); t != nil {
										playFailed.Set(t.MXC)
									}
								},
							}
						},
					}
				},
				Else: func(*core.Scope) core.Node {
					return core.Show{
						When: failed,
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								Style: core.Style{AlignItems: core.AlignCenter, Gap: 12, Padding: core.All(24)},
								Children: []core.Node{
									a.adwStatusPageFunc(cx, lucide.VideoOff, func() string { return locales.ModalVideoFailed(cx) }, func() string {
										return formatMatrixError(locales.For(cx), downloadErr())
									}),
									a.adwCompactButton(cx, func() string { return locales.AttachOpenInAppLower(cx) }, adwButtonRegular, openExternally),
								},
							}
						},
						Else: func(*core.Scope) core.Node {
							return core.Group{
								thumb.View(mediaViewSpec{
									Fit:   core.Contain,
									Style: core.Style{Width: core.Pct(100), Height: core.Pct(100), Opacity: core.Alpha(0.5)},
								}),
								core.View{
									PointerEvents: core.PointerEventsNone,
									Style: core.Style{
										Position:       core.Absolute,
										Top:            core.Pt(0),
										Left:           core.Pt(0),
										Width:          core.Pct(100),
										Height:         core.Pct(100),
										AlignItems:     core.AlignCenter,
										JustifyContent: core.JustifyCenter,
									},
									Children: []core.Node{
										nsui.ProgressRing{
											Value:         func() float32 { pct, _ := progress(); return pct },
											Indeterminate: func() bool { _, known := progress(); return !known },
											Size:          36,
											LineWidth:     3,
											Tint:          func() core.Color { return a.palette().Blue },
										},
									},
								},
							}
						},
					}
				},
			},
		},
	}
}
