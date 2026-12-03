package fly_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/hosted-orca/controller/fly"
	"github.com/hosted-orca/controller/hostprovider"
)

func TestFlyProviderStatusMapsStartedMachine(t *testing.T) {
	t.Parallel()

	var gotMethod string
	var gotPath string
	var gotAuth string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod = r.Method
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"machine-123","state":"started"}`))
	}))
	defer srv.Close()

	provider := fly.NewProvider(fly.Config{
		AppName:    "orca-host-app",
		APIToken:   "FlyV1 fm2_testtoken",
		BaseURL:    srv.URL,
		HTTPClient: srv.Client(),
	})

	status, err := provider.Status(context.Background(), "machine-123")
	if err != nil {
		t.Fatalf("Status returned unexpected error: %v", err)
	}
	if gotMethod != http.MethodGet {
		t.Fatalf("expected GET request, got %q", gotMethod)
	}
	if gotPath != "/v1/apps/orca-host-app/machines/machine-123" {
		t.Fatalf("expected path /v1/apps/orca-host-app/machines/machine-123, got %q", gotPath)
	}
	if gotAuth != "FlyV1 fm2_testtoken" {
		t.Fatalf("expected Authorization header %q, got %q", "FlyV1 fm2_testtoken", gotAuth)
	}
	if status.State != hostprovider.HostStateStarted {
		t.Fatalf("expected state %q, got %q", hostprovider.HostStateStarted, status.State)
	}
	if status.HostID != "machine-123" {
		t.Fatalf("expected host ID %q, got %q", "machine-123", status.HostID)
	}
}

func TestFlyProviderStatusMapsLifecycleStates(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name     string
		flyState string
		want     hostprovider.HostState
	}{
		{name: "stopped", flyState: "stopped", want: hostprovider.HostStateStopped},
		{name: "created", flyState: "created", want: hostprovider.HostStateStopped},
		{name: "suspended", flyState: "suspended", want: hostprovider.HostStateStopped},
		{name: "starting", flyState: "starting", want: hostprovider.HostStateStarting},
		{name: "started", flyState: "started", want: hostprovider.HostStateStarted},
		{name: "stopping", flyState: "stopping", want: hostprovider.HostStateStopping},
		{name: "destroyed", flyState: "destroyed", want: hostprovider.HostStateMissing},
		{name: "destroying", flyState: "destroying", want: hostprovider.HostStateMissing},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"id":"machine-123","state":"` + tc.flyState + `"}`))
			}))
			defer srv.Close()

			provider := fly.NewProvider(fly.Config{
				AppName:    "orca-host-app",
				APIToken:   "raw-token",
				BaseURL:    srv.URL,
				HTTPClient: srv.Client(),
			})

			status, err := provider.Status(context.Background(), "machine-123")
			if err != nil {
				t.Fatalf("Status returned unexpected error: %v", err)
			}
			if status.State != tc.want {
				t.Fatalf("expected state %q, got %q", tc.want, status.State)
			}
		})
	}
}

func TestFlyProviderStatusReturnsMissingOnNotFoundOrEmptyHostID(t *testing.T) {
	t.Parallel()

	t.Run("404 response", func(t *testing.T) {
		t.Parallel()

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, `{"error":"machine not found"}`, http.StatusNotFound)
		}))
		defer srv.Close()

		provider := fly.NewProvider(fly.Config{
			AppName:    "orca-host-app",
			APIToken:   "FlyV1 fm2_testtoken",
			BaseURL:    srv.URL,
			HTTPClient: srv.Client(),
		})

		status, err := provider.Status(context.Background(), "machine-missing")
		if err != nil {
			t.Fatalf("Status returned unexpected error: %v", err)
		}
		if status.State != hostprovider.HostStateMissing {
			t.Fatalf("expected state %q, got %q", hostprovider.HostStateMissing, status.State)
		}
	})

	t.Run("empty host id", func(t *testing.T) {
		t.Parallel()

		called := false
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			called = true
			w.WriteHeader(http.StatusOK)
		}))
		defer srv.Close()

		provider := fly.NewProvider(fly.Config{
			AppName:    "orca-host-app",
			APIToken:   "FlyV1 fm2_testtoken",
			BaseURL:    srv.URL,
			HTTPClient: srv.Client(),
		})

		status, err := provider.Status(context.Background(), "")
		if err != nil {
			t.Fatalf("Status returned unexpected error: %v", err)
		}
		if called {
			t.Fatal("expected no HTTP request when host ID is empty")
		}
		if status.State != hostprovider.HostStateMissing {
			t.Fatalf("expected state %q, got %q", hostprovider.HostStateMissing, status.State)
		}
	})
}

