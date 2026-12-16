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

package config

import (
	"fmt"
	"strings"
)

// insecureDefaultUser and insecureDefaultPassword are the credentials older
// releases shipped as the auth-user/auth-password flag defaults. They are
// publicly known, so a deployment still using them must be refused at
// startup rather than silently serving every visitor who guesses them.
const (
	insecureDefaultUser     = "usertest"
	insecureDefaultPassword = "passwordtest"
)

// ValidateAuth enforces fail-closed authentication configuration at startup.
// It is called once when the configuration is loaded, before the server
// starts; request handling never re-checks it.
//
// When LDAP is enabled the local credentials are unused, so any (including
// empty) values are accepted and valid LDAP-enabled configurations keep
// starting unchanged. Otherwise both AUTH_USER and AUTH_PASSWORD must be
// explicitly set to non-empty values — there are no defaults to fall back
// to, so an unset or empty environment variable cannot silently resurrect
// the old insecure pair — and the known default pair itself is rejected.
func (c *ProxyConfig) ValidateAuth() error {
	if c.LDAPEnabled {
		return nil
	}
	user := strings.TrimSpace(c.User.String())
	password := strings.TrimSpace(c.Password.String())
	if user == "" || password == "" {
		return fmt.Errorf("refusing to start: AUTH_USER and AUTH_PASSWORD must both be set to non-empty values when LDAP is disabled (or enable LDAP with LDAP_ENABLED)")
	}
	if user == insecureDefaultUser && password == insecureDefaultPassword {
		return fmt.Errorf("refusing to start with the known default credentials %q/%q: set AUTH_USER and AUTH_PASSWORD to unique values", insecureDefaultUser, insecureDefaultPassword)
	}
	return nil
}
