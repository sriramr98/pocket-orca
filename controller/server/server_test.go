package server_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/hosted-orca/controller/fly"
	"github.com/hosted-orca/controller/hostprovider"
	"github.com/hosted-orca/controller/server"
	"github.com/hosted-orca/controller/store"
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

func TestPairExchangesOneTimeSecretRevokesOldSessionAndPersistsAcrossRestart(t *testing.T) {
	t.Parallel()

	dataDir := t.TempDir()
	st, err := store.Open(dataDir)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	if err := st.SeedHostMetadata("mach-77", "vol-77"); err != nil {
		t.Fatalf("seed host metadata: %v", err)
	}
	if err := st.SetPairingSecret("pair-code-1"); err != nil {
		t.Fatalf("set first pairing secret: %v", err)
	}

	provider := &fakeHostProvider{
		statusFn: func(_ context.Context, hostID string) (hostprovider.HostStatus, error) {
			return hostprovider.HostStatus{
				State:  hostprovider.HostStateStarted,
				HostID: hostID,
			}, nil
		},
	}

	srv := httptest.NewServer(server.NewHandler(server.Config{
		Provider: provider,
		Store:    st,
	}))
	defer srv.Close()

	// Unauthenticated status fails before pairing.
	unauthResp, err := srv.Client().Get(srv.URL + "/status")
	if err != nil {
		t.Fatalf("get status before pairing: %v", err)
	}
	_ = unauthResp.Body.Close()
	if unauthResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 before pairing, got %d", unauthResp.StatusCode)
	}

	// Pair with the first one-time code.
	pairResp, err := srv.Client().Post(srv.URL+"/pair", "application/json", bytes.NewBufferString(`{"code":"pair-code-1"}`))
	if err != nil {
		t.Fatalf("post /pair: %v", err)
	}
	defer pairResp.Body.Close()
	if pairResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 OK on /pair, got %d", pairResp.StatusCode)
	}

	var firstPair struct {
		Token    string `json:"token"`
		HostID   string `json:"host_id"`
		VolumeID string `json:"volume_id"`
	}
	if err := json.NewDecoder(pairResp.Body).Decode(&firstPair); err != nil {
		t.Fatalf("decode pair response: %v", err)
	}
	if firstPair.Token == "" {
		t.Fatal("expected non-empty token from /pair")
	}
	if firstPair.HostID != "mach-77" || firstPair.VolumeID != "vol-77" {
		t.Fatalf("unexpected host metadata in pair response: %+v", firstPair)
	}

	// Reusing the same pairing code fails with 401 Unauthorized.
	reuseResp, err := srv.Client().Post(srv.URL+"/pair", "application/json", bytes.NewBufferString(`{"code":"pair-code-1"}`))
	if err != nil {
		t.Fatalf("reuse /pair: %v", err)
	}
	_ = reuseResp.Body.Close()
	if reuseResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 on reused pairing code, got %d", reuseResp.StatusCode)
	}

	// Issued bearer token authorizes GET /status using persisted HostID.
	statusReq, _ := http.NewRequest(http.MethodGet, srv.URL+"/status", nil)
	statusReq.Header.Set("Authorization", "Bearer "+firstPair.Token)
	statusResp, err := srv.Client().Do(statusReq)
	if err != nil {
		t.Fatalf("get status with paired token: %v", err)
	}
	defer statusResp.Body.Close()
	if statusResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 OK with paired token, got %d", statusResp.StatusCode)
	}
	if provider.lastID != "mach-77" {
		t.Fatalf("expected persisted host ID mach-77, got %q", provider.lastID)
	}

	// Re-pairing revokes the prior active session token.
	if err := st.SetPairingSecret("pair-code-2"); err != nil {
		t.Fatalf("set second pairing secret: %v", err)
	}
	pairResp2, err := srv.Client().Post(srv.URL+"/pair", "application/json", bytes.NewBufferString(`{"code":"pair-code-2"}`))
	if err != nil {
		t.Fatalf("post second /pair: %v", err)
	}
	defer pairResp2.Body.Close()
	if pairResp2.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 OK on second /pair, got %d", pairResp2.StatusCode)
	}
	var secondPair struct {
		Token string `json:"token"`
	}
	if err := json.NewDecoder(pairResp2.Body).Decode(&secondPair); err != nil {
		t.Fatalf("decode second pair response: %v", err)
	}

	oldReq, _ := http.NewRequest(http.MethodGet, srv.URL+"/status", nil)
	oldReq.Header.Set("Authorization", "Bearer "+firstPair.Token)
	oldResp, err := srv.Client().Do(oldReq)
	if err != nil {
		t.Fatalf("get status with revoked token: %v", err)
	}
	_ = oldResp.Body.Close()
	if oldResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 for revoked prior token, got %d", oldResp.StatusCode)
	}

	// Simulate controller restart with a new Store and Handler on the same data directory.
	restartedStore, err := store.Open(dataDir)
	if err != nil {
		t.Fatalf("reopen store: %v", err)
	}
	restartedSrv := httptest.NewServer(server.NewHandler(server.Config{
		Provider: provider,
		Store:    restartedStore,
	}))
	defer restartedSrv.Close()

	newReq, _ := http.NewRequest(http.MethodGet, restartedSrv.URL+"/status", nil)
	newReq.Header.Set("Authorization", "Bearer "+secondPair.Token)
	newResp, err := restartedSrv.Client().Do(newReq)
	if err != nil {
		t.Fatalf("get status after restart: %v", err)
	}
	_ = newResp.Body.Close()
	if newResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 OK after restart with active token, got %d", newResp.StatusCode)
	}
}

func TestPairRejectsInvalidMethodsAndMalformedPayloads(t *testing.T) {
	t.Parallel()

	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	if err := st.SetPairingSecret("valid-code"); err != nil {
		t.Fatalf("set pairing secret: %v", err)
	}

	srv := httptest.NewServer(server.NewHandler(server.Config{
		Store: st,
	}))
	defer srv.Close()

	getResp, err := srv.Client().Get(srv.URL + "/pair")
	if err != nil {
		t.Fatalf("GET /pair: %v", err)
	}
	_ = getResp.Body.Close()
	if getResp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("expected 405 Method Not Allowed, got %d", getResp.StatusCode)
	}

	badPayloads := []string{``, `{not-json`, `{"code":""}`, `{"code":"   "}`}
	for _, payload := range badPayloads {
		resp, err := srv.Client().Post(srv.URL+"/pair", "application/json", bytes.NewBufferString(payload))
		if err != nil {
			t.Fatalf("POST /pair %q: %v", payload, err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("payload %q: expected 400 Bad Request, got %d", payload, resp.StatusCode)
		}
	}

	wrongResp, err := srv.Client().Post(srv.URL+"/pair", "application/json", bytes.NewBufferString(`{"code":"wrong"}`))
	if err != nil {
		t.Fatalf("POST /pair wrong code: %v", err)
	}
	_ = wrongResp.Body.Close()
	if wrongResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 Unauthorized for wrong code, got %d", wrongResp.StatusCode)
	}
}

