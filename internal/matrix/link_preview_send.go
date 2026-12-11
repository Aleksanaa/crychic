// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"bytes"
	"context"
	"image"

	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

const rehostedPreviewImagesMax = 64

type rehostKey struct {
	mxc     id.ContentURIString
	encrypt bool
}

type rehostedImage struct {
	mxc  id.ContentURIString
	file *event.EncryptedFileInfo
	mime string
	w, h int
}

// LinkPreviewCandidate returns the link in a draft that a sent message would
// carry a preview for.
func LinkPreviewCandidate(body string) string {
	return previewCandidateURL(string(event.MsgText), body)
}

// LinkPreviewForSend returns the preview to bundle with a message linking
// rawURL in roomID, or nil when there is none or previews are not allowed
// there. Its image is uploaded again, encrypted in encrypted rooms, because
// the server's preview copy is unencrypted and may expire.
func (s *Service) LinkPreviewForSend(ctx context.Context, roomID id.RoomID, rawURL string) (*event.BeeperLinkPreview, error) {
	p, err := s.URLPreview(ctx, roomID, rawURL)
	if err != nil || p == nil {
		return nil, err
	}
	out := &event.BeeperLinkPreview{
		MatchedURL: p.URL,
		LinkPreview: event.LinkPreview{
			Title:       p.Title,
			Description: p.Description,
			SiteName:    p.SiteName,
		},
	}
	if p.ImageMXC == "" || s.media == nil {
		return out, nil
	}
	img, err := s.rehostPreviewImage(ctx, p.ImageMXC, s.IsRoomEncrypted(ctx, roomID))
	if err != nil {
		if ctx.Err() != nil {
			// The draft's link changed; nobody will send this preview.
			return nil, ctx.Err()
		}
		s.log.Warn().Err(err).Str("url", rawURL).Msg("Failed to upload link preview image")
		return out, nil
	}
	out.ImageType = img.mime
	out.ImageWidth = event.IntOrString(img.w)
	out.ImageHeight = event.IntOrString(img.h)
	if img.file != nil {
		out.ImageEncryption = img.file
	} else {
		out.ImageURL = img.mxc
	}
	return out, nil
}

func (s *Service) rehostPreviewImage(ctx context.Context, src id.ContentURIString, encrypt bool) (rehostedImage, error) {
	key := rehostKey{src, encrypt}
	s.mu.Lock()
	if s.rehostedPreviewImages == nil {
		s.rehostedPreviewImages = newLRUCache[rehostKey, rehostedImage](rehostedPreviewImagesMax)
	}
	img, ok := s.rehostedPreviewImages.get(key)
	s.mu.Unlock()
	if ok {
		return img, nil
	}
	raw, mime, err := s.media.FetchOriginalBytes(ctx, src, nil)
	if err != nil {
		return rehostedImage{}, err
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		return rehostedImage{}, err
	}
	img = rehostedImage{mime: mime, w: cfg.Width, h: cfg.Height}
	if t := makeThumbnail(raw); t != nil {
		raw, img.mime, img.w, img.h = t.data, t.mime, t.width, t.height
	}
	img.mxc, img.file, err = s.media.uploadBytes(ctx, raw, img.mime, encrypt)
	if err != nil {
		return rehostedImage{}, err
	}
	s.mu.Lock()
	s.rehostedPreviewImages.put(key, img, 0)
	s.mu.Unlock()
	return img, nil
}

// LinkPreviewState converts a bundled preview for display.
func LinkPreviewState(b *event.BeeperLinkPreview) *state.LinkPreview {
	if b == nil {
		return nil
	}
	p := linkPreviewFromEvent(&b.LinkPreview, b.MatchedURL)
	if p == nil {
		return nil
	}
	if enc := b.ImageEncryption; enc != nil && enc.URL != "" {
		p.ImageFile = enc
		p.ImageMXC = enc.URL
	}
	return p
}
