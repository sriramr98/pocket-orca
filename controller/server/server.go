// Package server implements the HTTP endpoints for the Lifecycle Controller.
package server

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/hosted-orca/controller/hostprovider"
	"github.com/hosted-orca/controller/store"
)

// Config sets the Host Provider, persistent store, Orca Host ID, and bearer authentication for the server.
type Config struct {
	HostID        string
	Provider      hostprovider.HostProvider
	Store         *store.Store
	AuthToken     string
	ValidateToken func(token string) bool
}

type statusResponse struct {
	Status hostprovider.HostState `json:"status"`
	HostID string                 `json:"host_id,omitempty"`
}

type pairRequest struct {
	Code string `json:"code"`
}

type pairResponse struct {
	Token    string `json:"token"`
	HostID   string `json:"host_id,omitempty"`
	VolumeID string `json:"volume_id,omitempty"`
}

type errorResponse struct {
	Error string `json:"error"`
}

// NewHandler creates the HTTP handler for the Lifecycle Controller.
func NewHandler(cfg Config) http.Handler {
	validate := cfg.ValidateToken
	if validate == nil {
		if cfg.Store != nil {
			validate = cfg.Store.ValidateSessionToken
		} else {
			validate = staticTokenValidator(cfg.AuthToken)
		}
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/pair", handlePair(cfg.Store))
	mux.HandleFunc("/status", withBearerAuth(validate, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			writeJSON(w, http.StatusMethodNotAllowed, errorResponse{Error: "method not allowed"})
			return
		}
		if cfg.Provider == nil {
			writeJSON(w, http.StatusBadGateway, errorResponse{Error: "host provider is not configured"})
			return
		}

		hostID := resolveHostID(cfg)
		status, err := cfg.Provider.Status(r.Context(), hostID)
		if err != nil {
			writeJSON(w, http.StatusBadGateway, errorResponse{Error: "failed to query orca host status"})
			return
		}

		writeJSON(w, http.StatusOK, statusResponse{
			Status: status.State,
			HostID: status.HostID,
		})
	}))
	mux.HandleFunc("/wake", withBearerAuth(validate, handleHostAction(
		cfg,
		hostprovider.HostStateStarting,
		"failed to wake orca host",
		func(ctx context.Context, hostID string) error {
			return cfg.Provider.Wake(ctx, hostID)
		},
	)))
	mux.HandleFunc("/stop", withBearerAuth(validate, handleHostAction(
		cfg,
		hostprovider.HostStateStopping,
		"failed to stop orca host",
		func(ctx context.Context, hostID string) error {
			return cfg.Provider.Stop(ctx, hostID)
		},
	)))

	return mux
}

func resolveHostID(cfg Config) string {
	hostID := cfg.HostID
	if cfg.Store != nil {
		if storedHostID, _ := cfg.Store.HostMetadata(); storedHostID != "" {
			hostID = storedHostID
		}
	}
	return hostID
}

func handleHostAction(
	cfg Config,
	nextState hostprovider.HostState,
	errMessage string,
	action func(ctx context.Context, hostID string) error,
) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, errorResponse{Error: "method not allowed"})
			return
		}
		if cfg.Provider == nil {
			writeJSON(w, http.StatusBadGateway, errorResponse{Error: "host provider is not configured"})
			return
		}

		hostID := resolveHostID(cfg)
		if err := action(r.Context(), hostID); err != nil {
			writeJSON(w, http.StatusBadGateway, errorResponse{Error: errMessage})
			return
		}

		writeJSON(w, http.StatusOK, statusResponse{
			Status: nextState,
			HostID: hostID,
		})
	}
}

func handlePair(st *store.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, errorResponse{Error: "method not allowed"})
			return
		}
		if st == nil {
			writeJSON(w, http.StatusServiceUnavailable, errorResponse{Error: "pairing store is not configured"})
			return
		}

		r.Body = http.MaxBytesReader(w, r.Body, 4096)
		var req pairRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, errorResponse{Error: "invalid pairing request"})
			return
		}

		code := strings.TrimSpace(req.Code)
		if code == "" {
			writeJSON(w, http.StatusBadRequest, errorResponse{Error: "pairing code is required"})
			return
		}

		token, err := st.ExchangePairingSecret(code)
		if err != nil {
			if errors.Is(err, store.ErrInvalidPairingSecret) {
				writeJSON(w, http.StatusUnauthorized, errorResponse{Error: "invalid pairing code"})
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

func writeJSON(w http.ResponseWriter, statusCode int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(statusCode)
	_ = json.NewEncoder(w).Encode(payload)
}
