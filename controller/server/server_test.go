package server_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/hosted-orca/controller/fly"
	"github.com/hosted-orca/controller/hostprovider"
	"github.com/hosted-orca/controller/server"
	"github.com/hosted-orca/controller/store"
)

type fakeHostProvider struct {
	statusFn         func(ctx context.Context, hostID string) (hostprovider.HostStatus, error)
	wakeFn           func(ctx context.Context, hostID string) error
	stopFn           func(ctx context.Context, hostID string) error
	listSnapshotsFn  func(ctx context.Context, volumeID string) ([]hostprovider.Snapshot, error)
	createSnapshotFn func(ctx context.Context, volumeID string) (hostprovider.Snapshot, error)
	replaceHostFn    func(ctx context.Context, current hostprovider.HostRef, snapshotID string) (hostprovider.ReplacementResult, error)
	confirmDeleteFn  func(ctx context.Context, old hostprovider.HostRef) error
	calls            int
	wakeCalls        int
	stopCalls        int
	listSnapCalls    int
	createSnapCalls  int
	replaceCalls     int
	deleteOldCalls   int
	lastID           string
	lastVolumeID     string
	lastReplaceRef   hostprovider.HostRef
	lastSnapshotID   string
	lastDeletedRef   hostprovider.HostRef
}

func (f *fakeHostProvider) Status(ctx context.Context, hostID string) (hostprovider.HostStatus, error) {
	f.calls++
	f.lastID = hostID
	return f.statusFn(ctx, hostID)
}

func (f *fakeHostProvider) Wake(ctx context.Context, hostID string) error {
	f.wakeCalls++
	f.lastID = hostID
	if f.wakeFn == nil {
		return hostprovider.ErrNotImplemented
	}
	return f.wakeFn(ctx, hostID)
}

func (f *fakeHostProvider) Stop(ctx context.Context, hostID string) error {
	f.stopCalls++
	f.lastID = hostID
	if f.stopFn == nil {
		return hostprovider.ErrNotImplemented
	}
	return f.stopFn(ctx, hostID)
}

func (f *fakeHostProvider) ListSnapshots(ctx context.Context, volumeID string) ([]hostprovider.Snapshot, error) {
	f.listSnapCalls++
	f.lastVolumeID = volumeID
	if f.listSnapshotsFn == nil {
		return nil, hostprovider.ErrNotImplemented
	}
	return f.listSnapshotsFn(ctx, volumeID)
}

func (f *fakeHostProvider) CreateSnapshot(ctx context.Context, volumeID string) (hostprovider.Snapshot, error) {
	f.createSnapCalls++
	f.lastVolumeID = volumeID
	if f.createSnapshotFn == nil {
		return hostprovider.Snapshot{}, hostprovider.ErrNotImplemented
	}
	return f.createSnapshotFn(ctx, volumeID)
}

func (f *fakeHostProvider) ReplaceHost(ctx context.Context, current hostprovider.HostRef, snapshotID string) (hostprovider.ReplacementResult, error) {
	f.replaceCalls++
	f.lastReplaceRef = current
	f.lastSnapshotID = snapshotID
	if f.replaceHostFn == nil {
		return hostprovider.ReplacementResult{}, hostprovider.ErrNotImplemented
	}
	return f.replaceHostFn(ctx, current, snapshotID)
}

