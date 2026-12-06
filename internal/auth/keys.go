package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"strings"
	"time"
)

// KeyRecord represents a DB-backed API key (plaintext secret is never stored).
type KeyRecord struct {
	KeyID      string     `json:"key_id"`
	TenantID   string     `json:"tenant_id"`
	KeyHash    string     `json:"-"`
	KeyPrefix  string     `json:"key_prefix"`
	Label      string     `json:"label,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
	RevokedAt  *time.Time `json:"revoked_at,omitempty"`
	LastUsedAt *time.Time `json:"last_used_at,omitempty"`
}

// KeyStore persists hashed API keys for multi-tenant rotation and revocation.
type KeyStore interface {
	CreateAPIKey(ctx context.Context, rec KeyRecord) error
	LookupAPIKeyByHash(ctx context.Context, keyHash string) (KeyRecord, bool, error)
	ListAPIKeys(ctx context.Context, tenantID string) ([]KeyRecord, error)
	RevokeAPIKey(ctx context.Context, keyID string) (KeyRecord, bool, error)
}

// HashKey computes the SHA-256 hex digest used for DB-backed key lookup.
func HashKey(secret string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(secret)))
	return hex.EncodeToString(sum[:])
}

// GenerateKey produces a cryptographically random API key ("bk_live_<hex>"),
// its display prefix, and its SHA-256 hash.
func GenerateKey() (secret, prefix, hash string, err error) {
	var raw [24]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", "", "", err
	}
	secret = "bk_live_" + hex.EncodeToString(raw[:])
	prefix = secret[:16]
	hash = HashKey(secret)
	return secret, prefix, hash, nil
}

// KeyRing maps static env API keys and optional DB-backed keys to tenant IDs.
type KeyRing struct {
	byKey map[string]string
	store KeyStore
}

func ParseKeyRing(raw string) *KeyRing {
	ring := &KeyRing{byKey: map[string]string{}}
	for _, entry := range strings.Split(raw, ",") {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		tenantID, key, ok := strings.Cut(entry, ":")
		if !ok || tenantID == "" || key == "" {
			continue
		}
		ring.byKey[key] = tenantID
	}
	return ring
}

func (r *KeyRing) WithStore(store KeyStore) *KeyRing {
	if r == nil {
		r = &KeyRing{byKey: map[string]string{}}
	}
	r.store = store
	return r
}

func (r *KeyRing) TenantForKey(key string) (string, bool) {
	if r == nil || key == "" {
		return "", false
	}
	for k, tenantID := range r.byKey {
		if subtle.ConstantTimeCompare([]byte(k), []byte(key)) == 1 {
			return tenantID, true
		}
	}
	return "", false
}

// TenantForKeyCtx checks static keys first, then falls back to DB-backed keys.
func (r *KeyRing) TenantForKeyCtx(ctx context.Context, key string) (string, bool) {
	if tenantID, ok := r.TenantForKey(key); ok {
		return tenantID, true
	}
	if r == nil || r.store == nil || strings.TrimSpace(key) == "" {
		return "", false
	}
	rec, found, err := r.store.LookupAPIKeyByHash(ctx, HashKey(key))
	if err != nil || !found || rec.RevokedAt != nil {
		return "", false
	}
	return rec.TenantID, true
}

func (r *KeyRing) Enabled() bool {
	return r != nil && len(r.byKey) > 0
}
