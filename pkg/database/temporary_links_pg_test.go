// Postgres integration test for the legacy temporary-link revocation; skipped
// unless SS_TEST_DSN points at a throwaway database (see stream_names_pg_test.go).
// Note it TRUNCATEs temporary_links and live_shares.

package database

import (
	"testing"
	"time"

	"github.com/lucasduport/stream-share/pkg/types"
	"github.com/lucasduport/stream-share/pkg/utils"
)

// The revocation deletes exactly the legacy eight-character base62 tokens:
// new 128-bit tokens keep resolving and live shares (their own table) are
// untouched. A second pass revokes nothing.
func TestRevokeLegacyTemporaryLinks(t *testing.T) {
	m := testDB(t)
	for _, table := range []string{"temporary_links", "live_shares"} {
		if _, err := m.db.Exec("TRUNCATE " + table); err != nil {
			t.Fatalf("truncate %s: %v", table, err)
		}
	}

	now := time.Now()
	future := now.Add(time.Hour)
	for _, tok := range []string{"abcd1234", "ABCDEFGH"} {
		if err := m.CreateTemporaryLink(tok, "bob", "http://x.com", "s1", "T", future); err != nil {
			t.Fatal(err)
		}
	}
	newToken, err := utils.GenerateToken()
	if err != nil {
		t.Fatal(err)
	}
	if err := m.CreateTemporaryLink(newToken, "alice", "http://x.com", "s1", "T", future); err != nil {
		t.Fatal(err)
	}
	shareToken, err := utils.GenerateToken()
	if err != nil {
		t.Fatal(err)
	}
	share := &types.LiveShare{Token: shareToken, StreamID: "11", Title: "Channel", CreatedBy: "alice",
		StartsAt: now, EndsAt: future, CreatedAt: now}
	if err := m.CreateLiveShare(share); err != nil {
		t.Fatal(err)
	}

	n, err := m.RevokeLegacyTemporaryLinks()
	if err != nil {
		t.Fatal(err)
	}
	if n != 2 {
		t.Fatalf("revoked = %d, want 2", n)
	}
	for _, tok := range []string{"abcd1234", "ABCDEFGH"} {
		if _, err := m.GetTemporaryLink(tok); err == nil {
			t.Fatalf("legacy token %q still resolves", tok)
		}
	}
	if _, err := m.GetTemporaryLink(newToken); err != nil {
		t.Fatalf("new token no longer resolves: %v", err)
	}
	shares, err := m.ListLiveShares(now.Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(shares) != 1 || shares[0].Token != shareToken {
		t.Fatalf("live shares after revocation = %+v", shares)
	}

	if n, err := m.RevokeLegacyTemporaryLinks(); err != nil || n != 0 {
		t.Fatalf("second pass = %d, %v; want 0, nil", n, err)
	}
}
