// Package fly implements the Host Provider interface against the Fly.io Machines API.
package fly

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/hosted-orca/controller/hostprovider"
)

const (
	defaultBaseURL      = "https://api.machines.dev"
	defaultRegion       = "sin"
	defaultMountPath    = "/data"
	defaultVolumeName   = "orca_data"
	defaultVolumeSizeGB = 40
	defaultPollInterval = 1 * time.Second
	defaultPollTimeout  = 120 * time.Second
)

// Config sets the Fly.io app, token, and HTTP client options for Provider.
type Config struct {
	AppName      string
	APIToken     string
	BaseURL      string
	Region       string
	HostImage    string
	VolumeSizeGB int
	MountPath    string
	PollInterval time.Duration
	PollTimeout  time.Duration
	HTTPClient   *http.Client
}

// Provider calls the Fly.io Machines API for one Orca Host Fly App.
type Provider struct {
	appName      string
	apiToken     string
	baseURL      string
	region       string
	hostImage    string
	volumeSizeGB int
	mountPath    string
	pollInterval time.Duration
	pollTimeout  time.Duration
	httpClient   *http.Client
}

// NewProvider creates a Fly.io Host Provider for the configured Fly App.
func NewProvider(cfg Config) *Provider {
	baseURL := strings.TrimRight(cfg.BaseURL, "/")
	if baseURL == "" {
		baseURL = defaultBaseURL
	}
	region := strings.TrimSpace(cfg.Region)
	if region == "" {
		region = defaultRegion
	}
	sizeGB := cfg.VolumeSizeGB
	if sizeGB <= 0 {
		sizeGB = defaultVolumeSizeGB
	}
	mountPath := strings.TrimSpace(cfg.MountPath)
	if mountPath == "" {
		mountPath = defaultMountPath
	}
	pollInterval := cfg.PollInterval
	if pollInterval <= 0 {
		pollInterval = defaultPollInterval
	}
	pollTimeout := cfg.PollTimeout
	if pollTimeout <= 0 {
		pollTimeout = defaultPollTimeout
	}
	client := cfg.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 60 * time.Second}
	}
	return &Provider{
		appName:      cfg.AppName,
		apiToken:     cfg.APIToken,
		baseURL:      baseURL,
		region:       region,
		hostImage:    strings.TrimSpace(cfg.HostImage),
		volumeSizeGB: sizeGB,
		mountPath:    mountPath,
		pollInterval: pollInterval,
		pollTimeout:  pollTimeout,
		httpClient:   client,
	}
}

// Compile-time check that Provider implements hostprovider.HostProvider.
var _ hostprovider.HostProvider = (*Provider)(nil)

type machineResponse struct {
	ID    string `json:"id"`
	State string `json:"state"`
}

type httpStatusError struct {
	statusCode int
	body       string
}

func (e *httpStatusError) Error() string {
	return fmt.Sprintf("HTTP %d: %s", e.statusCode, e.body)
}

func (p *Provider) doJSON(ctx context.Context, method, endpoint string, reqBody io.Reader, out any) error {
	req, err := http.NewRequestWithContext(ctx, method, endpoint, reqBody)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", formatAuthHeader(p.apiToken))
	req.Header.Set("Accept", "application/json")
	if reqBody != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := p.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return &httpStatusError{
			statusCode: resp.StatusCode,
			body:       strings.TrimSpace(string(body)),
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
