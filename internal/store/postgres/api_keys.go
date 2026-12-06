package postgres

import (
	"context"
	"errors"
	"strings"
	"time"

	"brainy/internal/auth"

	"github.com/jackc/pgx/v5"
)

func (s *Store) CreateAPIKey(ctx context.Context, rec auth.KeyRecord) error {
	now := rec.CreatedAt
	if now.IsZero() {
		now = time.Now().UTC()
	}
	_, err := s.pool.Exec(ctx, `
INSERT INTO api_keys (key_id, tenant_id, key_hash, key_prefix, label, created_at)
VALUES ($1, $2, $3, $4, $5, $6)
`, rec.KeyID, rec.TenantID, rec.KeyHash, rec.KeyPrefix, rec.Label, now)
	return err
}

func (s *Store) LookupAPIKeyByHash(ctx context.Context, keyHash string) (auth.KeyRecord, bool, error) {
	if strings.TrimSpace(keyHash) == "" {
		return auth.KeyRecord{}, false, nil
	}
	var rec auth.KeyRecord
	err := s.pool.QueryRow(ctx, `
SELECT key_id, tenant_id, key_hash, key_prefix, label, created_at, revoked_at, last_used_at
FROM api_keys
WHERE key_hash = $1
`, keyHash).Scan(
		&rec.KeyID, &rec.TenantID, &rec.KeyHash, &rec.KeyPrefix,
		&rec.Label, &rec.CreatedAt, &rec.RevokedAt, &rec.LastUsedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return auth.KeyRecord{}, false, nil
		}
		return auth.KeyRecord{}, false, err
	}
	if rec.RevokedAt == nil {
		_, _ = s.pool.Exec(ctx, `UPDATE api_keys SET last_used_at = $2 WHERE key_id = $1`, rec.KeyID, time.Now().UTC())
	}
	return rec, true, nil
}

func (s *Store) ListAPIKeys(ctx context.Context, tenantID string) ([]auth.KeyRecord, error) {
	var (
		rows pgx.Rows
		err  error
	)
	if strings.TrimSpace(tenantID) != "" {
		rows, err = s.pool.Query(ctx, `
SELECT key_id, tenant_id, key_hash, key_prefix, label, created_at, revoked_at, last_used_at
FROM api_keys
WHERE tenant_id = $1
ORDER BY created_at DESC
`, strings.TrimSpace(tenantID))
	} else {
		rows, err = s.pool.Query(ctx, `
SELECT key_id, tenant_id, key_hash, key_prefix, label, created_at, revoked_at, last_used_at
FROM api_keys
ORDER BY created_at DESC
LIMIT 200
`)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []auth.KeyRecord{}
	for rows.Next() {
		var rec auth.KeyRecord
		if err := rows.Scan(
			&rec.KeyID, &rec.TenantID, &rec.KeyHash, &rec.KeyPrefix,
			&rec.Label, &rec.CreatedAt, &rec.RevokedAt, &rec.LastUsedAt,
		); err != nil {
			return nil, err
		}
		out = append(out, rec)
	}
	return out, rows.Err()
}

func (s *Store) RevokeAPIKey(ctx context.Context, keyID string) (auth.KeyRecord, bool, error) {
	now := time.Now().UTC()
	var rec auth.KeyRecord
	err := s.pool.QueryRow(ctx, `
UPDATE api_keys
SET revoked_at = COALESCE(revoked_at, $2)
WHERE key_id = $1
RETURNING key_id, tenant_id, key_hash, key_prefix, label, created_at, revoked_at, last_used_at
`, strings.TrimSpace(keyID), now).Scan(
		&rec.KeyID, &rec.TenantID, &rec.KeyHash, &rec.KeyPrefix,
		&rec.Label, &rec.CreatedAt, &rec.RevokedAt, &rec.LastUsedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return auth.KeyRecord{}, false, nil
		}
		return auth.KeyRecord{}, false, err
	}
	return rec, true, nil
}