func (f *fakeHostProvider) ConfirmDeleteReplaced(ctx context.Context, old hostprovider.HostRef) error {
	f.deleteOldCalls++
	f.lastDeletedRef = old
	if f.confirmDeleteFn == nil {
		return hostprovider.ErrNotImplemented
	}
	return f.confirmDeleteFn(ctx, old)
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
				HostApp:   "orca-demo-host",
				Region:    "sin",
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
				Status  string `json:"status"`
				HostID  string `json:"host_id"`
				HostApp string `json:"host_app"`
				Region  string `json:"region"`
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
			if body.HostApp != "orca-demo-host" {
				t.Fatalf("expected host_app %q, got %q", "orca-demo-host", body.HostApp)
			}
			if body.Region != "sin" {
				t.Fatalf("expected region %q, got %q", "sin", body.Region)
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
		var errBody struct {
			Error string `json:"error"`
		}
		_ = json.NewDecoder(resp.Body).Decode(&errBody)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("payload %q: expected 400 Bad Request, got %d", payload, resp.StatusCode)
		}
		if payload == `{"code":""}` && errBody.Error != "controller pairing code is required" {
			t.Fatalf("expected controller pairing code is required error, got %q", errBody.Error)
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

func TestWakeAndStopRejectUnauthorizedAndInvalidMethods(t *testing.T) {
	t.Parallel()

	provider := &fakeHostProvider{
		wakeFn: func(context.Context, string) error { return nil },
		stopFn: func(context.Context, string) error { return nil },
	}
	srv := httptest.NewServer(server.NewHandler(server.Config{
		HostID:    "host-1",
		Provider:  provider,
		AuthToken: "secret-session-token",
	}))
	defer srv.Close()

	for _, path := range []string{"/wake", "/stop"} {
		for _, auth := range []string{"", "Basic abc", "Bearer ", "Bearer wrong-token"} {
			req, _ := http.NewRequest(http.MethodPost, srv.URL+path, nil)
			if auth != "" {
				req.Header.Set("Authorization", auth)
			}
			resp, err := srv.Client().Do(req)
			if err != nil {
				t.Fatalf("POST %s: %v", path, err)
			}
			_ = resp.Body.Close()
			if resp.StatusCode != http.StatusUnauthorized {
				t.Fatalf("POST %s auth=%q: expected 401, got %d", path, auth, resp.StatusCode)
			}
		}

		getReq, _ := http.NewRequest(http.MethodGet, srv.URL+path, nil)
		getReq.Header.Set("Authorization", "Bearer secret-session-token")
		getResp, err := srv.Client().Do(getReq)
		if err != nil {
			t.Fatalf("GET %s: %v", path, err)
		}
		_ = getResp.Body.Close()
		if getResp.StatusCode != http.StatusMethodNotAllowed {
			t.Fatalf("GET %s: expected 405, got %d", path, getResp.StatusCode)
		}
	}

	if provider.wakeCalls != 0 || provider.stopCalls != 0 {
		t.Fatalf("expected 0 provider calls, got wake=%d stop=%d", provider.wakeCalls, provider.stopCalls)
	}
}

func TestWakeAndStopExecuteSynchronouslyAndMapErrors(t *testing.T) {
	t.Parallel()

	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	if err := st.SeedHostMetadata("mach-stored", "vol-stored"); err != nil {
		t.Fatalf("seed host metadata: %v", err)
	}
	if err := st.SetPairingSecret("pair-code"); err != nil {
		t.Fatalf("set pairing secret: %v", err)
	}
	token, err := st.ExchangePairingSecret("pair-code")
	if err != nil {
		t.Fatalf("exchange pairing secret: %v", err)
	}

	var wakeErr error
	var stopErr error
	provider := &fakeHostProvider{
		wakeFn: func(_ context.Context, hostID string) error {
			return wakeErr
		},
		stopFn: func(_ context.Context, hostID string) error {
			return stopErr
		},
	}

	srv := httptest.NewServer(server.NewHandler(server.Config{
		HostID:   "fallback-host",
		Provider: provider,
		Store:    st,
	}))
	defer srv.Close()

	// Successful POST /wake uses persisted HostID.
	wakeReq, _ := http.NewRequest(http.MethodPost, srv.URL+"/wake", nil)
	wakeReq.Header.Set("Authorization", "Bearer "+token)
	wakeResp, err := srv.Client().Do(wakeReq)
	if err != nil {
		t.Fatalf("POST /wake: %v", err)
	}
	defer wakeResp.Body.Close()
	if wakeResp.StatusCode != http.StatusOK {
		t.Fatalf("POST /wake: expected 200 OK, got %d", wakeResp.StatusCode)
	}
	if provider.wakeCalls != 1 || provider.lastID != "mach-stored" {
		t.Fatalf("expected 1 wake call for mach-stored, got calls=%d id=%q", provider.wakeCalls, provider.lastID)
	}
	var wakeBody struct {
		Status string `json:"status"`
		HostID string `json:"host_id"`
	}
	if err := json.NewDecoder(wakeResp.Body).Decode(&wakeBody); err != nil {
		t.Fatalf("decode /wake response: %v", err)
	}
	if wakeBody.Status != "starting" || wakeBody.HostID != "mach-stored" {
		t.Fatalf("unexpected /wake body: %+v", wakeBody)
	}

	// Successful POST /stop uses persisted HostID.
	stopReq, _ := http.NewRequest(http.MethodPost, srv.URL+"/stop", nil)
	stopReq.Header.Set("Authorization", "Bearer "+token)
	stopResp, err := srv.Client().Do(stopReq)
	if err != nil {
		t.Fatalf("POST /stop: %v", err)
	}
	defer stopResp.Body.Close()
	if stopResp.StatusCode != http.StatusOK {
		t.Fatalf("POST /stop: expected 200 OK, got %d", stopResp.StatusCode)
	}
	if provider.stopCalls != 1 || provider.lastID != "mach-stored" {
		t.Fatalf("expected 1 stop call for mach-stored, got calls=%d id=%q", provider.stopCalls, provider.lastID)
	}
	var stopBody struct {
		Status string `json:"status"`
		HostID string `json:"host_id"`
	}
	if err := json.NewDecoder(stopResp.Body).Decode(&stopBody); err != nil {
		t.Fatalf("decode /stop response: %v", err)
	}
	if stopBody.Status != "stopping" || stopBody.HostID != "mach-stored" {
		t.Fatalf("unexpected /stop body: %+v", stopBody)
	}

	// Provider errors map to 502 Bad Gateway.
	wakeErr = errors.New("fly start failed")
	failWakeReq, _ := http.NewRequest(http.MethodPost, srv.URL+"/wake", nil)
	failWakeReq.Header.Set("Authorization", "Bearer "+token)
	failWakeResp, err := srv.Client().Do(failWakeReq)
	if err != nil {
		t.Fatalf("POST /wake error case: %v", err)
	}
	_ = failWakeResp.Body.Close()
	if failWakeResp.StatusCode != http.StatusBadGateway {
		t.Fatalf("expected 502 Bad Gateway on wake error, got %d", failWakeResp.StatusCode)
	}

	stopErr = errors.New("fly stop failed")
	failStopReq, _ := http.NewRequest(http.MethodPost, srv.URL+"/stop", nil)
	failStopReq.Header.Set("Authorization", "Bearer "+token)
	failStopResp, err := srv.Client().Do(failStopReq)
	if err != nil {
		t.Fatalf("POST /stop error case: %v", err)
	}
	_ = failStopResp.Body.Close()
	if failStopResp.StatusCode != http.StatusBadGateway {
		t.Fatalf("expected 502 Bad Gateway on stop error, got %d", failStopResp.StatusCode)
	}
}

func TestWakeAndStopEndToEndWithFlyProvider(t *testing.T) {
	t.Parallel()

	var startedCalls int
	var stoppedCalls int

	flyAPI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/apps/orca-host-sin/machines/mach-99/start":
			startedCalls++
			if startedCalls > 1 {
				w.WriteHeader(http.StatusConflict)
				_, _ = w.Write([]byte(`{"error":"machine already started"}`))
				return
			}
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodPost && r.URL.Path == "/v1/apps/orca-host-sin/machines/mach-99/stop":
			stoppedCalls++
			if stoppedCalls > 1 {
				w.WriteHeader(http.StatusConflict)
				_, _ = w.Write([]byte(`{"error":"machine already stopped"}`))
				return
			}
			w.WriteHeader(http.StatusOK)
		default:
			http.NotFound(w, r)
		}
	}))
	defer flyAPI.Close()

	provider := fly.NewProvider(fly.Config{
		AppName:    "orca-host-sin",
		APIToken:   "FlyV1 fm2_hosttoken",
		BaseURL:    flyAPI.URL,
		HTTPClient: flyAPI.Client(),
	})

	controllerSrv := httptest.NewServer(server.NewHandler(server.Config{
		HostID:    "mach-99",
		Provider:  provider,
		AuthToken: "controller-token",
	}))
	defer controllerSrv.Close()

	for i := 0; i < 2; i++ {
		wakeReq, _ := http.NewRequest(http.MethodPost, controllerSrv.URL+"/wake", nil)
		wakeReq.Header.Set("Authorization", "Bearer controller-token")
		wakeResp, err := controllerSrv.Client().Do(wakeReq)
		if err != nil {
			t.Fatalf("wake request %d: %v", i, err)
		}
		_ = wakeResp.Body.Close()
		if wakeResp.StatusCode != http.StatusOK {
			t.Fatalf("wake %d: expected 200 OK, got %d", i, wakeResp.StatusCode)
		}
	}

	for i := 0; i < 2; i++ {
		stopReq, _ := http.NewRequest(http.MethodPost, controllerSrv.URL+"/stop", nil)
		stopReq.Header.Set("Authorization", "Bearer controller-token")
		stopResp, err := controllerSrv.Client().Do(stopReq)
		if err != nil {
			t.Fatalf("stop request %d: %v", i, err)
		}
		_ = stopResp.Body.Close()
		if stopResp.StatusCode != http.StatusOK {
			t.Fatalf("stop %d: expected 200 OK, got %d", i, stopResp.StatusCode)
		}
	}

	if startedCalls != 2 || stoppedCalls != 2 {
		t.Fatalf("expected 2 start and 2 stop calls to Fly API, got start=%d stop=%d", startedCalls, stoppedCalls)
	}
}

