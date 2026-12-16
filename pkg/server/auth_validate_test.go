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
	"testing"

	"github.com/lucasduport/stream-share/pkg/config"
)

// invalidSchemeM3UURL uses an unsupported URL scheme, so parsing it fails
// hermetically — no network access, no dependence on any port being closed:
// m3u.Parse only fetches http(s) URLs and otherwise opens the string as a
// local file, which cannot exist. That lets the tests below prove *where*
// NewServer rejects a configuration: an auth-validation error can only be
// returned if validation ran before playlist parsing — and therefore before
// database/provider initialization, which happen later in NewServer.
func invalidSchemeM3UURL() *url.URL {
	return &url.URL{Scheme: "invalid", Host: "example.invalid", Path: "/playlist.m3u"}
}

// TestNewServerFailsClosedOnAuthConfig is the server-level regression test for
// the fail-closed authentication policy: an invalid configuration must be
// rejected by NewServer itself — not only by the CLI layer — before any
// database or provider initialization, so no caller of the exported NewServer
// can bypass the invariant.
func TestNewServerFailsClosedOnAuthConfig(t *testing.T) {
	cases := []struct {
		name        string
		user        string
		pass        string
		wantInError string
	}{
		{"missing credentials", "", "", "AUTH_USER"},
		{"empty password", "alice", "", "AUTH_USER"},
		{"known default pair", "usertest", "passwordtest", "default credentials"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := NewServer(&config.ProxyConfig{
				RemoteURL: invalidSchemeM3UURL(),
				User:      config.CredentialString(tc.user),
				Password:  config.CredentialString(tc.pass),
			})
			if err == nil {
				t.Fatalf("NewServer() error = nil, want auth validation failure for user=%q", tc.user)
			}
			if !strings.Contains(err.Error(), tc.wantInError) {
				t.Fatalf("NewServer() error = %q, want it to mention %q: auth validation must run before playlist parsing and database init", err.Error(), tc.wantInError)
			}
			if strings.Contains(err.Error(), "unable to open playlist") {
				t.Fatalf("NewServer() error = %q came from playlist parsing: auth validation must run before it", err.Error())
			}
			if strings.Contains(err.Error(), "database") {
				t.Fatalf("NewServer() error = %q mentions the database: validation must run before database initialization", err.Error())
			}
		})
	}
}

// TestNewServerLDAPConfigNotBlockedByAuthValidation is the positive control:
// an LDAP-enabled configuration with no local credentials must not be rejected
// by the auth validation. Initialization must proceed to a later stage — here
// the hermetic playlist-parse failure — and that later error must not be the
// auth-validation error.
func TestNewServerLDAPConfigNotBlockedByAuthValidation(t *testing.T) {
	_, err := NewServer(&config.ProxyConfig{
		RemoteURL:   invalidSchemeM3UURL(),
		LDAPEnabled: true,
	})
	if err == nil {
		t.Fatal("NewServer() error = nil, want the later playlist-parse failure: initialization must proceed past auth validation for LDAP-enabled configs")
	}
	if strings.Contains(err.Error(), "AUTH_USER") || strings.Contains(err.Error(), "default credentials") {
		t.Fatalf("NewServer() rejected an LDAP-enabled config with the auth validation error: %v", err)
	}
	if !strings.Contains(err.Error(), "unable to open playlist") {
		t.Fatalf("NewServer() error = %q, want the later playlist-parse failure (proves initialization proceeded past auth validation)", err.Error())
	}
}
