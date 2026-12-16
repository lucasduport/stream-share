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
	"crypto/subtle"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/go-ldap/ldap/v3"
	"github.com/google/uuid"
	"github.com/lucasduport/stream-share/pkg/types"
	"github.com/lucasduport/stream-share/pkg/utils"
)

var internalAPIKey string

func init() {
	// Generate a random API key at startup or use from environment
	envKey := os.Getenv("INTERNAL_API_KEY")
	if envKey != "" {
		internalAPIKey = envKey
		utils.InfoLog("Using API key from environment")
	} else {
		internalAPIKey = uuid.New().String()
		utils.InfoLog("Generated new internal API key (set INTERNAL_API_KEY env var to pin it)")
	}
}

func GetAPIKey() string {
	return internalAPIKey
}

// SetAPIKey pins the internal API key to the provided value (e.g. from
// configuration). An empty value leaves the existing (generated or env) key.
func SetAPIKey(key string) {
	if key != "" {
		internalAPIKey = key
		utils.InfoLog("Using internal API key from configuration")
	}
}

// apiKeyAuth middleware validates the internal API key
func (c *Config) apiKeyAuth() gin.HandlerFunc {
	return func(ctx *gin.Context) {
		key := ctx.GetHeader("X-API-Key")
		utils.DebugLog("API Key auth check - received key: %s...", utils.MaskString(key))

		if subtle.ConstantTimeCompare([]byte(key), []byte(internalAPIKey)) != 1 {
			utils.DebugLog("API authentication failed - invalid key: %s", utils.MaskString(key))
			ctx.AbortWithStatusJSON(401, types.APIResponse{
				Success: false,
				Error:   "Invalid API key",
			})
			return
		}
		utils.DebugLog("API authentication successful for endpoint: %s", ctx.Request.URL.Path)
		ctx.Next()
	}
}

// errMissingCredentials marks a viewer request without a username or password.
var errMissingCredentials = errors.New("missing username or password")

// viewerCredentials extracts the username/password pair of a viewer request
// with viewerForm's bounded parsing, aborting with 400 when either is missing.
// The full parameter set is returned for handlers needing more (player_api).
func viewerCredentials(ctx *gin.Context) (username, password string, q url.Values, ok bool) {
	q, ok = viewerForm(ctx)
	if !ok {
		return "", "", nil, false
	}
	username, password = q.Get("username"), q.Get("password")
	if username == "" || password == "" {
		_ = ctx.AbortWithError(http.StatusBadRequest, errMissingCredentials)
		return "", "", nil, false
	}
	return username, password, q, true
}

// checkCredentials validates a username/password pair against LDAP when
// enabled, otherwise against the local credentials in constant time.
func (c *Config) checkCredentials(username, password string) bool {
	if c.LDAPEnabled {
		ok := c.ldapAuthenticateCached(username, password)
		utils.DebugLog("LDAP authentication for user %s: %v", username, ok)
		return ok
	}
	userMatch := subtle.ConstantTimeCompare([]byte(c.User.String()), []byte(username))
	passMatch := subtle.ConstantTimeCompare([]byte(c.Password.String()), []byte(password))
	return userMatch&passMatch == 1
}

// authenticate validates viewer credentials from the query string or an
// application/x-www-form-urlencoded body, replacing the former automatic
// ctx.Bind with viewerForm's explicit, bounded parsing.
func (c *Config) authenticate(ctx *gin.Context) {
	utils.DebugLog("-> Incoming URL: %s", ctx.Request.URL)
	username, password, _, ok := viewerCredentials(ctx)
	if !ok {
		return
	}
	if !c.checkCredentials(username, password) {
		utils.DebugLog("Authentication failed for user: %s", username)
		ctx.AbortWithStatus(http.StatusUnauthorized)
	}
}

