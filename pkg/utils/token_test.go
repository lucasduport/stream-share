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

package utils

import (
	"strings"
	"testing"
)

const base64urlAlphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_"

// 128 bits as unpadded base64url is always 22 characters over the URL-safe
// alphabet, with no padding.
func TestGenerateToken_shape(t *testing.T) {
	for i := 0; i < 100; i++ {
		tok, err := GenerateToken()
		if err != nil {
			t.Fatalf("GenerateToken: %v", err)
		}
		if len(tok) != 22 {
			t.Fatalf("len = %d, want 22: %q", len(tok), tok)
		}
		for _, c := range tok {
			if !strings.ContainsRune(base64urlAlphabet, c) {
				t.Fatalf("non-base64url character %q in %q", c, tok)
			}
		}
	}
}

// Collisions are negligible at 128 bits: thousands of tokens are distinct.
func TestGenerateToken_unique(t *testing.T) {
	seen := make(map[string]bool, 2000)
	for i := 0; i < 2000; i++ {
		tok, err := GenerateToken()
		if err != nil {
			t.Fatalf("GenerateToken: %v", err)
		}
		if seen[tok] {
			t.Fatalf("duplicate token %q", tok)
		}
		seen[tok] = true
	}
}

// New tokens — the format live-share tokens also use — never match the legacy
// shape the startup revocation targets.
func TestGenerateToken_notLegacy(t *testing.T) {
	for i := 0; i < 100; i++ {
		tok, err := GenerateToken()
		if err != nil {
			t.Fatalf("GenerateToken: %v", err)
		}
		if IsLegacyShortToken(tok) {
			t.Fatalf("new token %q matched the legacy shape", tok)
		}
	}
}

func TestIsLegacyShortToken(t *testing.T) {
	cases := []struct {
		token string
		want  bool
	}{
		{"abcd1234", true},
		{"ABCDEFGH", true},
		{"00000000", true},
		{"zzZZ99", false},    // too short
		{"abcd12345", false}, // too long
		{"abcd-234", false},  // '-' is not base62
		{"abcd_234", false},  // '_' is not base62
		{"", false},
	}
	for _, c := range cases {
		if got := IsLegacyShortToken(c.token); got != c.want {
			t.Errorf("IsLegacyShortToken(%q) = %v, want %v", c.token, got, c.want)
		}
	}
}
