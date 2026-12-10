package server

import (
	"context"
	"log"
	"net/http"

	"github.com/hosted-orca/controller/hostprovider"
)

func handleStatus(cfg Config) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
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
			HostApp:  cfg.HostApp,
			Region:   cfg.Region,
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
