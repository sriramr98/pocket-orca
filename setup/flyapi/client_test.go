package flyapi_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/hosted-orca/setup/flyapi"
)

func TestResolveRegionChecksAvailabilityAndFallsBackToSin(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/v1/platform/regions" {
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("Authorization") != "Bearer org-token" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(`{
			"nearest": "sin",
			"regions": [
				{"code": "sin", "name": "Singapore, Singapore", "deprecated": false, "requires_paid_plan": false},
				{"code": "old", "name": "Deprecated", "deprecated": true, "requires_paid_plan": false}
			]
		}`))
	}))
	defer srv.Close()

	client := flyapi.NewClient(flyapi.Config{
		APIToken:   "org-token",
		BaseURL:    srv.URL,
		HTTPClient: srv.Client(),
	})

	res, err := client.ResolveRegion(context.Background(), "")
	if err != nil {
		t.Fatalf("ResolveRegion default error: %v", err)
	}
	if res.Region != "sin" || res.FallbackFrom != "" {
		t.Fatalf("unexpected default resolution: %+v", res)
	}

	fallbackRes, err := client.ResolveRegion(context.Background(), "bom")
	if err != nil {
		t.Fatalf("ResolveRegion fallback error: %v", err)
	}
	if fallbackRes.Region != "sin" || fallbackRes.FallbackFrom != "bom" {
		t.Fatalf("expected fallback bom -> sin, got %+v", fallbackRes)
	}

	if _, err := client.ResolveRegion(context.Background(), "iad"); err == nil {
		t.Fatalf("expected unsupported region iad to be rejected")
	}
	if _, err := client.ResolveRegion(context.Background(), "old"); err == nil {
		t.Fatalf("expected unsupported region old to be rejected")
	}
}

func TestEnsureAppIsIdempotentAndAppliesNetworkIsolation(t *testing.T) {
	t.Parallel()

	var createdBodies []map[string]any
	existing := map[string]bool{"existing-ctrl": true}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/v1/apps/"):
			name := strings.TrimPrefix(r.URL.Path, "/v1/apps/")
			if existing[name] {
				_, _ = w.Write([]byte(`{"name":"` + name + `","organization":{"slug":"personal"}}`))
				return
			}
			w.WriteHeader(http.StatusNotFound)
		case r.Method == http.MethodPost && r.URL.Path == "/v1/apps":
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Fatalf("decode create app: %v", err)
			}
			createdBodies = append(createdBodies, body)
			name, _ := body["app_name"].(string)
			existing[name] = true
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"name":"` + name + `"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	client := flyapi.NewClient(flyapi.Config{
		APIToken:   "FlyV1 fm2_org",
		BaseURL:    srv.URL,
		HTTPClient: srv.Client(),
	})

	ctrlApp, err := client.EnsureApp(context.Background(), flyapi.EnsureAppRequest{
		Name:    "existing-ctrl",
		OrgSlug: "personal",
	})
	if err != nil {
		t.Fatalf("EnsureApp existing error: %v", err)
	}
	if ctrlApp.Created {
		t.Fatalf("expected existing app Created=false")
	}

	hostApp, err := client.EnsureApp(context.Background(), flyapi.EnsureAppRequest{
		Name:    "new-host",
		OrgSlug: "personal",
		Network: "orca-net-new-host",
	})
	if err != nil {
		t.Fatalf("EnsureApp new host error: %v", err)
	}
	if !hostApp.Created {
		t.Fatalf("expected new app Created=true")
	}
	if len(createdBodies) != 1 {
		t.Fatalf("expected 1 POST /v1/apps call, got %d", len(createdBodies))
	}
	if createdBodies[0]["app_name"] != "new-host" || createdBodies[0]["network"] != "orca-net-new-host" {
		t.Fatalf("unexpected create app body: %+v", createdBodies[0])
	}
}

