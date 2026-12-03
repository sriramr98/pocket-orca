// Package server implements the HTTP endpoints for the Lifecycle Controller.
package server

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strings"
	"sync"

	"github.com/hosted-orca/controller/hosthelper"
	"github.com/hosted-orca/controller/hostprovider"
	"github.com/hosted-orca/controller/store"
)

// HelperClient queries the private Orca Host helper for Orca Relay status and Orca Pairing.
type HelperClient interface {
	RelayStatus(ctx context.Context, hostID string) (hosthelper.RelayStatus, error)
	CreateMobilePairing(ctx context.Context, hostID string) (hosthelper.MobilePairingOffer, error)
}

// Config sets the Host Provider, persistent store, Orca Host ID, and bearer authentication for the server.
type Config struct {
	HostID     string
	VolumeID   string
	Provider   hostprovider.HostProvider
	HostHelper HelperClient
	Store      *store.Store
	AuthToken  string
}

type pendingReplacementResponse struct {
	HostID   string `json:"host_id,omitempty"`
	VolumeID string `json:"volume_id,omitempty"`
}

type statusResponse struct {
	Status             hostprovider.HostState      `json:"status"`
	HostID             string                      `json:"host_id,omitempty"`
	VolumeID           string                      `json:"volume_id,omitempty"`
	PendingReplacement *pendingReplacementResponse `json:"pending_replacement,omitempty"`
}

type snapshotsListResponse struct {
	VolumeID  string                  `json:"volume_id"`
	Snapshots []hostprovider.Snapshot `json:"snapshots"`
}

type snapshotResponse struct {
	Snapshot hostprovider.Snapshot `json:"snapshot"`
}

type replaceRequest struct {
	SnapshotID string `json:"snapshot_id"`
}

type replaceResponse struct {
	HostID             string                      `json:"host_id"`
	VolumeID           string                      `json:"volume_id"`
	PendingReplacement *pendingReplacementResponse `json:"pending_replacement,omitempty"`
}

type deleteReplacedResponse struct {
	DeletedHostID   string `json:"deleted_host_id,omitempty"`
	DeletedVolumeID string `json:"deleted_volume_id,omitempty"`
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
	var validate func(string) bool
	if cfg.Store != nil {
		validate = cfg.Store.ValidateSessionToken
	} else {
		validate = staticTokenValidator(cfg.AuthToken)
	}

	var replaceMu sync.Mutex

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

		host := resolveHost(cfg)
		status, err := cfg.Provider.Status(r.Context(), host.HostID)
		if err != nil {
			log.Printf("GET /status error: %v", err)
			writeJSON(w, http.StatusBadGateway, errorResponse{Error: "failed to query orca host status"})
			return
		}

		resp := statusResponse{
			Status:   status.State,
			HostID:   status.HostID,
			VolumeID: host.VolumeID,
		}
		if cfg.Store != nil {
			if oldHostID, oldVolumeID, hasPending := cfg.Store.PendingReplacement(); hasPending {
				resp.PendingReplacement = &pendingReplacementResponse{
					HostID:   oldHostID,
					VolumeID: oldVolumeID,
				}
			}
		}

		writeJSON(w, http.StatusOK, resp)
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
	mux.HandleFunc("/snapshots", withBearerAuth(validate, handleSnapshots(cfg)))
	mux.HandleFunc("/replace", withBearerAuth(validate, handleReplace(cfg, &replaceMu)))
	mux.HandleFunc("/replace/old", withBearerAuth(validate, handleDeleteReplacedOld(cfg, &replaceMu)))
	mux.HandleFunc("/host/relay", withBearerAuth(validate, handleHostRelay(cfg)))
	mux.HandleFunc("/host/pair", withBearerAuth(validate, handleHostPair(cfg)))

	return mux
}

