// Package hosthelper calls the private Orca Host helper over Fly 6PN.
package hosthelper

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// RelayStatus reports whether Orca Relay is signed in on the Orca Host.
type RelayStatus struct {
	SignedIn bool `json:"signed_in"`
}

// MobilePairingOffer holds a short-lived Orca Pairing URL for Orca Mobile.
type MobilePairingOffer struct {
	PairingURL string `json:"pairing_url"`
}

// Client calls the private Orca Host helper for one Orca Host Fly App.
type Client struct {
	hostApp    string
	token      string
	baseURL    string
	httpClient *http.Client
}

// NewClient creates a private Orca Host helper client.
func NewClient(hostApp, token, baseURL string) *Client {
	return &Client{
		hostApp: strings.TrimSpace(hostApp),
		token:   strings.TrimSpace(token),
		baseURL: strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		httpClient: &http.Client{
			Timeout: 20 * time.Second,
		},
	}
}

// RelayStatus queries GET /relay/status on the Orca Host helper.
func (c *Client) RelayStatus(ctx context.Context, hostID string) (RelayStatus, error) {
	var out RelayStatus
	if err := c.doJSON(ctx, http.MethodGet, c.endpoint(hostID, "/relay/status"), &out); err != nil {
		return RelayStatus{}, err
	}
	return out, nil
}

// CreateMobilePairing calls POST /pair/mobile on the Orca Host helper.
func (c *Client) CreateMobilePairing(ctx context.Context, hostID string) (MobilePairingOffer, error) {
	var out MobilePairingOffer
	if err := c.doJSON(ctx, http.MethodPost, c.endpoint(hostID, "/pair/mobile"), &out); err != nil {
		return MobilePairingOffer{}, err
	}
	return out, nil
}

func (c *Client) endpoint(hostID, path string) string {
	if c.baseURL != "" {
		return c.baseURL + path
	}
	return fmt.Sprintf("http://%s.vm.%s.internal:7070%s", strings.TrimSpace(hostID), c.hostApp, path)
}

func (c *Client) doJSON(ctx context.Context, method, url string, out any) error {
	req, err := http.NewRequestWithContext(ctx, method, url, nil)
	if err != nil {
		return err
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	req.Header.Set("Accept", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return fmt.Errorf("host helper %s %s: HTTP %d", method, url, resp.StatusCode)
	}
	return json.NewDecoder(resp.Body).Decode(out)
}
