// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/tidwall/gjson"
	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/state"
)

const (
	linkPreviewCacheMax = 2048
	linkPreviewCacheTTL = 7 * 24 * time.Hour
	linkPreviewTimeout  = 15 * time.Second
)

// URLPreviewsAllowed reports whether links in roomID may be sent to the
// homeserver for previews: the server offers them, the user has not turned
// them off, and encrypted rooms are opted in separately because the server
// would learn links it otherwise cannot read.
func (s *Service) URLPreviewsAllowed(roomID id.RoomID) bool {
	var encrypted bool
	if s.store != nil {
		s.store.WithRLock(func(st *state.Store) {
			if r := st.Rooms[roomID]; r != nil {
				encrypted = r.IsEncrypted
			}
		})
	}
	var prefs config.Preferences
	if s.prefs != nil {
		prefs = s.prefs.Get()
	}
	return urlPreviewsAllowed(s.ServerCapabilities(), prefs, encrypted)
}

func urlPreviewsAllowed(caps ServerCapabilities, prefs config.Preferences, encrypted bool) bool {
	if !caps.PreviewURLEnabled || prefs.DisableURLPreviews {
		return false
	}
	return !encrypted || prefs.URLPreviewsInEncrypted
}

// PeekURLPreview returns a cached homeserver preview for m without
// fetching, so the timeline can reserve its height before the row mounts.
// It skips the room's encryption check to stay off the store lock; a wrong
// guess only costs one re-measure.
func (s *Service) PeekURLPreview(m *state.Message) *state.LinkPreview {
	if m == nil || m.IsRedacted || m.LinkPreview != nil || m.PreviewURL == "" {
		return nil
	}
	if !s.ServerCapabilities().PreviewURLEnabled || (s.prefs != nil && s.prefs.Get().DisableURLPreviews) {
		return nil
	}
	s.mu.Lock()
	p, _ := s.linkPreviewCacheLocked().peek(m.PreviewURL)
	s.mu.Unlock()
	return p
}

// URLPreview returns the homeserver's preview of rawURL as posted in
// roomID, or nil when the page has none or previews are not allowed there.
// Results, including misses, are cached and persisted so rows keep their
// height across restarts.
func (s *Service) URLPreview(ctx context.Context, roomID id.RoomID, rawURL string) (*state.LinkPreview, error) {
	if rawURL == "" || !s.URLPreviewsAllowed(roomID) {
		return nil, nil
	}
	s.mu.Lock()
	cached, ok := s.linkPreviewCacheLocked().get(rawURL)
	s.mu.Unlock()
	if ok {
		return cached, nil
	}
	v, err, _ := s.linkPreviewGroup.Do(rawURL, func() (any, error) {
		return s.fetchURLPreview(ctx, rawURL)
	})
	if err != nil {
		return nil, err
	}
	return v.(*state.LinkPreview), nil
}

func (s *Service) fetchURLPreview(ctx context.Context, rawURL string) (*state.LinkPreview, error) {
	if s.client == nil || s.client.Client == nil {
		return nil, nil
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), linkPreviewTimeout)
	defer cancel()
	resp, err := s.client.Client.GetURLPreview(mautrix.WithMaxRetries(ctx, 0), rawURL, false)
	var preview *state.LinkPreview
	switch {
	case err == nil:
		preview = linkPreviewFromEvent(resp, rawURL)
	case !isPreviewMiss(err):
		return nil, err
	}
	s.mu.Lock()
	s.linkPreviewCacheLocked().put(rawURL, preview, 0)
	db := s.sqlDB
	s.mu.Unlock()
	if err := saveURLPreviewDB(ctx, db, rawURL, preview, time.Now()); err != nil {
		s.log.Warn().Err(err).Msg("Failed to persist link preview")
	}
	return preview, nil
}

func ensureURLPreviewSchema(ctx context.Context, db *sql.DB) error {
	if db == nil {
		return nil
	}
	// preview is NULL for URLs known to have no preview.
	_, err := db.ExecContext(ctx, `
		CREATE TABLE IF NOT EXISTS crychic_url_previews (
			url        TEXT PRIMARY KEY,
			preview    TEXT,
			fetched_at INTEGER NOT NULL
		);
	`)
	return err
}

func saveURLPreviewDB(ctx context.Context, db *sql.DB, rawURL string, p *state.LinkPreview, at time.Time) error {
	if db == nil {
		return nil
	}
	var data sql.NullString
	if p != nil {
		raw, err := json.Marshal(p)
		if err != nil {
			return err
		}
		data = sql.NullString{String: string(raw), Valid: true}
	}
	_, err := db.ExecContext(ctx,
		`INSERT INTO crychic_url_previews (url, preview, fetched_at) VALUES (?, ?, ?)
		 ON CONFLICT(url) DO UPDATE SET preview = excluded.preview, fetched_at = excluded.fetched_at`,
		rawURL, data, at.UnixMilli(),
	)
	return err
}

