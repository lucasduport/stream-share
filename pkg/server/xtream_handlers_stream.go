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
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/lucasduport/stream-share/pkg/catchup"
	"github.com/lucasduport/stream-share/pkg/types"
	"github.com/lucasduport/stream-share/pkg/utils"
)

func (c *Config) xtreamApiGet(ctx *gin.Context) {
	// This handler only serves the M3U file; reject pathological range
	// counts before any playlist generation or file work (range_guard.go).
	if rejectExcessiveRanges(ctx) {
		return
	}
	const (
		apiGet = "apiget"
	)

	var (
		extension = ctx.Query("output")
		cacheName = apiGet + extension
	)

	xtreamM3uCacheLock.RLock()
	meta, ok := xtreamM3uCache[cacheName]
	d := time.Since(meta.Time)
	if !ok || d.Hours() >= float64(c.M3UCacheExpiration) {
		log.Printf("[stream-share] %v | %s | xtream cache API m3u file\n", time.Now().Format("2006/01/02 - 15:04:05"), ctx.ClientIP())
		xtreamM3uCacheLock.RUnlock()
		playlist, err := c.xtreamGenerateM3u(ctx, extension)
		if err != nil {
			ctx.AbortWithError(http.StatusInternalServerError, utils.PrintErrorAndReturn(err)) // nolint: errcheck
			return
		}
		if err := c.cacheXtreamM3u(playlist, cacheName); err != nil {
			ctx.AbortWithError(http.StatusInternalServerError, utils.PrintErrorAndReturn(err)) // nolint: errcheck
			return
		}
	} else {
		xtreamM3uCacheLock.RUnlock()
	}

	ctx.Header("Content-Disposition", fmt.Sprintf(`attachment; filename=%q`, c.M3UFileName))
	xtreamM3uCacheLock.RLock()
	path := xtreamM3uCache[cacheName].string
	xtreamM3uCacheLock.RUnlock()
	ctx.Header("Content-Type", "application/octet-stream")

	ctx.File(path)

}

// xtreamStream proxies a live stream through the session manager, which shares a
// single upstream connection across all viewers of the same channel and records
// the session so Discord/status endpoints see the active viewer. With a single
// viewer the multiplexed path applies full back-pressure and behaves like a
// direct proxy; additional viewers reuse the same upstream connection.
func (c *Config) xtreamStream(ctx *gin.Context, oriURL *url.URL) {
	utils.DebugLog("-> Xtream streaming request: %s", c.redactRequestURI(ctx.Request.URL, ctx.FullPath()))
	utils.DebugLog("-> Proxying to Xtream upstream: %s", c.redactRequestURI(oriURL, ""))
	c.multiplexedStream(ctx, oriURL)
}

// rejectFilteredLive answers 404 for a live channel the catalogue filter hides
// from players, so it cannot be played by id either. It only knows ids from
// the cached live catalogue and lets unknown ones through.
func (c *Config) rejectFilteredLive(ctx *gin.Context, id string) bool {
	if c.catalogFilter == nil || !c.liveStreamFiltered(id) {
		return false
	}
	ctx.AbortWithStatus(http.StatusNotFound)
	return true
}

func (c *Config) xtreamStreamHandler(ctx *gin.Context) {
	id := ctx.Param("id")
	if c.rejectFilteredLive(ctx, id) {
		return
	}
	rpURL, err := url.Parse(fmt.Sprintf("%s/%s/%s/%s", c.XtreamBaseURL, c.XtreamUser, c.XtreamPassword, id))
	if err != nil {
		_ = ctx.AbortWithError(http.StatusInternalServerError, utils.PrintErrorAndReturn(err))
		return
	}
	c.xtreamStream(ctx, rpURL)
}

func (c *Config) xtreamStreamLive(ctx *gin.Context) {
	id := ctx.Param("id")
	if c.rejectFilteredLive(ctx, id) {
		return
	}
	rpURL, err := url.Parse(fmt.Sprintf("%s/live/%s/%s/%s", c.XtreamBaseURL, c.XtreamUser, c.XtreamPassword, id))
	if err != nil {
		_ = ctx.AbortWithError(http.StatusInternalServerError, utils.PrintErrorAndReturn(err))
		return
	}
	c.xtreamStream(ctx, rpURL)
}

func (c *Config) xtreamStreamPlay(ctx *gin.Context) {
	token := ctx.Param("token")
	t := ctx.Param("type")
	rpURL, err := url.Parse(fmt.Sprintf("%s/play/%s/%s", c.XtreamBaseURL, token, t))
	if err != nil {
		_ = ctx.AbortWithError(http.StatusInternalServerError, utils.PrintErrorAndReturn(err))
		return
	}
	c.xtreamStream(ctx, rpURL)
}