func TestSnapshotsEndpointsRequireAuthListCreateAndMapErrors(t *testing.T) {
	t.Parallel()

	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	if err := st.SeedHostMetadata("mach-1", "vol-persisted"); err != nil {
		t.Fatalf("seed host metadata: %v", err)
	}
	if err := st.SetPairingSecret("pair-code"); err != nil {
		t.Fatalf("set pairing secret: %v", err)
	}
	token, err := st.ExchangePairingSecret("pair-code")
	if err != nil {
		t.Fatalf("exchange pairing secret: %v", err)
	}

	var listErr error
	var createErr error
	createdAt := time.Date(2026, 12, 3, 5, 0, 0, 0, time.UTC)
	provider := &fakeHostProvider{
		listSnapshotsFn: func(_ context.Context, volumeID string) ([]hostprovider.Snapshot, error) {
			if listErr != nil {
				return nil, listErr
			}
			return []hostprovider.Snapshot{
				{ID: "vs_1", Status: "created", SizeBytes: 1024, CreatedAt: createdAt},
			}, nil
		},
		createSnapshotFn: func(_ context.Context, volumeID string) (hostprovider.Snapshot, error) {
			if createErr != nil {
				return hostprovider.Snapshot{}, createErr
			}
			return hostprovider.Snapshot{ID: "vs_new", Status: "waiting", SizeBytes: 2048, CreatedAt: createdAt}, nil
		},
	}

	srv := httptest.NewServer(server.NewHandler(server.Config{
		Provider: provider,
		Store:    st,
	}))
	defer srv.Close()

	// Unauthorized requests fail with 401.
	for _, method := range []string{http.MethodGet, http.MethodPost} {
		req, _ := http.NewRequest(method, srv.URL+"/snapshots", nil)
		resp, err := srv.Client().Do(req)
		if err != nil {
			t.Fatalf("%s /snapshots unauth: %v", method, err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("%s /snapshots unauth: expected 401, got %d", method, resp.StatusCode)
		}
	}

	// Unsupported HTTP method returns 405.
	delReq, _ := http.NewRequest(http.MethodDelete, srv.URL+"/snapshots", nil)
	delReq.Header.Set("Authorization", "Bearer "+token)
	delResp, err := srv.Client().Do(delReq)
	if err != nil {
		t.Fatalf("DELETE /snapshots: %v", err)
	}
	_ = delResp.Body.Close()
	if delResp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("DELETE /snapshots: expected 405, got %d", delResp.StatusCode)
	}

	// GET /snapshots lists snapshots for persisted volume.
	listReq, _ := http.NewRequest(http.MethodGet, srv.URL+"/snapshots", nil)
	listReq.Header.Set("Authorization", "Bearer "+token)
	listResp, err := srv.Client().Do(listReq)
	if err != nil {
		t.Fatalf("GET /snapshots: %v", err)
	}
	defer listResp.Body.Close()
	if listResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /snapshots: expected 200 OK, got %d", listResp.StatusCode)
	}
	if provider.lastVolumeID != "vol-persisted" {
		t.Fatalf("expected persisted volume ID, got %q", provider.lastVolumeID)
	}
	var listBody struct {
		VolumeID  string                  `json:"volume_id"`
		Snapshots []hostprovider.Snapshot `json:"snapshots"`
	}
	if err := json.NewDecoder(listResp.Body).Decode(&listBody); err != nil {
		t.Fatalf("decode GET /snapshots: %v", err)
	}
	if listBody.VolumeID != "vol-persisted" || len(listBody.Snapshots) != 1 || listBody.Snapshots[0].ID != "vs_1" {
		t.Fatalf("unexpected GET /snapshots body: %+v", listBody)
	}

	// POST /snapshots triggers on-demand snapshot.
	createReq, _ := http.NewRequest(http.MethodPost, srv.URL+"/snapshots", nil)
	createReq.Header.Set("Authorization", "Bearer "+token)
	createResp, err := srv.Client().Do(createReq)
	if err != nil {
		t.Fatalf("POST /snapshots: %v", err)
	}
	defer createResp.Body.Close()
	if createResp.StatusCode != http.StatusOK {
		t.Fatalf("POST /snapshots: expected 200 OK, got %d", createResp.StatusCode)
	}
	var createBody struct {
		Snapshot hostprovider.Snapshot `json:"snapshot"`
	}
	if err := json.NewDecoder(createResp.Body).Decode(&createBody); err != nil {
		t.Fatalf("decode POST /snapshots: %v", err)
	}
	if createBody.Snapshot.ID != "vs_new" || createBody.Snapshot.Status != "waiting" {
		t.Fatalf("unexpected POST /snapshots body: %+v", createBody)
	}

	// Provider errors map to 502 Bad Gateway.
	listErr = errors.New("fly error")
	failListReq, _ := http.NewRequest(http.MethodGet, srv.URL+"/snapshots", nil)
	failListReq.Header.Set("Authorization", "Bearer "+token)
	failListResp, err := srv.Client().Do(failListReq)
	if err != nil {
		t.Fatalf("GET /snapshots error: %v", err)
	}
	_ = failListResp.Body.Close()
	if failListResp.StatusCode != http.StatusBadGateway {
		t.Fatalf("expected 502 on list error, got %d", failListResp.StatusCode)
	}

	createErr = errors.New("fly error")
	failCreateReq, _ := http.NewRequest(http.MethodPost, srv.URL+"/snapshots", nil)
	failCreateReq.Header.Set("Authorization", "Bearer "+token)
	failCreateResp, err := srv.Client().Do(failCreateReq)
	if err != nil {
		t.Fatalf("POST /snapshots error: %v", err)
	}
	_ = failCreateResp.Body.Close()
	if failCreateResp.StatusCode != http.StatusBadGateway {
		t.Fatalf("expected 502 on create error, got %d", failCreateResp.StatusCode)
	}
}

