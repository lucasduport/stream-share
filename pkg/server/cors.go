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
	"strings"

	"github.com/gin-contrib/cors"
	"github.com/gin-gonic/gin"
	"github.com/lucasduport/stream-share/pkg/utils"
)

// corsMiddleware enforces a fail-closed cross-origin policy, replacing
// cors.Default() (allow-all): cross-origin browser access is denied unless
// the exact origin is allowlisted via CORS_ALLOWED_ORIGINS. Requests without
// an Origin header (IPTV players) and same-host origins pass through.
func (c *Config) corsMiddleware() gin.HandlerFunc {
	allowed := map[string]bool{}
	for _, o := range strings.Split(c.CorsAllowedOrigins, ",") {
		o = strings.TrimRight(strings.TrimSpace(o), "/")
		if o == "" {
			continue
		}
		if !strings.HasPrefix(o, "http://") && !strings.HasPrefix(o, "https://") {
			// Fail closed: an unparseable entry is denied, not guessed at.
			utils.WarnLog("CORS: ignoring invalid origin %q (want an exact origin like https://dashboard.example.com)", o)
			continue
		}
		allowed[o] = true
	}
	cfg := cors.DefaultConfig()
	// AllowOriginFunc, not AllowOrigins: gin-contrib/cors panics on an empty
	// AllowOrigins, while a func stays valid and denies all when empty.
	cfg.AllowOriginFunc = func(origin string) bool { return allowed[origin] }
	return cors.New(cfg)
}
