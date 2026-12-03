// Package server implements the HTTP endpoints for the Lifecycle Controller.
package server

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/hosted-orca/controller/hostprovider"
)

// Config sets the Host Provider, Orca Host ID, and bearer authentication for the server.
type Config struct {
	HostID        string
	Provider      hostprovider.HostProvider
	AuthToken     string
	ValidateToken func(token string) bool
}

type statusResponse struct {
	Status hostprovider.HostState `json:"status"`
	HostID string                 `json:"host_id,omitempty"`
}

type errorResponse struct {
	Error string `json:"error"`
}

// NewHandler creates the HTTP handler for the Lifecycle Controller.
func NewHandler(cfg Config) http.Handler {
	validate := cfg.ValidateToken
	if validate == nil {
		validate = staticTokenValidator(cfg.AuthToken)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/status", withBearerAuth(validate, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			writeJSON(w, http.StatusMethodNotAllowed, errorResponse{Error: "method not allowed"})
			return
		}
		if cfg.Provider == nil {
			writeJSON(w, http.StatusBadGateway, errorResponse{Error: "host provider is not configured"})
			return
		}

		status, err := cfg.Provider.Status(r.Context(), cfg.HostID)
		if err != nil {
			writeJSON(w, http.StatusBadGateway, errorResponse{Error: "failed to query orca host status"})
			return
		}

		writeJSON(w, http.StatusOK, statusResponse{
			Status: status.State,
			HostID: status.HostID,
		})
	}))

	return mux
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

func writeJSON(w http.ResponseWriter, statusCode int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(statusCode)
	_ = json.NewEncoder(w).Encode(payload)
}