func resolveHost(cfg Config) hostprovider.HostRef {
	ref := hostprovider.HostRef{
		HostID:   cfg.HostID,
		VolumeID: cfg.VolumeID,
	}
	if cfg.Store != nil {
		storedHostID, storedVolumeID := cfg.Store.HostMetadata()
		if storedHostID != "" {
			ref.HostID = storedHostID
		}
		if storedVolumeID != "" {
			ref.VolumeID = storedVolumeID
		}
	}
	return ref
}

func handleSnapshots(cfg Config) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, errorResponse{Error: "method not allowed"})
			return
		}
		if cfg.Provider == nil {
			writeJSON(w, http.StatusBadGateway, errorResponse{Error: "host provider is not configured"})
			return
		}

		volumeID := resolveHost(cfg).VolumeID
		if volumeID == "" {
			writeJSON(w, http.StatusBadRequest, errorResponse{Error: "orca host volume ID is required"})
			return
		}

		if r.Method == http.MethodGet {
			snapshots, err := cfg.Provider.ListSnapshots(r.Context(), volumeID)
			if err != nil {
				log.Printf("GET /snapshots error: %v", err)
				writeJSON(w, http.StatusBadGateway, errorResponse{Error: "failed to list snapshots"})
				return
			}
			if snapshots == nil {
				snapshots = []hostprovider.Snapshot{}
			}
			writeJSON(w, http.StatusOK, snapshotsListResponse{
				VolumeID:  volumeID,
				Snapshots: snapshots,
			})
			return
		}

		snap, err := cfg.Provider.CreateSnapshot(r.Context(), volumeID)
		if err != nil {
			log.Printf("POST /snapshots error: %v", err)
			writeJSON(w, http.StatusBadGateway, errorResponse{Error: "failed to create snapshot"})
			return
		}
		writeJSON(w, http.StatusOK, snapshotResponse{Snapshot: snap})
	}
}

func handleReplace(cfg Config, mu *sync.Mutex) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, errorResponse{Error: "method not allowed"})
			return
		}
		if cfg.Provider == nil {
			writeJSON(w, http.StatusBadGateway, errorResponse{Error: "host provider is not configured"})
			return
		}
		if cfg.Store == nil {
			writeJSON(w, http.StatusServiceUnavailable, errorResponse{Error: "controller store is not configured"})
			return
		}

		r.Body = http.MaxBytesReader(w, r.Body, 4096)
		var req replaceRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, errorResponse{Error: "invalid host replacement request"})
			return
		}
		snapshotID := strings.TrimSpace(req.SnapshotID)
		if snapshotID == "" {
			writeJSON(w, http.StatusBadRequest, errorResponse{Error: "snapshot_id is required"})
			return
		}

		mu.Lock()
		defer mu.Unlock()

		if _, _, hasPending := cfg.Store.PendingReplacement(); hasPending {
			writeJSON(w, http.StatusConflict, errorResponse{Error: "confirm deletion of previous replaced orca host first"})
			return
		}

		current := resolveHost(cfg)
		if current.VolumeID == "" {
			writeJSON(w, http.StatusBadRequest, errorResponse{Error: "orca host volume ID is required"})
			return
		}

		result, err := cfg.Provider.ReplaceHost(r.Context(), current, snapshotID)
		if err != nil {
			log.Printf("POST /replace error: %v", err)
			writeJSON(w, http.StatusBadGateway, errorResponse{Error: "failed to replace orca host"})
			return
		}

		if err := cfg.Store.RecordHostReplacement(
			hostprovider.HostRef{HostID: result.NewHostID, VolumeID: result.NewVolumeID},
			hostprovider.HostRef{HostID: result.OldHostID, VolumeID: result.OldVolumeID},
		); err != nil {
			writeJSON(w, http.StatusInternalServerError, errorResponse{Error: "failed to persist host replacement state"})
			return
		}

		resp := replaceResponse{
			HostID:   result.NewHostID,
			VolumeID: result.NewVolumeID,
		}
		if result.OldHostID != "" || result.OldVolumeID != "" {
			resp.PendingReplacement = &pendingReplacementResponse{
				HostID:   result.OldHostID,
				VolumeID: result.OldVolumeID,
			}
		}
		writeJSON(w, http.StatusOK, resp)
	}
}

