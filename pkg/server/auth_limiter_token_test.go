package server

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/lucasduport/stream-share/pkg/session"
	"github.com/lucasduport/stream-share/pkg/types"
)

// PR 5B tests: internal API class and download/share token class. Both are
// IP-only (trackUsername=false); usernames on API routes name managed users,
// and token routes carry no username. Helpers (get, do, expect, failN,
// newEngine, authTestConfig, entryCount) live in auth_limiter_test.go (PR 5A).

func apiGet(r *gin.Engine, target, remote, key string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, target, nil)
	req.RemoteAddr = remote
	req.Header.Set("X-API-Key", key)
	return do(r, req)
}

// apiEngine wires the REAL production internal-API chain (setupInternalAPI:
// failLimit("api") -> apiKeyAuth -> handlers, in api.go) so broken or missing
// api.go wiring cannot pass these tests. Only the nil-safe /api/internal/ping
// handler is exercised; the other registered handlers need a live database.
func apiEngine(t *testing.T, c *Config) *gin.Engine {
	t.Helper()
	r := newEngine(t, c)
	c.setupInternalAPI(r)
	return r
}

func TestFailLimitAPI(t *testing.T) {
	old := GetAPIKey()
	SetAPIKey("test-key")
	defer SetAPIKey(old)
	c := authTestConfig(false)
	r := apiEngine(t, c)
	remote := "192.0.2.50:5000"
	for i := 0; i < authFailIPThreshold; i++ {
		expect(t, apiGet(r, "/api/internal/ping", remote, "wrong"), http.StatusUnauthorized, "api attempt")
	}
	expect(t, apiGet(r, "/api/internal/ping", remote, "wrong"), http.StatusTooManyRequests, "api after threshold")
	// Blocked clients are rejected before the key check, even with a valid key.
	expect(t, apiGet(r, "/api/internal/ping", remote, "test-key"), http.StatusTooManyRequests, "blocked with valid key")
	expect(t, apiGet(r, "/api/internal/ping", "192.0.2.51:5000", "test-key"), http.StatusOK, "valid key, other client")
}

func TestFailLimitClassIsolation(t *testing.T) {
	old := GetAPIKey()
	SetAPIKey("test-key")
	defer SetAPIKey(old)
	c := authTestConfig(false)
	c.shares = newShareStore()
	now := time.Now()
	c.shares.put(&types.LiveShare{
		Token: "goodtoken", StreamID: "1", Title: "Channel", CreatedBy: "alice",
		StartsAt: now.Add(-time.Minute), EndsAt: now.Add(time.Hour), CreatedAt: now,
	})
	r := apiEngine(t, c)
	r.GET("/get.php", c.failLimitAuth(), c.authenticate, func(ctx *gin.Context) { ctx.Status(http.StatusOK) })
	r.GET("/share/:token", c.failLimit("token", false), c.handleSharePlaylist)
	bad := "/get.php?username=alice&password=wrong"

	// viewer vs api: an api success must not reset a viewer block...
	x := "192.0.2.70:5000"
	expect(t, failN(r, bad, x, "", authFailIPThreshold-1), http.StatusUnauthorized, "viewer failures")
	expect(t, apiGet(r, "/api/internal/ping", x, "test-key"), http.StatusOK, "api success")
	expect(t, get(r, bad, x, ""), http.StatusUnauthorized, "10th viewer failure")
	expect(t, get(r, bad, x, ""), http.StatusTooManyRequests, "viewer block survives api success")
	// ...and a viewer block must not affect the api class.
	expect(t, apiGet(r, "/api/internal/ping", x, "wrong"), http.StatusUnauthorized, "api unaffected by viewer block")

	// viewer vs token: a token success must not reset a viewer block...
	y := "192.0.2.71:5000"
	expect(t, failN(r, bad, y, "", authFailIPThreshold-1), http.StatusUnauthorized, "viewer failures 2")
	expect(t, get(r, "/share/goodtoken", y, ""), http.StatusOK, "token success")
	expect(t, get(r, bad, y, ""), http.StatusUnauthorized, "10th viewer failure 2")
	expect(t, get(r, bad, y, ""), http.StatusTooManyRequests, "viewer block survives token success")
	// ...and a token block must not affect the viewer class.
	z := "192.0.2.72:5000"
	expect(t, failN(r, "/share/nope", z, "", authFailIPThreshold), http.StatusNotFound, "token failures")
	expect(t, get(r, "/share/nope", z, ""), http.StatusTooManyRequests, "token blocked")
	expect(t, get(r, bad, z, ""), http.StatusUnauthorized, "viewer unaffected by token block")

	// api vs token: an api success must not reset a token block...
	w := "192.0.2.73:5000"
	expect(t, failN(r, "/share/nope", w, "", authFailIPThreshold-1), http.StatusNotFound, "token failures 2")
	expect(t, apiGet(r, "/api/internal/ping", w, "test-key"), http.StatusOK, "api success 2")
	expect(t, get(r, "/share/nope", w, ""), http.StatusNotFound, "10th token failure")
	expect(t, get(r, "/share/nope", w, ""), http.StatusTooManyRequests, "token block survives api success")
	// ...and a token block must not affect the api class, in either direction:
	// neither the error path nor valid-key access may be throttled by it.
	v := "192.0.2.74:5000"
	expect(t, failN(r, "/share/nope", v, "", authFailIPThreshold), http.StatusNotFound, "token failures 3")
	expect(t, get(r, "/share/nope", v, ""), http.StatusTooManyRequests, "token blocked 2")
	expect(t, apiGet(r, "/api/internal/ping", v, "wrong"), http.StatusUnauthorized, "api error unaffected by token block")
	expect(t, apiGet(r, "/api/internal/ping", v, "test-key"), http.StatusOK, "api valid key unaffected by token block")
}