func (c *Config) xtreamStreamTimeshift(ctx *gin.Context) {
	duration := ctx.Param("duration")
	start := ctx.Param("start")
	idRaw := ctx.Param("id")

	// These become provider URL path segments; "/" or ".." would let a viewer
	// steer the request to another provider endpoint.
	if !isValidStreamID(duration) || !isValidStreamID(start) || !isValidStreamID(idRaw) {
		utils.WarnLog("Timeshift: rejected request with invalid path segment")
		ctx.AbortWithStatus(http.StatusBadRequest)
		return
	}

	// Proxy upstream if catchup is disabled or the channel has native upstream support.
	if c.catchupManager == nil || !c.catchupManager.IsEnabled() || c.catchupManager.HasUpstreamCatchup(idRaw) {
		rpURL, err := url.Parse(fmt.Sprintf("%s/timeshift/%s/%s/%s/%s/%s",
			c.XtreamBaseURL, c.XtreamUser, c.XtreamPassword, duration, providerTimeshiftStart(start, c.providerLocation()), idRaw))
		if err != nil {
			_ = ctx.AbortWithError(http.StatusInternalServerError, utils.PrintErrorAndReturn(err))
			return
		}
		c.stream(ctx, rpURL)
		return
	}

	startTime, err := parseTimeshiftStart(start)
	if err != nil {
		utils.WarnLog("Catchup: unparseable start param %q: %v", start, err)
		ctx.AbortWithStatus(http.StatusBadRequest)
		return
	}
	utils.DebugLog("Catchup: timeshift start raw=%q parsed=%s (unix=%d)", start, startTime.Format(time.RFC3339), startTime.Unix())

	// A client is actively reading the catchup buffer (e.g. resuming after a
	// pause) — cancel any pending pause-grace stop so recording continues
	// uninterrupted and there's no gap once the buffer catches up to live.
	if c.sessionManager != nil {
		c.sessionManager.NotifyCatchupActivity(idRaw)
	}

	buf := c.catchupManager.GetBuffer(idRaw)
	if buf == nil {
		utils.DebugLog("Catchup: no buffer for %s (never watched or already cleaned up)", c.streamLabel(idRaw))
		ctx.AbortWithStatus(http.StatusNotFound)
		return
	}
	utils.DebugLog("Catchup: buffer for %s started at %s (unix=%d), buffered=%d bytes", c.streamLabel(idRaw), buf.StartTime().Format(time.RFC3339), buf.StartTime().Unix(), buf.BytesBuffered())

	// Set response headers before the first write so they reach the client.
	ctx.Header("Content-Type", "video/mp2t")
	ctx.Header("Cache-Control", "no-cache")

	offset := buf.OffsetForTime(startTime)
	utils.DebugLog("Catchup: serving %s from local buffer at offset %d / %d bytes (start raw=%q parsed=%s)", c.streamLabel(idRaw), offset, buf.BytesBuffered(), start, startTime.Format(time.RFC3339))
	c.serveFromCatchupBuffer(ctx, buf, startTime)

	// If the client disconnected or the handler aborted, we're done.
	select {
	case <-ctx.Request.Context().Done():
		return
	default:
	}
	if ctx.IsAborted() {
		return
	}

	// Buffer exhausted — transition seamlessly to the live upstream so TiviMate
	// catches up and continues watching without reconnecting on its own.
	liveURL, err := url.Parse(fmt.Sprintf("%s/live/%s/%s/%s",
		c.XtreamBaseURL, c.XtreamUser, c.XtreamPassword, idRaw))
	if err != nil {
		return
	}
	utils.DebugLog("Catchup: buffer exhausted for %s, transitioning to live upstream", c.streamLabel(idRaw))
	c.stream(ctx, liveURL)
}

// parseTimeshiftStart parses a timeshift start parameter.
// TiviMate-style players send "YYYY-MM-DD:HH-MM"; it is read as UTC, so leave
// the player's time adjustment at +0. When the request is proxied to the
// provider, providerTimeshiftStart converts it to the zone the provider
// expects (see timeshift_tz.go). Unix timestamp integers are also accepted
// and are always timezone-independent.
func parseTimeshiftStart(start string) (time.Time, error) {
	if n, err := strconv.ParseInt(start, 10, 64); err == nil {
		return time.Unix(n, 0), nil
	}
	return time.ParseInLocation(timeshiftLayout, start, time.UTC)
}

