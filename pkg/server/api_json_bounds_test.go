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
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/lucasduport/stream-share/pkg/types"
)

// newInternalAPIRouter wires the production internal-API middleware order
// (apiKeyAuth, then boundedJSONBody) with a sentinel JSON endpoint that counts
// handler hits and echoes the bound query length, so tests can prove whether
// a request reached the handler (and therefore any database path behind it).
func newInternalAPIRouter(hits *atomic.Int32) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	api := r.Group("/api/internal")
	api.Use((&Config{}).apiKeyAuth())
	api.Use(boundedJSONBody())
	api.POST("/echo", func(ctx *gin.Context) {
		hits.Add(1)
		var req struct {
			Query string `json:"query"`
		}
		if err := ctx.ShouldBindJSON(&req); err != nil {
			// Same error shape as the production handlers.
			ctx.JSON(http.StatusBadRequest, types.APIResponse{
				Success: false,
				Error:   "Invalid request: " + err.Error(),
			})
			return
		}
		ctx.JSON(http.StatusOK, types.APIResponse{
			Success: true,
			Message: strconv.Itoa(len(req.Query)),
		})
	})
	return r
}

// doInternalAPIRequest POSTs body to /api/internal/echo with the given API key;
// chunked gives the request an unknown Content-Length.
func doInternalAPIRequest(r *gin.Engine, key, body string, chunked bool) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/api/internal/echo", strings.NewReader(body))
	req.Header.Set("Content-Type", jsonCT)
	req.Header.Set("X-API-Key", key)
	if chunked {
		req.ContentLength = -1
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

// jsonBody builds a valid JSON document of exactly n bytes carrying an
// n-len(prefix)-2 character query string.
func jsonBody(n int) (body string, queryLen int) {
	prefix := `{"query":"`
	queryLen = n - len(prefix) - 2
	return prefix + strings.Repeat("x", queryLen) + `"}`, queryLen
}

// requireAPIError decodes the response and checks the API error shape.
func requireAPIError(t *testing.T, w *httptest.ResponseRecorder, wantStatus int) {
	t.Helper()
	if w.Code != wantStatus {
		t.Fatalf("status = %d, want %d (body %q)", w.Code, wantStatus, w.Body.String())
	}
	var resp types.APIResponse
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("response is not the API response shape: %v (body %q)", err, w.Body.String())
	}
	if resp.Success || resp.Error == "" {
		t.Fatalf("response = %+v, want success=false with an error", resp)
	}
}

// TestInternalAPIJSONBodyLimit: a body of exactly maxJSONBodyBytes is accepted
// and bound intact; one byte over gets 413 with a known Content-Length and
// with a chunked (unknown) one, and the handler never runs.
func TestInternalAPIJSONBodyLimit(t *testing.T) {
	var hits atomic.Int32
	r := newInternalAPIRouter(&hits)
	key := GetAPIKey()

	atLimit, queryLen := jsonBody(maxJSONBodyBytes)
	w := doInternalAPIRequest(r, key, atLimit, false)
	if w.Code != http.StatusOK {
		t.Fatalf("body at limit: status = %d, want 200 (body %q)", w.Code, w.Body.String())
	}
	var resp types.APIResponse
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("at-limit response: %v", err)
	}
	if resp.Message != strconv.Itoa(queryLen) {
		t.Fatalf("handler bound query length = %q, want %d: body not preserved for ShouldBindJSON", resp.Message, queryLen)
	}
	if hits.Load() != 1 {
		t.Fatalf("at-limit handler hits = %d, want 1", hits.Load())
	}

	over, _ := jsonBody(maxJSONBodyBytes + 1)
	for _, chunked := range []bool{false, true} {
		w = doInternalAPIRequest(r, key, over, chunked)
		requireAPIError(t, w, http.StatusRequestEntityTooLarge)
		if hits.Load() != 1 {
			t.Fatalf("over-limit (chunked=%v) reached the handler: hits = %d, want 1", chunked, hits.Load())
		}
	}
}

// failingBody is a request body whose reads always fail.
type failingBody struct{ err error }

func (f failingBody) Read([]byte) (int, error) { return 0, f.err }
func (f failingBody) Close() error             { return nil }

// TestInternalAPIJSONBodyUnreadable: a body that fails mid-read gets 400 in
// the API response shape, and the handler never runs.
func TestInternalAPIJSONBodyUnreadable(t *testing.T) {
	var hits atomic.Int32
	r := newInternalAPIRouter(&hits)
	req := httptest.NewRequest(http.MethodPost, "/api/internal/echo", nil)
	req.Header.Set("Content-Type", jsonCT)
	req.Header.Set("X-API-Key", GetAPIKey())
	req.Body = failingBody{errors.New("read failure")}
	req.ContentLength = 16
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	requireAPIError(t, w, http.StatusBadRequest)
	if hits.Load() != 0 {
		t.Fatalf("unreadable body reached the handler: hits = %d, want 0", hits.Load())
	}
}