func handleDeleteReplacedOld(cfg Config, mu *sync.Mutex) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodDelete {
			writeJSON(w, http.StatusMethodNotAllowed, errorResponse{Error: "method not allowed"})
			return
		}
		if cfg.Provider == nil {
			writeJSON(w, http.StatusBadGateway, errorResponse{Error: "host provider is not configured"})
			return
		}
		if cfg.Store == nil {
			writeJSON(w, http.StatusServiceUnavailable, errorResponse{Error: "controller store is not configured"})
			return
		}

		mu.Lock()
		defer mu.Unlock()

		oldHostID, oldVolumeID, hasPending := cfg.Store.PendingReplacement()
		if !hasPending {
			writeJSON(w, http.StatusNotFound, errorResponse{Error: "no replaced orca host is pending deletion"})
			return
		}

		if err := cfg.Provider.ConfirmDeleteReplaced(r.Context(), hostprovider.HostRef{
			HostID:   oldHostID,
			VolumeID: oldVolumeID,
		}); err != nil {
			log.Printf("DELETE /replace/old error: %v", err)
			writeJSON(w, http.StatusBadGateway, errorResponse{Error: "failed to delete replaced orca host"})
			return
		}

		if err := cfg.Store.ClearPendingReplacement(); err != nil {
			writeJSON(w, http.StatusInternalServerError, errorResponse{Error: "failed to clear pending replacement state"})
			return
		}

		writeJSON(w, http.StatusOK, deleteReplacedResponse{
			DeletedHostID:   oldHostID,
			DeletedVolumeID: oldVolumeID,
		})
	}
}

func handleHostRelay(cfg Config) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			writeJSON(w, http.StatusMethodNotAllowed, errorResponse{Error: "method not allowed"})
			return
		}
		if cfg.HostHelper == nil {
			writeJSON(w, http.StatusServiceUnavailable, errorResponse{Error: "orca host helper is not configured"})
			return
		}
		hostID := resolveHost(cfg).HostID
		if hostID == "" {
			writeJSON(w, http.StatusBadRequest, errorResponse{Error: "orca host ID is required"})
			return
		}
		status, err := cfg.HostHelper.RelayStatus(r.Context(), hostID)
		if err != nil {
			log.Printf("GET /host/relay error: %v", err)
			writeJSON(w, http.StatusBadGateway, errorResponse{Error: "orca host helper is unreachable"})
			return
		}
		writeJSON(w, http.StatusOK, status)
	}
}

func handleHostPair(cfg Config) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, errorResponse{Error: "method not allowed"})
			return
		}
		if cfg.HostHelper == nil {
			writeJSON(w, http.StatusServiceUnavailable, errorResponse{Error: "orca host helper is not configured"})
			return
		}
		hostID := resolveHost(cfg).HostID
		if hostID == "" {
			writeJSON(w, http.StatusBadRequest, errorResponse{Error: "orca host ID is required"})
			return
		}
		offer, err := cfg.HostHelper.CreateMobilePairing(r.Context(), hostID)
		if err != nil {
			log.Printf("POST /host/pair error: %v", err)
			writeJSON(w, http.StatusBadGateway, errorResponse{Error: "failed to create orca pairing offer"})
			return
		}
		writeJSON(w, http.StatusOK, offer)
	}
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

		hostID := resolveHost(cfg).HostID
		if err := action(r.Context(), hostID); err != nil {
			log.Printf("POST %s error: %v", r.URL.Path, err)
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

func writeJSON(w http.ResponseWriter, statusCode int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(statusCode)
	_ = json.NewEncoder(w).Encode(payload)
}
