// Package flyapi calls the Fly.io Machines API during Hosted Orca Installation setup.
package flyapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	defaultBaseURL           = "https://api.machines.dev"
	defaultRegion            = "sin"
	defaultDeployTokenExpiry = "175200h0m0s"
	defaultSnapshotRetention = 5
)

// Config configures the Fly.io Machines API setup client.
type Config struct {
	APIToken   string
	TokenFunc  func(context.Context) (string, error)
	BaseURL    string
	HTTPClient *http.Client
}

// Client manages Fly Apps, Fly Volumes, deploy tokens, and Fly Machines for setup.
type Client struct {
	apiToken   string
	tokenFunc  func(context.Context) (string, error)
	baseURL    string
	httpClient *http.Client
}

// NewClient creates a Fly.io Machines API client.
func NewClient(cfg Config) *Client {
	baseURL := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if baseURL == "" {
		baseURL = defaultBaseURL
	}
	httpClient := cfg.HTTPClient
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 30 * time.Second}
	}
	return &Client{
		apiToken:   strings.TrimSpace(cfg.APIToken),
		tokenFunc:  cfg.TokenFunc,
		baseURL:    baseURL,
		httpClient: httpClient,
	}
}

// RegionResolution holds the chosen Fly region and any fallback source region.
type RegionResolution struct {
	Region       string
	FallbackFrom string
}

type platformRegion struct {
	Code             string `json:"code"`
	Name             string `json:"name"`
	Deprecated       bool   `json:"deprecated"`
	RequiresPaidPlan bool   `json:"requires_paid_plan"`
}

type platformRegionsResponse struct {
	Nearest string           `json:"nearest"`
	Regions []platformRegion `json:"regions"`
}

// ResolveRegion checks region availability via Fly.io for sin or optional bom fallback to sin.
func (c *Client) ResolveRegion(ctx context.Context, preferred string) (RegionResolution, error) {
	target := strings.ToLower(strings.TrimSpace(preferred))
	switch target {
	case "", defaultRegion:
		target = defaultRegion
	case "bom":
	default:
		return RegionResolution{}, fmt.Errorf("unsupported Fly region %q: only %q (or %q fallback to %q) is supported", preferred, defaultRegion, "bom", defaultRegion)
	}

	endpoint := fmt.Sprintf("%s/v1/platform/regions", c.baseURL)
	var resp platformRegionsResponse
	if err := c.doJSON(ctx, http.MethodGet, endpoint, nil, &resp); err != nil {
		return RegionResolution{}, fmt.Errorf("check Fly regions: %w", err)
	}

	if isRegionAvailable(resp.Regions, target) {
		return RegionResolution{Region: target}, nil
	}
	if target != defaultRegion && isRegionAvailable(resp.Regions, defaultRegion) {
		return RegionResolution{
			Region:       defaultRegion,
			FallbackFrom: target,
		}, nil
	}
	return RegionResolution{}, fmt.Errorf("Fly region %q is not available", target)
}

func isRegionAvailable(regions []platformRegion, code string) bool {
	for _, r := range regions {
		if strings.EqualFold(strings.TrimSpace(r.Code), code) && !r.Deprecated {
			return true
		}
	}
	return false
}

// EnsureAppRequest identifies a Fly App to look up or create.
type EnsureAppRequest struct {
	Name    string
	OrgSlug string
	Network string
}

// App describes a Fly App resolved during setup.
type App struct {
	Name     string
	Hostname string
	Created  bool
}

type getAppResponse struct {
	Name     string `json:"name"`
	Hostname string `json:"hostname"`
}

type createAppBody struct {
	AppName string `json:"app_name"`
	OrgSlug string `json:"org_slug"`
	Network string `json:"network,omitempty"`
}

// EnsureApp creates the Fly App if it does not exist.
func (c *Client) EnsureApp(ctx context.Context, req EnsureAppRequest) (App, error) {
	name := strings.TrimSpace(req.Name)
	if name == "" {
		return App{}, errors.New("Fly App name is required")
	}
	orgSlug := strings.TrimSpace(req.OrgSlug)
	if orgSlug == "" {
		orgSlug = "personal"
	}

	endpoint := fmt.Sprintf("%s/v1/apps/%s", c.baseURL, url.PathEscape(name))
	var existing getAppResponse
	err := c.doJSON(ctx, http.MethodGet, endpoint, nil, &existing)
	if err == nil {
		return App{
			Name:     name,
			Hostname: existing.Hostname,
			Created:  false,
		}, nil
	}

	var statusErr *httpStatusError
	if !errors.As(err, &statusErr) || statusErr.statusCode != http.StatusNotFound {
		return App{}, fmt.Errorf("check Fly App %q: %w", name, err)
	}

	createEndpoint := fmt.Sprintf("%s/v1/apps", c.baseURL)
	payload := createAppBody{
		AppName: name,
		OrgSlug: orgSlug,
		Network: strings.TrimSpace(req.Network),
	}
	if err := c.doJSON(ctx, http.MethodPost, createEndpoint, payload, nil); err != nil {
		return App{}, fmt.Errorf("create Fly App %q: %w", name, err)
	}
	return App{
		Name:    name,
		Created: true,
	}, nil
}

