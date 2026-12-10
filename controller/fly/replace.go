package fly

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/hosted-orca/controller/hostprovider"
)

type flyVolume struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	State     string `json:"state"`
	Region    string `json:"region"`
	SizeGB    int    `json:"size_gb"`
	Encrypted bool   `json:"encrypted"`
}

type flyMachineSpec struct {
	ID     string         `json:"id"`
	Region string         `json:"region"`
	State  string         `json:"state"`
	Config map[string]any `json:"config"`
}

type volumeComputeHints struct {
	CPUKind  string `json:"cpu_kind"`
	CPUs     int    `json:"cpus"`
	MemoryMB int    `json:"memory_mb"`
}

type createVolumeRequest struct {
	Name       string              `json:"name"`
	Region     string              `json:"region"`
	SizeGB     int                 `json:"size_gb"`
	SnapshotID string              `json:"snapshot_id"`
	Encrypted  bool                `json:"encrypted"`
	Compute    *volumeComputeHints `json:"compute,omitempty"`
}

type createMachineRequest struct {
	Region string         `json:"region"`
	Config map[string]any `json:"config"`
}

// ReplaceHost creates a new Fly Volume from snapshotID in sin, waits until it
// reaches created, and starts a replacement Fly Machine mounted to it.
func (p *Provider) ReplaceHost(
	ctx context.Context,
	current hostprovider.HostRef,
	snapshotID string,
) (hostprovider.ReplacementResult, error) {
	if strings.TrimSpace(current.VolumeID) == "" {
		return hostprovider.ReplacementResult{}, fmt.Errorf("orca host volume ID is required")
	}
	if strings.TrimSpace(snapshotID) == "" {
		return hostprovider.ReplacementResult{}, fmt.Errorf("snapshot ID is required")
	}
	if err := p.validateSnapshot(ctx, current.VolumeID, snapshotID); err != nil {
		return hostprovider.ReplacementResult{}, err
	}

	machineCfg, err := p.readMachineConfig(ctx, current.HostID)
	if err != nil {
		return hostprovider.ReplacementResult{}, err
	}
	if machineCfg == nil {
		if p.hostImage == "" {
			return hostprovider.ReplacementResult{}, fmt.Errorf("orca host image is required when existing machine config is unavailable")
		}
		machineCfg = baseMachineConfig(p.hostImage)
	}

	volMeta, err := p.readVolumeMetadata(ctx, current.VolumeID)
	if err != nil {
		return hostprovider.ReplacementResult{}, err
	}

	compute := extractComputeHints(machineCfg)
	newVolume, err := p.createVolumeFromSnapshot(ctx, volMeta, snapshotID, compute)
	if err != nil {
		return hostprovider.ReplacementResult{}, err
	}
	if err := p.waitForVolumeCreated(ctx, newVolume); err != nil {
		return hostprovider.ReplacementResult{}, err
	}

	replacementCfg := buildReplacementMachineConfig(machineCfg, newVolume.ID, p.mountPath)
	newMachine, err := p.createMachine(ctx, p.region, replacementCfg)
	if err != nil {
		return hostprovider.ReplacementResult{}, err
	}

	return hostprovider.ReplacementResult{
		NewHostID:   newMachine.ID,
		NewVolumeID: newVolume.ID,
		OldHostID:   current.HostID,
		OldVolumeID: current.VolumeID,
	}, nil
}

func (p *Provider) validateSnapshot(ctx context.Context, volumeID, snapshotID string) error {
	snapshots, err := p.ListSnapshots(ctx, volumeID)
	if err != nil {
		return fmt.Errorf("validate snapshot %q: %w", snapshotID, err)
	}
	for _, snap := range snapshots {
		if snap.ID != snapshotID {
			continue
		}
		if strings.ToLower(strings.TrimSpace(snap.Status)) != "created" {
			return fmt.Errorf("snapshot %q has status %q; expected created", snapshotID, snap.Status)
		}
		return nil
	}
	return fmt.Errorf("snapshot %q not found for volume %q", snapshotID, volumeID)
}

