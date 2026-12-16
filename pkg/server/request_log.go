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

// verboseRequestLogger is the debug-mode request logger. It replaces
// gin.Logger(), which writes the raw request path: stream URLs carry
// usernames and passwords as path segments and share/download links carry
// bearer tokens, so every debug-mode request log leaked credentials. Like
// quietRequestLogger it renders the URI through redactRequestURI; unlike it,
// it logs every request rather than only failures.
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
// username/password query parameters, path segments the matched route declares
// as :username, :password or :token (stream routes carry viewer credentials as
// /live/<user>/<pass>/<id>; share/download links carry bearer tokens), and any
// segment equal to the proxy's or provider's username or password. route is
// the matched pattern (ctx.FullPath()); pass "" for upstream URLs — their
// scheme and host are kept, but any userinfo (http://user:pass@host/) is masked.
func (c *Config) redactRequestURI(u *url.URL, route string) string {
	secrets := map[string]bool{}
	for _, s := range []string{c.User.String(), c.Password.String(), c.XtreamUser.String(), c.XtreamPassword.String()} {
		if s != "" {
			secrets[s] = true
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
		userinfo := ""
		if u.User != nil {
			userinfo = "***@"
		}
		scheme := u.Scheme
		if scheme == "" {
			scheme = "http"
		}
		out = scheme + "://" + userinfo + u.Host + out
	}
	if u.RawQuery == "" {
		return out
	}
	// Mask the credential parameters in the raw query so the rest of the
	// encoding — and the "***" markers — stays readable in logs.
	parts := strings.Split(u.RawQuery, "&")
	for i, kv := range parts {
		k, _, _ := strings.Cut(kv, "=")
		if k == "username" || k == "password" {
			parts[i] = k + "=***"
		}
	}
	return out + "?" + strings.Join(parts, "&")
}
