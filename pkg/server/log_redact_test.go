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
	"bytes"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/lucasduport/stream-share/pkg/config"
	"github.com/lucasduport/stream-share/pkg/utils"
)

func TestRedactRequestURIMasksCredentials(t *testing.T) {
	c := &Config{ProxyConfig: &config.ProxyConfig{
		User: "proxyuser", Password: "proxypass",
		XtreamUser: "provuser", XtreamPassword: "provpass",
	}}
	cases := []struct {
		name, uri, route string
		secrets          []string
		keep             string
	}{
		{"provider creds in path", "/live/provuser/provpass/123.ts", "/live/provuser/provpass/:id", []string{"provuser", "provpass"}, "123.ts"},
		{"ldap creds by route param", "/movie/alice/s3cret/42.mkv", "/movie/:username/:password/:id", []string{"s3cret"}, "42.mkv"},
		{"share token", "/share/abcdefghijklmnopqrstuv/live.ts", "/share/:token/live.ts", []string{"abcdefghijklmnopqrstuv"}, "/live.ts"},
		{"share playlist token", "/share/abcdefghijklmnopqrstuv.m3u", "/share/:token", []string{"abcdefghijklmnopqrstuv"}, "/share/"},
		{"download token", "/download/abcdef123456", "/download/:token", []string{"abcdef123456"}, "/download/"},
		{"query creds", "/player_api.php?username=alice&password=s3cret&action=get_vod_streams", "/player_api.php", []string{"alice", "s3cret"}, "get_vod_streams"},
		{"unmatched route still masks known secrets", "/nope/provuser/provpass", "", []string{"provuser", "provpass"}, "/nope/"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			u, err := url.Parse(tc.uri)
			if err != nil {
				t.Fatal(err)
			}
			got := c.redactRequestURI(u, tc.route)
			for _, s := range tc.secrets {
				if strings.Contains(got, s) {
					t.Fatalf("redacted %q still contains %q", got, s)
				}
			}
			if !strings.Contains(got, tc.keep) {
				t.Fatalf("redacted %q lost %q", got, tc.keep)
			}
		})
	}
}

func TestRedactRequestURIMasksUpstreamURLs(t *testing.T) {
	c := &Config{ProxyConfig: &config.ProxyConfig{
		XtreamUser: "produser42", XtreamPassword: "pr0vPass!",
	}}
	// Upstream URLs carry the provider credentials in the path (position
	// varies with base path and type prefix) or in the query.
	cases := []struct{ name, raw string }{
		{"path creds, no type prefix", "http://prov.example.com/produser42/pr0vPass!/123.ts"},
		{"path creds, live prefix", "http://prov.example.com/live/produser42/pr0vPass!/123.ts"},
		{"path creds, base path prefix", "http://prov.example.com:8080/c/live/produser42/pr0vPass!/123.ts"},
		{"query creds", "http://prov.example.com/player_api.php?username=produser42&password=pr0vPass!&action=get_live_streams"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			u, err := url.Parse(tc.raw)
			if err != nil {
				t.Fatal(err)
			}
			got := c.redactRequestURI(u, "")
			for _, s := range []string{"produser42", "pr0vPass!"} {
				if strings.Contains(got, s) {
					t.Fatalf("redacted %q still contains %q", got, s)
				}
			}
			if !strings.Contains(got, "prov.example.com") {
				t.Fatalf("redacted %q lost the host", got)
			}
		})
	}
}

// captureDebugLogs runs fn with debug logging captured into a buffer.
func captureDebugLogs(t *testing.T, fn func()) string {
	t.Helper()
	var buf bytes.Buffer
	prev := log.Writer()
	log.SetOutput(&buf)
	defer log.SetOutput(prev)
	oldDebug := utils.Config.DebugLoggingEnabled
	utils.Config.DebugLoggingEnabled = true
	defer func() { utils.Config.DebugLoggingEnabled = oldDebug }()
	fn()
	return buf.String()
}

func TestVerboseRequestLoggerRedactsCredentials(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c := &Config{ProxyConfig: &config.ProxyConfig{
		User: "proxyuser", Password: "proxypass",
		XtreamUser: "produser42", XtreamPassword: "pr0vPass!",
	}}
	r := gin.New()
	r.Use(c.verboseRequestLogger())
	r.GET("/live/:username/:password/:id", func(ctx *gin.Context) { ctx.Status(http.StatusOK) })
	r.GET("/share/:token", func(ctx *gin.Context) { ctx.Status(http.StatusOK) })
	r.GET("/player_api.php", func(ctx *gin.Context) { ctx.Status(http.StatusOK) })

	secrets := []string{"alice", "s3cretPA$$", "produser42", "pr0vPass!", "tokentokentoken123", "proxyuser", "proxypass"}
	requests := []string{
		"/live/alice/s3cretPA$$/123.ts",
		"/live/produser42/pr0vPass!/123.ts",
		"/share/tokentokentoken123",
		"/player_api.php?username=alice&password=s3cretPA$$&action=get_vod_streams",
	}
	for _, target := range requests {
		out := captureDebugLogs(t, func() {
			req := httptest.NewRequest(http.MethodGet, target, nil)
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)
		})
		for _, s := range secrets {
			if strings.Contains(out, s) {
				t.Errorf("GET %s: log %q still contains %q", target, out, s)
			}
		}
		if !strings.Contains(out, "***") {
			t.Errorf("GET %s: log %q shows no redaction marker", target, out)
		}
	}
}
