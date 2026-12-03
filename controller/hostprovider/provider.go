// Package hostprovider defines the provider-neutral Host Provider boundary
// for managing an Orca Host.
package hostprovider

import (
	"context"
	"errors"
	"time"
)

// ErrNotImplemented reports that a Host Provider operation is not implemented yet.
var ErrNotImplemented = errors.New("host provider operation not implemented")

// HostState represents the normalized lifecycle state of an Orca Host.
type HostState string

const (
	HostStateStopped  HostState = "stopped"
	HostStateStarting HostState = "starting"
	HostStateStarted  HostState = "started"
	HostStateStopping HostState = "stopping"
	HostStateMissing  HostState = "missing"
)

// HostStatus describes the current state and identifier of an Orca Host.
type HostStatus struct {
	State  HostState `json:"state"`
	HostID string    `json:"host_id,omitempty"`
}

// HostRef identifies an Orca Host compute instance and its Host State volume.
type HostRef struct {
	HostID   string `json:"host_id"`
	VolumeID string `json:"volume_id"`
}

// Snapshot describes a point-in-time backup of a Host State volume.
type Snapshot struct {
	ID        string    `json:"id"`
	Status    string    `json:"status"`
	SizeBytes int64     `json:"size_bytes,omitempty"`
	CreatedAt time.Time `json:"created_at,omitempty"`
}

// ReplacementResult describes the resources created during Host Replacement.
type ReplacementResult struct {
	NewHostID   string `json:"new_host_id"`
	NewVolumeID string `json:"new_volume_id"`
	OldHostID   string `json:"old_host_id"`
	OldVolumeID string `json:"old_volume_id"`
}

// HostProvider abstracts hosting-platform operations for one Orca Host.
type HostProvider interface {
	Status(ctx context.Context, hostID string) (HostStatus, error)
	Wake(ctx context.Context, hostID string) error
	Stop(ctx context.Context, hostID string) error
	ListSnapshots(ctx context.Context, volumeID string) ([]Snapshot, error)
	CreateSnapshot(ctx context.Context, volumeID string) (Snapshot, error)
	ReplaceHost(ctx context.Context, current HostRef, snapshotID string) (ReplacementResult, error)
	ConfirmDeleteReplaced(ctx context.Context, old HostRef) error
}
