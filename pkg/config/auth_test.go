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

package config_test

import (
	"testing"

	"github.com/lucasduport/stream-share/pkg/config"
)

// TestValidateAuth pins the fail-closed startup policy for viewer
// credentials: with LDAP disabled, missing/empty credentials and the known
// default pair must be refused, while explicit credentials and any
// LDAP-enabled configuration must start.
func TestValidateAuth(t *testing.T) {
	cases := []struct {
		name    string
		user    string
		pass    string
		ldap    bool
		wantErr bool
	}{
		// Missing / empty credentials (LDAP disabled): refuse.
		{"both credentials missing", "", "", false, true},
		{"empty password", "alice", "", false, true},
		{"empty user", "", "s3cret", false, true},
		{"whitespace-only credentials", "   ", "\t", false, true},
		{"whitespace-only password", "alice", "  ", false, true},

		// The known default pair: refuse, even with surrounding whitespace.
		{"known default pair", "usertest", "passwordtest", false, true},
		{"known default pair padded with whitespace", " usertest ", " passwordtest\n", false, true},

		// Only the pair is refused: one default value with a unique other
		// value is an explicit choice, not the silent fallback.
		{"default user with unique password", "usertest", "s3cret", false, false},
		{"unique user with default password", "alice", "passwordtest", false, false},

		// Valid explicit local credentials: start.
		{"valid explicit credentials", "alice", "s3cret", false, false},

		// LDAP-enabled startup is preserved: local credentials are unused,
		// so empty or arbitrary values must not block startup.
		{"ldap enabled without local credentials", "", "", true, false},
		{"ldap enabled with local credentials set", "alice", "s3cret", true, false},
		{"ldap enabled with the old default pair", "usertest", "passwordtest", true, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := &config.ProxyConfig{
				User:        config.CredentialString(tc.user),
				Password:    config.CredentialString(tc.pass),
				LDAPEnabled: tc.ldap,
			}
			err := cfg.ValidateAuth()
			if tc.wantErr && err == nil {
				t.Fatalf("ValidateAuth() = nil, want error for user=%q ldap=%v", tc.user, tc.ldap)
			}
			if !tc.wantErr && err != nil {
				t.Fatalf("ValidateAuth() = %v, want nil for user=%q ldap=%v", err, tc.user, tc.ldap)
			}
		})
	}
}
