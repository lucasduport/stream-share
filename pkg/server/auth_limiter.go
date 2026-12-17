/*
 * stream-share is a project to efficiently share the use of an IPTV service.
 * Copyright (C) 2026  Lucas Duport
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
	"math"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/lucasduport/stream-share/pkg/types"
)

// Failure-based rate limiting for credential checks: only FAILURES count, so
// playback (re-sending credentials on every Range request) is never throttled.
// Blocks trip at authFailIPThreshold failures per authFailWindow per client IP,
// or authFailUserThreshold per username from authoritative sources only (path
// parameter, or query on GET; the body is never read). A success resets the
// counters; a tripped key gets 429 + Retry-After for authBlockDuration,
// rejected before any credential check. State is bounded (authLimiterMaxKeys,
// oldest evicted) and janitor-swept; the client IP is ctx.ClientIP(), so
// spoofed X-Forwarded-For mints no identities. Counting never infers outcomes
// from HTTP status: credential middleware records an explicit result with
// markAuthResult and failLimit consumes only that marker — parse errors,
// public routes and downstream/upstream statuses change nothing. Each
// credential class uses its own key namespace.
const (
	authFailWindow        = 5 * time.Minute
	authFailIPThreshold   = 10
	authFailUserThreshold = 25
	authBlockDuration     = 5 * time.Minute
	authLimiterMaxKeys    = 4096
	authJanitorInterval   = time.Minute
)

// authResultKey carries the explicit validation outcome: true = validated,
// false = rejected. Absent = no validation ran.
const authResultKey = "stream-share:auth-result"

// markAuthResult records the validation outcome for failLimit to consume.
func markAuthResult(ctx *gin.Context, ok bool) { ctx.Set(authResultKey, ok) }

// failEntry is the failure state of one key (an IP or a username).
type failEntry struct {
	threshold    int
	count        int
	windowStart  time.Time
	blockedUntil time.Time
}

// failureLimiter counts failed credential checks per key; safe for concurrent use.
type failureLimiter struct {
	mu        sync.Mutex
	entries   map[string]*failEntry
	now       func() time.Time // injectable for tests
	lastSweep time.Time
}

// retryAfter reports whether key is blocked and for how long; it also runs
// the janitor at most once per authJanitorInterval.
func (l *failureLimiter) retryAfter(key string) (time.Duration, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	if now.Sub(l.lastSweep) >= authJanitorInterval {
		l.lastSweep = now
		l.sweepLocked(now)
	}
	e, ok := l.entries[key]
	if !ok {
		return 0, false
	}
	if remaining := e.blockedUntil.Sub(now); remaining > 0 {
		return remaining, true
	}
	return 0, false
}

// recordFailure counts one failed check, tripping the block at the threshold.
func (l *failureLimiter) recordFailure(key string, threshold int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	e, ok := l.entries[key]
	if !ok {
		l.makeRoomLocked(now)
		e = &failEntry{threshold: threshold, windowStart: now}
		l.entries[key] = e
	}
	if now.Sub(e.windowStart) >= authFailWindow {
		// Window elapsed: start a fresh one instead of accumulating forever.
		e.count = 0
		e.windowStart = now
		e.blockedUntil = time.Time{}
	}
	e.count++
	if e.count >= e.threshold {
		e.blockedUntil = now.Add(authBlockDuration)
	}
}

// recordSuccess clears key's counters: successes never accumulate towards a block.
func (l *failureLimiter) recordSuccess(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.entries, key)
}

// sweepLocked removes entries that are neither counting nor blocking anymore.
func (l *failureLimiter) sweepLocked(now time.Time) {
	for k, e := range l.entries {
		if now.Sub(e.windowStart) >= authFailWindow && !now.Before(e.blockedUntil) {
			delete(l.entries, k)
		}
	}
}

// makeRoomLocked caps the map at authLimiterMaxKeys, evicting expired entries
// first, then the oldest windowStart. The caller holds l.mu.
func (l *failureLimiter) makeRoomLocked(now time.Time) {
	if len(l.entries) < authLimiterMaxKeys {
		return
	}
	l.sweepLocked(now)
	if len(l.entries) < authLimiterMaxKeys {
		return
	}
	oldestKey := ""
	var oldest time.Time
	for k, e := range l.entries {
		if oldestKey == "" || e.windowStart.Before(oldest) {
			oldestKey, oldest = k, e.windowStart
		}
	}
	delete(l.entries, oldestKey)
}

// failLimiter returns the Config's limiter, created on first use.
func (c *Config) failLimiter() *failureLimiter {
	c.failuresOnce.Do(func() {
		c.failures = &failureLimiter{entries: make(map[string]*failEntry), now: time.Now}
	})
	return c.failures
}

// failLimit builds the middleware enforcing failure-based limiting on one
// authenticated route. class namespaces the counters; trackUsername adds a
// per-username counter from authoritative parameters only. The block check
// runs before credential verification; the counting after it consumes only
// the markAuthResult outcome, never the response status; bodies are never read.
func (c *Config) failLimit(class string, trackUsername bool) gin.HandlerFunc {
	return func(ctx *gin.Context) {
		l := c.failLimiter()
		ipKey := class + ":ip:" + ctx.ClientIP()
		userKey := ""
		if trackUsername {
			// Authoritative sources only: path parameter, or query on GET.
			// POST/body routes are IP-only (the unread body is authoritative).
			if u := ctx.Param("username"); u != "" {
				userKey = class + ":user:" + u
			} else if ctx.Request.Method == http.MethodGet {
				if u := ctx.Query("username"); u != "" {
					userKey = class + ":user:" + u
				}
			}
		}
		retry, blocked := l.retryAfter(ipKey)
		if userKey != "" {
			if r, b := l.retryAfter(userKey); b && r > retry {
				retry, blocked = r, true
			}
		}
		if blocked {
			ctx.Header("Retry-After", strconv.Itoa(int(math.Ceil(retry.Seconds()))))
			ctx.AbortWithStatusJSON(http.StatusTooManyRequests, types.APIResponse{Success: false, Error: "too many failed authentication attempts, retry later"})
			return
		}
		ctx.Next()
		v, ok := ctx.Get(authResultKey)
		valid, isBool := v.(bool)
		if !ok || !isBool {
			return // no (bool) validation outcome recorded: nothing to count
		}
		if valid {
			l.recordSuccess(ipKey)
			if userKey != "" {
				l.recordSuccess(userKey)
			}
			return
		}
		l.recordFailure(ipKey, authFailIPThreshold)
		if userKey != "" {
			l.recordFailure(userKey, authFailUserThreshold)
		}
	}
}

// failLimitAuth guards viewer credential routes, per route only.
func (c *Config) failLimitAuth() gin.HandlerFunc {
	return c.failLimit("viewer", true)
}
