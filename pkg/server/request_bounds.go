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
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strings"

	"github.com/gin-gonic/gin"
)

// Request parsing bounds: viewer credentials and player_api actions are short,
// so larger inputs are abuse.
const (
	maxFormBodyBytes = 8 << 10 // viewer bodies (URL-encoded or JSON)
	maxQueryBytes    = 8 << 10 // raw query string
	maxRequestParams = 32      // per query string, and separately per form body
)

// playerAPIFormKey is the gin context key under which appAuthenticate stores the
// bounded player_api.php POST parameters for xtreamPlayerAPIPOST, so the body is
// read once, not once per handler.
const playerAPIFormKey = "stream-share/player-api-form"

var errTooLarge = errors.New("request too large")
var errTooManyParams = errors.New("too many request parameters")

// abortParseError aborts with 413 for oversized inputs, 400 for the rest.
func abortParseError(ctx *gin.Context, err error) {
	status := http.StatusBadRequest
	if errors.Is(err, errTooLarge) {
		status = http.StatusRequestEntityTooLarge
	}
	_ = ctx.AbortWithError(status, err)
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