func TestHostReplacementTwoStepFlowKeepsOldResourcesUntilConfirmed(t *testing.T) {
	t.Parallel()

	dataDir := t.TempDir()
	st, err := store.Open(dataDir)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	if err := st.SeedHostMetadata("mach-old", "vol-old"); err != nil {
		t.Fatalf("seed host metadata: %v", err)
	}
	if err := st.SetPairingSecret("pair-code"); err != nil {
		t.Fatalf("set pairing secret: %v", err)
	}
	token, err := st.ExchangePairingSecret("pair-code")
	if err != nil {
		t.Fatalf("exchange pairing secret: %v", err)
	}

	replaceErr := errors.New("volume restore failed")
	var deleteErr error
	provider := &fakeHostProvider{
		statusFn: func(_ context.Context, hostID string) (hostprovider.HostStatus, error) {
			return hostprovider.HostStatus{State: hostprovider.HostStateStarted, HostID: hostID}, nil
		},
		replaceHostFn: func(_ context.Context, current hostprovider.HostRef, snapshotID string) (hostprovider.ReplacementResult, error) {
			if replaceErr != nil {
				return hostprovider.ReplacementResult{}, replaceErr
			}
			return hostprovider.ReplacementResult{
				NewHostID:   "mach-new",
				NewVolumeID: "vol-new",
				OldHostID:   current.HostID,
				OldVolumeID: current.VolumeID,
			}, nil
		},
		confirmDeleteFn: func(_ context.Context, old hostprovider.HostRef) error {
			return deleteErr
		},
	}

	srv := httptest.NewServer(server.NewHandler(server.Config{
		Provider: provider,
		Store:    st,
	}))
	defer srv.Close()

	// Auth and method checks.
	unauthReplace, _ := srv.Client().Post(srv.URL+"/replace", "application/json", bytes.NewBufferString(`{"snapshot_id":"vs_1"}`))
	_ = unauthReplace.Body.Close()
	if unauthReplace.StatusCode != http.StatusUnauthorized {
		t.Fatalf("POST /replace unauth: expected 401, got %d", unauthReplace.StatusCode)
	}
	unauthDelReq, _ := http.NewRequest(http.MethodDelete, srv.URL+"/replace/old", nil)
	unauthDelResp, _ := srv.Client().Do(unauthDelReq)
	_ = unauthDelResp.Body.Close()
	if unauthDelResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("DELETE /replace/old unauth: expected 401, got %d", unauthDelResp.StatusCode)
	}

	getReplaceReq, _ := http.NewRequest(http.MethodGet, srv.URL+"/replace", nil)
	getReplaceReq.Header.Set("Authorization", "Bearer "+token)
	getReplaceResp, _ := srv.Client().Do(getReplaceReq)
	_ = getReplaceResp.Body.Close()
	if getReplaceResp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("GET /replace: expected 405, got %d", getReplaceResp.StatusCode)
	}

	// Empty snapshot_id returns 400.
	badReplaceReq, _ := http.NewRequest(http.MethodPost, srv.URL+"/replace", bytes.NewBufferString(`{"snapshot_id":" "}`))
	badReplaceReq.Header.Set("Authorization", "Bearer "+token)
	badReplaceResp, _ := srv.Client().Do(badReplaceReq)
	_ = badReplaceResp.Body.Close()
	if badReplaceResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("empty snapshot_id: expected 400, got %d", badReplaceResp.StatusCode)
	}

	// Failed replacement keeps old metadata and does not delete old resources.
	failReq, _ := http.NewRequest(http.MethodPost, srv.URL+"/replace", bytes.NewBufferString(`{"snapshot_id":"vs_1"}`))
	failReq.Header.Set("Authorization", "Bearer "+token)
	failResp, _ := srv.Client().Do(failReq)
	_ = failResp.Body.Close()
	if failResp.StatusCode != http.StatusBadGateway {
		t.Fatalf("failed replace: expected 502, got %d", failResp.StatusCode)
	}
	if hostID, volID := st.HostMetadata(); hostID != "mach-old" || volID != "vol-old" {
		t.Fatalf("expected old metadata kept on failure, got (%q, %q)", hostID, volID)
	}
	if provider.deleteOldCalls != 0 {
		t.Fatalf("expected 0 delete calls on failed replace, got %d", provider.deleteOldCalls)
	}

	// Successful replacement updates active host/volume and keeps old resources pending.
	replaceErr = nil
	okReq, _ := http.NewRequest(http.MethodPost, srv.URL+"/replace", bytes.NewBufferString(`{"snapshot_id":"vs_1"}`))
	okReq.Header.Set("Authorization", "Bearer "+token)
	okResp, err := srv.Client().Do(okReq)
	if err != nil {
		t.Fatalf("POST /replace: %v", err)
	}
	defer okResp.Body.Close()
	if okResp.StatusCode != http.StatusOK {
		t.Fatalf("POST /replace: expected 200 OK, got %d", okResp.StatusCode)
	}
	if provider.lastReplaceRef.HostID != "mach-old" || provider.lastReplaceRef.VolumeID != "vol-old" || provider.lastSnapshotID != "vs_1" {
		t.Fatalf("unexpected ReplaceHost args: ref=%+v snap=%q", provider.lastReplaceRef, provider.lastSnapshotID)
	}
	if provider.deleteOldCalls != 0 {
		t.Fatalf("expected 0 delete calls before explicit confirmation, got %d", provider.deleteOldCalls)
	}

	var replaceBody struct {
		HostID             string `json:"host_id"`
		VolumeID           string `json:"volume_id"`
		PendingReplacement *struct {
			HostID   string `json:"host_id"`
			VolumeID string `json:"volume_id"`
		} `json:"pending_replacement"`
	}
	if err := json.NewDecoder(okResp.Body).Decode(&replaceBody); err != nil {
		t.Fatalf("decode /replace response: %v", err)
	}
	if replaceBody.HostID != "mach-new" || replaceBody.VolumeID != "vol-new" ||
		replaceBody.PendingReplacement == nil ||
		replaceBody.PendingReplacement.HostID != "mach-old" ||
		replaceBody.PendingReplacement.VolumeID != "vol-old" {
		t.Fatalf("unexpected /replace body: %+v", replaceBody)
	}

	// Second POST /replace while old resources are pending returns 409 Conflict.
	secondReq, _ := http.NewRequest(http.MethodPost, srv.URL+"/replace", bytes.NewBufferString(`{"snapshot_id":"vs_2"}`))
	secondReq.Header.Set("Authorization", "Bearer "+token)
	secondResp, _ := srv.Client().Do(secondReq)
	_ = secondResp.Body.Close()
	if secondResp.StatusCode != http.StatusConflict {
		t.Fatalf("expected 409 Conflict when pending cleanup exists, got %d", secondResp.StatusCode)
	}

	// Simulate restart; GET /status exposes new host and pending cleanup state.
	restartedStore, err := store.Open(dataDir)
	if err != nil {
		t.Fatalf("reopen store: %v", err)
	}
	restartedSrv := httptest.NewServer(server.NewHandler(server.Config{
		Provider: provider,
		Store:    restartedStore,
	}))
	defer restartedSrv.Close()

	statusReq, _ := http.NewRequest(http.MethodGet, restartedSrv.URL+"/status", nil)
	statusReq.Header.Set("Authorization", "Bearer "+token)
	statusResp, err := restartedSrv.Client().Do(statusReq)
	if err != nil {
		t.Fatalf("GET /status after replace: %v", err)
	}
	defer statusResp.Body.Close()
	var statusBody struct {
		Status             string `json:"status"`
		HostID             string `json:"host_id"`
		VolumeID           string `json:"volume_id"`
		PendingReplacement *struct {
			HostID   string `json:"host_id"`
			VolumeID string `json:"volume_id"`
		} `json:"pending_replacement"`
	}
	if err := json.NewDecoder(statusResp.Body).Decode(&statusBody); err != nil {
		t.Fatalf("decode GET /status: %v", err)
	}
	if statusBody.HostID != "mach-new" || statusBody.VolumeID != "vol-new" ||
		statusBody.PendingReplacement == nil ||
		statusBody.PendingReplacement.HostID != "mach-old" ||
		statusBody.PendingReplacement.VolumeID != "vol-old" {
		t.Fatalf("unexpected GET /status body after replace: %+v", statusBody)
	}

	// Failed DELETE /replace/old preserves pending state.
	deleteErr = errors.New("fly delete failed")
	failDelReq, _ := http.NewRequest(http.MethodDelete, restartedSrv.URL+"/replace/old", nil)
	failDelReq.Header.Set("Authorization", "Bearer "+token)
	failDelResp, _ := restartedSrv.Client().Do(failDelReq)
	_ = failDelResp.Body.Close()
	if failDelResp.StatusCode != http.StatusBadGateway {
		t.Fatalf("expected 502 on delete error, got %d", failDelResp.StatusCode)
	}
	if _, _, hasPending := restartedStore.PendingReplacement(); !hasPending {
		t.Fatal("expected pending replacement kept when delete fails")
	}

	// Confirmed DELETE /replace/old deletes old resources and clears pending state.
	deleteErr = nil
	delReq, _ := http.NewRequest(http.MethodDelete, restartedSrv.URL+"/replace/old", nil)
	delReq.Header.Set("Authorization", "Bearer "+token)
	delResp, err := restartedSrv.Client().Do(delReq)
	if err != nil {
		t.Fatalf("DELETE /replace/old: %v", err)
	}
	_ = delResp.Body.Close()
	if delResp.StatusCode != http.StatusOK {
		t.Fatalf("DELETE /replace/old: expected 200 OK, got %d", delResp.StatusCode)
	}
	if provider.deleteOldCalls != 2 || provider.lastDeletedRef.HostID != "mach-old" || provider.lastDeletedRef.VolumeID != "vol-old" {
		t.Fatalf("unexpected ConfirmDeleteReplaced call: calls=%d ref=%+v", provider.deleteOldCalls, provider.lastDeletedRef)
	}
	if _, _, hasPending := restartedStore.PendingReplacement(); hasPending {
		t.Fatal("expected pending replacement cleared after confirmation")
	}

	// Subsequent DELETE /replace/old returns 404 Not Found.
	againReq, _ := http.NewRequest(http.MethodDelete, restartedSrv.URL+"/replace/old", nil)
	againReq.Header.Set("Authorization", "Bearer "+token)
	againResp, _ := restartedSrv.Client().Do(againReq)
	_ = againResp.Body.Close()
	if againResp.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 when nothing is pending, got %d", againResp.StatusCode)
	}
}

