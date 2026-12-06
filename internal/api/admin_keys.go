package api

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"net/http"
	"strings"
	"time"

	"brainy/internal/auth"
)

func (r *Router) authorizeAdmin(w http.ResponseWriter, req *http.Request) bool {
	if strings.TrimSpace(r.adminKey) == "" || r.keyStore == nil {
		writeError(w, http.StatusServiceUnavailable, "admin_disabled", "admin key management is not configured (set BRAINY_ADMIN_API_KEY)")
		return false
	}
	provided := apiKeyFromRequest(req)
	if provided == "" || subtle.ConstantTimeCompare([]byte(provided), []byte(r.adminKey)) != 1 {
		writeError(w, http.StatusUnauthorized, "unauthorized", "invalid or missing admin API key")
		return false
	}
	return true
}

func (r *Router) handleAdminKeys(w http.ResponseWriter, req *http.Request) {
	if !r.authorizeAdmin(w, req) {
		return
	}
	switch req.Method {
	case http.MethodGet:
		tenantID := strings.TrimSpace(req.URL.Query().Get("tenant_id"))
		keys, err := r.keyStore.ListAPIKeys(req.Context(), tenantID)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"keys": keys})
	case http.MethodPost:
		var payload struct {
			TenantID string `json:"tenant_id"`
			Label    string `json:"label"`
		}
		if err := decodeJSON(w, req, &payload); err != nil {
			return
		}
		payload.TenantID = strings.TrimSpace(payload.TenantID)
		if payload.TenantID == "" {
			writeError(w, http.StatusBadRequest, "bad_request", "tenant_id is required")
			return
		}
		secret, prefix, hash, err := auth.GenerateKey()
		if err != nil {
			writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
			return
		}
		rec := auth.KeyRecord{
			KeyID:     newKeyID(),
			TenantID:  payload.TenantID,
			KeyHash:   hash,
			KeyPrefix: prefix,
			Label:     strings.TrimSpace(payload.Label),
			CreatedAt: time.Now().UTC(),
		}
		if err := r.keyStore.CreateAPIKey(req.Context(), rec); err != nil {
			writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
			return
		}
		writeJSON(w, http.StatusCreated, map[string]any{
			"key_id":     rec.KeyID,
			"tenant_id":  rec.TenantID,
			"key_prefix": rec.KeyPrefix,
			"label":      rec.Label,
			"created_at": rec.CreatedAt,
			"api_key":    secret,
		})
	default:
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed")
	}
}

func (r *Router) handleAdminKeyAction(w http.ResponseWriter, req *http.Request) {
	if !r.authorizeAdmin(w, req) {
		return
	}
	if req.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed")
		return
	}
	path := strings.TrimPrefix(req.URL.Path, "/admin/keys/")
	switch {
	case strings.HasSuffix(path, "/revoke"):
		keyID := strings.TrimSuffix(strings.TrimSuffix(path, "/revoke"), "/")
		if keyID == "" {
			writeError(w, http.StatusBadRequest, "bad_request", "key_id is required")
			return
		}
		rec, found, err := r.keyStore.RevokeAPIKey(req.Context(), keyID)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
			return
		}
		if !found {
			writeError(w, http.StatusNotFound, "not_found", "api key not found")
			return
		}
		writeJSON(w, http.StatusOK, rec)
	case strings.HasSuffix(path, "/rotate"):
		keyID := strings.TrimSuffix(strings.TrimSuffix(path, "/rotate"), "/")
		if keyID == "" {
			writeError(w, http.StatusBadRequest, "bad_request", "key_id is required")
			return
		}
		oldRec, found, err := r.keyStore.RevokeAPIKey(req.Context(), keyID)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
			return
		}
		if !found {
			writeError(w, http.StatusNotFound, "not_found", "api key not found")
			return
		}
		secret, prefix, hash, err := auth.GenerateKey()
		if err != nil {
			writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
			return
		}
		newRec := auth.KeyRecord{
			KeyID:     newKeyID(),
			TenantID:  oldRec.TenantID,
			KeyHash:   hash,
			KeyPrefix: prefix,
			Label:     oldRec.Label,
			CreatedAt: time.Now().UTC(),
		}
		if err := r.keyStore.CreateAPIKey(req.Context(), newRec); err != nil {
			writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
			return
		}
		writeJSON(w, http.StatusCreated, map[string]any{
			"revoked_key_id": oldRec.KeyID,
			"key_id":         newRec.KeyID,
			"tenant_id":      newRec.TenantID,
			"key_prefix":     newRec.KeyPrefix,
			"label":          newRec.Label,
			"created_at":     newRec.CreatedAt,
			"api_key":        secret,
		})
	default:
		writeError(w, http.StatusNotFound, "not_found", "route not found")
	}
}

func newKeyID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return "key_" + hex.EncodeToString(b[:])
}
