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

func TestNewControllerHandlerHonorsFlyRegion(t *testing.T) {
	t.Parallel()

	var createVolumeRegion string
	var createMachineRegion string

	flyAPI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/apps/orca-host-bom/volumes/vol-old/snapshots":
			_, _ = w.Write([]byte(`[{"id":"vs_1","status":"created"}]`))
		case r.Method == http.MethodGet && r.URL.Path == "/v1/apps/orca-host-bom/machines/mach-old":
			_, _ = w.Write([]byte(`{"id":"mach-old","region":"bom","config":{"image":"img:1"}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/v1/apps/orca-host-bom/volumes/vol-old":
			_, _ = w.Write([]byte(`{"id":"vol-old","name":"orca_data","region":"bom","size_gb":40}`))
		case r.Method == http.MethodPost && r.URL.Path == "/v1/apps/orca-host-bom/volumes":
			var body struct {
				Region string `json:"region"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Fatalf("decode create volume: %v", err)
			}
			createVolumeRegion = body.Region
			_, _ = w.Write([]byte(`{"id":"vol-new","state":"created","region":"bom"}`))
		case r.Method == http.MethodPost && r.URL.Path == "/v1/apps/orca-host-bom/machines":
			var body struct {
				Region string `json:"region"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Fatalf("decode create machine: %v", err)
			}
			createMachineRegion = body.Region
			_, _ = w.Write([]byte(`{"id":"mach-new","state":"started","region":"bom"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer flyAPI.Close()

	env := map[string]string{
		"CONTROLLER_DATA_DIR":       t.TempDir(),
		"ORCA_HOST_ID":              "mach-old",
		"ORCA_VOLUME_ID":            "vol-old",
		"CONTROLLER_PAIRING_SECRET": "boot-secret",
		"FLY_HOST_APP":              "orca-host-bom",
		"FLY_REGION":                "bom",
		"FLY_API_TOKEN":             "fly-token",
		"FLY_API_BASE_URL":          flyAPI.URL,
	}
	handler, err := newControllerHandler(func(key string) string { return env[key] })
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
	var pairBody struct {
		Token string `json:"token"`
	}
	if err := json.NewDecoder(pairResp.Body).Decode(&pairBody); err != nil {
		t.Fatalf("decode pair response: %v", err)
	}

	replaceReq, _ := http.NewRequest(http.MethodPost, srv.URL+"/replace", bytes.NewBufferString(`{"snapshot_id":"vs_1"}`))
	replaceReq.Header.Set("Authorization", "Bearer "+pairBody.Token)
	replaceReq.Header.Set("Content-Type", "application/json")
	replaceResp, err := srv.Client().Do(replaceReq)
	if err != nil {
		t.Fatalf("post /replace: %v", err)
	}
	_ = replaceResp.Body.Close()
	if replaceResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 OK on /replace, got %d", replaceResp.StatusCode)
	}

	if createVolumeRegion != "bom" {
		t.Fatalf("expected volume region bom from FLY_REGION, got %q", createVolumeRegion)
	}
	if createMachineRegion != "bom" {
		t.Fatalf("expected machine region bom from FLY_REGION, got %q", createMachineRegion)
	}
}

func TestNewControllerHandlerHonorsVolumeSizeGB(t *testing.T) {
	t.Parallel()

	var createVolumeSizeGB int

	flyAPI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/apps/orca-host-sin/volumes/vol-old/snapshots":
			_, _ = w.Write([]byte(`[{"id":"vs_1","status":"created"}]`))
		case r.Method == http.MethodGet && r.URL.Path == "/v1/apps/orca-host-sin/machines/mach-old":
			_, _ = w.Write([]byte(`{"id":"mach-old","region":"sin","config":{"image":"img:1"}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/v1/apps/orca-host-sin/volumes/vol-old":
			w.WriteHeader(http.StatusNotFound)
		case r.Method == http.MethodPost && r.URL.Path == "/v1/apps/orca-host-sin/volumes":
			var body struct {
				SizeGB int `json:"size_gb"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Fatalf("decode create volume: %v", err)
			}
			createVolumeSizeGB = body.SizeGB
			_, _ = w.Write([]byte(`{"id":"vol-new","state":"created","region":"sin","size_gb":5}`))
		case r.Method == http.MethodPost && r.URL.Path == "/v1/apps/orca-host-sin/machines":
			_, _ = w.Write([]byte(`{"id":"mach-new","state":"started","region":"sin"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer flyAPI.Close()

	env := map[string]string{
		"CONTROLLER_DATA_DIR":       t.TempDir(),
		"ORCA_HOST_ID":              "mach-old",
		"ORCA_VOLUME_ID":            "vol-old",
		"ORCA_VOLUME_SIZE_GB":       "5",
		"CONTROLLER_PAIRING_SECRET": "boot-secret",
		"FLY_HOST_APP":              "orca-host-sin",
		"FLY_REGION":                "sin",
		"FLY_API_TOKEN":             "fly-token",
		"FLY_API_BASE_URL":          flyAPI.URL,
	}
	handler, err := newControllerHandler(func(key string) string { return env[key] })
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
	var pairBody struct {
		Token string `json:"token"`
	}
	if err := json.NewDecoder(pairResp.Body).Decode(&pairBody); err != nil {
		t.Fatalf("decode pair response: %v", err)
	}

	replaceReq, _ := http.NewRequest(http.MethodPost, srv.URL+"/replace", bytes.NewBufferString(`{"snapshot_id":"vs_1"}`))
	replaceReq.Header.Set("Authorization", "Bearer "+pairBody.Token)
	replaceReq.Header.Set("Content-Type", "application/json")
	replaceResp, err := srv.Client().Do(replaceReq)
	if err != nil {
		t.Fatalf("post /replace: %v", err)
	}
	_ = replaceResp.Body.Close()
	if replaceResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 OK on /replace, got %d", replaceResp.StatusCode)
	}
	if createVolumeSizeGB != 5 {
		t.Fatalf("expected fallback volume size 5 GB from ORCA_VOLUME_SIZE_GB, got %d", createVolumeSizeGB)
	}
}

func TestNewControllerHandlerRejectsUnknownHostProviderAndRequiresAWSTable(t *testing.T) {
	t.Parallel()

	if _, err := newControllerHandler(func(key string) string {
		if key == "HOST_PROVIDER" {
			return "gcp"
		}
		return ""
	}); err == nil {
		t.Fatal("expected error for unsupported HOST_PROVIDER")
	}

	if _, err := newControllerHandler(func(key string) string {
		if key == "HOST_PROVIDER" {
			return "aws"
		}
		return ""
	}); err == nil {
		t.Fatal("expected error when HOST_PROVIDER=aws and AWS_DYNAMODB_TABLE is missing")
	}
}