func shareEngine(t *testing.T, c *Config) *gin.Engine {
	t.Helper()
	r := newEngine(t, c)
	r.GET("/share/:token", c.failLimit("token", false), c.handleSharePlaylist)
	// A validated token whose request later fails (downstream 404/410) must
	// not be counted: the marker was already recorded at validation.
	r.GET("/sharefile/:token", c.failLimit("token", false), func(ctx *gin.Context) {
		if _, ok := c.shareFromRequest(ctx); !ok {
			return
		}
		ctx.String(http.StatusNotFound, "missing file\n")
	})
	r.GET("/sharegone/:token", c.failLimit("token", false), func(ctx *gin.Context) {
		if _, ok := c.shareFromRequest(ctx); !ok {
			return
		}
		ctx.String(http.StatusGone, "gone downstream\n")
	})
	return r
}

func putShare(c *Config, token string, startsAt, endsAt time.Time, revokedAt *time.Time) {
	c.shares.put(&types.LiveShare{
		Token: token, StreamID: "1", Title: "Channel", CreatedBy: "alice",
		StartsAt: startsAt, EndsAt: endsAt, RevokedAt: revokedAt, CreatedAt: time.Now(),
	})
}

func TestFailLimitToken(t *testing.T) {
	now := time.Now()
	revoked := now.Add(-time.Minute)

	// Unknown tokens are failed validations and count.
	c := authTestConfig(false)
	c.shares = newShareStore()
	r := shareEngine(t, c)
	remote := "192.0.2.40:5000"
	for i := 0; i < authFailIPThreshold; i++ {
		expect(t, get(r, "/share/nope", remote, ""), http.StatusNotFound, "unknown token")
	}
	expect(t, get(r, "/share/nope", remote, ""), http.StatusTooManyRequests, "unknown token after threshold")

	// Nil store: no token can validate; also failed validations that count.
	cNil := authTestConfig(false)
	rNil := shareEngine(t, cNil)
	remoteNil := "192.0.2.42:5000"
	for i := 0; i < authFailIPThreshold; i++ {
		expect(t, get(rNil, "/share/nope", remoteNil, ""), http.StatusNotFound, "nil store token")
	}
	expect(t, get(rNil, "/share/nope", remoteNil, ""), http.StatusTooManyRequests, "nil store after threshold")

	// Revoked and ended shares are failed validations (410) and count.
	putShare(c, "revokedtoken", now.Add(-time.Hour), now.Add(time.Hour), &revoked)
	putShare(c, "endedtoken", now.Add(-2*time.Hour), now.Add(-time.Hour), nil)
	remoteRev := "192.0.2.43:5000"
	for i := 0; i < authFailIPThreshold; i++ {
		expect(t, get(r, "/share/revokedtoken", remoteRev, ""), http.StatusGone, "revoked token")
	}
	expect(t, get(r, "/share/revokedtoken", remoteRev, ""), http.StatusTooManyRequests, "revoked after threshold")
	remoteEnd := "192.0.2.44:5000"
	for i := 0; i < authFailIPThreshold; i++ {
		expect(t, get(r, "/share/endedtoken", remoteEnd, ""), http.StatusGone, "ended token")
	}
	expect(t, get(r, "/share/endedtoken", remoteEnd, ""), http.StatusTooManyRequests, "ended after threshold")

	// Scheduled and active tokens validate (true) and are never counted, even
	// when the request later fails downstream with 404 or 410.
	putShare(c, "scheduledtoken", now.Add(time.Hour), now.Add(2*time.Hour), nil)
	putShare(c, "activetoken", now.Add(-time.Minute), now.Add(time.Hour), nil)
	remoteOk := "192.0.2.45:5000"
	for i := 0; i < 2*authFailIPThreshold; i++ {
		expect(t, get(r, "/share/scheduledtoken", remoteOk, ""), http.StatusOK, "scheduled token")
		expect(t, get(r, "/sharefile/activetoken", remoteOk, ""), http.StatusNotFound, "active + downstream 404")
		expect(t, get(r, "/sharegone/activetoken", remoteOk, ""), http.StatusGone, "active + downstream 410")
	}
}

