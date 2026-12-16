/*
 * stream-share is a project to efficiently share the use of an IPTV service.
 * Copyright (C) 2025  Lucas Duport
 *
 * This program is free software: you can redistribute it and/or modify
 * it under the terms of the GNU General Public License as published by
 * the Free Software Foundation, either version 3 of the License, or
 * (at your option) any later version.
 *
 * This program is distributed in the hope that it will be useful,
 * but WITHOUT ANY WARRANTY; without even the implied warranty of
 * MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
 * GNU General Public License for more details.
 *
 * You should have received a copy of the GNU General Public License
 * along with this program.  If not, see <https://www.gnu.org/licenses/>.
 */

package server

import (
	"fmt"
	"net/http"
	"os"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/lucasduport/stream-share/pkg/utils"
)

// prepareVODHeaders returns a clean set of headers for strict VOD providers.
func prepareVODHeaders(ctx *gin.Context) http.Header {
	clean := http.Header{}
	// Accept
	if v := ctx.Request.Header.Get("Accept"); v != "" {
		clean.Set("Accept", v)
	} else {
		clean.Set("Accept", "*/*")
	}
	// Accept-Language
	if v := ctx.Request.Header.Get("Accept-Language"); v != "" {
		clean.Set("Accept-Language", v)
	} else {
		clean.Set("Accept-Language", utils.GetLanguageHeader())
	}
	// Range — only forward if the client actually sent it; do not inject bytes=0- because
	// that forces a 206 response which may lack a Content-Range total, leaving the player
	// unable to determine file size and triggering avformat errors.
	if v := ctx.Request.Header.Get("Range"); v != "" {
		clean.Set("Range", v)
	}
	// Connection
	clean.Set("Connection", "keep-alive")
	// UA and encoding
	clean.Set("User-Agent", utils.GetIPTVUserAgent())
	clean.Set("Accept-Encoding", "identity")
	return clean
}

// isVODPath reports whether the given URL path likely targets VOD content
// (movie or series) based on known path segments or file extensions.
func isVODPath(p string) bool {
	lp := strings.ToLower(p)
	// Live, timeshift, and HLS are never VOD even if they end in .ts
	if strings.Contains(lp, "/live/") || strings.Contains(lp, "/timeshift/") ||
		strings.Contains(lp, "/hls/") || strings.Contains(lp, "/hlsr/") || strings.Contains(lp, "/play/") {
		return false
	}
	if strings.Contains(lp, "/movie/") || strings.Contains(lp, "/series/") {
		return true
	}
	switch strings.ToLower(path.Ext(lp)) {
	case ".mp4", ".mkv", ".ts":
		return true
	default:
		return false
	}
}

// contentTypeForPath maps a file extension or known path to an appropriate
// Content-Type value for streaming responses.
func contentTypeForPath(p string) string {
	lp := strings.ToLower(p)
	ext := strings.ToLower(path.Ext(lp))
	if strings.Contains(lp, "/live/") || ext == ".ts" {
		return "video/mp2t"
	}
	switch ext {
	case ".m3u8":
		return "application/vnd.apple.mpegurl"
	case ".mp4":
		return "video/mp4"
	case ".mkv":
		return "video/x-matroska"
	default:
		return "application/octet-stream"
	}
}

// mediaNoStore marks a media response as not to be stored by intermediaries.
// A caching CDN in front of the server (e.g. one that caches .mkv/.mp4 by
// extension) otherwise turns a player's Range request into a full-object fetch
// from this server and makes the player wait for the CDN to fill its cache up
// to the requested bytes, which defeats progressive serving and seeking. The
// URLs also embed viewer credentials, which must not key a shared cache.
func mediaNoStore(h http.Header) {
	h.Set("Cache-Control", "no-store")
}

// setNoBufferingHeaders configures common headers to minimize intermediary
// buffering and keep the connection alive during long-running streams.
func setNoBufferingHeaders(ctx *gin.Context, contentType string) {
	if contentType != "" {
		ctx.Header("Content-Type", contentType)
	}
	ctx.Header("Cache-Control", "no-store")
	ctx.Header("Pragma", "no-cache")
	ctx.Header("Connection", "keep-alive")
	ctx.Header("X-Accel-Buffering", "no")
}

type values []string

func (vs values) contains(s string) bool {
	for _, v := range vs {
		if v == s {
			return true
		}
	}
	return false
}

// mergeHttpHeader copies headers from src to dst without duplicating identical values.
func mergeHttpHeader(dst, src http.Header) {
	for k, vv := range src {
		for _, v := range vv {
			if values(dst.Values(k)).contains(v) {
				continue
			}
			dst.Add(k, v)
		}
	}
}

