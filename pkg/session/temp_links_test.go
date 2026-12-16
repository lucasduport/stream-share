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

package session

import (
	"strings"
	"testing"
	"time"

	"github.com/lucasduport/stream-share/pkg/types"
	"github.com/lucasduport/stream-share/pkg/utils"
)

// New temporary-link tokens are 128-bit base64url (22 characters) and resolve
// through GetTemporaryLink. Expiration and unknown-token behavior are covered
// by TestGetTemporaryLink_expired / TestGetTemporaryLink_notFound in
// manager_test.go.
func TestGenerateTemporaryLink_tokenShape(t *testing.T) {
	sm := newTestManager()
	sm.SetTempLinkTimeout(time.Hour)
	defer sm.Stop()

	token, err := sm.GenerateTemporaryLink("alice", "stream1", "My Stream", "http://example.com/stream")
	if err != nil {
		t.Fatalf("GenerateTemporaryLink: %v", err)
	}
	if len(token) != 22 {
		t.Fatalf("token length = %d, want 22 (128-bit base64url): %q", len(token), token)
	}
	for _, c := range token {
		if !strings.ContainsRune("ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_", c) {
			t.Fatalf("token %q has non-base64url character %q", token, c)
		}
	}
	if utils.IsLegacyShortToken(token) {
		t.Fatalf("new token %q must not look legacy", token)
	}
	link, err := sm.GetTemporaryLink(token)
	if err != nil {
		t.Fatalf("new token does not resolve: %v", err)
	}
	if link.Username != "alice" || link.StreamID != "stream1" {
		t.Fatalf("link = %+v", link)
	}
}

// A few hundred generated tokens are all distinct.
func TestGenerateTemporaryLink_unique(t *testing.T) {
	sm := newTestManager()
	defer sm.Stop()

	seen := make(map[string]bool, 500)
	for i := 0; i < 500; i++ {
		token, err := sm.GenerateTemporaryLink("alice", "s1", "T", "http://x.com")
		if err != nil {
			t.Fatalf("GenerateTemporaryLink: %v", err)
		}
		if seen[token] {
			t.Fatalf("duplicate token %q", token)
		}
		seen[token] = true
	}
}

// The lookup boundary rejects legacy eight-character tokens outright, with the
// same not-found/expired error as unknown links, even when one is present in
// memory and unexpired (so it would otherwise resolve): the check runs before
// the map and the database are consulted. This is what revokes old short links
// immediately; leftover rows age out through the normal expired-link cleanup.
// New 22-character tokens keep resolving.
func TestGetTemporaryLink_rejectsLegacyToken(t *testing.T) {
	sm := newTestManager()
	sm.SetTempLinkTimeout(time.Hour)
	defer sm.Stop()

	newToken, err := sm.GenerateTemporaryLink("alice", "s1", "T", "http://x.com")
	if err != nil {
		t.Fatalf("GenerateTemporaryLink: %v", err)
	}
	legacy := &types.TemporaryLink{Token: "abcd1234", Username: "bob", URL: "http://y.com", ExpiresAt: time.Now().Add(time.Hour)}
	sm.tempLinkLock.Lock()
	sm.tempLinks[legacy.Token] = legacy
	sm.tempLinkLock.Unlock()

	if _, err := sm.GetTemporaryLink(legacy.Token); err == nil {
		t.Fatal("legacy token resolved despite being present in memory")
	} else if err.Error() != "temporary link not found or expired" {
		t.Fatalf("legacy token error = %q, want the not-found/expired error", err.Error())
	}
	if _, err := sm.GetTemporaryLink(newToken); err != nil {
		t.Fatalf("new token no longer resolves: %v", err)
	}
}