func TestFailLimitTemporaryToken(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("media"))
	}))
	defer upstream.Close()

	c := authTestConfig(false)
	c.sessionManager = session.NewSessionManager(nil)
	r := newEngine(t, c)
	r.GET("/download/:token", c.failLimit("token", false), c.handleTemporaryLink)

	// Unknown temporary tokens are failed validations and count.
	remote := "192.0.2.60:5000"
	for i := 0; i < authFailIPThreshold; i++ {
		expect(t, get(r, "/download/nope", remote, ""), http.StatusNotFound, "unknown temp token")
	}
	expect(t, get(r, "/download/nope", remote, ""), http.StatusTooManyRequests, "unknown temp token after threshold")

	// A valid temporary token validates (true) on GetTemporaryLink success;
	// the proxied upstream response afterwards is not a token guess.
	token, err := c.sessionManager.GenerateTemporaryLink("alice", "", "Title", upstream.URL)
	if err != nil {
		t.Fatal(err)
	}
	remoteOk := "192.0.2.61:5000"
	for i := 0; i < 2*authFailIPThreshold; i++ {
		expect(t, get(r, "/download/"+token, remoteOk, ""), http.StatusOK, "valid temp token")
	}

	// A valid temporary token whose upstream later answers 404 or 410 is
	// still a validated credential: markAuthResult(true) was recorded at
	// GetTemporaryLink success, so the downstream status is ignored and the
	// responses must never become 429, however many requests are made.
	missing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer missing.Close()
	gone := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusGone)
	}))
	defer gone.Close()
	tokMissing, err := c.sessionManager.GenerateTemporaryLink("alice", "", "Missing", missing.URL)
	if err != nil {
		t.Fatal(err)
	}
	tokGone, err := c.sessionManager.GenerateTemporaryLink("alice", "", "Gone", gone.URL)
	if err != nil {
		t.Fatal(err)
	}
	remoteDown := "192.0.2.62:5000"
	for i := 0; i < 2*authFailIPThreshold; i++ {
		expect(t, get(r, "/download/"+tokMissing, remoteDown, ""), http.StatusNotFound, "valid token + upstream 404")
		expect(t, get(r, "/download/"+tokGone, remoteDown, ""), http.StatusGone, "valid token + upstream 410")
	}
}
