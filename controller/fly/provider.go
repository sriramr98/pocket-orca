// Package fly implements the Host Provider interface against the Fly.io Machines API.
package fly

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/hosted-orca/controller/hostprovider"
)

const defaultBaseURL = "https://api.machines.dev"

// Config sets the Fly.io app, token, and HTTP client options for Provider.
type Config struct {
	AppName    string
	APIToken   string
	BaseURL    string
	HTTPClient *http.Client
}

// Provider calls the Fly.io Machines API for one Orca Host Fly App.
type Provider struct {
	appName    string
	apiToken   string
	baseURL    string
	httpClient *http.Client
}

// NewProvider creates a Fly.io Host Provider for the configured Fly App.
func NewProvider(cfg Config) *Provider {
	baseURL := strings.TrimRight(cfg.BaseURL, "/")
	if baseURL == "" {
		baseURL = defaultBaseURL
	}
	client := cfg.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}
	return &Provider{
		appName:    cfg.AppName,
		apiToken:   cfg.APIToken,
		baseURL:    baseURL,
		httpClient: client,
	}
}

// Compile-time check that Provider implements hostprovider.HostProvider.
var _ hostprovider.HostProvider = (*Provider)(nil)

type machineResponse struct {
	ID    string `json:"id"`
	State string `json:"state"`
}

var flyStateMap = map[string]hostprovider.HostState{
	"stopped":    hostprovider.HostStateStopped,
	"created":    hostprovider.HostStateStopped,
	"suspended":  hostprovider.HostStateStopped,
	"starting":   hostprovider.HostStateStarting,
	"started":    hostprovider.HostStateStarted,
	"stopping":   hostprovider.HostStateStopping,
	"destroyed":  hostprovider.HostStateMissing,
	"destroying": hostprovider.HostStateMissing,
}

// Status queries the Fly Machine state for hostID and maps it to HostStatus.
func (p *Provider) Status(ctx context.Context, hostID string) (hostprovider.HostStatus, error) {
	if strings.TrimSpace(hostID) == "" {
		return hostprovider.HostStatus{State: hostprovider.HostStateMissing}, nil
	}

	endpoint := fmt.Sprintf(
		"%s/v1/apps/%s/machines/%s",
		p.baseURL,
		url.PathEscape(p.appName),
		url.PathEscape(hostID),
	)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return hostprovider.HostStatus{}, fmt.Errorf("build status request: %w", err)
	}
	req.Header.Set("Authorization", formatAuthHeader(p.apiToken))
	req.Header.Set("Accept", "application/json")

	resp, err := p.httpClient.Do(req)
	if err != nil {
		return hostprovider.HostStatus{}, fmt.Errorf("query fly machine status: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound {
		return hostprovider.HostStatus{State: hostprovider.HostStateMissing, HostID: hostID}, nil
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return hostprovider.HostStatus{}, fmt.Errorf(
			"fly machine status returned HTTP %d: %s",
			resp.StatusCode,
			strings.TrimSpace(string(body)),
		)
	}

	var m machineResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&m); err != nil {
		return hostprovider.HostStatus{}, fmt.Errorf("decode fly machine response: %w", err)
	}

	mapped, ok := flyStateMap[strings.ToLower(strings.TrimSpace(m.State))]
	if !ok {
		return hostprovider.HostStatus{}, fmt.Errorf("unsupported fly machine state %q", m.State)
	}

	resolvedID := m.ID
	if resolvedID == "" {
		resolvedID = hostID
	}
	return hostprovider.HostStatus{State: mapped, HostID: resolvedID}, nil
}

// Wake starts the Fly Machine for hostID and treats an already-started Orca Host as a success.
func (p *Provider) Wake(ctx context.Context, hostID string) error {
	return p.postMachineAction(
		ctx,
		hostID,
		"start",
		hostprovider.HostStateStarted,
		[]string{"already started", "already running"},
	)
}

func (p *Provider) postMachineAction(
	ctx context.Context,
	hostID string,
	action string,
	idempotentState hostprovider.HostState,
	idempotentSubstrings []string,
) error {
	if strings.TrimSpace(hostID) == "" {
		return fmt.Errorf("orca host ID is required")
	}

	endpoint := fmt.Sprintf(
		"%s/v1/apps/%s/machines/%s/%s",
		p.baseURL,
		url.PathEscape(p.appName),
		url.PathEscape(hostID),
		url.PathEscape(action),
	)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, nil)
	if err != nil {
		return fmt.Errorf("build %s request: %w", action, err)
	}
	req.Header.Set("Authorization", formatAuthHeader(p.apiToken))
	req.Header.Set("Accept", "application/json")

	resp, err := p.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("fly machine %s: %w", action, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode >= http.StatusOK && resp.StatusCode < http.StatusMultipleChoices {
		return nil
	}

	rawBody, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	bodyText := strings.TrimSpace(string(rawBody))
	if isIdempotentConflict(resp.StatusCode, bodyText, idempotentSubstrings) {
		return nil
	}

	if resp.StatusCode == http.StatusConflict || resp.StatusCode == http.StatusPreconditionFailed {
		if status, statusErr := p.Status(ctx, hostID); statusErr == nil && status.State == idempotentState {
			return nil
		}
	}

	return fmt.Errorf("fly machine %s returned HTTP %d: %s", action, resp.StatusCode, bodyText)
}

func isIdempotentConflict(statusCode int, bodyText string, idempotentSubstrings []string) bool {
	if statusCode != http.StatusBadRequest &&
		statusCode != http.StatusConflict &&
		statusCode != http.StatusPreconditionFailed &&
		statusCode != http.StatusUnprocessableEntity {
		return false
	}
	lowerBody := strings.ToLower(bodyText)
	for _, needle := range idempotentSubstrings {
		if strings.Contains(lowerBody, needle) {
			return true
		}
	}
	return false
}

// Stop stops the Fly Machine for hostID and treats an already-stopped Orca Host as a success.
func (p *Provider) Stop(ctx context.Context, hostID string) error {
	return p.postMachineAction(
		ctx,
		hostID,
		"stop",
		hostprovider.HostStateStopped,
		[]string{"already stopped", "already stopping"},
	)
}

func (p *Provider) ListSnapshots(context.Context, string) ([]hostprovider.Snapshot, error) {
	return nil, hostprovider.ErrNotImplemented
}

func (p *Provider) CreateSnapshot(context.Context, string) (hostprovider.Snapshot, error) {
	return hostprovider.Snapshot{}, hostprovider.ErrNotImplemented
}

func (p *Provider) ReplaceHost(context.Context, hostprovider.HostRef, string) (hostprovider.ReplacementResult, error) {
	return hostprovider.ReplacementResult{}, hostprovider.ErrNotImplemented
}

func (p *Provider) ConfirmDeleteReplaced(context.Context, hostprovider.HostRef) error {
	return hostprovider.ErrNotImplemented
}

func formatAuthHeader(token string) string {
	trimmed := strings.TrimSpace(token)
	if strings.HasPrefix(trimmed, "FlyV1 ") || strings.HasPrefix(trimmed, "Bearer ") {
		return trimmed
	}
	return "Bearer " + trimmed
}