// ComputeHints provides Fly Machine sizing hints when creating a Fly Volume.
type ComputeHints struct {
	CPUKind  string `json:"cpu_kind"`
	CPUs     int    `json:"cpus"`
	MemoryMB int    `json:"memory_mb"`
}

// CreateVolumeRequest describes a Fly Volume to look up or create.
type CreateVolumeRequest struct {
	Name              string        `json:"name"`
	Region            string        `json:"region"`
	SizeGB            int           `json:"size_gb"`
	SnapshotRetention int           `json:"snapshot_retention,omitempty"`
	Compute           *ComputeHints `json:"compute,omitempty"`
}

// Volume describes an active Fly Volume.
type Volume struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Region  string `json:"region"`
	SizeGB  int    `json:"size_gb"`
	State   string `json:"state"`
	Created bool   `json:"-"`
}

type createVolumeBody struct {
	Name              string        `json:"name"`
	Region            string        `json:"region"`
	SizeGB            int           `json:"size_gb"`
	Encrypted         bool          `json:"encrypted"`
	AutoBackupEnabled bool          `json:"auto_backup_enabled"`
	SnapshotRetention int           `json:"snapshot_retention"`
	Compute           *ComputeHints `json:"compute,omitempty"`
}

// EnsureVolume reuses an active Fly Volume or creates one with daily snapshots enabled.
func (c *Client) EnsureVolume(ctx context.Context, appName string, req CreateVolumeRequest) (Volume, error) {
	if strings.TrimSpace(appName) == "" {
		return Volume{}, errors.New("Fly App name is required")
	}
	if strings.TrimSpace(req.Name) == "" {
		return Volume{}, errors.New("Fly Volume name is required")
	}
	region := strings.TrimSpace(req.Region)
	if region == "" {
		region = defaultRegion
	}

	endpoint := fmt.Sprintf("%s/v1/apps/%s/volumes", c.baseURL, url.PathEscape(appName))
	var existing []Volume
	if err := c.doJSON(ctx, http.MethodGet, endpoint, nil, &existing); err != nil {
		return Volume{}, fmt.Errorf("list Fly Volumes for %q: %w", appName, err)
	}
	for _, vol := range existing {
		if vol.Name == req.Name && vol.Region == region && isActiveVolumeState(vol.State) {
			return vol, nil
		}
	}

	retention := req.SnapshotRetention
	if retention <= 0 {
		retention = defaultSnapshotRetention
	}
	body := createVolumeBody{
		Name:              req.Name,
		Region:            region,
		SizeGB:            req.SizeGB,
		Encrypted:         true,
		AutoBackupEnabled: true,
		SnapshotRetention: retention,
		Compute:           req.Compute,
	}
	var created Volume
	if err := c.doJSON(ctx, http.MethodPost, endpoint, body, &created); err != nil {
		return Volume{}, fmt.Errorf("create Fly Volume %q: %w", req.Name, err)
	}
	if strings.TrimSpace(created.ID) == "" {
		return Volume{}, fmt.Errorf("create Fly Volume %q: missing volume ID", req.Name)
	}
	created.Created = true
	return created, nil
}

func isActiveVolumeState(state string) bool {
	switch strings.ToLower(strings.TrimSpace(state)) {
	case "destroyed", "destroying", "pending_destroy", "failed", "error":
		return false
	default:
		return true
	}
}

type deployTokenRequest struct {
	Expiry string `json:"expiry,omitempty"`
}

type deployTokenResponse struct {
	Token string `json:"token"`
}

// CreateAppDeployToken creates a Fly deploy token scoped only to appName.
func (c *Client) CreateAppDeployToken(ctx context.Context, appName, expiry string) (string, error) {
	if strings.TrimSpace(appName) == "" {
		return "", errors.New("Fly App name is required")
	}
	if strings.TrimSpace(expiry) == "" {
		expiry = defaultDeployTokenExpiry
	}

	endpoint := fmt.Sprintf("%s/v1/apps/%s/deploy_token", c.baseURL, url.PathEscape(appName))
	var resp deployTokenResponse
	if err := c.doJSON(ctx, http.MethodPost, endpoint, deployTokenRequest{Expiry: expiry}, &resp); err != nil {
		return "", fmt.Errorf("create app deploy token for %q: %w", appName, err)
	}
	token := strings.TrimSpace(resp.Token)
	if token == "" {
		return "", fmt.Errorf("create app deploy token for %q: empty token", appName)
	}
	return token, nil
}

// Machine describes a Fly Machine attached to a Fly App.
type Machine struct {
	ID        string
	Region    string
	State     string
	Image     string
	VolumeIDs []string
}