func TestHostReplacementEndToEndWithFlyProvider(t *testing.T) {
	t.Parallel()

	var deletedOldMachine bool
	var deletedOldVolume bool

	flyAPI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/apps/orca-host-sin/volumes/vol-1/snapshots":
			_, _ = w.Write([]byte(`[{"id":"vs_ready","status":"created","size":512}]`))
		case r.Method == http.MethodPost && r.URL.Path == "/v1/apps/orca-host-sin/volumes/vol-1/snapshots":
			_, _ = w.Write([]byte(`{"id":"vs_created_now","status":"waiting","size":512}`))
		case r.Method == http.MethodGet && r.URL.Path == "/v1/apps/orca-host-sin/machines/mach-1":
			_, _ = w.Write([]byte(`{"id":"mach-1","region":"sin","state":"stopped","config":{"image":"orca:v1","guest":{"cpu_kind":"shared","cpus":2,"memory_mb":4096},"mounts":[{"volume":"vol-1","path":"/data"}]}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/v1/apps/orca-host-sin/volumes/vol-1":
			_, _ = w.Write([]byte(`{"id":"vol-1","name":"orca_data","region":"sin","size_gb":40,"encrypted":true,"state":"created"}`))
		case r.Method == http.MethodPost && r.URL.Path == "/v1/apps/orca-host-sin/volumes":
			_, _ = w.Write([]byte(`{"id":"vol-2","state":"created","region":"sin","size_gb":40}`))
		case r.Method == http.MethodPost && r.URL.Path == "/v1/apps/orca-host-sin/machines":
			_, _ = w.Write([]byte(`{"id":"mach-2","state":"started","region":"sin"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/v1/apps/orca-host-sin/machines/mach-2":
			_, _ = w.Write([]byte(`{"id":"mach-2","state":"started"}`))
		case r.Method == http.MethodDelete && r.URL.Path == "/v1/apps/orca-host-sin/machines/mach-1":
			deletedOldMachine = true
			_, _ = w.Write([]byte(`{"ok":true}`))
		case r.Method == http.MethodDelete && r.URL.Path == "/v1/apps/orca-host-sin/volumes/vol-1":
			deletedOldVolume = true
			_, _ = w.Write([]byte(`{"ok":true}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer flyAPI.Close()

	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	if err := st.SeedHostMetadata("mach-1", "vol-1"); err != nil {
		t.Fatalf("seed host metadata: %v", err)
	}
	if err := st.SetPairingSecret("pair-code"); err != nil {
		t.Fatalf("set pairing secret: %v", err)
	}
	token, err := st.ExchangePairingSecret("pair-code")
	if err != nil {
		t.Fatalf("exchange pairing secret: %v", err)
	}

	provider := fly.NewProvider(fly.Config{
		AppName:      "orca-host-sin",
		APIToken:     "FlyV1 fm2_hosttoken",
		BaseURL:      flyAPI.URL,
		HTTPClient:   flyAPI.Client(),
		PollInterval: time.Millisecond,
		PollTimeout:  time.Second,
	})

	ctrl := httptest.NewServer(server.NewHandler(server.Config{
		Provider: provider,
		Store:    st,
	}))
	defer ctrl.Close()

	// Replace host using snapshot vs_ready.
	repReq, _ := http.NewRequest(http.MethodPost, ctrl.URL+"/replace", bytes.NewBufferString(`{"snapshot_id":"vs_ready"}`))
	repReq.Header.Set("Authorization", "Bearer "+token)
	repResp, err := ctrl.Client().Do(repReq)
	if err != nil {
		t.Fatalf("POST /replace: %v", err)
	}
	_ = repResp.Body.Close()
	if repResp.StatusCode != http.StatusOK {
		t.Fatalf("POST /replace: expected 200 OK, got %d", repResp.StatusCode)
	}
	if deletedOldMachine || deletedOldVolume {
		t.Fatal("old resources must not be deleted before confirmation")
	}

	// Confirm deletion of old host resources.
	delReq, _ := http.NewRequest(http.MethodDelete, ctrl.URL+"/replace/old", nil)
	delReq.Header.Set("Authorization", "Bearer "+token)
	delResp, err := ctrl.Client().Do(delReq)
	if err != nil {
		t.Fatalf("DELETE /replace/old: %v", err)
	}
	_ = delResp.Body.Close()
	if delResp.StatusCode != http.StatusOK {
		t.Fatalf("DELETE /replace/old: expected 200 OK, got %d", delResp.StatusCode)
	}
	if !deletedOldMachine || !deletedOldVolume {
		t.Fatalf("expected old machine and volume deleted, got machine=%v volume=%v", deletedOldMachine, deletedOldVolume)
	}
}