// loadURLPreviewsDB drops expired rows and returns the newest ones that fit
// the memory cache, oldest first so the newest end up most recently used.
func loadURLPreviewsDB(ctx context.Context, db *sql.DB, now time.Time) ([]string, []*state.LinkPreview, error) {
	if db == nil {
		return nil, nil, nil
	}
	cutoff := now.Add(-linkPreviewCacheTTL).UnixMilli()
	if _, err := db.ExecContext(ctx, `DELETE FROM crychic_url_previews WHERE fetched_at < ?`, cutoff); err != nil {
		return nil, nil, err
	}
	rows, err := db.QueryContext(ctx, `
		SELECT url, preview FROM (
			SELECT url, preview, fetched_at FROM crychic_url_previews ORDER BY fetched_at DESC LIMIT ?
		) ORDER BY fetched_at ASC`, linkPreviewCacheMax)
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = rows.Close() }()
	var urls []string
	var previews []*state.LinkPreview
	for rows.Next() {
		var u string
		var data sql.NullString
		if err := rows.Scan(&u, &data); err != nil {
			return nil, nil, err
		}
		var p *state.LinkPreview
		if data.Valid {
			p = new(state.LinkPreview)
			if json.Unmarshal([]byte(data.String), p) != nil {
				continue
			}
		}
		urls = append(urls, u)
		previews = append(previews, p)
	}
	return urls, previews, rows.Err()
}

func (s *Service) loadURLPreviews(ctx context.Context) {
	urls, previews, err := loadURLPreviewsDB(ctx, s.sqlDB, time.Now())
	if err != nil {
		s.log.Warn().Err(err).Msg("Failed to load link previews")
		return
	}
	s.mu.Lock()
	c := s.linkPreviewCacheLocked()
	for i, u := range urls {
		c.put(u, previews[i], 0)
	}
	s.mu.Unlock()
}

func (s *Service) linkPreviewCacheLocked() *lruCache[string, *state.LinkPreview] {
	if s.linkPreviews == nil {
		s.linkPreviews = newTTLCache[string, *state.LinkPreview](linkPreviewCacheMax, linkPreviewCacheTTL)
	}
	return s.linkPreviews
}

// isPreviewMiss reports whether err is a definitive answer that rawURL has
// no preview, as opposed to a failure worth retrying: the server refused
// (MSC4452's 403), could not fetch the page, or does not implement previews.
func isPreviewMiss(err error) bool {
	if isEndpointUnsupported(err) {
		return true
	}
	var httpErr mautrix.HTTPError
	if !errors.As(err, &httpErr) || httpErr.Response == nil {
		return false
	}
	code := httpErr.Response.StatusCode
	return code >= 400 && code < 500 && code != http.StatusTooManyRequests
}

// parseBundledLinkPreview reads the first usable MSC4095 preview the sender
// bundled in m.url_previews, else in the unstable com.beeper.linkpreviews.
// Only http(s) matched URLs count: the card opens matched_url and shows its
// host, never og:url, so a sender cannot dress one link up as another.
func parseBundledLinkPreview(raw []byte) *state.LinkPreview {
	list := gjson.GetBytes(raw, "m\\.url_previews")
	if !list.IsArray() {
		list = gjson.GetBytes(raw, "com\\.beeper\\.linkpreviews")
	}
	if !list.IsArray() {
		return nil
	}
	var bundled []event.BeeperLinkPreview
	if json.Unmarshal([]byte(list.Raw), &bundled) != nil {
		return nil
	}
	for i := range bundled {
		b := &bundled[i]
		if !isWebURL(b.MatchedURL) {
			continue
		}
		p := linkPreviewFromEvent(&b.LinkPreview, b.MatchedURL)
		if p == nil {
			continue
		}
		if enc := b.ImageEncryption; enc != nil && enc.URL != "" {
			p.ImageFile = enc
			p.ImageMXC = enc.URL
		}
		return p
	}
	return nil
}

// previewCandidateURL picks the first web link in a text message's body
// for the homeserver to preview. Matrix permalinks already render as pills.
func previewCandidateURL(msgType, body string) string {
	switch event.MessageType(msgType) {
	case event.MsgText, event.MsgNotice, event.MsgEmote:
	default:
		return ""
	}
	for _, loc := range PlainURLRe.FindAllStringIndex(body, -1) {
		raw := body[loc[0]:loc[1]]
		if u, err := url.Parse(raw); err == nil && u.Host != "" && !isPermalinkURL(u) {
			return raw
		}
	}
	return ""
}

func isWebURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Host != "" && (u.Scheme == "https" || u.Scheme == "http")
}

// linkPreviewFromEvent keeps a preview only when it has text to show; an
// image alone does not tell the reader what the link is.
func linkPreviewFromEvent(p *event.LinkPreview, matchedURL string) *state.LinkPreview {
	if p == nil {
		return nil
	}
	title := strings.TrimSpace(p.Title)
	desc := strings.TrimSpace(p.Description)
	if title == "" && desc == "" {
		return nil
	}
	return &state.LinkPreview{
		URL:         matchedURL,
		Title:       title,
		Description: desc,
		SiteName:    strings.TrimSpace(p.SiteName),
		ImageMXC:    p.ImageURL,
		ImageMime:   p.ImageType,
		ImageWidth:  int(p.ImageWidth),
		ImageHeight: int(p.ImageHeight),
	}
}
