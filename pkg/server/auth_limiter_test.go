package server

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/lucasduport/stream-share/pkg/config"
)

// fakeClock is an injectable clock for single-threaded tests.
type fakeClock struct{ t time.Time }

func (f *fakeClock) now() time.Time          { return f.t }
func (f *fakeClock) advance(d time.Duration) { f.t = f.t.Add(d) }

func authTestConfig(reverseProxy bool) *Config {
	return &Config{ProxyConfig: &config.ProxyConfig{
		User: "alice", Password: "secret", ReverseProxyEnabled: reverseProxy,
	}}
}

func newEngine(t *testing.T, c *Config) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	r := gin.New()
	if err := c.applyTrustedProxies(r); err != nil {
		t.Fatal(err)
	}
	return r
}

func do(r *gin.Engine, req *http.Request) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func get(r *gin.Engine, target, remote, xff string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, target, nil)
	req.RemoteAddr = remote
	if xff != "" {
		req.Header.Set("X-Forwarded-For", xff)
	}
	return do(r, req)
}

func failN(r *gin.Engine, target, remote, xff string, n int) *httptest.ResponseRecorder {
	var w *httptest.ResponseRecorder
	for i := 0; i < n; i++ {
		w = get(r, target, remote, xff)
	}
	return w
}

func expect(t *testing.T, w *httptest.ResponseRecorder, want int, ctx string) {
	t.Helper()
	if w.Code != want {
		t.Fatalf("%s: got %d, want %d", ctx, w.Code, want)
	}
}

// authEngine wires real authenticate behind failLimitAuth; the handler
// answers 206 to Range requests.
func authEngine(t *testing.T, c *Config) *gin.Engine {
	t.Helper()
	r := newEngine(t, c)
	r.GET("/get.php", c.failLimitAuth(), c.authenticate, func(ctx *gin.Context) {
		if ctx.GetHeader("Range") != "" {
			ctx.Status(http.StatusPartialContent)
			return
		}
		ctx.Status(http.StatusOK)
	})
	return r
}

func entryCount(l *failureLimiter) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.entries)
}

func TestFailureLimiter(t *testing.T) {
	l := (&Config{}).failLimiter()
	clock := &fakeClock{t: time.Now()}
	l.now = clock.now
	key := "viewer:ip:192.0.2.1"
	for i := 0; i < authFailIPThreshold-1; i++ {
		l.recordFailure(key, authFailIPThreshold)
	}
	if _, blocked := l.retryAfter(key); blocked {
		t.Fatal("blocked before the threshold")
	}
	l.recordFailure(key, authFailIPThreshold)
	if retry, blocked := l.retryAfter(key); !blocked || retry <= 0 || retry > authBlockDuration {
		t.Fatalf("at threshold: blocked=%v retry=%v", blocked, retry)
	}
	for i := 0; i < authFailIPThreshold; i++ {
		l.recordFailure(key, authFailIPThreshold)
		clock.advance(authFailWindow + time.Second)
	}
	if _, blocked := l.retryAfter(key); blocked {
		t.Fatal("failures outside the window accumulated")
	}
	l.recordFailure("viewer:ip:192.0.2.2", authFailIPThreshold)
	clock.advance(authFailWindow + authBlockDuration + time.Second)
	l.retryAfter(key)
	if n := entryCount(l); n != 0 {
		t.Fatalf("janitor left %d entries, want 0", n)
	}
	for i := 0; i < authLimiterMaxKeys; i++ {
		clock.advance(time.Millisecond)
		l.recordFailure(fmt.Sprintf("viewer:ip:10.1.%d.%d", i/256, i%256), authFailIPThreshold)
	}
	l.recordFailure("viewer:ip:203.0.113.9", authFailIPThreshold)
	if n := entryCount(l); n != authLimiterMaxKeys {
		t.Fatalf("entries = %d, want cap %d", n, authLimiterMaxKeys)
	}
	l.mu.Lock()
	_, ok := l.entries["viewer:ip:10.1.0.0"]
	l.mu.Unlock()
	if ok {
		t.Fatal("oldest entry not evicted")
	}
}

