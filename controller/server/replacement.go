package server

import (
	"encoding/json"
	"log"
	"net/http"
	"strings"
	"sync"

	"github.com/hosted-orca/controller/hostprovider"
)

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
