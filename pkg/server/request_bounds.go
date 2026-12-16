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
	"encoding/json"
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

// Request parsing bounds: viewer credentials and player_api actions are short,
// so larger inputs are abuse.
const (
	maxFormBodyBytes = 8 << 10 // viewer bodies (URL-encoded or JSON)
	maxQueryBytes    = 8 << 10 // raw query string
	maxRequestParams = 32      // per query string, and separately per form body
	maxJSONBodyBytes = 1 << 20 // internal API JSON bodies (1 MiB)
)

// playerAPIFormKey is the gin context key under which appAuthenticate stores the
// bounded player_api.php POST parameters for xtreamPlayerAPIPOST, so the body is
// read once, not once per handler.
const playerAPIFormKey = "stream-share/player-api-form"

var errTooLarge = errors.New("request too large")
var errTooManyParams = errors.New("too many request parameters")

// parseErrorStatus maps a body/parse error to its HTTP status: 413 for
// oversized inputs, 400 for the rest.
func parseErrorStatus(err error) int {
	if errors.Is(err, errTooLarge) {
		return http.StatusRequestEntityTooLarge
	}
	return http.StatusBadRequest
}

// abortParseError aborts with 413 for oversized inputs, 400 for the rest.
func abortParseError(ctx *gin.Context, err error) {
	_ = ctx.AbortWithError(parseErrorStatus(err), err)
}

// readBoundedBody reads r's body, refusing it up front when Content-Length
// exceeds maxBytes and capping the read at maxBytes+1 so chunked bodies cannot
// pull unbounded data into memory either. Exactly maxBytes bytes is accepted.
func readBoundedBody(r *http.Request, maxBytes int64) ([]byte, error) {
	if r.Body == nil {
		return nil, nil
	}
	if r.ContentLength > maxBytes {
		return nil, errTooLarge
	}
	b, err := io.ReadAll(io.LimitReader(r.Body, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > maxBytes {
		return nil, errTooLarge
	}
	return b, nil
}

// parseBoundedParams parses a raw URL-encoded string, refusing more than
// maxRequestParams parameters before parsing (no unbounded allocation) and
// counting again after, because url.ParseQuery silently drops invalid pairs.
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

// boundedQuery parses the raw query string under the byte and parameter bounds.
func boundedQuery(r *http.Request) (url.Values, error) {
	if len(r.URL.RawQuery) > maxQueryBytes {
		return nil, errTooLarge
	}
	return parseBoundedParams(r.URL.RawQuery)
}

// isMultipart reports a multipart/form-data body, even behind a malformed header.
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

// viewerForm returns a viewer request's parameters, replacing the former
// ctx.Bind: the URL query, plus on POST/PUT/PATCH a body dispatched on
// Content-Type like the old binding — URL-encoded bodies merge over the query,
// JSON bodies supply credentials alone, other Content-Types leave the body
// unread. multipart gets 415 (no upload use case). Query and body are capped
// at 8 KiB and maxRequestParams parameters; oversized gets 413, malformed 400.
func viewerForm(ctx *gin.Context) (url.Values, bool) {
	r := ctx.Request
	if isMultipart(r) {
		ctx.AbortWithStatus(http.StatusUnsupportedMediaType)
		return nil, false
	}
	q, err := boundedQuery(r)
	if err != nil {
		abortParseError(ctx, err)
		return nil, false
	}
	if r.Method != http.MethodPost && r.Method != http.MethodPut && r.Method != http.MethodPatch {
		return q, true
	}
	mediaType, _, _ := mime.ParseMediaType(strings.TrimSpace(r.Header.Get("Content-Type")))
	switch mediaType {
	case "application/x-www-form-urlencoded":
		body, err := readBoundedBody(r, maxFormBodyBytes)
		if err != nil {
			abortParseError(ctx, err)
			return nil, false
		}
		form, err := parseBoundedParams(string(body))
		if err != nil {
			abortParseError(ctx, err)
			return nil, false
		}
		for k, vs := range form {
			q[k] = vs
		}
		return q, true
	case "application/json":
		// The old JSON binding took credentials from the body alone.
		body, err := readBoundedBody(r, maxFormBodyBytes)
		if err != nil {
			abortParseError(ctx, err)
			return nil, false
		}
		var creds struct{ Username, Password string }
		if err := json.Unmarshal(body, &creds); err != nil {
			abortParseError(ctx, err)
			return nil, false
		}
		return url.Values{"username": {creds.Username}, "password": {creds.Password}}, true
	default:
		// Missing or other Content-Type: the old ParseForm left the body unread.
		return q, true
	}
}

// playerAPIBody parses a player_api.php POST body as appAuthenticate always
// did: the body alone, URL-encoded whatever the Content-Type, query ignored;
// multipart gets 415 like on every viewer endpoint.
func playerAPIBody(ctx *gin.Context) (url.Values, bool) {
	r := ctx.Request
	if isMultipart(r) {
		ctx.AbortWithStatus(http.StatusUnsupportedMediaType)
		return nil, false
	}
	body, err := readBoundedBody(r, maxFormBodyBytes)
	if err != nil {
		abortParseError(ctx, err)
		return nil, false
	}
	q, err := parseBoundedParams(string(body))
	if err != nil {
		abortParseError(ctx, err)
		return nil, false
	}
	return q, true
}

// boundedJSONBody caps internal API request bodies at maxJSONBodyBytes before
// any handler reads them, whatever the Content-Type: ShouldBindJSON reads the
// body regardless of it. It must run after apiKeyAuth, so unauthenticated
// callers are rejected before anything is buffered. Accepted bodies are
// buffered and restored on the request so ShouldBindJSON reads them unchanged;
// oversized bodies get 413 and unreadable ones 400, both in the API response
// shape, and the handler never runs.
func boundedJSONBody() gin.HandlerFunc {
	return func(ctx *gin.Context) {
		r := ctx.Request
		if r.Body == nil || r.Body == http.NoBody {
			ctx.Next()
			return
		}
		body, err := readBoundedBody(r, maxJSONBodyBytes)
		if err != nil {
			ctx.AbortWithStatusJSON(parseErrorStatus(err), types.APIResponse{
				Success: false,
				Error:   "Invalid request: " + err.Error(),
			})
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		r.ContentLength = int64(len(body))
		ctx.Next()
	}
}
