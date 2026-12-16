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
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
)

// maxServeRanges caps how many byte ranges a single Range request may ask
// for on files served through http.ServeContent / http.ServeFile (local VOD,
// downloads, share files, compressed M3U catalogues). net/http parses and
// serves every requested range with no limit of its own, so a request like
// "Range: bytes=0-0,0-0,0-0,..." with thousands of tiny ranges forces
// proportional per-range work (seeks, multipart framing) before a single
// byte goes out. Players seek with one range at a time and never need more
// than a handful; 16 is a conservative limit that leaves normal playback
// and seeking untouched while rejecting pathological requests up front.
const maxServeRanges = 16

// countRanges returns how many range specs the Range header value asks for.
// The unit prefix ("bytes=") is skipped and empty specs are not counted.
// Malformed values are left to http.ServeContent, which ignores or rejects
// them itself — this guard only bounds the count.
func countRanges(rangeHeader string) int {
	spec := rangeHeader
	if i := strings.IndexByte(spec, '='); i >= 0 {
		spec = spec[i+1:]
	}
	n := 0
	for _, part := range strings.Split(spec, ",") {
		if strings.TrimSpace(part) != "" {
			n++
		}
	}
	return n
}

// rejectExcessiveRanges answers 416 Range Not Satisfiable and returns true
// when the request asks for more than maxServeRanges ranges. It must run
// before any file is opened or served: rejecting costs nothing, while
// serving the ranges would not. The 416 carries no Content-Range because
// the file size is deliberately not looked up on the rejected path.
func rejectExcessiveRanges(ctx *gin.Context) bool {
	if countRanges(ctx.GetHeader("Range")) <= maxServeRanges {
		return false
	}
	ctx.AbortWithStatus(http.StatusRequestedRangeNotSatisfiable)
	return true
}