func TestFlyProviderStatusPropagatesAPIErrors(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name       string
		statusCode int
		body       string
	}{
		{name: "server error", statusCode: http.StatusInternalServerError, body: `{"error":"internal error"}`},
		{name: "unauthorized", statusCode: http.StatusUnauthorized, body: `{"error":"unauthorized"}`},
		{name: "invalid json", statusCode: http.StatusOK, body: `not-json`},
		{name: "unknown state", statusCode: http.StatusOK, body: `{"id":"machine-123","state":"mystery"}`},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.statusCode)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()

			provider := fly.NewProvider(fly.Config{
				AppName:    "orca-host-app",
				APIToken:   "FlyV1 fm2_testtoken",
				BaseURL:    srv.URL,
				HTTPClient: srv.Client(),
			})

			if _, err := provider.Status(context.Background(), "machine-123"); err == nil {
				t.Fatal("expected Status to return an error")
			}
		})
	}
}

func TestFlyProviderWakeStartsMachineAndHandlesAlreadyStartedIdempotently(t *testing.T) {
	t.Parallel()

	t.Run("200 OK on start", func(t *testing.T) {
		t.Parallel()

		var gotMethod string
		var gotPath string
		var gotAuth string

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotMethod = r.Method
			gotPath = r.URL.Path
			gotAuth = r.Header.Get("Authorization")
			w.WriteHeader(http.StatusOK)
		}))
		defer srv.Close()

		provider := fly.NewProvider(fly.Config{
			AppName:    "orca-host-app",
			APIToken:   "FlyV1 fm2_testtoken",
			BaseURL:    srv.URL,
			HTTPClient: srv.Client(),
		})

		if err := provider.Wake(context.Background(), "machine-123"); err != nil {
			t.Fatalf("Wake returned unexpected error: %v", err)
		}
		if gotMethod != http.MethodPost {
			t.Fatalf("expected POST request, got %q", gotMethod)
		}
		if gotPath != "/v1/apps/orca-host-app/machines/machine-123/start" {
			t.Fatalf("expected start path, got %q", gotPath)
		}
		if gotAuth != "FlyV1 fm2_testtoken" {
			t.Fatalf("expected Authorization header %q, got %q", "FlyV1 fm2_testtoken", gotAuth)
		}
	})

	t.Run("already started message on conflict", func(t *testing.T) {
		t.Parallel()

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusConflict)
			_, _ = w.Write([]byte(`{"error":"machine already started"}`))
		}))
		defer srv.Close()

		provider := fly.NewProvider(fly.Config{
			AppName:    "orca-host-app",
			APIToken:   "FlyV1 fm2_testtoken",
			BaseURL:    srv.URL,
			HTTPClient: srv.Client(),
		})

		if err := provider.Wake(context.Background(), "machine-123"); err != nil {
			t.Fatalf("expected idempotent nil error for already started machine, got %v", err)
		}
	})

	t.Run("precondition failed when status confirms started", func(t *testing.T) {
		t.Parallel()

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodPost && r.URL.Path == "/v1/apps/orca-host-app/machines/machine-123/start" {
				w.WriteHeader(http.StatusPreconditionFailed)
				_, _ = w.Write([]byte(`{"error":"invalid machine state"}`))
				return
			}
			if r.Method == http.MethodGet && r.URL.Path == "/v1/apps/orca-host-app/machines/machine-123" {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"id":"machine-123","state":"started"}`))
				return
			}
			http.NotFound(w, r)
		}))
		defer srv.Close()

		provider := fly.NewProvider(fly.Config{
			AppName:    "orca-host-app",
			APIToken:   "FlyV1 fm2_testtoken",
			BaseURL:    srv.URL,
			HTTPClient: srv.Client(),
		})

		if err := provider.Wake(context.Background(), "machine-123"); err != nil {
			t.Fatalf("expected idempotent nil error when status is started, got %v", err)
		}
	})
}

func TestFlyProviderWakePropagatesErrors(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name       string
		hostID     string
		statusCode int
		body       string
		flyState   string
	}{
		{name: "empty host id", hostID: "   "},
		{name: "unauthorized", hostID: "machine-123", statusCode: http.StatusUnauthorized, body: `{"error":"unauthorized"}`},
		{name: "not found", hostID: "machine-123", statusCode: http.StatusNotFound, body: `{"error":"machine not found"}`},
		{name: "server error", hostID: "machine-123", statusCode: http.StatusInternalServerError, body: `{"error":"internal error"}`},
		{name: "conflict while destroying", hostID: "machine-123", statusCode: http.StatusConflict, body: `{"error":"cannot start"}`, flyState: "destroying"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodGet && tc.flyState != "" {
					w.Header().Set("Content-Type", "application/json")
					_, _ = w.Write([]byte(`{"id":"machine-123","state":"` + tc.flyState + `"}`))
					return
				}
				w.WriteHeader(tc.statusCode)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()

			provider := fly.NewProvider(fly.Config{
				AppName:    "orca-host-app",
				APIToken:   "FlyV1 fm2_testtoken",
				BaseURL:    srv.URL,
				HTTPClient: srv.Client(),
			})

			if err := provider.Wake(context.Background(), tc.hostID); err == nil {
				t.Fatal("expected Wake to return an error")
			}
		})
	}
}

func TestFlyProviderStopStopsMachineAndHandlesAlreadyStoppedIdempotently(t *testing.T) {
	t.Parallel()

	t.Run("200 OK on stop", func(t *testing.T) {
		t.Parallel()

		var gotMethod string
		var gotPath string
		var gotAuth string

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotMethod = r.Method
			gotPath = r.URL.Path
			gotAuth = r.Header.Get("Authorization")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"ok":true}`))
		}))
		defer srv.Close()

		provider := fly.NewProvider(fly.Config{
			AppName:    "orca-host-app",
			APIToken:   "FlyV1 fm2_testtoken",
			BaseURL:    srv.URL,
			HTTPClient: srv.Client(),
		})

		if err := provider.Stop(context.Background(), "machine-123"); err != nil {
			t.Fatalf("Stop returned unexpected error: %v", err)
		}
		if gotMethod != http.MethodPost {
			t.Fatalf("expected POST request, got %q", gotMethod)
		}
		if gotPath != "/v1/apps/orca-host-app/machines/machine-123/stop" {
			t.Fatalf("expected stop path, got %q", gotPath)
		}
		if gotAuth != "FlyV1 fm2_testtoken" {
			t.Fatalf("expected Authorization header %q, got %q", "FlyV1 fm2_testtoken", gotAuth)
		}
	})

	t.Run("already stopped message on conflict", func(t *testing.T) {
		t.Parallel()

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusConflict)
			_, _ = w.Write([]byte(`{"error":"machine already stopped"}`))
		}))
		defer srv.Close()

		provider := fly.NewProvider(fly.Config{
			AppName:    "orca-host-app",
			APIToken:   "FlyV1 fm2_testtoken",
			BaseURL:    srv.URL,
			HTTPClient: srv.Client(),
		})

		if err := provider.Stop(context.Background(), "machine-123"); err != nil {
			t.Fatalf("expected idempotent nil error for already stopped machine, got %v", err)
		}
	})

	t.Run("precondition failed when status confirms stopped", func(t *testing.T) {
		t.Parallel()

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodPost && r.URL.Path == "/v1/apps/orca-host-app/machines/machine-123/stop" {
				w.WriteHeader(http.StatusPreconditionFailed)
				_, _ = w.Write([]byte(`{"error":"invalid machine state"}`))
				return
			}
			if r.Method == http.MethodGet && r.URL.Path == "/v1/apps/orca-host-app/machines/machine-123" {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"id":"machine-123","state":"stopped"}`))
				return
			}
			http.NotFound(w, r)
		}))
		defer srv.Close()

		provider := fly.NewProvider(fly.Config{
			AppName:    "orca-host-app",
			APIToken:   "FlyV1 fm2_testtoken",
			BaseURL:    srv.URL,
			HTTPClient: srv.Client(),
		})

		if err := provider.Stop(context.Background(), "machine-123"); err != nil {
			t.Fatalf("expected idempotent nil error when status is stopped, got %v", err)
		}
	})
}

func TestFlyProviderStopPropagatesErrors(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name       string
		hostID     string
		statusCode int
		body       string
		flyState   string
	}{
		{name: "empty host id", hostID: ""},
		{name: "unauthorized", hostID: "machine-123", statusCode: http.StatusUnauthorized, body: `{"error":"unauthorized"}`},
		{name: "not found", hostID: "machine-123", statusCode: http.StatusNotFound, body: `{"error":"machine not found"}`},
		{name: "server error", hostID: "machine-123", statusCode: http.StatusInternalServerError, body: `{"error":"internal error"}`},
		{name: "conflict while starting", hostID: "machine-123", statusCode: http.StatusConflict, body: `{"error":"cannot stop"}`, flyState: "starting"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodGet && tc.flyState != "" {
					w.Header().Set("Content-Type", "application/json")
					_, _ = w.Write([]byte(`{"id":"machine-123","state":"` + tc.flyState + `"}`))
					return
				}
				w.WriteHeader(tc.statusCode)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()

			provider := fly.NewProvider(fly.Config{
				AppName:    "orca-host-app",
				APIToken:   "FlyV1 fm2_testtoken",
				BaseURL:    srv.URL,
				HTTPClient: srv.Client(),
			})

			if err := provider.Stop(context.Background(), tc.hostID); err == nil {
				t.Fatal("expected Stop to return an error")
			}
		})
	}
}

func TestFlyProviderListSnapshotsReturnsSnapshotsAndPropagatesErrors(t *testing.T) {
	t.Parallel()

	t.Run("lists snapshots for volume", func(t *testing.T) {
		t.Parallel()

		var gotMethod string
		var gotPath string
		var gotAuth string

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotMethod = r.Method
			gotPath = r.URL.Path
			gotAuth = r.Header.Get("Authorization")
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`[
				{"id":"vs_1","status":"created","size":1048576,"created_at":"2026-12-01T10:00:00Z"},
				{"id":"vs_2","status":"waiting","size":2097152,"created_at":"2026-12-02T10:00:00Z"}
			]`))
		}))
		defer srv.Close()

		provider := fly.NewProvider(fly.Config{
			AppName:    "orca-host-app",
			APIToken:   "FlyV1 fm2_testtoken",
			BaseURL:    srv.URL,
			HTTPClient: srv.Client(),
		})

		snapshots, err := provider.ListSnapshots(context.Background(), "vol_abc")
		if err != nil {
			t.Fatalf("ListSnapshots returned unexpected error: %v", err)
		}
		if gotMethod != http.MethodGet {
			t.Fatalf("expected GET request, got %q", gotMethod)
		}
		if gotPath != "/v1/apps/orca-host-app/volumes/vol_abc/snapshots" {
			t.Fatalf("expected snapshots path, got %q", gotPath)
		}
		if gotAuth != "FlyV1 fm2_testtoken" {
			t.Fatalf("expected Authorization header, got %q", gotAuth)
		}
		if len(snapshots) != 2 {
			t.Fatalf("expected 2 snapshots, got %d", len(snapshots))
		}
		if snapshots[0].ID != "vs_1" || snapshots[0].Status != "created" || snapshots[0].SizeBytes != 1048576 {
			t.Fatalf("unexpected first snapshot: %+v", snapshots[0])
		}
		wantTime := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
		if !snapshots[0].CreatedAt.Equal(wantTime) {
			t.Fatalf("expected CreatedAt %v, got %v", wantTime, snapshots[0].CreatedAt)
		}
		if snapshots[1].ID != "vs_2" || snapshots[1].Status != "waiting" {
			t.Fatalf("unexpected second snapshot: %+v", snapshots[1])
		}
	})

	t.Run("rejects empty volume ID and propagates HTTP errors", func(t *testing.T) {
		t.Parallel()

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, `{"error":"volume not found"}`, http.StatusNotFound)
		}))
		defer srv.Close()

		provider := fly.NewProvider(fly.Config{
			AppName:    "orca-host-app",
			APIToken:   "FlyV1 fm2_testtoken",
			BaseURL:    srv.URL,
			HTTPClient: srv.Client(),
		})

		if _, err := provider.ListSnapshots(context.Background(), "   "); err == nil {
			t.Fatal("expected error for empty volume ID")
		}
		if _, err := provider.ListSnapshots(context.Background(), "vol_missing"); err == nil {
			t.Fatal("expected error for HTTP 404")
		}
	})
}

func TestFlyProviderCreateSnapshotTriggersSnapshotAndPropagatesErrors(t *testing.T) {
	t.Parallel()

	t.Run("creates snapshot for volume", func(t *testing.T) {
		t.Parallel()

		var gotMethod string
		var gotPath string
		var gotAuth string

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotMethod = r.Method
			gotPath = r.URL.Path
			gotAuth = r.Header.Get("Authorization")
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":"vs_new","status":"waiting","size":4096,"created_at":"2026-12-03T05:00:00Z"}`))
		}))
		defer srv.Close()

		provider := fly.NewProvider(fly.Config{
			AppName:    "orca-host-app",
			APIToken:   "FlyV1 fm2_testtoken",
			BaseURL:    srv.URL,
			HTTPClient: srv.Client(),
		})

		snap, err := provider.CreateSnapshot(context.Background(), "vol_abc")
		if err != nil {
			t.Fatalf("CreateSnapshot returned unexpected error: %v", err)
		}
		if gotMethod != http.MethodPost {
			t.Fatalf("expected POST request, got %q", gotMethod)
		}
		if gotPath != "/v1/apps/orca-host-app/volumes/vol_abc/snapshots" {
			t.Fatalf("expected create snapshot path, got %q", gotPath)
		}
		if gotAuth != "FlyV1 fm2_testtoken" {
			t.Fatalf("expected Authorization header, got %q", gotAuth)
		}
		if snap.ID != "vs_new" || snap.Status != "waiting" || snap.SizeBytes != 4096 {
			t.Fatalf("unexpected created snapshot: %+v", snap)
		}
	})

	t.Run("rejects empty volume ID and propagates HTTP errors", func(t *testing.T) {
		t.Parallel()

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, `{"error":"internal error"}`, http.StatusInternalServerError)
		}))
		defer srv.Close()

		provider := fly.NewProvider(fly.Config{
			AppName:    "orca-host-app",
			APIToken:   "FlyV1 fm2_testtoken",
			BaseURL:    srv.URL,
			HTTPClient: srv.Client(),
		})

		if _, err := provider.CreateSnapshot(context.Background(), ""); err == nil {
			t.Fatal("expected error for empty volume ID")
		}
		if _, err := provider.CreateSnapshot(context.Background(), "vol_abc"); err == nil {
			t.Fatal("expected error for HTTP 500")
		}
	})

	t.Run("resolves snapshot from list when POST returns empty body", func(t *testing.T) {
		t.Parallel()

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/v1/apps/orca-host-app/volumes/vol_abc/snapshots" {
				http.NotFound(w, r)
				return
			}
			if r.Method == http.MethodPost {
				w.WriteHeader(http.StatusOK)
				return
			}
			if r.Method == http.MethodGet {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`[
					{"id":"vs_old","status":"created","size":4096,"created_at":"2026-12-03T01:00:00Z"},
					{"id":"vs_queued","status":"running","size":0,"created_at":"0001-01-01T00:00:00Z"}
				]`))
				return
			}
			http.NotFound(w, r)
		}))
		defer srv.Close()

		provider := fly.NewProvider(fly.Config{
			AppName:    "orca-host-app",
			APIToken:   "FlyV1 fm2_testtoken",
			BaseURL:    srv.URL,
			HTTPClient: srv.Client(),
		})

		snap, err := provider.CreateSnapshot(context.Background(), "vol_abc")
		if err != nil {
			t.Fatalf("CreateSnapshot returned unexpected error: %v", err)
		}
		if snap.ID != "vs_queued" || snap.Status != "running" {
			t.Fatalf("expected vs_queued/running from list fallback, got %+v", snap)
		}
	})
}

