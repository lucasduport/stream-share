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
	"bytes"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/lucasduport/stream-share/pkg/types"
)

// Request parsing bounds. Viewer credentials and player_api actions are short
// and internal API JSON payloads are small, so anything larger is abuse.
const (
	maxFormBodyBytes = 8 << 10 // viewer URL-encoded bodies (auth, player_api)
	maxJSONBodyBytes = 1 << 20 // internal API JSON bodies
	maxRequestParams = 32      // per query string, and separately per form body
)

// playerAPIFormKey is the gin context key under which appAuthenticate stores
// the bounded player_api.php POST parameters for xtreamPlayerAPIPOST, so the
// body is read and parsed once instead of once per handler.
const playerAPIFormKey = "stream-share/player-api-form"

var (
	errBodyTooLarge  = errors.New("request body too large")
	errTooManyParams = errors.New("too many request parameters")
)

// readBoundedBody reads r's body, refusing it up front when Content-Length
// exceeds maxBytes and capping the read at maxBytes+1 so chunked or
// unknown-length bodies cannot pull unbounded data into memory either. A body
// of exactly maxBytes bytes is accepted.
func readBoundedBody(r *http.Request, maxBytes int64) ([]byte, error) {
	if r.Body == nil {
		return nil, nil
	}
	if r.ContentLength > maxBytes {
		return nil, errBodyTooLarge
	}
	b, err := io.ReadAll(io.LimitReader(r.Body, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > maxBytes {
		return nil, errBodyTooLarge
	}
	return b, nil
}

// parseBoundedParams parses a raw URL-encoded query string or form body,
// refusing more than maxRequestParams parameters before parsing (so a hostile
// string cannot force unbounded allocation) and counting again afterwards
// because url.ParseQuery silently drops invalid pairs.
func parseBoundedParams(raw string) (url.Values, error) {
	if raw == "" {
		return url.Values{}, nil
	}
	if strings.Count(raw, "&")+1 > maxRequestParams {
		return nil, errTooManyParams
	}
	v, err := url.ParseQuery(raw)
	if err != nil {
		return nil, fmt.Errorf("malformed url-encoded parameters: %w", err)
	}
	n := 0
	for _, vs := range v {
		n += len(vs)
	}
	if n > maxRequestParams {
		return nil, errTooManyParams
	}
	return v, nil
}

// isMultipart reports whether the request carries a multipart/form-data body,
// including behind a malformed Content-Type header.
func isMultipart(r *http.Request) bool {
	ct := strings.ToLower(strings.TrimSpace(r.Header.Get("Content-Type")))
	if ct == "" {
		return false
	}
	if mediaType, _, err := mime.ParseMediaType(ct); err == nil {
		return mediaType == "multipart/form-data"
	}
	return strings.HasPrefix(ct, "multipart/form-data")
}

// viewerForm returns the parameters of a viewer-facing request: the URL query
// plus, on POST/PUT/PATCH, an application/x-www-form-urlencoded body (body
// values win, matching the ParseForm semantics the former ctx.Bind relied on).
// A missing Content-Type is treated as a form too: players are sloppy about
// the header and appAuthenticate historically ignored it.
//
// Every input is bounded: multipart/form-data is refused with 415 (StreamShare
// has no upload use case — streaming is GET/Range-based, viewer POSTs are
// URL-encoded, internal POST APIs are JSON), bodies are capped at
// maxFormBodyBytes via Content-Length and io.LimitReader, and the query and
// body each carry at most maxRequestParams parameters. Other content types are
// not parsed as forms; the query alone applies. Violations abort the context
// with 400, 413 or 415 and return false.
func viewerForm(ctx *gin.Context) (url.Values, bool) {
	r := ctx.Request
	if isMultipart(r) {
		ctx.AbortWithStatus(http.StatusUnsupportedMediaType)
		return nil, false
	}
	q, err := parseBoundedParams(r.URL.RawQuery)
	if err != nil {
		_ = ctx.AbortWithError(http.StatusBadRequest, err)
		return nil, false
	}
	if r.Method != http.MethodPost && r.Method != http.MethodPut && r.Method != http.MethodPatch {
		return q, true
	}
	if ct := strings.TrimSpace(r.Header.Get("Content-Type")); ct != "" {
		mediaType, _, err := mime.ParseMediaType(ct)
		if err != nil || mediaType != "application/x-www-form-urlencoded" {
			return q, true // not a form body: leave it unread, query alone applies
		}
	}
	body, err := readBoundedBody(r, maxFormBodyBytes)
	if err != nil {
		if errors.Is(err, errBodyTooLarge) {
			ctx.AbortWithStatus(http.StatusRequestEntityTooLarge)
		} else {
			_ = ctx.AbortWithError(http.StatusBadRequest, err)
		}
		return nil, false
	}
	form, err := parseBoundedParams(string(body))
	if err != nil {
		_ = ctx.AbortWithError(http.StatusBadRequest, err)
		return nil, false
	}
	for k, vs := range form {
		q[k] = vs
	}
	return q, true
}

// boundedJSONBody caps internal API request bodies at maxJSONBodyBytes. It runs
// after apiKeyAuth, so only authenticated callers are ever buffered. Oversized
// bodies are refused with 413 before the handler — and its database or provider
// calls — runs; accepted bodies are replayed so ShouldBindJSON reads them
// unchanged.
func boundedJSONBody() gin.HandlerFunc {
	return func(ctx *gin.Context) {
		r := ctx.Request
		if r.Body == nil || r.ContentLength == 0 {
			ctx.Next()
			return
		}
		b, err := readBoundedBody(r, maxJSONBodyBytes)
		if err != nil {
			msg, status := "unreadable request body", http.StatusBadRequest
			if errors.Is(err, errBodyTooLarge) {
				msg, status = errBodyTooLarge.Error(), http.StatusRequestEntityTooLarge
			}
			ctx.AbortWithStatusJSON(status, types.APIResponse{Success: false, Error: msg})
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(b))
		r.ContentLength = int64(len(b))
		ctx.Next()
	}
}