func TestEnsureVolumeCreatesWithDailySnapshotsAndReusesActiveVolume(t *testing.T) {
	t.Parallel()

	var createPayload map[string]any
	volumes := []map[string]any{
		{"id": "vol_dead", "name": "orca_data", "region": "sin", "size_gb": 40, "state": "pending_destroy"},
		{"id": "vol_ctrl_existing", "name": "controller_data", "region": "sin", "size_gb": 1, "state": "created"},
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/apps/ctrl-app/volumes":
			_ = json.NewEncoder(w).Encode([]map[string]any{volumes[1]})
		case r.Method == http.MethodGet && r.URL.Path == "/v1/apps/host-app/volumes":
			_ = json.NewEncoder(w).Encode([]map[string]any{volumes[0]})
		case r.Method == http.MethodPost && r.URL.Path == "/v1/apps/host-app/volumes":
			if err := json.NewDecoder(r.Body).Decode(&createPayload); err != nil {
				t.Fatalf("decode create volume: %v", err)
			}
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":"vol_host_new","name":"orca_data","region":"sin","size_gb":40,"state":"created","encrypted":true,"auto_backup_enabled":true}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	client := flyapi.NewClient(flyapi.Config{
		APIToken:   "org-token",
		BaseURL:    srv.URL,
		HTTPClient: srv.Client(),
	})

	ctrlVol, err := client.EnsureVolume(context.Background(), "ctrl-app", flyapi.CreateVolumeRequest{
		Name:   "controller_data",
		Region: "sin",
		SizeGB: 1,
	})
	if err != nil {
		t.Fatalf("EnsureVolume ctrl error: %v", err)
	}
	if ctrlVol.ID != "vol_ctrl_existing" || ctrlVol.Created {
		t.Fatalf("expected existing ctrl volume reuse, got %+v", ctrlVol)
	}

	hostVol, err := client.EnsureVolume(context.Background(), "host-app", flyapi.CreateVolumeRequest{
		Name:   "orca_data",
		Region: "sin",
		SizeGB: 40,
		Compute: &flyapi.ComputeHints{
			CPUKind:  "shared",
			CPUs:     2,
			MemoryMB: 4096,
		},
	})
	if err != nil {
		t.Fatalf("EnsureVolume host error: %v", err)
	}
	if hostVol.ID != "vol_host_new" || !hostVol.Created {
		t.Fatalf("expected new host volume, got %+v", hostVol)
	}
	if createPayload["auto_backup_enabled"] != true {
		t.Fatalf("expected auto_backup_enabled=true, got %+v", createPayload)
	}
	if createPayload["encrypted"] != true {
		t.Fatalf("expected encrypted=true, got %+v", createPayload)
	}
	if createPayload["size_gb"] != float64(40) {
		t.Fatalf("expected size_gb=40, got %+v", createPayload["size_gb"])
	}
}

func TestCreateAppDeployTokenAndManageMachines(t *testing.T) {
	t.Parallel()

	var tokenPath string
	var startCalled bool
	var restartCalled bool

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/apps/host-app/deploy_token":
			tokenPath = r.URL.Path
			_, _ = w.Write([]byte(`{"token":"FlyV1 fm2_host_only"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/v1/apps/host-app/machines":
			_, _ = w.Write([]byte(`[
				{
					"id": "mach_123",
					"region": "sin",
					"state": "stopped",
					"config": {
						"image": "registry.fly.io/host-app:deployment-01",
						"mounts": [{"volume": "vol_host_new", "path": "/data"}]
					}
				}
			]`))
		case r.Method == http.MethodPost && r.URL.Path == "/v1/apps/host-app/machines/mach_123/start":
			startCalled = true
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodPost && r.URL.Path == "/v1/apps/host-app/machines/mach_123/restart":
			restartCalled = true
			w.WriteHeader(http.StatusOK)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	client := flyapi.NewClient(flyapi.Config{
		APIToken:   "org-token",
		BaseURL:    srv.URL,
		HTTPClient: srv.Client(),
	})

	tok, err := client.CreateAppDeployToken(context.Background(), "host-app", "")
	if err != nil {
		t.Fatalf("CreateAppDeployToken error: %v", err)
	}
	if tok != "FlyV1 fm2_host_only" || tokenPath != "/v1/apps/host-app/deploy_token" {
		t.Fatalf("unexpected token result %q path %q", tok, tokenPath)
	}

	machines, err := client.ListMachines(context.Background(), "host-app")
	if err != nil {
		t.Fatalf("ListMachines error: %v", err)
	}
	if len(machines) != 1 || machines[0].ID != "mach_123" || machines[0].Image != "registry.fly.io/host-app:deployment-01" {
		t.Fatalf("unexpected machines: %+v", machines)
	}
	if len(machines[0].VolumeIDs) != 1 || machines[0].VolumeIDs[0] != "vol_host_new" {
		t.Fatalf("unexpected machine volume IDs: %+v", machines[0].VolumeIDs)
	}

	if err := client.StartMachine(context.Background(), "host-app", "mach_123"); err != nil {
		t.Fatalf("StartMachine error: %v", err)
	}
	if !startCalled {
		t.Fatalf("expected StartMachine to call /start")
	}

	if err := client.RestartMachine(context.Background(), "host-app", "mach_123"); err != nil {
		t.Fatalf("RestartMachine error: %v", err)
	}
	if !restartCalled {
		t.Fatalf("expected RestartMachine to call /restart")
	}
}

func TestClientRefreshesTokenViaTokenFunc(t *testing.T) {
	t.Parallel()

	calls := 0
	var authHeaders []string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		authHeaders = append(authHeaders, r.Header.Get("Authorization"))
		_, _ = w.Write([]byte(`{"regions":[{"code":"sin","deprecated":false}]}`))
	}))
	defer srv.Close()

	client := flyapi.NewClient(flyapi.Config{
		BaseURL:    srv.URL,
		HTTPClient: srv.Client(),
		TokenFunc: func(context.Context) (string, error) {
			calls++
			if calls == 1 {
				return "token-1", nil
			}
			return "token-2", nil
		},
	})

	if _, err := client.ResolveRegion(context.Background(), "sin"); err != nil {
		t.Fatalf("first ResolveRegion error: %v", err)
	}
	if _, err := client.ResolveRegion(context.Background(), "sin"); err != nil {
		t.Fatalf("second ResolveRegion error: %v", err)
	}

	if len(authHeaders) != 2 || authHeaders[0] != "Bearer token-1" || authHeaders[1] != "Bearer token-2" {
		t.Fatalf("expected refreshed auth headers, got %+v", authHeaders)
	}
}