func TestFlyProviderReplaceHostCreatesVolumePollsUntilCreatedAndCreatesMachine(t *testing.T) {
	t.Parallel()

	t.Run("replaces host preserving existing machine config", func(t *testing.T) {
		t.Parallel()

		var steps []string
		var createVolReq map[string]any
		var createMachReq map[string]any
		volPolls := 0

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			switch {
			case r.Method == http.MethodGet && r.URL.Path == "/v1/apps/orca-host-app/volumes/vol-old/snapshots":
				steps = append(steps, "list-snapshots")
				_, _ = w.Write([]byte(`[{"id":"vs_snap1","status":"created"}]`))
			case r.Method == http.MethodGet && r.URL.Path == "/v1/apps/orca-host-app/machines/mach-old":
				steps = append(steps, "get-old-machine")
				_, _ = w.Write([]byte(`{
					"id":"mach-old",
					"region":"sin",
					"state":"stopped",
					"config":{
						"image":"registry.fly.io/orca-host:v1",
						"guest":{"cpu_kind":"performance","cpus":2,"memory_mb":4096},
						"env":{"ORCA_DATA_DIR":"/data"},
						"mounts":[{"volume":"vol-old","path":"/data"}],
						"restart":{"policy":"on-failure"}
					}
				}`))
			case r.Method == http.MethodGet && r.URL.Path == "/v1/apps/orca-host-app/volumes/vol-old":
				steps = append(steps, "get-old-volume")
				_, _ = w.Write([]byte(`{"id":"vol-old","name":"orca_data","region":"sin","size_gb":40,"encrypted":true,"state":"created"}`))
			case r.Method == http.MethodPost && r.URL.Path == "/v1/apps/orca-host-app/volumes":
				steps = append(steps, "create-volume")
				if err := json.NewDecoder(r.Body).Decode(&createVolReq); err != nil {
					t.Fatalf("decode create volume request: %v", err)
				}
				_, _ = w.Write([]byte(`{"id":"vol-new","state":"creating","region":"sin","size_gb":40}`))
			case r.Method == http.MethodGet && r.URL.Path == "/v1/apps/orca-host-app/volumes/vol-new":
				volPolls++
				steps = append(steps, "poll-volume")
				state := "restoring"
				if volPolls >= 2 {
					state = "created"
				}
				_, _ = w.Write([]byte(`{"id":"vol-new","state":"` + state + `","region":"sin","size_gb":40}`))
			case r.Method == http.MethodPost && r.URL.Path == "/v1/apps/orca-host-app/machines":
				steps = append(steps, "create-machine")
				if err := json.NewDecoder(r.Body).Decode(&createMachReq); err != nil {
					t.Fatalf("decode create machine request: %v", err)
				}
				_, _ = w.Write([]byte(`{"id":"mach-new","state":"starting","region":"sin"}`))
			default:
				t.Fatalf("unexpected Fly API request: %s %s", r.Method, r.URL.Path)
			}
		}))
		defer srv.Close()

		provider := fly.NewProvider(fly.Config{
			AppName:      "orca-host-app",
			APIToken:     "FlyV1 fm2_testtoken",
			BaseURL:      srv.URL,
			HTTPClient:   srv.Client(),
			PollInterval: time.Millisecond,
			PollTimeout:  time.Second,
		})

		res, err := provider.ReplaceHost(context.Background(), hostprovider.HostRef{
			HostID:   "mach-old",
			VolumeID: "vol-old",
		}, "vs_snap1")
		if err != nil {
			t.Fatalf("ReplaceHost returned unexpected error: %v", err)
		}

		if res.NewHostID != "mach-new" || res.NewVolumeID != "vol-new" {
			t.Fatalf("unexpected new IDs: %+v", res)
		}
		if res.OldHostID != "mach-old" || res.OldVolumeID != "vol-old" {
			t.Fatalf("unexpected old IDs: %+v", res)
		}
		if volPolls != 2 {
			t.Fatalf("expected 2 volume status polls, got %d", volPolls)
		}

		if createVolReq["snapshot_id"] != "vs_snap1" || createVolReq["region"] != "sin" {
			t.Fatalf("unexpected create volume payload: %+v", createVolReq)
		}
		if createVolReq["size_gb"] != float64(40) {
			t.Fatalf("expected size_gb 40, got %v", createVolReq["size_gb"])
		}
		compute, _ := createVolReq["compute"].(map[string]any)
		if compute["cpu_kind"] != "performance" || compute["cpus"] != float64(2) || compute["memory_mb"] != float64(4096) {
			t.Fatalf("unexpected compute hints: %+v", compute)
		}

		if createMachReq["region"] != "sin" {
			t.Fatalf("expected machine region sin, got %v", createMachReq["region"])
		}
		machCfg, _ := createMachReq["config"].(map[string]any)
		if machCfg["image"] != "registry.fly.io/orca-host:v1" {
			t.Fatalf("expected preserved image, got %v", machCfg["image"])
		}
		envMap, _ := machCfg["env"].(map[string]any)
		if envMap["ORCA_DATA_DIR"] != "/data" {
			t.Fatalf("expected preserved env, got %+v", envMap)
		}
		mounts, _ := machCfg["mounts"].([]any)
		if len(mounts) != 1 {
			t.Fatalf("expected 1 mount, got %+v", mounts)
		}
		firstMount, _ := mounts[0].(map[string]any)
		if firstMount["volume"] != "vol-new" || firstMount["path"] != "/data" {
			t.Fatalf("expected mount to vol-new at /data, got %+v", firstMount)
		}

		wantLast := []string{"create-volume", "poll-volume", "poll-volume", "create-machine"}
		if len(steps) < len(wantLast) {
			t.Fatalf("unexpected steps: %v", steps)
		}
		tail := steps[len(steps)-len(wantLast):]
		for i := range wantLast {
			if tail[i] != wantLast[i] {
				t.Fatalf("expected trailing steps %v, got %v (full: %v)", wantLast, tail, steps)
			}
		}
	})

	t.Run("uses base config when existing machine is missing", func(t *testing.T) {
		t.Parallel()

		var createMachReq map[string]any
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			switch {
			case r.Method == http.MethodGet && r.URL.Path == "/v1/apps/orca-host-app/volumes/vol-old/snapshots":
				_, _ = w.Write([]byte(`[{"id":"vs_snap2","status":"created"}]`))
			case r.Method == http.MethodGet && r.URL.Path == "/v1/apps/orca-host-app/machines/mach-gone":
				http.Error(w, `{"error":"not found"}`, http.StatusNotFound)
			case r.Method == http.MethodGet && r.URL.Path == "/v1/apps/orca-host-app/volumes/vol-old":
				http.Error(w, `{"error":"not found"}`, http.StatusNotFound)
			case r.Method == http.MethodPost && r.URL.Path == "/v1/apps/orca-host-app/volumes":
				_, _ = w.Write([]byte(`{"id":"vol-restored","state":"created"}`))
			case r.Method == http.MethodPost && r.URL.Path == "/v1/apps/orca-host-app/machines":
				if err := json.NewDecoder(r.Body).Decode(&createMachReq); err != nil {
					t.Fatalf("decode create machine request: %v", err)
				}
				_, _ = w.Write([]byte(`{"id":"mach-restored","state":"created"}`))
			default:
				t.Fatalf("unexpected Fly API request: %s %s", r.Method, r.URL.Path)
			}
		}))
		defer srv.Close()

		provider := fly.NewProvider(fly.Config{
			AppName:      "orca-host-app",
			APIToken:     "FlyV1 fm2_testtoken",
			BaseURL:      srv.URL,
			HTTPClient:   srv.Client(),
			HostImage:    "registry.fly.io/orca-host:pinned",
			PollInterval: time.Millisecond,
			PollTimeout:  time.Second,
		})

		res, err := provider.ReplaceHost(context.Background(), hostprovider.HostRef{
			HostID:   "mach-gone",
			VolumeID: "vol-old",
		}, "vs_snap2")
		if err != nil {
			t.Fatalf("ReplaceHost returned unexpected error: %v", err)
		}
		if res.NewHostID != "mach-restored" || res.NewVolumeID != "vol-restored" {
			t.Fatalf("unexpected replacement result: %+v", res)
		}
		machCfg, _ := createMachReq["config"].(map[string]any)
		if machCfg["image"] != "registry.fly.io/orca-host:pinned" {
			t.Fatalf("expected fallback HostImage, got %v", machCfg["image"])
		}
	})

	t.Run("propagates errors and rejects missing inputs", func(t *testing.T) {
		t.Parallel()

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			switch {
			case r.Method == http.MethodGet && r.URL.Path == "/v1/apps/orca-host-app/volumes/vol-old/snapshots":
				_, _ = w.Write([]byte(`[{"id":"vs_1","status":"created"}]`))
			case r.Method == http.MethodGet && r.URL.Path == "/v1/apps/orca-host-app/machines/mach-old":
				_, _ = w.Write([]byte(`{"id":"mach-old","region":"sin","config":{"image":"img:1"}}`))
			case r.Method == http.MethodGet && r.URL.Path == "/v1/apps/orca-host-app/volumes/vol-old":
				_, _ = w.Write([]byte(`{"id":"vol-old","size_gb":40}`))
			case r.Method == http.MethodPost && r.URL.Path == "/v1/apps/orca-host-app/volumes":
				_, _ = w.Write([]byte(`{"id":"vol-new","state":"creating"}`))
			case r.Method == http.MethodGet && r.URL.Path == "/v1/apps/orca-host-app/volumes/vol-new":
				_, _ = w.Write([]byte(`{"id":"vol-new","state":"failed"}`))
			default:
				http.Error(w, `{"error":"boom"}`, http.StatusInternalServerError)
			}
		}))
		defer srv.Close()

		provider := fly.NewProvider(fly.Config{
			AppName:      "orca-host-app",
			APIToken:     "FlyV1 fm2_testtoken",
			BaseURL:      srv.URL,
			HTTPClient:   srv.Client(),
			PollInterval: time.Millisecond,
			PollTimeout:  50 * time.Millisecond,
		})

		if _, err := provider.ReplaceHost(context.Background(), hostprovider.HostRef{HostID: "mach-old", VolumeID: "vol-old"}, ""); err == nil {
			t.Fatal("expected error for empty snapshot ID")
		}
		if _, err := provider.ReplaceHost(context.Background(), hostprovider.HostRef{HostID: "mach-old", VolumeID: ""}, "vs_1"); err == nil {
			t.Fatal("expected error for empty volume ID")
		}
		if _, err := provider.ReplaceHost(context.Background(), hostprovider.HostRef{HostID: "mach-old", VolumeID: "vol-old"}, "vs_1"); err == nil {
			t.Fatal("expected error when new volume enters failed state")
		}
	})

	t.Run("rejects missing or non-created snapshot before calling POST /volumes", func(t *testing.T) {
		t.Parallel()

		postVolumesCalled := false
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			switch {
			case r.Method == http.MethodGet && r.URL.Path == "/v1/apps/orca-host-app/volumes/vol-old/snapshots":
				_, _ = w.Write([]byte(`[
					{"id":"vs_waiting","status":"waiting"},
					{"id":"vs_created","status":"created"}
				]`))
			case r.Method == http.MethodPost && r.URL.Path == "/v1/apps/orca-host-app/volumes":
				postVolumesCalled = true
				w.WriteHeader(http.StatusCreated)
				_, _ = w.Write([]byte(`{"id":"vol-new","state":"created"}`))
			default:
				t.Fatalf("unexpected Fly API request: %s %s", r.Method, r.URL.Path)
			}
		}))
		defer srv.Close()

		provider := fly.NewProvider(fly.Config{
			AppName:    "orca-host-app",
			APIToken:   "FlyV1 fm2_testtoken",
			BaseURL:    srv.URL,
			HTTPClient: srv.Client(),
		})

		if _, err := provider.ReplaceHost(context.Background(), hostprovider.HostRef{HostID: "mach-old", VolumeID: "vol-old"}, "vs_missing"); err == nil {
			t.Fatal("expected error for missing snapshot")
		}
		if _, err := provider.ReplaceHost(context.Background(), hostprovider.HostRef{HostID: "mach-old", VolumeID: "vol-old"}, "vs_waiting"); err == nil {
			t.Fatal("expected error for non-created snapshot")
		}
		if postVolumesCalled {
			t.Fatal("expected POST /volumes not to be called when snapshot is missing or not created")
		}
	})
}