func TestFailLimitAuth(t *testing.T) {
	c := authTestConfig(false)
	clock := &fakeClock{t: time.Now()}
	c.failLimiter().now = clock.now
	r := authEngine(t, c)
	remote := "192.0.2.10:5000"
	bad := "/get.php?username=alice&password=wrong"
	good := "/get.php?username=alice&password=secret"
	for i := 0; i < authFailIPThreshold; i++ {
		expect(t, get(r, bad, remote, ""), http.StatusUnauthorized, "auth attempt")
	}
	w := get(r, bad, remote, "")
	expect(t, w, http.StatusTooManyRequests, "after threshold")
	secs, err := strconv.Atoi(w.Header().Get("Retry-After"))
	if err != nil || secs < 1 || secs > int(authBlockDuration/time.Second) {
		t.Fatalf("Retry-After = %q, want 1..%d", w.Header().Get("Retry-After"), int(authBlockDuration/time.Second))
	}
	// Rejected before the credential check, even with valid credentials.
	expect(t, get(r, good, remote, ""), http.StatusTooManyRequests, "blocked with valid credentials")
	clock.advance(authBlockDuration + time.Second)
	expect(t, get(r, good, remote, ""), http.StatusOK, "after block expiry")
	expect(t, get(r, good, "192.0.2.21:5000", ""), http.StatusOK, "other client valid")
	expect(t, get(r, bad, "192.0.2.21:5000", ""), http.StatusUnauthorized, "other client bad")
	other := "192.0.2.22:5000"
	for i := 0; i < 2*authFailIPThreshold; i++ {
		req := httptest.NewRequest(http.MethodGet, good, nil)
		req.RemoteAddr = other
		req.Header.Set("Range", "bytes=0-99")
		expect(t, do(r, req), http.StatusPartialContent, "valid range request")
	}
	expect(t, failN(r, bad, other, "", authFailIPThreshold-1), http.StatusUnauthorized, "failures before reset")
	expect(t, get(r, good, other, ""), http.StatusOK, "reset by success")
}

func TestFailLimitTrustedProxy(t *testing.T) {
	bad := "/get.php?username=alice&password=wrong"
	good := "/get.php?username=alice&password=secret"
	c := authTestConfig(false)
	r := authEngine(t, c)
	failN(r, bad, "192.0.2.30:5000", "198.51.100.1", authFailIPThreshold)
	expect(t, get(r, bad, "192.0.2.30:5000", "198.51.100.99"), http.StatusTooManyRequests, "spoofed XFF")
	c2 := authTestConfig(true)
	r2 := authEngine(t, c2)
	failN(r2, bad, "10.0.0.5:5000", "203.0.113.10", authFailIPThreshold)
	expect(t, get(r2, bad, "10.0.0.5:5000", "203.0.113.10"), http.StatusTooManyRequests, "forwarded client")
	expect(t, get(r2, good, "10.0.0.5:5000", "203.0.113.11"), http.StatusOK, "other forwarded client")
	c3 := authTestConfig(true)
	r3 := authEngine(t, c3)
	failN(r3, bad, "203.0.113.7:5000", "198.51.100.1", authFailIPThreshold)
	expect(t, get(r3, bad, "203.0.113.7:5000", "198.51.100.99"), http.StatusTooManyRequests, "untrusted peer XFF")
}

func TestFailLimitUsername(t *testing.T) {
	c := authTestConfig(false)
	r := newEngine(t, c)
	r.GET("/live/:username/:password/:id", c.failLimitAuth(), c.authWithPathCredentials(), func(ctx *gin.Context) {
		ctx.Status(http.StatusOK)
	})
	for i := 0; i < authFailUserThreshold; i++ {
		remote := fmt.Sprintf("192.0.2.%d:5000", i+1)
		expect(t, get(r, "/live/bob/wrong/42.ts", remote, ""), http.StatusUnauthorized, "username attempt")
	}
	expect(t, get(r, "/live/bob/wrong/42.ts", "192.0.2.250:5000", ""), http.StatusTooManyRequests, "blocked username, fresh IP")
	expect(t, get(r, "/live/alice/secret/42.ts", "192.0.2.250:5000", ""), http.StatusOK, "other username")
	r.POST("/player_api.php", c.failLimitAuth(), func(ctx *gin.Context) {
		body, err := io.ReadAll(ctx.Request.Body)
		if err != nil || !strings.Contains(string(body), "username=carol") {
			t.Errorf("handler saw a consumed or altered body: %q, err=%v", body, err)
		}
		markAuthResult(ctx, false) // simulate the credential result of a failed login
		ctx.AbortWithStatus(http.StatusUnauthorized)
	})
	for i := 0; i < authFailUserThreshold+5; i++ {
		req := httptest.NewRequest(http.MethodPost, "/player_api.php", strings.NewReader("username=carol&password=wrong"))
		req.RemoteAddr = fmt.Sprintf("198.51.100.%d:5000", i+1)
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		expect(t, do(r, req), http.StatusUnauthorized, "body attempt")
	}
	l := c.failLimiter()
	l.mu.Lock()
	defer l.mu.Unlock()
	if _, ok := l.entries["viewer:user:carol"]; ok {
		t.Fatal("body-derived username was tracked")
	}
}