type rawMachine struct {
	ID     string `json:"id"`
	Region string `json:"region"`
	State  string `json:"state"`
	Config struct {
		Image  string `json:"image"`
		Mounts []struct {
			Volume string `json:"volume"`
		} `json:"mounts"`
	} `json:"config"`
}

// ListMachines returns Fly Machines in appName.
func (c *Client) ListMachines(ctx context.Context, appName string) ([]Machine, error) {
	if strings.TrimSpace(appName) == "" {
		return nil, errors.New("Fly App name is required")
	}
	endpoint := fmt.Sprintf("%s/v1/apps/%s/machines", c.baseURL, url.PathEscape(appName))
	var raw []rawMachine
	if err := c.doJSON(ctx, http.MethodGet, endpoint, nil, &raw); err != nil {
		return nil, fmt.Errorf("list Fly Machines for %q: %w", appName, err)
	}

	machines := make([]Machine, 0, len(raw))
	for _, m := range raw {
		vols := make([]string, 0, len(m.Config.Mounts))
		for _, mount := range m.Config.Mounts {
			if strings.TrimSpace(mount.Volume) != "" {
				vols = append(vols, mount.Volume)
			}
		}
		machines = append(machines, Machine{
			ID:        m.ID,
			Region:    m.Region,
			State:     m.State,
			Image:     m.Config.Image,
			VolumeIDs: vols,
		})
	}
	return machines, nil
}

// StartMachine starts machineID inside appName and succeeds if already started.
func (c *Client) StartMachine(ctx context.Context, appName, machineID string) error {
	if strings.TrimSpace(appName) == "" || strings.TrimSpace(machineID) == "" {
		return errors.New("Fly App name and machine ID are required")
	}
	endpoint := fmt.Sprintf(
		"%s/v1/apps/%s/machines/%s/start",
		c.baseURL,
		url.PathEscape(appName),
		url.PathEscape(machineID),
	)
	err := c.doJSON(ctx, http.MethodPost, endpoint, nil, nil)
	if err == nil {
		return nil
	}
	var statusErr *httpStatusError
	if errors.As(err, &statusErr) &&
		(statusErr.statusCode == http.StatusConflict || statusErr.statusCode == http.StatusPreconditionFailed) {
		lower := strings.ToLower(statusErr.body)
		if strings.Contains(lower, "already started") || strings.Contains(lower, "already running") {
			return nil
		}
	}
	return fmt.Errorf("start Fly Machine %q: %w", machineID, err)
}

// RestartMachine restarts machineID inside appName so process environments reload.
func (c *Client) RestartMachine(ctx context.Context, appName, machineID string) error {
	if strings.TrimSpace(appName) == "" || strings.TrimSpace(machineID) == "" {
		return errors.New("Fly App name and machine ID are required")
	}
	endpoint := fmt.Sprintf(
		"%s/v1/apps/%s/machines/%s/restart",
		c.baseURL,
		url.PathEscape(appName),
		url.PathEscape(machineID),
	)
	if err := c.doJSON(ctx, http.MethodPost, endpoint, nil, nil); err != nil {
		return fmt.Errorf("restart Fly Machine %q: %w", machineID, err)
	}
	return nil
}

type httpStatusError struct {
	statusCode int
	body       string
}

func (e *httpStatusError) Error() string {
	return fmt.Sprintf("HTTP %d: %s", e.statusCode, e.body)
}

func (c *Client) doJSON(ctx context.Context, method, endpoint string, reqPayload, out any) error {
	var bodyReader io.Reader
	if reqPayload != nil {
		encoded, err := json.Marshal(reqPayload)
		if err != nil {
			return fmt.Errorf("encode request: %w", err)
		}
		bodyReader = bytes.NewReader(encoded)
	}

	req, err := http.NewRequestWithContext(ctx, method, endpoint, bodyReader)
	if err != nil {
		return err
	}
	token := c.apiToken
	if c.tokenFunc != nil {
		resolved, err := c.tokenFunc(ctx)
		if err != nil {
			return fmt.Errorf("resolve Fly API token: %w", err)
		}
		if trimmed := strings.TrimSpace(resolved); trimmed != "" {
			token = trimmed
		}
	}
	if token != "" {
		req.Header.Set("Authorization", formatAuthHeader(token))
	}
	req.Header.Set("Accept", "application/json")
	if reqPayload != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		rawBody, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return &httpStatusError{
			statusCode: resp.StatusCode,
			body:       strings.TrimSpace(string(rawBody)),
		}
	}

	if out != nil {
		raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		if err != nil {
			return fmt.Errorf("read response: %w", err)
		}
		if len(strings.TrimSpace(string(raw))) > 0 {
			if err := json.Unmarshal(raw, out); err != nil {
				return fmt.Errorf("decode response: %w", err)
			}
		}
	}
	return nil
}

func formatAuthHeader(token string) string {
	trimmed := strings.TrimSpace(token)
	if strings.HasPrefix(trimmed, "FlyV1 ") || strings.HasPrefix(trimmed, "Bearer ") {
		return trimmed
	}
	return "Bearer " + trimmed
}