// alignToTSPacket seeks f to startOffset then scans forward (up to 3 packet-widths) for
// two consecutive MPEG-TS sync bytes (0x47) exactly 188 bytes apart, confirming a packet
// boundary. f is left positioned at the aligned offset. If no alignment is found, f is
// repositioned at startOffset.
func alignToTSPacket(f *os.File, startOffset int64) {
	const syncByte = byte(0x47)
	const pktSize = 188

	if _, err := f.Seek(startOffset, io.SeekStart); err != nil {
		return
	}
	search := make([]byte, pktSize*3)
	n, _ := f.Read(search)
	search = search[:n]
	for i := 0; i+pktSize < len(search); i++ {
		if search[i] == syncByte && search[i+pktSize] == syncByte {
			_, _ = f.Seek(startOffset+int64(i), io.SeekStart)
			return
		}
	}
	// No boundary found; restore original position.
	_, _ = f.Seek(startOffset, io.SeekStart)
}

// serveFromCatchupBuffer serves a timeshift request from the local disk buffer.
// It resolves the correct file for startTime (which may be the previous file after a
// rotation), serves that file to completion, then seamlessly continues from the current
// file when necessary — so rewinds that span a rotation boundary play through without
// interruption.
func (c *Config) serveFromCatchupBuffer(ctx *gin.Context, buf *catchup.DiskBuffer, startTime time.Time) {
	filePath, startOffset := buf.FileForTime(startTime)
	currentPath := buf.FilePath()

	if filePath != currentPath {
		// Serving from the previous (fully-written) file. A closed drainDone signals
		// "no more data to wait for" — the prev file is complete.
		closedCh := make(chan struct{})
		close(closedCh)
		c.streamFileSegment(ctx, filePath, startOffset, closedCh)
		if ctx.Request.Context().Err() != nil || ctx.IsAborted() {
			return
		}
		// Seamlessly continue from the beginning of the current file.
		filePath = buf.FilePath() // re-read in case another rotation happened
		startOffset = 0
	}

	c.streamFileSegment(ctx, filePath, startOffset, buf.DrainDone())
}

// streamFileSegment serves bytes from filePath starting at startOffset, flushing to the
// client as they arrive. It blocks until drainDone closes (all data written), polling
// every 200 ms when EOF is hit before that point.
func (c *Config) streamFileSegment(ctx *gin.Context, filePath string, startOffset int64, drainDone <-chan struct{}) {
	f, err := os.Open(filePath)
	if err != nil {
		utils.ErrorLog("Catchup: failed to open buffer file %s: %v", filePath, err)
		ctx.AbortWithStatus(http.StatusInternalServerError)
		return
	}
	defer func() { _ = f.Close() }()

	alignToTSPacket(f, startOffset)

	readBuf := make([]byte, 64*1024)
	clientGone := ctx.Request.Context().Done()
	pollTimer := time.NewTimer(200 * time.Millisecond)
	defer pollTimer.Stop()
	for {
		select {
		case <-clientGone:
			return
		default:
		}
		n, rerr := f.Read(readBuf)
		if n > 0 {
			if _, werr := ctx.Writer.Write(readBuf[:n]); werr != nil {
				return
			}
			if flusher, ok := ctx.Writer.(http.Flusher); ok {
				flusher.Flush()
			}
		}
		if rerr == io.EOF {
			if !pollTimer.Stop() {
				select {
				case <-pollTimer.C:
				default:
				}
			}
			pollTimer.Reset(200 * time.Millisecond)
			select {
			case <-drainDone:
				// All writes are on disk. Flush any bytes written between our last
				// read and drain completion, then exit.
				drainDone = nil // nil channel blocks forever — prevent re-entry
				for {
					n2, err2 := f.Read(readBuf)
					if n2 > 0 {
						if _, werr := ctx.Writer.Write(readBuf[:n2]); werr != nil {
							return
						}
						if flusher, ok := ctx.Writer.(http.Flusher); ok {
							flusher.Flush()
						}
					}
					if err2 != nil {
						return
					}
				}
			case <-clientGone:
				return
			case <-pollTimer.C:
			}
			continue
		}
		if rerr != nil {
			return
		}
	}
}

