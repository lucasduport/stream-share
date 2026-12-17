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
	"time"
)

// HTTP server bounds, set intentionally instead of accepting net/http's
// zero-value defaults (which mean no timeouts at all):
//
//   - ReadHeaderTimeout bounds how long a peer may take to send the request
//     headers — the slowloris vector: a connection that trickles headers
//     forever would otherwise hold a goroutine and a file descriptor open
//     indefinitely. 10s is far above what any player needs to send a request
//     line and a handful of headers, even on a saturated uplink.
//   - IdleTimeout bounds how long a keep-alive connection may wait between
//     requests, so abandoned player connections are reaped instead of
//     accumulating. 2 minutes covers players that poll playlists slowly.
//   - MaxHeaderBytes caps the request header block at 64 KiB (net/http's
//     default is 1 MiB). Player requests carry a few small headers; 64 KiB
//     is conservative headroom that still bounds per-connection memory.
//
// WriteTimeout is deliberately left at zero: IPTV and VOD responses are
// long-lived streams that can run for hours, and a global write deadline
// would kill them mid-playback. Stall handling stays per-stream, in the
// session/proxy code that owns each upstream connection. ReadTimeout is
// likewise left at zero so request bodies are never cut off mid-upload;
// only the header phase is bounded.
const (
	httpReadHeaderTimeout = 10 * time.Second
	httpIdleTimeout       = 2 * time.Minute
	httpMaxHeaderBytes    = 64 << 10 // 64 KiB
)

// newHTTPServer builds the HTTP server that serves the gin router with the
// bounds above. It replaces router.Run, which is a bare http.ListenAndServe
// with no timeouts. The caller starts it with ListenAndServe (or Serve).
func newHTTPServer(addr string, handler http.Handler) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           handler,
		ReadHeaderTimeout: httpReadHeaderTimeout,
		IdleTimeout:       httpIdleTimeout,
		MaxHeaderBytes:    httpMaxHeaderBytes,
	}
}