func TestFlyProviderConfirmDeleteReplacedDeletesMachineAndVolume(t *testing.T) {
	t.Parallel()

	t.Run("deletes old machine with force=true and old volume", func(t *testing.T) {
		t.Parallel()

		var deleted []string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodDelete {
				t.Fatalf("expected DELETE, got %s", r.Method)
			}
			deleted = append(deleted, r.URL.RequestURI())
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"ok":true}`))
		}))
		defer srv.Close()

		provider := fly.NewProvider(fly.Config{
			AppName:    "orca-host-app",
			APIToken:   "FlyV1 fm2_testtoken",
			BaseURL:    srv.URL,
			HTTPClient: srv.Client(),
		})

		err := provider.ConfirmDeleteReplaced(context.Background(), hostprovider.HostRef{
			HostID:   "mach-old",
			VolumeID: "vol-old",
		})
		if err != nil {
			t.Fatalf("ConfirmDeleteReplaced returned unexpected error: %v", err)
		}
		if len(deleted) != 2 {
			t.Fatalf("expected 2 DELETE requests, got %v", deleted)
		}
		if deleted[0] != "/v1/apps/orca-host-app/machines/mach-old?force=true" {
			t.Fatalf("unexpected machine delete URI: %q", deleted[0])
		}
		if deleted[1] != "/v1/apps/orca-host-app/volumes/vol-old" {
			t.Fatalf("unexpected volume delete URI: %q", deleted[1])
		}
	})

	t.Run("treats 404 Not Found as already deleted and propagates other errors", func(t *testing.T) {
		t.Parallel()

		var volumeStatus = http.StatusNotFound
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/v1/apps/orca-host-app/machines/mach-old":
				http.Error(w, `{"error":"not found"}`, http.StatusNotFound)
			case "/v1/apps/orca-host-app/volumes/vol-old":
				http.Error(w, `{"error":"response"}`, volumeStatus)
			default:
				http.NotFound(w, r)
			}
		}))
		defer srv.Close()

		provider := fly.NewProvider(fly.Config{
			AppName:    "orca-host-app",
			APIToken:   "FlyV1 fm2_testtoken",
			BaseURL:    srv.URL,
			HTTPClient: srv.Client(),
		})

		if err := provider.ConfirmDeleteReplaced(context.Background(), hostprovider.HostRef{
			HostID:   "mach-old",
			VolumeID: "vol-old",
		}); err != nil {
			t.Fatalf("expected 404 to be idempotent, got %v", err)
		}

		volumeStatus = http.StatusInternalServerError
		if err := provider.ConfirmDeleteReplaced(context.Background(), hostprovider.HostRef{
			HostID:   "mach-old",
			VolumeID: "vol-old",
		}); err == nil {
			t.Fatal("expected error when volume delete returns 500")
		}

		if err := provider.ConfirmDeleteReplaced(context.Background(), hostprovider.HostRef{}); err == nil {
			t.Fatal("expected error when HostRef is empty")
		}
	})
}

