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
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/lucasduport/stream-share/pkg/config"
)

const formCT = "application/x-www-form-urlencoded"

// viewerTestConfig returns a Config with local credentials alice/secret.
func viewerTestConfig() *Config {
	gin.SetMode(gin.TestMode)
	return &Config{ProxyConfig: &config.ProxyConfig{
		User: "alice", Password: "secret",
		HostConfig: &config.HostConfiguration{Hostname: "test.local", Port: 8080},
	}}
}

// newViewerRouter wires the production auth chain with a sentinel endpoint.
func newViewerRouter(c *Config) *gin.Engine {
	r := gin.New()
	ok := func(ctx *gin.Context) { ctx.String(http.StatusOK, "ok") }
	r.GET("/get.php", c.authenticate, ok)
	r.POST("/get.php", c.authenticate, ok)
	r.GET("/player_api.php", c.authenticate, c.xtreamPlayerAPIGET)
	r.POST("/player_api.php", c.appAuthenticate, c.xtreamPlayerAPIPOST)
	return r
}

// doRequest sends a request through r; chunked gives it an unknown Content-Length.
func doRequest(r *gin.Engine, method, target, ct, body string, chunked bool) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	if ct != "" {
		req.Header.Set("Content-Type", ct)
	}
	if chunked {
		req.ContentLength = -1
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

// TestViewerAuthCompatibility covers the logins that must keep working (GET
// query, POST form, body precedence, missing Content-Type) and the rejections:
// bad credentials 401, malformed form 400, multipart 415.
func TestViewerAuthCompatibility(t *testing.T) {
	r := newViewerRouter(viewerTestConfig())
	cases := []struct {
		name, method, target, ct, body string
		want                           int
	}{
		{"get query login", "GET", "/get.php?username=alice&password=secret", "", "", 200},
		{"get query wrong password", "GET", "/get.php?username=alice&password=nope", "", "", 401},
		{"get query missing password", "GET", "/get.php?username=alice", "", "", 400},
		{"post form login", "POST", "/get.php", formCT, "username=alice&password=secret", 200},
		{"post form wrong password", "POST", "/get.php", formCT, "username=alice&password=nope", 401},
		{"post form missing username", "POST", "/get.php", formCT, "password=secret", 400},
		{"post body beats query", "POST", "/get.php?username=alice&password=nope", formCT, "username=alice&password=secret", 200},
		{"post no content type", "POST", "/get.php", "", "username=alice&password=secret", 200},
		{"post json body not parsed", "POST", "/get.php?username=alice&password=secret", "application/json", `{"username":"mallory"}`, 200},
		{"malformed query", "GET", "/get.php?username=alice&password=%zz", "", "", 400},
		{"malformed form", "POST", "/get.php", formCT, "username=alice&password=%zz", 400},
		{"multipart get.php", "POST", "/get.php", "multipart/form-data; boundary=x", "--x--", 415},
		{"multipart player_api", "POST", "/player_api.php", "multipart/form-data; boundary=x", "--x--", 415},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := doRequest(r, tc.method, tc.target, tc.ct, tc.body, false)
			if w.Code != tc.want {
				t.Fatalf("status = %d, want %d (body %q)", w.Code, tc.want, w.Body.String())
			}
		})
	}
}

// TestViewerAuthParamCountLimits: 32 query/body parameters pass, 33 are refused.
func TestViewerAuthParamCountLimits(t *testing.T) {
	r := newViewerRouter(viewerTestConfig())
	withParams := func(n int) string {
		var b strings.Builder
		b.WriteString("username=alice&password=secret")
		for i := 2; i < n; i++ {
			fmt.Fprintf(&b, "&p%d=v", i)
		}
		return b.String()
	}
	for _, tc := range []struct {
		name, method, target, ct, body string
		want                           int
	}{
		{"query at limit", "GET", "/get.php?" + withParams(maxRequestParams), "", "", 200},
		{"query over limit", "GET", "/get.php?" + withParams(maxRequestParams+1), "", "", 400},
		{"body at limit", "POST", "/get.php", formCT, withParams(maxRequestParams), 200},
		{"body over limit", "POST", "/get.php", formCT, withParams(maxRequestParams + 1), 400},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if w := doRequest(r, tc.method, tc.target, tc.ct, tc.body, false); w.Code != tc.want {
				t.Fatalf("status = %d, want %d", w.Code, tc.want)
			}
		})
	}
	// The player_api GET handler carries its own bound, independent of the middleware.
	w := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(w)
	ctx.Request = httptest.NewRequest("GET", "/player_api.php?"+strings.Repeat("a=1&", maxRequestParams)+"a=1", nil)
	viewerTestConfig().xtreamPlayerAPIGET(ctx)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("player_api GET over limit: status = %d, want 400", w.Code)
	}
}

