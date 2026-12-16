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

package database

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/lib/pq"
	"github.com/lucasduport/stream-share/pkg/types"
	"github.com/lucasduport/stream-share/pkg/utils"
)

// IsUniqueViolation reports whether err is a PostgreSQL unique-constraint
// violation (SQLSTATE 23505). Used by callers that retry on token collisions
// but must surface other DB failures.
func IsUniqueViolation(err error) bool {
	var pqErr *pq.Error
	return errors.As(err, &pqErr) && pqErr.Code == "23505"
}

// CreateTemporaryLink generates a new temporary download link
func (m *DBManager) CreateTemporaryLink(token, username, url, streamID, title string, expirationTime time.Time) error {
	utils.DebugLog("Database: Creating temporary link - token: %s, user: %s, expires: %v", token, username, expirationTime)
	if m == nil || m.db == nil {
		return fmt.Errorf("database not initialized")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err := m.db.ExecContext(ctx, `
        INSERT INTO temporary_links (token, username, url, expires_at, stream_id, title)
        VALUES ($1, $2, $3, $4, $5, $6)
    `, token, username, url, expirationTime, streamID, title)
	if err != nil {
		utils.ErrorLog("Database error creating temporary link: %v", err)
		return err
	}
	return nil
}

// GetTemporaryLink retrieves a temporary link by token
func (m *DBManager) GetTemporaryLink(token string) (*types.TemporaryLink, error) {
	utils.DebugLog("Database: Getting temporary link for token %s", token)
	if m == nil || m.db == nil {
		return nil, fmt.Errorf("database not initialized")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	link := &types.TemporaryLink{}
	err := m.db.QueryRowContext(ctx, `
        SELECT token, username, url, expires_at, stream_id, title
        FROM temporary_links
        WHERE token = $1 AND expires_at > CURRENT_TIMESTAMP
    `, token).Scan(&link.Token, &link.Username, &link.URL, &link.ExpiresAt, &link.StreamID, &link.Title)

	if err != nil {
		return nil, err
	}
	return link, nil
}

// RevokeLegacyTemporaryLinks deletes temporary links whose token has the
// legacy shape — exactly eight base62 characters, the pre-128-bit format — so
// old short links stop resolving. New tokens are 22 base64url characters and
// never match the pattern; live shares live in their own table and are
// untouched. It is a one-time startup migration (see
// session.SessionManager.revokeLegacyTempLinks) and returns the number of
// revoked links.
func (m *DBManager) RevokeLegacyTemporaryLinks() (int64, error) {
	if m == nil || m.db == nil {
		return 0, fmt.Errorf("database not initialized")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	res, err := m.db.ExecContext(ctx, `DELETE FROM temporary_links WHERE token ~ '^[0-9A-Za-z]{8}$'`)
	if err != nil {
		utils.ErrorLog("Database error revoking legacy temporary links: %v", err)
		return 0, err
	}
	return res.RowsAffected()
}

// CleanupExpiredLinks removes expired temporary links
func (m *DBManager) CleanupExpiredLinks() (int64, error) {
	utils.DebugLog("Database: Cleaning up expired temporary links")
	if m == nil || m.db == nil {
		return 0, fmt.Errorf("database not initialized")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	result, err := m.db.ExecContext(ctx, `DELETE FROM temporary_links WHERE expires_at < CURRENT_TIMESTAMP`)
	if err != nil {
		utils.ErrorLog("Database error cleaning up expired links: %v", err)
		return 0, err
	}
	rows, _ := result.RowsAffected()
	if rows > 0 {
		utils.InfoLog("Cleaned up %d expired temporary links", rows)
	}
	return rows, nil
}
