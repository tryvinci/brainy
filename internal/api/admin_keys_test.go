package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"brainy/internal/auth"
	"brainy/internal/memory"
	"brainy/internal/observability"
)

type memKeyStore struct {
	byID   map[string]auth.KeyRecord
	byHash map[string]string
}

func newMemKeyStore() *memKeyStore {
	return &memKeyStore{byID: map[string]auth.KeyRecord{}, byHash: map[string]string{}}
}

func (m *memKeyStore) CreateAPIKey(_ context.Context, rec auth.KeyRecord) error {
	m.byID[rec.KeyID] = rec
	m.byHash[rec.KeyHash] = rec.KeyID
	return nil
}

func (m *memKeyStore) LookupAPIKeyByHash(_ context.Context, keyHash string) (auth.KeyRecord, bool, error) {
	id, ok := m.byHash[keyHash]
	if !ok {
		return auth.KeyRecord{}, false, nil
	}
	return m.byID[id], true, nil
}

func (m *memKeyStore) ListAPIKeys(_ context.Context, tenantID string) ([]auth.KeyRecord, error) {
	out := []auth.KeyRecord{}
	for _, r := range m.byID {
		if tenantID == "" || r.TenantID == tenantID {
			out = append(out, r)
		}
	}
	return out, nil
}

func (m *memKeyStore) RevokeAPIKey(_ context.Context, keyID string) (auth.KeyRecord, bool, error) {
	rec, ok := m.byID[keyID]
	if !ok {
		return auth.KeyRecord{}, false, nil
	}
	now := time.Now().UTC()
	rec.RevokedAt = &now
	m.byID[keyID] = rec
	return rec, true, nil
}

func TestAdminAPIKeyLifecycleCreateRotateRevoke(t *testing.T) {
	keyStore := newMemKeyStore()
	ring := auth.ParseKeyRing("").WithStore(keyStore)
	svc := memory.NewService(newMemoryStoreAdapter())
	handler := APIKeyMiddleware(ring, true)(NewRouter(svc, observability.NewMetrics(), WithKeyAdmin(keyStore, "admin-secret")))

	// Missing admin key => 401
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/admin/keys", bytes.NewBufferString(`{"tenant_id":"acme","label":"prod"}`))
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without admin key, got %d", rec.Code)
	}

	// Create key for tenant acme
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/admin/keys", bytes.NewBufferString(`{"tenant_id":"acme","label":"prod"}`))
	req.Header.Set("Authorization", "Bearer admin-secret")
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201 create key, got %d: %s", rec.Code, rec.Body.String())
	}
	var created struct {
		KeyID  string `json:"key_id"`
		APIKey string `json:"api_key"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil || created.APIKey == "" {
		t.Fatalf("bad create response: %s", rec.Body.String())
	}

	// New DB key authenticates tenant acme
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/memories/search?tenant_id=acme&subject_id=u1&q=hello", nil)
	req.Header.Set("Authorization", "Bearer "+created.APIKey)
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 with DB key, got %d: %s", rec.Code, rec.Body.String())
	}

	// Cross-tenant rejected => 403
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/memories/search?tenant_id=other&subject_id=u1&q=hello", nil)
	req.Header.Set("Authorization", "Bearer "+created.APIKey)
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 cross-tenant, got %d", rec.Code)
	}

	// Rotate key: old key revoked, new key active
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/admin/keys/"+created.KeyID+"/rotate", nil)
	req.Header.Set("Authorization", "Bearer admin-secret")
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201 rotate, got %d: %s", rec.Code, rec.Body.String())
	}
	var rotated struct {
		KeyID  string `json:"key_id"`
		APIKey string `json:"api_key"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &rotated)

	// Old key must now fail with 401
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/memories/search?tenant_id=acme&subject_id=u1&q=hello", nil)
	req.Header.Set("Authorization", "Bearer "+created.APIKey)
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for rotated-out key, got %d", rec.Code)
	}

	// Rotated key must succeed with 200
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/memories/search?tenant_id=acme&subject_id=u1&q=hello", nil)
	req.Header.Set("Authorization", "Bearer "+rotated.APIKey)
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for rotated key, got %d: %s", rec.Code, rec.Body.String())
	}
}