// TestFailLimitOutcomeMarkers proves counting follows the explicit validation
// marker, never the response status.
func TestFailLimitOutcomeMarkers(t *testing.T) {
	c := authTestConfig(false)
	r := newEngine(t, c)
	r.GET("/upstream.php", c.failLimitAuth(), c.authenticate, func(ctx *gin.Context) {
		ctx.AbortWithStatus(http.StatusUnauthorized)
	})
	r.GET("/public.php", c.failLimitAuth(), func(ctx *gin.Context) {
		ctx.AbortWithStatus(http.StatusUnauthorized)
	})
	good := "/upstream.php?username=alice&password=secret"
	bad := "/upstream.php?username=alice&password=wrong"
	remote := "192.0.2.60:5000"
	failN(r, "/public.php", remote, "", 2*authFailIPThreshold)
	if n := entryCount(c.failLimiter()); n != 0 {
		t.Fatalf("unmarked statuses changed counters: %d entries", n)
	}
	for i := 0; i < authFailIPThreshold+5; i++ {
		expect(t, get(r, good, remote, ""), http.StatusUnauthorized, "valid login + upstream 401")
	}
	expect(t, failN(r, bad, remote, "", authFailIPThreshold), http.StatusUnauthorized, "real failures")
	expect(t, get(r, bad, remote, ""), http.StatusTooManyRequests, "after real failures")
}

// TestFailLimitPOSTQueryUsername proves a misleading query username on POST
// (body-authoritative routes) neither increments nor resets another user's
// counter, while GET query and path username tracking still work.
func TestFailLimitPOSTQueryUsername(t *testing.T) {
	c := authTestConfig(false)
	r := newEngine(t, c)
	r.GET("/get.php", c.failLimitAuth(), c.authenticate, func(ctx *gin.Context) { ctx.Status(http.StatusOK) })
	r.POST("/player_api.php", c.failLimitAuth(), c.appAuthenticate, func(ctx *gin.Context) { ctx.Status(http.StatusOK) })
	post := func(target, body, remote string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, target, strings.NewReader(body))
		req.RemoteAddr = remote
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		return do(r, req)
	}
	for i := 0; i < authFailUserThreshold+5; i++ {
		remote := fmt.Sprintf("198.51.100.%d:5000", i+1)
		expect(t, post("/player_api.php?username=alice", "username=bob&password=wrong", remote), http.StatusUnauthorized, "POST misleading query")
	}
	expect(t, get(r, "/get.php?username=alice&password=secret", "192.0.2.80:5000", ""), http.StatusOK, "alice not blocked by POST query")
	bad := "/get.php?username=carol&password=wrong"
	for i := 0; i < authFailUserThreshold-5; i++ {
		remote := fmt.Sprintf("192.0.2.%d:5000", i+1)
		expect(t, get(r, bad, remote, ""), http.StatusUnauthorized, "seed carol")
	}
	expect(t, post("/player_api.php?username=carol", "username=alice&password=secret", "192.0.2.99:5000"), http.StatusOK, "POST valid body, misleading query")
	for i := 0; i < 5; i++ {
		remote := fmt.Sprintf("192.0.2.%d:5000", 50+i)
		expect(t, get(r, bad, remote, ""), http.StatusUnauthorized, "carol after POST")
	}
	expect(t, get(r, bad, "192.0.2.99:5000", ""), http.StatusTooManyRequests, "carol block proves no reset")
	for i := 0; i < authFailUserThreshold; i++ {
		remote := fmt.Sprintf("192.0.3.%d:5000", i+1)
		expect(t, get(r, "/get.php?username=dave&password=wrong", remote, ""), http.StatusUnauthorized, "GET query attempt")
	}
	expect(t, get(r, "/get.php?username=dave&password=secret", "192.0.3.100:5000", ""), http.StatusTooManyRequests, "GET query username blocked")
}

func TestFailLimitConcurrent(t *testing.T) {
	c := authTestConfig(false)
	r := authEngine(t, c)
	bad := "/get.php?username=alice&password=wrong"
	good := "/get.php?username=alice&password=secret"
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			remote := fmt.Sprintf("192.0.2.%d:5000", 60+g)
			for i := 0; i < 50; i++ {
				target := good
				if (i+g)%3 == 0 {
					target = bad
				}
				get(r, target, remote, "")
			}
		}(g)
	}
	wg.Wait()
	if n := entryCount(c.failLimiter()); n > authLimiterMaxKeys {
		t.Fatalf("entries = %d, exceeds cap %d", n, authLimiterMaxKeys)
	}
}