// streamVODWithCache serves a movie or series request, transparently caching
// it to local disk on first access. When a ready cache entry exists it serves
// the local file; otherwise it starts (or joins) the background download and
// serves the player from the file as it is written, so the download is the
// only provider connection for it (see serveVODDownload). When caching is
// disabled or no database is configured the request is proxied directly to
// upstream via c.stream.
//
// A synthetic VOD view is always registered with the session manager so that
// /status and watch history reflect the playback regardless of the serving
// path (cache hit, cache-miss proxy, or disabled-cache proxy).
//
// basePath is "movie" or "series"; defaultExt is the extension used when none
// can be resolved from the request or the M3U catalogue (".mp4" for movies,
// ".mkv" for series).
func (c *Config) streamVODWithCache(ctx *gin.Context, basePath, defaultExt string) {
	id := ctx.Param("id")
	idRaw := strings.TrimSuffix(id, path.Ext(id))
	if !isValidStreamID(idRaw) {
		utils.ErrorLog("Rejected stream ID with path traversal characters: %q", idRaw)
		ctx.AbortWithStatus(http.StatusBadRequest)
		return
	}

	defer c.registerVODView(c.resolveRequestUsername(ctx), idRaw, basePath, idRaw)()

	if c.VODCacheEnabled && c.db != nil {
		if entry := c.cachedVODEntry(idRaw); entry != nil {
			ct := contentTypeForPath(entry.FilePath)
			c.touchVODCache(idRaw)
			// Only the opening read gets an INFO line; seeks are DEBUG.
			logServe := utils.DebugLog
			if rng := ctx.GetHeader("Range"); rng == "" || strings.HasPrefix(rng, "bytes=0-") {
				logServe = utils.InfoLog
			}
			logServe("Serving cached %s for %s from %s", basePath, c.vodLabel(idRaw), entry.FilePath)
			serveLocalFileRange(ctx, entry.FilePath, ct, "", false)
			return
		}

		// Not cached yet: auto-start 7-day caching in the background (or join
		// the download already running) and serve the player from it. A
		// second, direct provider connection for the same file would make a
		// one-connection provider cut the download, and vice versa.
		upstream, dest, _ := c.resolveVODCacheURL(basePath, defaultExt, id)
		expires := time.Now().Add(7 * 24 * time.Hour)
		dl := c.startBackgroundDownload(upstream, dest, idRaw, basePath, expires, func() {
			if err := c.db.UpsertVODCache(&types.VODCacheEntry{StreamID: idRaw, Type: basePath, FilePath: dest, Status: "downloading", ExpiresAt: expires, CreatedAt: time.Now()}); err != nil {
				utils.ErrorLog("Failed to record %s cache entry for %s: %v", basePath, idRaw, err)
			}
		})
		c.serveVODDownload(ctx, dl, vodCachedLabel(idRaw), "", false)
		return
	}

	// Caching disabled or no database: proxy directly to upstream. VOD is
	// seekable and each viewer may be at a different position, so the direct
	// proxy (c.stream) is used instead of multiplexing — sharing a single
	// linear upstream connection across viewers does not work for VOD.
	rpURL, err := url.Parse(fmt.Sprintf("%s/%s/%s/%s/%s", c.XtreamBaseURL, basePath, c.XtreamUser, c.XtreamPassword, id))
	if err != nil {
		_ = ctx.AbortWithError(http.StatusInternalServerError, utils.PrintErrorAndReturn(err))
		return
	}
	utils.DebugLog("VOD %s streaming request - proxying to upstream: %s", basePath, c.redactRequestURI(rpURL, ""))
	c.stream(ctx, rpURL)
}

func (c *Config) xtreamStreamMovie(ctx *gin.Context) {
	c.streamVODWithCache(ctx, "movie", ".mp4")
}

func (c *Config) xtreamStreamSeries(ctx *gin.Context) {
	c.streamVODWithCache(ctx, "series", ".mkv")
}

// Direct handlers using proxy credentials
func (c *Config) xtreamProxyCredentialsStreamHandler(ctx *gin.Context) {
	id := ctx.Param("id")
	if c.rejectFilteredLive(ctx, id) {
		return
	}
	utils.DebugLog("Direct stream request with proxy credentials: username=%s, id=%s", utils.MaskString(ctx.Param("username")), id)
	rpURL, err := url.Parse(fmt.Sprintf("%s/%s/%s/%s", c.XtreamBaseURL, c.XtreamUser, c.XtreamPassword, id))
	if err != nil {
		utils.ErrorLog("Failed to parse upstream URL: %s", utils.ErrForLog(err))
		ctx.AbortWithStatus(500)
		return
	}
	c.xtreamStream(ctx, rpURL)
}

func (c *Config) xtreamProxyCredentialsLiveStreamHandler(ctx *gin.Context) {
	id := ctx.Param("id")
	if c.rejectFilteredLive(ctx, id) {
		return
	}
	utils.DebugLog("Direct live stream request with proxy credentials: username=%s, id=%s", utils.MaskString(ctx.Param("username")), id)
	rpURL, err := url.Parse(fmt.Sprintf("%s/live/%s/%s/%s", c.XtreamBaseURL, c.XtreamUser, c.XtreamPassword, id))
	if err != nil {
		utils.ErrorLog("Failed to parse upstream URL: %s", utils.ErrForLog(err))
		ctx.AbortWithStatus(500)
		return
	}
	c.xtreamStream(ctx, rpURL)
}

func (c *Config) xtreamProxyCredentialsMovieStreamHandler(ctx *gin.Context) {
	c.streamVODWithCache(ctx, "movie", ".mp4")
}

func (c *Config) xtreamProxyCredentialsSeriesStreamHandler(ctx *gin.Context) {
	c.streamVODWithCache(ctx, "series", ".mkv")
}