// TestViewerAuthBodyLimits verifies the form body cap: exactly at the limit is
// accepted, one byte over is refused with 413, known or unknown Content-Length.
func TestViewerAuthBodyLimits(t *testing.T) {
	r := newViewerRouter(viewerTestConfig())
	prefix := "username=alice&password=secret&pad="
	atLimit := prefix + strings.Repeat("x", maxFormBodyBytes-len(prefix))
	if w := doRequest(r, "POST", "/get.php", formCT, atLimit, false); w.Code != 200 {
		t.Fatalf("body at limit: status = %d, want 200", w.Code)
	}
	over := atLimit + "x"
	if w := doRequest(r, "POST", "/get.php", formCT, over, false); w.Code != 413 {
		t.Fatalf("body over limit: status = %d, want 413", w.Code)
	}
	if w := doRequest(r, "POST", "/get.php", formCT, over, true); w.Code != 413 {
		t.Fatalf("chunked body over limit: status = %d, want 413", w.Code)
	}
}

// TestViewerAuthOverLimitSkipsLDAP verifies an over-limit body is refused
// before any LDAP dial, and that a well-formed request does dial (not vacuous).
func TestViewerAuthOverLimitSkipsLDAP(t *testing.T) {
	// Counting listener that closes connections at once: dials are observed and fail fast.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	var dials atomic.Int32
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			dials.Add(1)
			_ = conn.Close()
		}
	}()
	c := viewerTestConfig()
	c.LDAPEnabled = true
	c.LDAPServer = "ldap://" + ln.Addr().String()
	r := newViewerRouter(c)

	if w := doRequest(r, "POST", "/get.php", formCT, strings.Repeat("x", maxFormBodyBytes+1), false); w.Code != 413 {
		t.Fatalf("over-limit body: status = %d, want 413", w.Code)
	}
	if n := dials.Load(); n != 0 {
		t.Fatalf("over-limit body triggered %d LDAP dials, want 0", n)
	}
	// A well-formed request does dial (and fails against the dead listener),
	// so the zero-dial assertion above is not vacuous.
	if w := doRequest(r, "POST", "/get.php", formCT, "username=alice&password=secret", false); w.Code != 401 {
		t.Fatalf("valid form against dead LDAP: status = %d, want 401", w.Code)
	}
	if dials.Load() == 0 {
		t.Fatal("well-formed request never dialed LDAP; test is vacuous")
	}
}

// TestPlayerAPIPOSTBoundsAndActions verifies the player_api.php chains: action
// parameters survive the bounded parse and reach the provider, an over-limit
// body is refused before any provider call, and GET login still works.
func TestPlayerAPIPOSTBoundsAndActions(t *testing.T) {
	invalidateCatalogCache()
	t.Cleanup(invalidateCatalogCache)
	var hits atomic.Int32
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[{"stream_id":"1","name":"Bounded","tv_archive":0}]`))
	}))
	defer provider.Close()
	c := viewerTestConfig()
	c.XtreamBaseURL, c.XtreamUser, c.XtreamPassword = provider.URL, "prov", "secret"
	r := newViewerRouter(c)

	w := doRequest(r, "POST", "/player_api.php", formCT, "username=alice&password=secret&action=get_vod_streams", false)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "Bounded") {
		t.Fatalf("player_api action: status = %d body = %s", w.Code, w.Body.String())
	}
	if n := hits.Load(); n != 1 {
		t.Fatalf("provider hits = %d, want 1", n)
	}
	if w := doRequest(r, "POST", "/player_api.php", formCT, strings.Repeat("x", maxFormBodyBytes+1), false); w.Code != 413 {
		t.Fatalf("over-limit player_api body: status = %d, want 413", w.Code)
	}
	if n := hits.Load(); n != 1 {
		t.Fatalf("over-limit body reached the provider: hits = %d, want 1", n)
	}
	w = doRequest(r, "GET", "/player_api.php?username=alice&password=secret", "", "", false)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "user_info") {
		t.Fatalf("player_api GET login: status = %d body = %s", w.Code, w.Body.String())
	}
}

// TestBoundedJSONBody verifies the internal API cap: at the limit the handler
// runs; one byte over is refused with 413 before the handler — and its database
// calls — runs, known or unknown Content-Length.
func TestBoundedJSONBody(t *testing.T) {
	gin.SetMode(gin.TestMode)
	var called atomic.Bool
	r := gin.New()
	r.POST("/api", boundedJSONBody(), func(ctx *gin.Context) {
		called.Store(true)
		ctx.Status(http.StatusOK)
	})
	atLimit := strings.Repeat("x", maxJSONBodyBytes)
	if w := doRequest(r, "POST", "/api", "application/json", atLimit, false); w.Code != 200 || !called.Load() {
		t.Fatalf("body at limit: status = %d called = %v", w.Code, called.Load())
	}
	called.Store(false)
	over := atLimit + "x"
	if w := doRequest(r, "POST", "/api", "application/json", over, false); w.Code != 413 {
		t.Fatalf("body over limit: status = %d, want 413", w.Code)
	}
	if w := doRequest(r, "POST", "/api", "application/json", over, true); w.Code != 413 {
		t.Fatalf("chunked over limit: status = %d, want 413", w.Code)
	}
	if called.Load() {
		t.Fatal("over-limit body reached the handler")
	}
}