// registerVODView creates a synthetic VOD session for /status and watch-history
// tracking. It resolves the best display title (canonical name lookup, then
// fallbackTitle, then streamID), calls RegisterVODView, and returns a cleanup
// func that schedules the grace-period teardown via UnregisterVODView. The
// caller should defer the returned func. No-op when username or streamID is
// empty.
func (c *Config) registerVODView(username, streamID, streamType, fallbackTitle string) func() {
	if c.sessionManager == nil || username == "" || streamID == "" {
		return func() {}
	}
	label := fallbackTitle
	if name, ok := c.titleAtStartBounded(username, streamID, streamType); ok && strings.TrimSpace(name) != "" {
		label = name
	}
	if strings.TrimSpace(label) == "" {
		label = streamID
	}
	// A playback issues many Range requests (open, index near the end, seeks):
	// announce the view once, on the request that starts it.
	if c.sessionManager.HasVODViewer(username, streamID) {
		utils.DebugLog("VOD %s request: %s for user %s", streamType, label, utils.MaskString(username))
	} else {
		utils.InfoLog("VOD %s started: %s for user %s", streamType, label, utils.MaskString(username))
	}
	c.sessionManager.RegisterVODView(username, streamID, streamType, label)
	return func() { c.sessionManager.UnregisterVODView(username, streamID) }
}

// titleWaitAtStart bounds how long a VOD request waits for its title before
// serving: resolving one can take a provider round trip (get_vod_info), and a
// playback must not wait on the provider just to name itself in logs.
const titleWaitAtStart = time.Second

// titleResolving tracks the background title resolutions running, per
// normalized stream id, so the many Range requests of one playback start one.
var titleResolving sync.Map // id -> chan struct{} (closed when done)

// titleAtStartBounded is resolveTitleAtStart for request paths: a title known
// locally is returned at once; otherwise the resolution runs in the background
// and is waited for at most titleWaitAtStart. A title that lands later still
// reaches the view's session and history row through UpdateVODViewTitle.
func (c *Config) titleAtStartBounded(username, streamID, streamType string) (string, bool) {
	if streamType != "movie" && streamType != "series" {
		return c.resolveTitleAtStart(streamID, streamType) // no provider call
	}
	if name, ok := c.getChannelNameByID(streamID); ok && strings.TrimSpace(name) != "" {
		return name, true
	}
	if title, done := titleResolvedLookup(streamID); done {
		return title, title != ""
	}
	if name, ok := vodNameCached(streamID); ok {
		return name, true
	}

	id := normalizeStreamID(streamID)
	ch := make(chan struct{})
	if v, running := titleResolving.LoadOrStore(id, ch); running {
		ch = v.(chan struct{})
	} else {
		go func() {
			defer func() {
				titleResolving.Delete(id)
				close(ch)
			}()
			if name, ok := c.resolveTitleAtStart(streamID, streamType); ok && c.sessionManager != nil {
				c.sessionManager.UpdateVODViewTitle(username, streamID, strings.TrimSpace(name))
			}
		}()
	}
	select {
	case <-ch:
	case <-time.After(titleWaitAtStart):
		return "", false
	}
	if title, done := titleResolvedLookup(streamID); done {
		return title, title != ""
	}
	return vodNameCached(streamID)
}

// serveLocalFileRange serves a local file with HTTP Range support for seamless seeking.
// Uses http.ServeContent, which handles Range parsing, conditional requests
// (If-Modified-Since / If-None-Match → 304), ETag generation, and HEAD for free.
// If asAttachment is true, a Content-Disposition header will be set using filename.
// Requests asking for more than maxServeRanges ranges are rejected up front
// (see range_guard.go), before the file is opened.
func serveLocalFileRange(ctx *gin.Context, filePath string, contentType string, filename string, asAttachment bool) {
	if rejectExcessiveRanges(ctx) {
		return
	}
	f, err := os.Open(filePath)
	if err != nil {
		ctx.Status(http.StatusNotFound)
		return
	}
	defer func() { _ = f.Close() }()

	fi, err := f.Stat()
	if err != nil || fi.IsDir() {
		ctx.Status(http.StatusNotFound)
		return
	}

	if contentType != "" {
		ctx.Header("Content-Type", contentType)
	}
	ctx.Header("X-Accel-Buffering", "no")
	mediaNoStore(ctx.Writer.Header())
	if asAttachment {
		if filename == "" {
			filename = path.Base(filePath)
		}
		ctx.Header("Content-Disposition", fmt.Sprintf("attachment; filename=\"%s\"", filename))
	}

	http.ServeContent(ctx.Writer, ctx.Request, path.Base(filePath), fi.ModTime(), f)
}