func (p *Provider) readMachineConfig(ctx context.Context, hostID string) (map[string]any, error) {
	if strings.TrimSpace(hostID) == "" {
		return nil, nil
	}
	endpoint := fmt.Sprintf(
		"%s/v1/apps/%s/machines/%s",
		p.baseURL,
		url.PathEscape(p.appName),
		url.PathEscape(hostID),
	)
	var spec flyMachineSpec
	if err := p.doJSON(ctx, http.MethodGet, endpoint, nil, &spec); err != nil {
		var statusErr *httpStatusError
		if errors.As(err, &statusErr) && statusErr.statusCode == http.StatusNotFound {
			return nil, nil
		}
		return nil, fmt.Errorf("read existing fly machine: %w", err)
	}
	if len(spec.Config) == 0 {
		return nil, nil
	}
	return spec.Config, nil
}

func (p *Provider) readVolumeMetadata(ctx context.Context, volumeID string) (flyVolume, error) {
	defaults := flyVolume{
		Name:      defaultVolumeName,
		Region:    p.region,
		SizeGB:    p.volumeSizeGB,
		Encrypted: true,
	}
	endpoint := fmt.Sprintf(
		"%s/v1/apps/%s/volumes/%s",
		p.baseURL,
		url.PathEscape(p.appName),
		url.PathEscape(volumeID),
	)
	var vol flyVolume
	if err := p.doJSON(ctx, http.MethodGet, endpoint, nil, &vol); err != nil {
		var statusErr *httpStatusError
		if errors.As(err, &statusErr) && statusErr.statusCode == http.StatusNotFound {
			return defaults, nil
		}
		return flyVolume{}, fmt.Errorf("read existing fly volume: %w", err)
	}
	if strings.TrimSpace(vol.Name) == "" {
		vol.Name = defaults.Name
	}
	if vol.SizeGB <= 0 {
		vol.SizeGB = defaults.SizeGB
	}
	vol.Region = p.region
	vol.Encrypted = true
	return vol, nil
}

func (p *Provider) createVolumeFromSnapshot(
	ctx context.Context,
	volMeta flyVolume,
	snapshotID string,
	compute volumeComputeHints,
) (flyVolume, error) {
	payload := createVolumeRequest{
		Name:       volMeta.Name,
		Region:     p.region,
		SizeGB:     volMeta.SizeGB,
		SnapshotID: snapshotID,
		Encrypted:  volMeta.Encrypted,
		Compute:    &compute,
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return flyVolume{}, fmt.Errorf("encode create volume request: %w", err)
	}

	endpoint := fmt.Sprintf("%s/v1/apps/%s/volumes", p.baseURL, url.PathEscape(p.appName))
	var created flyVolume
	if err := p.doJSON(ctx, http.MethodPost, endpoint, bytes.NewReader(body), &created); err != nil {
		return flyVolume{}, fmt.Errorf("create replacement fly volume: %w", err)
	}
	if strings.TrimSpace(created.ID) == "" {
		return flyVolume{}, fmt.Errorf("create replacement fly volume: missing volume ID")
	}
	return created, nil
}

func (p *Provider) waitForVolumeCreated(ctx context.Context, vol flyVolume) error {
	state := strings.ToLower(strings.TrimSpace(vol.State))
	if state == "created" {
		return nil
	}
	if isTerminalVolumeFailure(state) {
		return fmt.Errorf("replacement fly volume %s entered state %q", vol.ID, vol.State)
	}

	endpoint := fmt.Sprintf(
		"%s/v1/apps/%s/volumes/%s",
		p.baseURL,
		url.PathEscape(p.appName),
		url.PathEscape(vol.ID),
	)

	deadline := time.Now().Add(p.pollTimeout)
	for {
		timer := time.NewTimer(p.pollInterval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return fmt.Errorf("wait for fly volume %s: %w", vol.ID, ctx.Err())
		case <-timer.C:
		}

		var polled flyVolume
		if err := p.doJSON(ctx, http.MethodGet, endpoint, nil, &polled); err != nil {
			if time.Now().After(deadline) {
				return fmt.Errorf("poll fly volume %s: %w", vol.ID, err)
			}
			continue
		}
		state = strings.ToLower(strings.TrimSpace(polled.State))
		if state == "created" {
			return nil
		}
		if isTerminalVolumeFailure(state) {
			return fmt.Errorf("replacement fly volume %s entered state %q", vol.ID, polled.State)
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("timed out waiting for fly volume %s to become created (last state %q)", vol.ID, polled.State)
		}
	}
}

func isTerminalVolumeFailure(state string) bool {
	switch state {
	case "destroyed", "destroying", "failed", "error":
		return true
	default:
		return false
	}
}

