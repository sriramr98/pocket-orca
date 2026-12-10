package fly

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/hosted-orca/controller/hostprovider"
)

type snapshotResponse struct {
	ID        string    `json:"id"`
	Status    string    `json:"status"`
	Size      int64     `json:"size"`
	CreatedAt time.Time `json:"created_at"`
}

func (s snapshotResponse) toSnapshot() hostprovider.Snapshot {
	return hostprovider.Snapshot{
		ID:        s.ID,
		Status:    s.Status,
		SizeBytes: s.Size,
		CreatedAt: s.CreatedAt,
	}
}

// ListSnapshots returns all Fly Volume snapshots for volumeID.
func (p *Provider) ListSnapshots(ctx context.Context, volumeID string) ([]hostprovider.Snapshot, error) {
	if strings.TrimSpace(volumeID) == "" {
		return nil, fmt.Errorf("orca host volume ID is required")
	}

	endpoint := fmt.Sprintf(
		"%s/v1/apps/%s/volumes/%s/snapshots",
		p.baseURL,
		url.PathEscape(p.appName),
		url.PathEscape(volumeID),
	)

	var raw []snapshotResponse
	if err := p.doJSON(ctx, http.MethodGet, endpoint, nil, &raw); err != nil {
		return nil, fmt.Errorf("list fly volume snapshots: %w", err)
	}

	snapshots := make([]hostprovider.Snapshot, 0, len(raw))
	for _, item := range raw {
		snapshots = append(snapshots, item.toSnapshot())
	}
	return snapshots, nil
}

// CreateSnapshot triggers an on-demand Fly Volume snapshot for volumeID.
func (p *Provider) CreateSnapshot(ctx context.Context, volumeID string) (hostprovider.Snapshot, error) {
	if strings.TrimSpace(volumeID) == "" {
		return hostprovider.Snapshot{}, fmt.Errorf("orca host volume ID is required")
	}

	endpoint := fmt.Sprintf(
		"%s/v1/apps/%s/volumes/%s/snapshots",
		p.baseURL,
		url.PathEscape(p.appName),
		url.PathEscape(volumeID),
	)

	var raw snapshotResponse
	if err := p.doJSON(ctx, http.MethodPost, endpoint, nil, &raw); err != nil {
		return hostprovider.Snapshot{}, fmt.Errorf("create fly volume snapshot: %w", err)
	}
	snap := raw.toSnapshot()
	if strings.TrimSpace(snap.ID) != "" && strings.TrimSpace(snap.Status) != "" {
		return snap, nil
	}

	// Fly.io POST /snapshots can return an empty body after queueing the snapshot.
	listed, err := p.ListSnapshots(ctx, volumeID)
	if err == nil {
		if resolved, ok := pickCreatedSnapshot(listed); ok {
			return resolved, nil
		}
	}
	if strings.TrimSpace(snap.ID) == "" {
		snap.ID = "pending"
	}
	if strings.TrimSpace(snap.Status) == "" {
		snap.Status = "waiting"
	}
	return snap, nil
}

func pickCreatedSnapshot(snapshots []hostprovider.Snapshot) (hostprovider.Snapshot, bool) {
	if len(snapshots) == 0 {
		return hostprovider.Snapshot{}, false
	}
	for i := len(snapshots) - 1; i >= 0; i-- {
		s := strings.ToLower(strings.TrimSpace(snapshots[i].Status))
		if s == "waiting" || s == "running" {
			return snapshots[i], true
		}
	}
	newest := snapshots[len(snapshots)-1]
	for _, item := range snapshots {
		if item.CreatedAt.After(newest.CreatedAt) {
			newest = item
		}
	}
	return newest, true
}
