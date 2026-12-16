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
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/lucasduport/stream-share/pkg/config"
)

// corsProbe runs one request through the CORS middleware and returns the
// status code and the Access-Control-Allow-Origin response header.
func corsProbe(t *testing.T, origins []string, method, origin string) (int, string) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	c := &Config{ProxyConfig: &config.ProxyConfig{CorsAllowedOrigins: origins}}
	r := gin.New()
	r.Use(c.corsMiddleware())
	r.GET("/x", func(ctx *gin.Context) { ctx.Status(http.StatusOK) })
	req := httptest.NewRequest(method, "/x", nil)
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	if method == http.MethodOptions {
		req.Header.Set("Access-Control-Request-Method", "GET")
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w.Code, w.Header().Get("Access-Control-Allow-Origin")
}

func TestCORSFailClosed(t *testing.T) {
	for _, tc := range []struct {
		name    string
		origins []string
		method  string
		origin  string
		want    int
	}{
		{"default denies cross-origin GET", nil, http.MethodGet, "https://evil.example.com", http.StatusForbidden},
		{"default denies preflight", nil, http.MethodOptions, "https://evil.example.com", http.StatusForbidden},
		{"no Origin header passes (IPTV players)", nil, http.MethodGet, "", http.StatusOK},
		{"same-host origin passes", nil, http.MethodGet, "http://example.com", http.StatusOK},
		{"allowlisted origin passes", []string{"https://dashboard.example.com"}, http.MethodGet, "https://dashboard.example.com", http.StatusOK},
		{"allowlisted preflight passes", []string{"https://dashboard.example.com"}, http.MethodOptions, "https://dashboard.example.com", http.StatusNoContent},
		{"other origin denied", []string{"https://dashboard.example.com"}, http.MethodGet, "https://evil.example.com", http.StatusForbidden},
		{"subdomain denied", []string{"https://dashboard.example.com"}, http.MethodGet, "https://sub.dashboard.example.com", http.StatusForbidden},
		{"scheme variant denied", []string{"https://dashboard.example.com"}, http.MethodGet, "http://dashboard.example.com", http.StatusForbidden},
		{"suffix trick denied", []string{"https://dashboard.example.com"}, http.MethodGet, "https://dashboard.example.com.evil.com", http.StatusForbidden},
		{"invalid entry ignored, fails closed", []string{"dashboard.example.com"}, http.MethodGet, "https://dashboard.example.com", http.StatusForbidden},
		{"trailing slash normalized", []string{"https://ok.example.com/"}, http.MethodGet, "https://ok.example.com", http.StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code, acao := corsProbe(t, tc.origins, tc.method, tc.origin)
			if code != tc.want {
				t.Fatalf("got status %d, want %d", code, tc.want)
			}
			if (tc.want == http.StatusOK || tc.want == http.StatusNoContent) && tc.origin != "" && tc.origin != "http://example.com" && acao != tc.origin {
				t.Fatalf("got ACAO %q, want %q", acao, tc.origin)
			}
			if tc.want == http.StatusForbidden && acao != "" {
				t.Fatalf("denied request got ACAO header %q", acao)
			}
		})
	}
}
