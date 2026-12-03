package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestNewControllerServerWiresPersistentStoreAndPairing(t *testing.T) {
	t.Parallel()

	dataDir := t.TempDir()

	flyAPI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/apps/orca-host-sin/machines/mach-1" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"mach-1","state":"stopped"}`))
	}))
	defer flyAPI.Close()

	env := map[string]string{
		"CONTROLLER_DATA_DIR":       dataDir,
		"ORCA_HOST_ID":              "mach-1",
		"ORCA_VOLUME_ID":            "vol-1",
		"CONTROLLER_PAIRING_SECRET": "boot-secret",
		"FLY_HOST_APP":              "orca-host-sin",
		"FLY_API_TOKEN":             "fly-token",
		"FLY_API_BASE_URL":          flyAPI.URL,
	}
	getenv := func(key string) string { return env[key] }

	handler, err := newControllerHandler(getenv)
	if err != nil {
		t.Fatalf("build controller handler: %v", err)
	}
	srv := httptest.NewServer(handler)
	defer srv.Close()

	pairResp, err := srv.Client().Post(srv.URL+"/pair", "application/json", bytes.NewBufferString(`{"code":"boot-secret"}`))
	if err != nil {
		t.Fatalf("post /pair: %v", err)
	}
	defer pairResp.Body.Close()
	if pairResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 OK on /pair, got %d", pairResp.StatusCode)
	}

	var pairBody struct {
		Token string `json:"token"`
	}
	if err := json.NewDecoder(pairResp.Body).Decode(&pairBody); err != nil {
		t.Fatalf("decode pair response: %v", err)
	}

	// Simulate restart with the same environment; pairing secret must stay consumed and token must work.
	restartedHandler, err := newControllerHandler(getenv)
	if err != nil {
		t.Fatalf("rebuild controller handler: %v", err)
	}
	restartedSrv := httptest.NewServer(restartedHandler)
	defer restartedSrv.Close()

	statusReq, _ := http.NewRequest(http.MethodGet, restartedSrv.URL+"/status", nil)
	statusReq.Header.Set("Authorization", "Bearer "+pairBody.Token)
	statusResp, err := restartedSrv.Client().Do(statusReq)
	if err != nil {
		t.Fatalf("get /status: %v", err)
	}
	_ = statusResp.Body.Close()
	if statusResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 OK on /status after restart, got %d", statusResp.StatusCode)
	}

	reuseResp, err := restartedSrv.Client().Post(restartedSrv.URL+"/pair", "application/json", bytes.NewBufferString(`{"code":"boot-secret"}`))
	if err != nil {
		t.Fatalf("reuse /pair after restart: %v", err)
	}
	_ = reuseResp.Body.Close()
	if reuseResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 on reused secret after restart, got %d", reuseResp.StatusCode)
	}
}