// appAuthenticate validates player_api.php POST credentials and stores the
// bounded parameters for xtreamPlayerAPIPOST, so the body is read once, not
// replayed into a second unbounded read.
func (c *Config) appAuthenticate(ctx *gin.Context) {
	utils.DebugLog("-> Incoming URL: %s", ctx.Request.URL)
	username, password, q, ok := viewerCredentials(ctx)
	if !ok {
		return
	}
	log.Printf("[stream-share] %v | %s |App Auth\n", time.Now().Format("2006/01/02 - 15:04:05"), ctx.ClientIP())
	if !c.checkCredentials(username, password) {
		utils.DebugLog("App authentication failed for user: %s", username)
		ctx.AbortWithStatus(http.StatusUnauthorized)
		return
	}
	ctx.Set(playerAPIFormKey, q)
}

// ldapAuthenticate binds with an optional service account, finds the user DN,
// optionally validates group membership, then attempts a user bind.
func ldapAuthenticate(server, baseDN, bindDN, bindPassword, userAttr, groupAttr, requiredGroup, username, password string) bool {
	utils.DebugLog("LDAP DialURL: %s", server)
	l, err := ldap.DialURL(server)
	if err != nil {
		utils.DebugLog("LDAP DialURL error: %v", err)
		return false
	}
	defer l.Close()

	// Bind with service account
	if bindDN != "" && bindPassword != "" {
		utils.DebugLog("LDAP service bind attempt: DN=%s", bindDN)
		if err := l.Bind(bindDN, bindPassword); err != nil {
			utils.DebugLog("LDAP service bind error: %v", err)
			return false
		}
		utils.DebugLog("LDAP service bind succeeded")
	}

	// Search for user DN
	filter := fmt.Sprintf("(%s=%s)", userAttr, ldap.EscapeFilter(username))
	utils.DebugLog("LDAP search: baseDN=%s, filter=%s", baseDN, filter)
	searchRequest := ldap.NewSearchRequest(
		baseDN,
		ldap.ScopeWholeSubtree, ldap.NeverDerefAliases, 1, 0, false,
		filter,
		[]string{"dn", groupAttr}, // Include group attribute
		nil,
	)
	sr, err := l.Search(searchRequest)
	if err != nil {
		utils.DebugLog("LDAP search error: %v", err)
		return false
	}
	if len(sr.Entries) == 0 {
		utils.DebugLog("LDAP search: no entries found for user: %s", username)
		return false
	}
	userDN := sr.Entries[0].DN
	utils.DebugLog("LDAP user DN found: %s", userDN)

	// Check group membership if requiredGroup is specified
	if requiredGroup != "" && groupAttr != "" {
		hasGroup := false
		for _, entry := range sr.Entries {
			for _, groupValue := range entry.GetAttributeValues(groupAttr) {
				utils.DebugLog("LDAP user group: %s", groupValue)
				if ldapGroupMatches(groupValue, requiredGroup) {
					hasGroup = true
					break
				}
			}
		}
		if !hasGroup {
			utils.DebugLog("LDAP user %s is not a member of required group: %s", username, requiredGroup)
			return false
		}
		utils.DebugLog("LDAP user %s is a member of required group: %s", username, requiredGroup)
	}

	// Try to bind as user
	utils.DebugLog("LDAP user bind attempt: DN=%s", userDN)
	if err := l.Bind(userDN, password); err != nil {
		utils.DebugLog("LDAP user bind error: %v", err)
		return false
	}
	utils.DebugLog("LDAP user bind succeeded for user: %s", username)
	return true
}

// ldapGroupMatches reports whether groupValue (which may be a DN like
// "cn=iptv,ou=groups,dc=example,dc=com" or a plain name) matches requiredGroup.
// For DN values it extracts the CN and compares; for plain values it compares exactly
// (case-insensitive). This replaces a substring match that would accept "notiptv"
// when requiredGroup is "iptv".
func ldapGroupMatches(groupValue, requiredGroup string) bool {
	lower := strings.ToLower(groupValue)
	prefix := "cn=" + strings.ToLower(requiredGroup)
	// DN form: must start with "cn=<group>," or equal "cn=<group>"
	if strings.HasPrefix(lower, "cn=") {
		return strings.HasPrefix(lower, prefix+",") || lower == prefix
	}
	// Plain name: exact case-insensitive equality
	return lower == strings.ToLower(requiredGroup)
}
