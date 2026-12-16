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
	"bufio"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"
)

// startTestHTTPServer serves srv on a random loopback port and returns its
// address. Tests shorten srv's timeouts before calling this; the constructor
// under test is still newHTTPServer.
func startTestHTTPServer(t *testing.T, srv *http.Server) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	return ln.Addr().String()
}

func okHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("ok"))
	})
}

func TestNewHTTPServerBounds(t *testing.T) {
	srv := newHTTPServer(":0", http.NotFoundHandler())
	if srv.ReadHeaderTimeout != httpReadHeaderTimeout {
		t.Errorf("ReadHeaderTimeout = %v, want %v", srv.ReadHeaderTimeout, httpReadHeaderTimeout)
	}
	if srv.IdleTimeout != httpIdleTimeout {
		t.Errorf("IdleTimeout = %v, want %v", srv.IdleTimeout, httpIdleTimeout)
	}
	if srv.MaxHeaderBytes != httpMaxHeaderBytes {
		t.Errorf("MaxHeaderBytes = %d, want %d", srv.MaxHeaderBytes, httpMaxHeaderBytes)
	}
	// Long-lived IPTV streams: no global write deadline, and request bodies
	// are not cut off either — only the header phase is bounded.
	if srv.WriteTimeout != 0 {
		t.Errorf("WriteTimeout = %v, want 0 (would kill long-lived streams)", srv.WriteTimeout)
	}
	if srv.ReadTimeout != 0 {
		t.Errorf("ReadTimeout = %v, want 0 (only the header phase is bounded)", srv.ReadTimeout)
	}
}

// TestSlowHeadersClosedByReadHeaderTimeout dials the real server, trickles an
// incomplete header block, and expects the server's own (shortened) header
// timeout to close the connection — not the client's much later deadline.
func TestSlowHeadersClosedByReadHeaderTimeout(t *testing.T) {
	srv := newHTTPServer("", okHandler())
	srv.ReadHeaderTimeout = 200 * time.Millisecond
	addr := startTestHTTPServer(t, srv)

	conn, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer func() { _ = conn.Close() }()
	// No terminating CRLF: the server is still reading headers.
	_, _ = fmt.Fprintf(conn, "GET / HTTP/1.1\r\nHost: example\r\nX-Slow: 1\r\n")

	start := time.Now()
	_ = conn.SetReadDeadline(start.Add(10 * time.Second))
	_, err = bufio.NewReader(conn).ReadString('\n')
	elapsed := time.Since(start)
	if err == nil {
		t.Fatal("expected the server to close the slow-header connection, got a response line")
	}
	if elapsed > 5*time.Second {
		t.Fatalf("connection closed after %v; the server's %v ReadHeaderTimeout should have fired first", elapsed, srv.ReadHeaderTimeout)
	}

	// Control: a complete request on a fresh connection is served normally.
	resp, err := http.Get("http://" + addr + "/")
	if err != nil {
		t.Fatalf("control request: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("control request status = %d, want 200", resp.StatusCode)
	}
}

// TestOversizedHeadersRejected sends a header block larger than the server's
// (shortened) MaxHeaderBytes and expects a 431 or a dropped connection —
// never a served request.
func TestOversizedHeadersRejected(t *testing.T) {
	srv := newHTTPServer("", okHandler())
	srv.MaxHeaderBytes = 1 << 10 // 1 KiB, shortened for the test
	addr := startTestHTTPServer(t, srv)

	conn, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer func() { _ = conn.Close() }()
	// The wire read limit is MaxHeaderBytes plus a 4096-byte bufio slop, so
	// the padding must clearly exceed MaxHeaderBytes+4096.
	_, _ = fmt.Fprintf(conn, "GET / HTTP/1.1\r\nHost: example\r\nX-Pad: %s\r\n\r\n", strings.Repeat("a", 16<<10))
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	raw, _ := io.ReadAll(conn)
	got := string(raw)
	if strings.Contains(got, "200 OK") {
		t.Fatalf("oversized headers were served: %q", got)
	}
	// A reset can discard the 431 before the client reads it; an empty
	// response is therefore also a pass, but any status line must be 431.
	if got != "" && !strings.Contains(got, "431") {
		t.Fatalf("expected 431 or a dropped connection, got %q", got)
	}

	// Control: a small request is served normally.
	resp, err := http.Get("http://" + addr + "/")
	if err != nil {
		t.Fatalf("control request: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("control request status = %d, want 200", resp.StatusCode)
	}
}

// TestIdleKeepAliveReaped checks that a keep-alive connection left idle past
// the server's (shortened) IdleTimeout is closed before the next request.
func TestIdleKeepAliveReaped(t *testing.T) {
	srv := newHTTPServer("", okHandler())
	srv.IdleTimeout = 200 * time.Millisecond
	addr := startTestHTTPServer(t, srv)

	conn, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer func() { _ = conn.Close() }()
	br := bufio.NewReader(conn)
	readResp := func() error {
		_, _ = fmt.Fprintf(conn, "GET / HTTP/1.1\r\nHost: example\r\n\r\n")
		resp, err := http.ReadResponse(br, nil)
		if err != nil {
			return err
		}
		defer func() { _ = resp.Body.Close() }()
		_, err = io.Copy(io.Discard, resp.Body)
		return err
	}

	if err := readResp(); err != nil {
		t.Fatalf("first request: %v", err)
	}
	time.Sleep(5 * srv.IdleTimeout)
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	if err := readResp(); err == nil {
		t.Fatal("expected the idle keep-alive connection to be reaped by the server")
	}
}

// TestLongLivedStreamCompletes streams a response for longer than the
// server's (shortened) header and idle timeouts and expects the full body:
// those timeouts bound only the header phase and the idle time between
// requests, and WriteTimeout is deliberately zero so hours-long IPTV
// streams are never cut mid-playback.
func TestLongLivedStreamCompletes(t *testing.T) {
	const chunks = 6
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/octet-stream")
		fl, _ := w.(http.Flusher)
		for i := 0; i < chunks; i++ {
			_, _ = w.Write([]byte("chunk\n"))
			if fl != nil {
				fl.Flush()
			}
			time.Sleep(150 * time.Millisecond)
		}
	})
	srv := newHTTPServer("", handler)
	srv.ReadHeaderTimeout = 500 * time.Millisecond
	srv.IdleTimeout = 500 * time.Millisecond
	addr := startTestHTTPServer(t, srv)

	resp, err := http.Get("http://" + addr + "/stream")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	if want := strings.Repeat("chunk\n", chunks); string(body) != want {
		t.Fatalf("streamed body = %q, want %q", body, want)
	}
}