func (p *Provider) createMachine(ctx context.Context, region string, config map[string]any) (machineResponse, error) {
	payload := createMachineRequest{
		Region: region,
		Config: config,
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return machineResponse{}, fmt.Errorf("encode create machine request: %w", err)
	}

	endpoint := fmt.Sprintf("%s/v1/apps/%s/machines", p.baseURL, url.PathEscape(p.appName))
	var created machineResponse
	if err := p.doJSON(ctx, http.MethodPost, endpoint, bytes.NewReader(body), &created); err != nil {
		return machineResponse{}, fmt.Errorf("create replacement fly machine: %w", err)
	}
	if strings.TrimSpace(created.ID) == "" {
		return machineResponse{}, fmt.Errorf("create replacement fly machine: missing machine ID")
	}
	return created, nil
}

func baseMachineConfig(image string) map[string]any {
	return map[string]any{
		"image": image,
		"guest": map[string]any{
			"cpu_kind":  "shared",
			"cpus":      2,
			"memory_mb": 4096,
		},
		"restart": map[string]any{
			"policy": "on-failure",
		},
	}
}

func extractComputeHints(config map[string]any) volumeComputeHints {
	hints := volumeComputeHints{
		CPUKind:  "shared",
		CPUs:     2,
		MemoryMB: 4096,
	}
	guest, ok := config["guest"].(map[string]any)
	if !ok {
		return hints
	}
	if cpuKind, ok := guest["cpu_kind"].(string); ok && strings.TrimSpace(cpuKind) != "" {
		hints.CPUKind = cpuKind
	}
	if cpus, ok := intFromAny(guest["cpus"]); ok && cpus > 0 {
		hints.CPUs = cpus
	}
	if mem, ok := intFromAny(guest["memory_mb"]); ok && mem > 0 {
		hints.MemoryMB = mem
	}
	return hints
}

func intFromAny(v any) (int, bool) {
	switch n := v.(type) {
	case int:
		return n, true
	case int64:
		return int(n), true
	case float64:
		return int(n), true
	default:
		return 0, false
	}
}

func buildReplacementMachineConfig(source map[string]any, newVolumeID, fallbackMountPath string) map[string]any {
	cloned := make(map[string]any, len(source)+1)
	for k, v := range source {
		cloned[k] = v
	}

	mountPath := fallbackMountPath
	if mounts, ok := source["mounts"].([]any); ok && len(mounts) > 0 {
		if first, ok := mounts[0].(map[string]any); ok {
			if p, ok := first["path"].(string); ok && strings.TrimSpace(p) != "" {
				mountPath = p
			}
		}
	}

	cloned["mounts"] = []map[string]any{
		{
			"volume": newVolumeID,
			"path":   mountPath,
		},
	}
	return cloned
}

// ConfirmDeleteReplaced deletes the old Fly Machine and old Fly Volume.
func (p *Provider) ConfirmDeleteReplaced(ctx context.Context, old hostprovider.HostRef) error {
	hostID := strings.TrimSpace(old.HostID)
	volumeID := strings.TrimSpace(old.VolumeID)
	if hostID == "" && volumeID == "" {
		return fmt.Errorf("old host ID or volume ID is required")
	}

	if hostID != "" {
		endpoint := fmt.Sprintf(
			"%s/v1/apps/%s/machines/%s?force=true",
			p.baseURL,
			url.PathEscape(p.appName),
			url.PathEscape(hostID),
		)
		if err := p.deleteResource(ctx, endpoint); err != nil {
			return fmt.Errorf("delete replaced fly machine: %w", err)
		}
	}

	if volumeID != "" {
		endpoint := fmt.Sprintf(
			"%s/v1/apps/%s/volumes/%s",
			p.baseURL,
			url.PathEscape(p.appName),
			url.PathEscape(volumeID),
		)
		if err := p.deleteResource(ctx, endpoint); err != nil {
			return fmt.Errorf("delete replaced fly volume: %w", err)
		}
	}

	return nil
}

func (p *Provider) deleteResource(ctx context.Context, endpoint string) error {
	err := p.doJSON(ctx, http.MethodDelete, endpoint, nil, nil)
	if err == nil {
		return nil
	}
	var statusErr *httpStatusError
	if errors.As(err, &statusErr) && statusErr.statusCode == http.StatusNotFound {
		return nil
	}
	return err
}
