package server

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/hosted-orca/controller/store"
)

func handlePair(st store.StateStore) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, errorResponse{Error: "method not allowed"})
			return
		}
		if st == nil {
			writeJSON(w, http.StatusServiceUnavailable, errorResponse{Error: "controller pairing store is not configured"})
			return
		}

		r.Body = http.MaxBytesReader(w, r.Body, 4096)
		var req pairRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, errorResponse{Error: "invalid controller pairing request"})
			return
		}

		code := strings.TrimSpace(req.Code)
		if code == "" {
			writeJSON(w, http.StatusBadRequest, errorResponse{Error: "controller pairing code is required"})
			return
		}

		token, err := st.ExchangePairingSecret(code)
		if err != nil {
			if errors.Is(err, store.ErrInvalidPairingSecret) {
				writeJSON(w, http.StatusUnauthorized, errorResponse{Error: "invalid controller pairing code"})
				return
			}
			writeJSON(w, http.StatusInternalServerError, errorResponse{Error: "failed to persist controller pairing session"})
			return
		}

		hostID, volumeID := st.HostMetadata()
		writeJSON(w, http.StatusOK, pairResponse{
			Token:    token,
			HostID:   hostID,
			VolumeID: volumeID,
		})
	}
}

func withBearerAuth(validate func(string) bool, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		token, ok := extractBearerToken(r.Header.Get("Authorization"))
		if !ok || !validate(token) {
			writeJSON(w, http.StatusUnauthorized, errorResponse{Error: "unauthorized"})
			return
		}
		next(w, r)
	}
}

func extractBearerToken(header string) (string, bool) {
	scheme, token, found := strings.Cut(strings.TrimSpace(header), " ")
	if !found || !strings.EqualFold(scheme, "Bearer") {
		return "", false
	}
	token = strings.TrimSpace(token)
	if token == "" {
		return "", false
	}
	return token, true
}

func staticTokenValidator(expected string) func(string) bool {
	if expected == "" {
		return func(string) bool { return false }
	}
	expectedSum := sha256.Sum256([]byte(expected))
	return func(candidate string) bool {
		if candidate == "" {
			return false
		}
		candidateSum := sha256.Sum256([]byte(candidate))
		return subtle.ConstantTimeCompare(candidateSum[:], expectedSum[:]) == 1
	}
}
