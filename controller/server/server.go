// Package server implements the HTTP endpoints for the Lifecycle Controller.
package server

import (
	"context"
	"encoding/json"
	"net/http"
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
	HostApp    string
	Region     string
	Provider   hostprovider.HostProvider
	HostHelper HelperClient
	Store      store.StateStore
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
	HostApp            string                      `json:"host_app,omitempty"`
	Region             string                      `json:"region,omitempty"`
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
	mux.HandleFunc("/status", withBearerAuth(validate, handleStatus(cfg)))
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

func writeJSON(w http.ResponseWriter, statusCode int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(statusCode)
	_ = json.NewEncoder(w).Encode(payload)
}