// trackingBody counts the bytes read from it.
type trackingBody struct {
	io.Reader
	n *atomic.Int32
}

func (t trackingBody) Read(p []byte) (int, error) {
	n, err := t.Reader.Read(p)
	t.n.Add(int32(n))
	return n, err
}
func (t trackingBody) Close() error { return nil }

// TestInternalAPIJSONAuthBeforeBuffering: an unauthenticated caller is
// rejected with 401 before a single body byte is buffered, even when the body
// is oversized; an authenticated oversized request gets 413 and never reaches
// the handler.
func TestInternalAPIJSONAuthBeforeBuffering(t *testing.T) {
	var hits atomic.Int32
	r := newInternalAPIRouter(&hits)
	over, _ := jsonBody(maxJSONBodyBytes + 1)

	var read atomic.Int32
	req := httptest.NewRequest(http.MethodPost, "/api/internal/echo", nil)
	req.Header.Set("Content-Type", jsonCT)
	req.Header.Set("X-API-Key", "wrong-key")
	req.Body = trackingBody{Reader: strings.NewReader(over), n: &read}
	req.ContentLength = int64(len(over))
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated oversized body: status = %d, want 401 (not 413: auth must run first)", w.Code)
	}
	if n := read.Load(); n != 0 {
		t.Fatalf("unauthenticated request buffered %d body bytes, want 0", n)
	}
	if hits.Load() != 0 {
		t.Fatalf("unauthenticated request reached the handler: hits = %d", hits.Load())
	}

	w = doInternalAPIRequest(r, GetAPIKey(), over, false)
	requireAPIError(t, w, http.StatusRequestEntityTooLarge)
	if hits.Load() != 0 {
		t.Fatalf("authenticated oversized request reached the handler: hits = %d, want 0", hits.Load())
	}
}

// TestInternalAPIJSONBodyPassthrough: accepted bodies reach ShouldBindJSON
// unchanged — valid JSON binds, malformed JSON gets the handler's own 400
// shape, not the middleware's.
func TestInternalAPIJSONBodyPassthrough(t *testing.T) {
	var hits atomic.Int32
	r := newInternalAPIRouter(&hits)
	key := GetAPIKey()

	w := doInternalAPIRequest(r, key, `{"query":"stars"}`, false)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"message":"5"`) {
		t.Fatalf("valid JSON: status = %d body = %s", w.Code, w.Body.String())
	}

	w = doInternalAPIRequest(r, key, `{"query":`, false)
	requireAPIError(t, w, http.StatusBadRequest)
	if !strings.Contains(w.Body.String(), "Invalid request:") {
		t.Fatalf("malformed JSON: body = %s, want the handler's bind-error shape", w.Body.String())
	}
	if hits.Load() != 2 {
		t.Fatalf("handler hits = %d, want 2 (both requests must reach it)", hits.Load())
	}
}

// TestInternalAPIProductionRegistration verifies the bound is registered on
// the real internal API chain: an oversized POST to a production JSON endpoint
// is refused with 413 before its handler (and its database/provider path) runs,
// authentication still precedes buffering, accepted bodies still reach
// ShouldBindJSON, and body-less GET routes are unaffected.
func TestInternalAPIProductionRegistration(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c := &Config{}
	r := gin.New()
	c.setupInternalAPI(r)
	key := GetAPIKey()

	post := func(key, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/internal/vod/search", strings.NewReader(body))
		req.Header.Set("Content-Type", jsonCT)
		req.Header.Set("X-API-Key", key)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w
	}

	over, _ := jsonBody(maxJSONBodyBytes + 1)
	requireAPIError(t, post(key, over), http.StatusRequestEntityTooLarge)

	// Malformed but small JSON reaches searchVOD and gets its own bind error.
	w := post(key, `{"query":`)
	requireAPIError(t, w, http.StatusBadRequest)
	if !strings.Contains(w.Body.String(), "Invalid request:") {
		t.Fatalf("malformed JSON on production route: body = %s, want the handler's bind-error shape", w.Body.String())
	}

	// Authentication still runs before the body bound.
	if w = post("wrong-key", over); w.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated oversized body: status = %d, want 401", w.Code)
	}

	// A body-less GET route is unaffected.
	req := httptest.NewRequest(http.MethodGet, "/api/internal/ping", nil)
	req.Header.Set("X-API-Key", key)
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("GET /api/internal/ping: status = %d, want 200", w.Code)
	}
}
