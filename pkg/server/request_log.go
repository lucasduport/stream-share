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
	"net/url"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/lucasduport/stream-share/pkg/utils"
)

// verboseRequestLogger is the debug-mode request logger: like
// quietRequestLogger it redacts the URI (gin.Logger() leaked raw paths), but
// logs every request rather than only failures.
func (c *Config) verboseRequestLogger() gin.HandlerFunc {
	return func(ctx *gin.Context) {
		start := time.Now()
		ctx.Next()
		utils.DebugLog("[HTTP] %d | %v | %s | %s %q",
			ctx.Writer.Status(), time.Since(start), ctx.ClientIP(), ctx.Request.Method,
			c.redactRequestURI(ctx.Request.URL, ctx.FullPath()))
	}
}

// redactRequestURI renders a URL for logging with every credential masked:
// query credentials (utils.MaskQuery), segments the route declares as
// :username/:password/:token, and any segment matching the configured
// credentials — whole, per "/" component (credentials may contain raw or
// escaped separators), or unescaped. Over-masking beats leaking. route is
// the matched pattern (ctx.FullPath()); "" keeps scheme/host, masks userinfo.
func (c *Config) redactRequestURI(u *url.URL, route string) string {
	secrets := map[string]bool{}
	var credentials []string
	if p := c.ProxyConfig; p != nil {
		credentials = []string{p.User.String(), p.Password.String(), p.XtreamUser.String(), p.XtreamPassword.String()}
	}
	for _, s := range credentials {
		if s == "" {
			continue
		}
		forms := []string{s}
		if d, err := url.PathUnescape(s); err == nil && d != s {
			forms = append(forms, d)
		}
		for _, f := range forms {
			secrets[f] = true
			for _, part := range strings.Split(f, "/") {
				if part != "" {
					secrets[part] = true
				}
			}
		}
	}
	segs := strings.Split(u.Path, "/")
	routeSegs := strings.Split(route, "/")
	for i, seg := range segs {
		if secrets[seg] || (i < len(routeSegs) && (routeSegs[i] == ":username" || routeSegs[i] == ":password" || routeSegs[i] == ":token")) {
			segs[i] = "***"
		}
	}
	out := strings.Join(segs, "/")
	if u.Host != "" {
		host := u.Host
		if u.User != nil {
			host = "***@" + host
		}
		scheme := u.Scheme
		if scheme == "" {
			scheme = "http"
		}
		out = scheme + "://" + host + out
	}
	if u.RawQuery == "" {
		return out
	}
	return out + "?" + utils.MaskQuery(u.RawQuery)
}
