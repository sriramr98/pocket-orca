package fly_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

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

