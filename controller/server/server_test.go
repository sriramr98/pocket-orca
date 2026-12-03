package server_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/hosted-orca/controller/fly"
	"github.com/hosted-orca/controller/hostprovider"
	"github.com/hosted-orca/controller/server"
)

type fakeHostProvider struct {
	statusFn func(ctx context.Context, hostID string) (hostprovider.HostStatus, error)
	calls    int
	lastID   string
}

func (f *fakeHostProvider) Status(ctx context.Context, hostID string) (hostprovider.HostStatus, error) {
	f.calls++
	f.lastID = hostID
	return f.statusFn(ctx, hostID)
}

func (f *fakeHostProvider) Wake(context.Context, string) error {
	return hostprovider.ErrNotImplemented
}

func (f *fakeHostProvider) Stop(context.Context, string) error {
	return hostprovider.ErrNotImplemented
}

func (f *fakeHostProvider) ListSnapshots(context.Context, string) ([]hostprovider.Snapshot, error) {
	return nil, hostprovider.ErrNotImplemented
}

func (f *fakeHostProvider) CreateSnapshot(context.Context, string) (hostprovider.Snapshot, error) {
	return hostprovider.Snapshot{}, hostprovider.ErrNotImplemented
}

func (f *fakeHostProvider) ReplaceHost(context.Context, hostprovider.HostRef, string) (hostprovider.ReplacementResult, error) {
	return hostprovider.ReplacementResult{}, hostprovider.ErrNotImplemented
}

func (f *fakeHostProvider) ConfirmDeleteReplaced(context.Context, hostprovider.HostRef) error {
	return hostprovider.ErrNotImplemented
}

func TestStatusRejectsMissingOrInvalidBearerToken(t *testing.T) {
	t.Parallel()

	provider := &fakeHostProvider{
		statusFn: func(context.Context, string) (hostprovider.HostStatus, error) {
			return hostprovider.HostStatus{State: hostprovider.HostStateStarted}, nil
		},
	}

	handler := server.NewHandler(server.Config{
		HostID:    "host-1",
		Provider:  provider,
		AuthToken: "secret-session-token",
	})
	ts := httptest.NewServer(handler)
	defer ts.Close()

	headers := []string{"", "Basic abc", "Bearer ", "Bearer wrong-token"}
	for _, auth := range headers {
		req, err := http.NewRequest(http.MethodGet, ts.URL+"/status", nil)
		if err != nil {
			t.Fatalf("build request: %v", err)
		}
		if auth != "" {
			req.Header.Set("Authorization", auth)
		}
		resp, err := ts.Client().Do(req)
		if err != nil {
			t.Fatalf("send request: %v", err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("auth=%q: expected 401 Unauthorized, got %d", auth, resp.StatusCode)
		}
	}

	if provider.calls != 0 {
		t.Fatalf("expected 0 provider calls on unauthorized requests, got %d", provider.calls)
	}
}

func TestStatusReturnsHostStateForAuthenticatedRequest(t *testing.T) {
	t.Parallel()

	states := []hostprovider.HostState{
		hostprovider.HostStateStopped,
		hostprovider.HostStateStarting,
		hostprovider.HostStateStarted,
		hostprovider.HostStateStopping,
		hostprovider.HostStateMissing,
	}

	for _, state := range states {
		t.Run(string(state), func(t *testing.T) {
			t.Parallel()

			provider := &fakeHostProvider{
				statusFn: func(_ context.Context, hostID string) (hostprovider.HostStatus, error) {
					return hostprovider.HostStatus{
						State:  state,
						HostID: hostID,
					}, nil
				},
			}

			handler := server.NewHandler(server.Config{
				HostID:    "host-1",
				Provider:  provider,
				AuthToken: "secret-session-token",
			})
			ts := httptest.NewServer(handler)
			defer ts.Close()

			req, err := http.NewRequest(http.MethodGet, ts.URL+"/status", nil)
			if err != nil {
				t.Fatalf("build request: %v", err)
			}
			req.Header.Set("Authorization", "Bearer secret-session-token")

			resp, err := ts.Client().Do(req)
			if err != nil {
				t.Fatalf("send request: %v", err)
			}
			defer resp.Body.Close()

			if resp.StatusCode != http.StatusOK {
				t.Fatalf("expected 200 OK, got %d", resp.StatusCode)
			}
			if provider.lastID != "host-1" {
				t.Fatalf("expected provider called with host ID %q, got %q", "host-1", provider.lastID)
			}

			var body struct {
				Status string `json:"status"`
				HostID string `json:"host_id"`
			}
			if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
				t.Fatalf("decode response: %v", err)
			}
			if body.Status != string(state) {
				t.Fatalf("expected status %q, got %q", state, body.Status)
			}
			if body.HostID != "host-1" {
				t.Fatalf("expected host_id %q, got %q", "host-1", body.HostID)
			}
		})
	}
}

func TestStatusReturnsBadGatewayOnProviderErrorAndMethodNotAllowedForPost(t *testing.T) {
	t.Parallel()

	provider := &fakeHostProvider{
		statusFn: func(context.Context, string) (hostprovider.HostStatus, error) {
			return hostprovider.HostStatus{}, errors.New("fly api unavailable")
		},
	}

	handler := server.NewHandler(server.Config{
		HostID:    "host-1",
		Provider:  provider,
		AuthToken: "secret-session-token",
	})
	ts := httptest.NewServer(handler)
	defer ts.Close()

	getReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/status", nil)
	getReq.Header.Set("Authorization", "Bearer secret-session-token")
	getResp, err := ts.Client().Do(getReq)
	if err != nil {
		t.Fatalf("send GET request: %v", err)
	}
	_ = getResp.Body.Close()
	if getResp.StatusCode != http.StatusBadGateway {
		t.Fatalf("expected 502 Bad Gateway, got %d", getResp.StatusCode)
	}

	postReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/status", nil)
	postReq.Header.Set("Authorization", "Bearer secret-session-token")
	postResp, err := ts.Client().Do(postReq)
	if err != nil {
		t.Fatalf("send POST request: %v", err)
	}
	_ = postResp.Body.Close()
	if postResp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("expected 405 Method Not Allowed, got %d", postResp.StatusCode)
	}
}

func TestStatusEndToEndWithFlyProvider(t *testing.T) {
	t.Parallel()

	flyAPI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/apps/orca-host-sin/machines/mach-99" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"mach-99","state":"stopped"}`))
	}))
	defer flyAPI.Close()

	provider := fly.NewProvider(fly.Config{
		AppName:    "orca-host-sin",
		APIToken:   "FlyV1 fm2_hosttoken",
		BaseURL:    flyAPI.URL,
		HTTPClient: flyAPI.Client(),
	})

	handler := server.NewHandler(server.Config{
		HostID:    "mach-99",
		Provider:  provider,
		AuthToken: "controller-token",
	})
	controllerSrv := httptest.NewServer(handler)
	defer controllerSrv.Close()

	req, err := http.NewRequest(http.MethodGet, controllerSrv.URL+"/status", nil)
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	req.Header.Set("Authorization", "Bearer controller-token")

	resp, err := controllerSrv.Client().Do(req)
	if err != nil {
		t.Fatalf("send request: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d", resp.StatusCode)
	}
	var body struct {
		Status string `json:"status"`
		HostID string `json:"host_id"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if body.Status != "stopped" || body.HostID != "mach-99" {
		t.Fatalf("unexpected response body: %+v", body)
	}
}

