/*
 * stream-share is a project to efficiently share the use of an IPTV service.
 * Copyright (C) 2025  Lucas Duport
 *
 * This program is free software: you can redistribute it and/or modify
 * it under the terms of the GNU General Public License, version 3 or later.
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
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestCountRanges(t *testing.T) {
	many := "bytes=" + strings.TrimSuffix(strings.Repeat("0-0,", maxServeRanges+5), ",")
	cases := []struct {
		header string
		want   int
	}{
		{"", 0},
		{"bytes=0-99", 1},
		{"bytes=0-99,200-299,400-499", 3},
		{"bytes=-500", 1},     // suffix range
		{"bytes=500-", 1},     // open-ended range
		{"bytes=0-1,,2-3", 2}, // empty spec not counted
		{"bytes=0-1, 2-3", 2},
		{"garbage", 1}, // no '=' → the whole value is one spec
		{many, maxServeRanges + 5},
	}
	for _, tc := range cases {
		if got := countRanges(tc.header); got != tc.want {
			t.Errorf("countRanges(%q) = %d, want %d", tc.header, got, tc.want)
		}
	}
}

// rangeSet builds a Range header value with n one-byte ranges.
func rangeSet(n int) string {
	parts := make([]string, n)
	for i := range parts {
		parts[i] = fmt.Sprintf("%d-%d", i, i)
	}
	return "bytes=" + strings.Join(parts, ",")
}

func writeTestFile(t *testing.T, size int) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "vod.ts")
	data := make([]byte, size)
	for i := range data {
		data[i] = byte(i % 251)
	}
	if err := os.WriteFile(p, data, 0o600); err != nil {
		t.Fatalf("write test file: %v", err)
	}
	return p
}

func serveLocalFile(t *testing.T, filePath, rangeHeader string) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(w)
	ctx.Request = httptest.NewRequest(http.MethodGet, "/file", nil)
	if rangeHeader != "" {
		ctx.Request.Header.Set("Range", rangeHeader)
	}
	serveLocalFileRange(ctx, filePath, "application/octet-stream", "", false)
	// The gin engine flushes the status after the handler chain; do the same
	// so a bare ctx.Status (e.g. the 404 path) reaches the recorder.
	ctx.Writer.WriteHeaderNow()
	return w
}

// TestServeLocalFileRangeNormalRequests pins that the guard leaves ordinary
// playback and seeking untouched: full body, single range, open-ended seek,
// and a few multipart ranges.
func TestServeLocalFileRangeNormalRequests(t *testing.T) {
	gin.SetMode(gin.TestMode)
	p := writeTestFile(t, 1000)

	w := serveLocalFile(t, p, "")
	if w.Code != http.StatusOK || w.Body.Len() != 1000 {
		t.Fatalf("no-range: status = %d body len = %d, want 200/1000", w.Code, w.Body.Len())
	}

	w = serveLocalFile(t, p, "bytes=0-99")
	if w.Code != http.StatusPartialContent || w.Body.Len() != 100 {
		t.Fatalf("single range: status = %d body len = %d, want 206/100", w.Code, w.Body.Len())
	}
	if cr := w.Header().Get("Content-Range"); cr != "bytes 0-99/1000" {
		t.Fatalf("Content-Range = %q, want %q", cr, "bytes 0-99/1000")
	}

	w = serveLocalFile(t, p, "bytes=900-")
	if w.Code != http.StatusPartialContent || w.Body.Len() != 100 {
		t.Fatalf("seek: status = %d body len = %d, want 206/100", w.Code, w.Body.Len())
	}

	w = serveLocalFile(t, p, "bytes=0-9,20-29,40-49")
	if w.Code != http.StatusPartialContent {
		t.Fatalf("multi-range: status = %d, want 206", w.Code)
	}
	if ct := w.Header().Get("Content-Type"); !strings.Contains(ct, "multipart/byteranges") {
		t.Fatalf("multi-range Content-Type = %q, want multipart/byteranges", ct)
	}
}

// TestServeLocalFileRangeExcessiveRanges pins the guard itself: at the limit
// ranges are served, over it they are rejected with 416 — before any file
// work, which the nonexistent-file cases prove (416 instead of 404).
func TestServeLocalFileRangeExcessiveRanges(t *testing.T) {
	gin.SetMode(gin.TestMode)
	p := writeTestFile(t, 1000)

	if w := serveLocalFile(t, p, rangeSet(maxServeRanges)); w.Code != http.StatusPartialContent {
		t.Fatalf("at-limit status = %d, want 206", w.Code)
	}
	if w := serveLocalFile(t, p, rangeSet(maxServeRanges+1)); w.Code != http.StatusRequestedRangeNotSatisfiable {
		t.Fatalf("over-limit status = %d, want 416", w.Code)
	}
	if w := serveLocalFile(t, p, rangeSet(10000)); w.Code != http.StatusRequestedRangeNotSatisfiable {
		t.Fatalf("pathological status = %d, want 416", w.Code)
	}

	missing := filepath.Join(t.TempDir(), "nope.ts")
	if w := serveLocalFile(t, missing, rangeSet(maxServeRanges+1)); w.Code != http.StatusRequestedRangeNotSatisfiable {
		t.Fatalf("missing file + excessive ranges: status = %d, want 416 (guard must run before open)", w.Code)
	}
	if w := serveLocalFile(t, missing, "bytes=0-99"); w.Code != http.StatusNotFound {
		t.Fatalf("missing file + normal range: status = %d, want 404", w.Code)
	}
}

// TestServeFileCompressedRangeGuard covers the compressed-M3U serving path:
// normal ranges still reach the plain file, excessive ones are rejected.
func TestServeFileCompressedRangeGuard(t *testing.T) {
	gin.SetMode(gin.TestMode)
	p := writeTestFile(t, 1000)

	serve := func(rangeHeader string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		ctx, _ := gin.CreateTestContext(w)
		ctx.Request = httptest.NewRequest(http.MethodGet, "/playlist.m3u", nil)
		if rangeHeader != "" {
			ctx.Request.Header.Set("Range", rangeHeader)
		}
		serveFileCompressed(ctx, p, "application/octet-stream")
		ctx.Writer.WriteHeaderNow()
		return w
	}

	if w := serve("bytes=0-99"); w.Code != http.StatusPartialContent {
		t.Fatalf("single-range status = %d, want 206", w.Code)
	}
	if w := serve(rangeSet(maxServeRanges + 1)); w.Code != http.StatusRequestedRangeNotSatisfiable {
		t.Fatalf("excessive-ranges status = %d, want 416", w.Code)
	}
}
