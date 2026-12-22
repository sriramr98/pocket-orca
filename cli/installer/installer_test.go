package installer_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/hosted-orca/cli/flyapi"
	"github.com/hosted-orca/cli/installer"
	"github.com/hosted-orca/cli/manifest"
)

type recordedCommand struct {
	Name        string
	Args        []string
	Dir         string
	Stdin       string
	Interactive bool
}

type fakeRunner struct {
	commands []recordedCommand
	handler  func(spec installer.CommandSpec, stdin string) (stdout string, stderr string, err error)
}

func (f *fakeRunner) Run(_ context.Context, spec installer.CommandSpec) (string, string, error) {
	var stdinText string
	if spec.Stdin != nil {
		raw, err := io.ReadAll(spec.Stdin)
		if err != nil {
			return "", "", err
		}
		stdinText = string(raw)
	}
	f.commands = append(f.commands, recordedCommand{
		Name:        spec.Name,
		Args:        append([]string(nil), spec.Args...),
		Dir:         spec.Dir,
		Stdin:       stdinText,
		Interactive: spec.Interactive,
	})
	if f.handler != nil {
		return f.handler(spec, stdinText)
	}
	return "", "", nil
}

func TestBuildPlanValidationAndDefaults(t *testing.T) {
	t.Parallel()

	if _, err := installer.BuildPlan(installer.Options{
		ControllerApp: "same-app",
		HostApp:       "same-app",
	}); err == nil {
		t.Fatalf("expected error when controller and host apps match")
	}

	if _, err := installer.BuildPlan(installer.Options{
		ControllerApp: "Bad_App",
		HostApp:       "orca-host",
	}); err == nil {
		t.Fatalf("expected error for invalid Fly App name")
	}

	if _, err := installer.BuildPlan(installer.Options{
		ControllerApp: "orca-ctrl-demo",
		HostApp:       "orca-host-demo",
		Region:        "iad",
	}); err == nil {
		t.Fatalf("expected error for unsupported region outside sin/bom")
	}

	plan, err := installer.BuildPlan(installer.Options{
		ControllerApp: "orca-ctrl-demo",
		HostApp:       "orca-host-demo",
		RepoRoot:      "/tmp/repo",
	})
	if err != nil {
		t.Fatalf("BuildPlan error: %v", err)
	}
	if plan.Region != "sin" || plan.OrgSlug != "personal" {
		t.Fatalf("unexpected defaults: %+v", plan)
	}
	if plan.HostNetwork == "" {
		t.Fatalf("expected isolated host network name")
	}
	if plan.ControllerVolumeSizeGB != 1 || plan.HostVolumeSizeGB != 40 {
		t.Fatalf("unexpected volume sizes: %+v", plan)
	}

	customPlan, err := installer.BuildPlan(installer.Options{
		ControllerApp:    "orca-ctrl-demo",
		HostApp:          "orca-host-demo",
		HostVolumeSizeGB: 5,
		RepoRoot:         "/tmp/repo",
	})
	if err != nil {
		t.Fatalf("BuildPlan custom volume size error: %v", err)
	}
	if customPlan.HostVolumeSizeGB != 5 {
		t.Fatalf("expected custom host volume size 5, got %d", customPlan.HostVolumeSizeGB)
	}

	if _, err := installer.BuildPlan(installer.Options{
		ControllerApp:    "orca-ctrl-demo",
		HostApp:          "orca-host-demo",
		HostVolumeSizeGB: -1,
	}); err == nil {
		t.Fatalf("expected error for negative HostVolumeSizeGB")
	}
}

func TestRunFullProvisioningFlowAgainstFakeFlyAndRunner(t *testing.T) {
	t.Parallel()

	var (
		createdApps        []map[string]any
		createdVolumes     []map[string]any
		deployTokenTargets []string
		machineStarted     bool
		machineRestarted   bool
		hostDeployed       bool
		bootstrapEvents    []string
	)

	flyServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/platform/regions":
			_, _ = w.Write([]byte(`{"nearest":"sin","regions":[{"code":"sin","name":"Singapore","deprecated":false}]}`))

		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/restart"):
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/v1/apps/"):
			rest := strings.TrimPrefix(r.URL.Path, "/v1/apps/")
			switch {
			case rest == "orca-ctrl-demo" || rest == "orca-host-demo":
				w.WriteHeader(http.StatusNotFound)
			case rest == "orca-ctrl-demo/volumes" || rest == "orca-host-demo/volumes":
				_, _ = w.Write([]byte(`[]`))
			case rest == "orca-host-demo/machines":
				if !hostDeployed {
					_, _ = w.Write([]byte(`[]`))
					return
				}
				_, _ = w.Write([]byte(`[
					{
						"id": "mach_orca_1",
						"region": "sin",
						"state": "stopped",
						"config": {
							"image": "registry.fly.io/orca-host-demo:v1",
							"mounts": [{"volume": "vol_host_40", "path": "/data"}]
						}
					}
				]`))
			default:
				http.NotFound(w, r)
			}

		case r.Method == http.MethodPost && r.URL.Path == "/v1/apps":
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Fatalf("decode create app: %v", err)
			}
			createdApps = append(createdApps, body)
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"name":"ok"}`))

		case r.Method == http.MethodPost && r.URL.Path == "/v1/apps/orca-ctrl-demo/volumes":
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Fatalf("decode create ctrl volume: %v", err)
			}
			createdVolumes = append(createdVolumes, body)
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":"vol_ctrl_1","name":"controller_data","region":"sin","size_gb":1,"state":"created"}`))

		case r.Method == http.MethodPost && r.URL.Path == "/v1/apps/orca-host-demo/volumes":
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Fatalf("decode create host volume: %v", err)
			}
			createdVolumes = append(createdVolumes, body)
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":"vol_host_40","name":"orca_data","region":"sin","size_gb":40,"state":"created"}`))

		case r.Method == http.MethodPost && r.URL.Path == "/v1/apps/orca-host-demo/machines/mach_orca_1/start":
			machineStarted = true
			w.WriteHeader(http.StatusOK)

		case r.Method == http.MethodPost && r.URL.Path == "/v1/apps/orca-host-demo/machines/mach_orca_1/restart":
			machineRestarted = true
			bootstrapEvents = append(bootstrapEvents, "machine-restart")
			w.WriteHeader(http.StatusOK)

		default:
			http.NotFound(w, r)
		}
	}))
	defer flyServer.Close()

	runner := &fakeRunner{
		handler: func(spec installer.CommandSpec, _ string) (string, string, error) {
			joined := strings.Join(spec.Args, " ")
			if strings.HasPrefix(joined, "tokens create deploy ") {
				for i := 0; i+1 < len(spec.Args); i++ {
					if spec.Args[i] == "-a" {
						deployTokenTargets = append(deployTokenTargets, spec.Args[i+1])
					}
				}
				return "FlyV1 fm2_host_scoped_token\n", "", nil
			}
			if strings.Contains(joined, "deploy ") {
				if !strings.Contains(joined, "--primary-region sin") {
					t.Fatalf("expected fly deploy to use --primary-region sin, got %q", joined)
				}
			}
			if strings.Contains(joined, "deploy ") && strings.Contains(joined, "orca-host-demo") {
				hostDeployed = true
			}
			if strings.Contains(joined, "orca-ide auth status --json") {
				return `{"signedIn":false}`, "", errors.New("exit status 1")
			}
			if strings.Contains(joined, "gh auth setup-git") {
				bootstrapEvents = append(bootstrapEvents, "gh-setup")
			}
			if strings.Contains(joined, "orca-ide pair --mobile --relay --json") {
				bootstrapEvents = append(bootstrapEvents, "orca-pair")
				return `{"pairingUrl":"orca://pair?code=mobile-relay-123","expiresInSeconds":600}`, "", nil
			}
			return "", "", nil
		},
	}

	var outBuf bytes.Buffer
	repoRoot := findRepoRoot(t)
	flyClient := flyapi.NewClient(flyapi.Config{
		APIToken:   "org-secret",
		BaseURL:    flyServer.URL,
		HTTPClient: flyServer.Client(),
	})

	result, err := installer.Run(context.Background(), installer.Dependencies{
		Fly:    flyClient,
		Runner: runner,
		In:     strings.NewReader(""),
		Out:    &outBuf,
	}, installer.Options{
		ControllerApp: "orca-ctrl-demo",
		HostApp:       "orca-host-demo",
		OrgSlug:       "personal",
		Region:        "bom", // triggers fallback to sin
		RepoRoot:      repoRoot,
		GitHubPAT:     "github_pat_scoped_xyz",
	})
	if err != nil {
		t.Fatalf("installer.Run error: %v", err)
	}

	if result.Region != "sin" || result.RegionFallbackFrom != "bom" {
		t.Fatalf("expected region fallback bom -> sin, got %+v", result)
	}
	if len(createdApps) != 2 {
		t.Fatalf("expected 2 created apps, got %d", len(createdApps))
	}
	if len(createdVolumes) != 2 {
		t.Fatalf("expected 2 created volumes, got %d", len(createdVolumes))
	}
	if len(deployTokenTargets) != 1 || deployTokenTargets[0] != "orca-host-demo" {
		t.Fatalf("expected deploy token only for orca-host-demo, got %v", deployTokenTargets)
	}
	if !machineStarted {
		t.Fatalf("expected stopped Orca Host machine to be started for SSH setup")
	}
	if machineRestarted {
		t.Fatalf("expected no Orca Host restart when GH_TOKEN was staged before first deploy")
	}
	wantBootstrapOrder := []string{"gh-setup", "orca-pair"}
	if len(bootstrapEvents) != len(wantBootstrapOrder) {
		t.Fatalf("expected bootstrap order %v, got %v", wantBootstrapOrder, bootstrapEvents)
	}
	for i := range wantBootstrapOrder {
		if bootstrapEvents[i] != wantBootstrapOrder[i] {
			t.Fatalf("expected bootstrap order %v, got %v", wantBootstrapOrder, bootstrapEvents)
		}
	}

	// Verify secrets import on controller app received exact env vars and valid hash.
	var secretStdin string
	var sawAuthLogin, sawGitHubSetup, sawOrcaPair bool
	hostHelperSecretIdx := -1
	hostDeployIdx := -1
	for i, cmd := range runner.commands {
		joined := strings.Join(cmd.Args, " ")
		if cmd.Name == "fly" && strings.Contains(joined, "secrets import --stage -a orca-host-demo") && strings.Contains(cmd.Stdin, "ORCA_HOST_HELPER_TOKEN=") {
			hostHelperSecretIdx = i
		}
		if cmd.Name == "fly" && strings.Contains(joined, "deploy ") && strings.Contains(joined, "--app orca-host-demo") {
			hostDeployIdx = i
		}
		if cmd.Name == "fly" && strings.Contains(joined, "secrets import --stage -a orca-ctrl-demo") {
			secretStdin = cmd.Stdin
		}
		if strings.Contains(joined, "orca-ide auth login") {
			sawAuthLogin = true
			if !cmd.Interactive {
				t.Fatalf("expected orca-ide auth login to run interactively")
			}
		}
		if strings.Contains(joined, "gh auth setup-git") {
			sawGitHubSetup = true
			if strings.Contains(joined, "github_pat_scoped_xyz") {
				t.Fatalf("GitHub PAT must not appear in command args")
			}
			if !strings.Contains(cmd.Stdin, "export GH_TOKEN='github_pat_scoped_xyz'") {
				t.Fatalf("expected GH_TOKEN exported via stdin, got %q", cmd.Stdin)
			}
		}
		if strings.Contains(joined, "orca-ide pair --mobile --relay --json") {
			sawOrcaPair = true
		}
	}

	if secretStdin == "" {
		t.Fatalf("missing fly secrets import command")
	}
	if hostHelperSecretIdx == -1 || hostDeployIdx == -1 || hostHelperSecretIdx > hostDeployIdx {
		t.Fatalf("expected ORCA_HOST_HELPER_TOKEN staged (%d) before host deploy (%d)", hostHelperSecretIdx, hostDeployIdx)
	}
	sum := sha256.Sum256([]byte(result.PairingCode))
	wantHash := hex.EncodeToString(sum[:])
	for _, wantLine := range []string{
		"FLY_API_TOKEN=FlyV1 fm2_host_scoped_token",
		"FLY_HOST_APP=orca-host-demo",
		"FLY_REGION=sin",
		"ORCA_HOST_ID=mach_orca_1",
		"ORCA_VOLUME_ID=vol_host_40",
		"CONTROLLER_PAIRING_SECRET_HASH=" + wantHash,
		"ORCA_HOST_IMAGE=registry.fly.io/orca-host-demo:v1",
	} {
		if !strings.Contains(secretStdin, wantLine) {
			t.Fatalf("secrets stdin missing %q:\n%s", wantLine, secretStdin)
		}
	}

	if !sawAuthLogin || !sawGitHubSetup || !sawOrcaPair {
		t.Fatalf("expected remote setup steps (auth=%v git=%v pair=%v)", sawAuthLogin, sawGitHubSetup, sawOrcaPair)
	}

	output := outBuf.String()
	wantPayload := `{"url":"https://orca-ctrl-demo.fly.dev","code":"` + result.PairingCode + `"}`
	if !strings.Contains(output, wantPayload) {
		t.Fatalf("expected Controller Pairing payload %q in output:\n%s", wantPayload, output)
	}
	if !strings.Contains(output, "orca://pair?code=mobile-relay-123") {
		t.Fatalf("expected Orca Pairing URL in output:\n%s", output)
	}
}

func TestRunReSetupReusesExistingResourcesAndSkipsAuthLoginWhenSignedIn(t *testing.T) {
	t.Parallel()

	flyServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/platform/regions":
			_, _ = w.Write([]byte(`{"regions":[{"code":"sin","deprecated":false}]}`))
		case r.Method == http.MethodGet && r.URL.Path == "/v1/apps/ctrl-existing":
			_, _ = w.Write([]byte(`{"name":"ctrl-existing","hostname":"ctrl-existing.fly.dev"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/v1/apps/host-existing":
			_, _ = w.Write([]byte(`{"name":"host-existing"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/v1/apps/ctrl-existing/volumes":
			_, _ = w.Write([]byte(`[{"id":"vol_c","name":"controller_data","region":"sin","size_gb":1,"state":"created"}]`))
		case r.Method == http.MethodGet && r.URL.Path == "/v1/apps/host-existing/volumes":
			_, _ = w.Write([]byte(`[{"id":"vol_h","name":"orca_data","region":"sin","size_gb":40,"state":"created"}]`))
		case r.Method == http.MethodGet && r.URL.Path == "/v1/apps/host-existing/machines":
			_, _ = w.Write([]byte(`[{"id":"mach_h","region":"sin","state":"started","config":{"image":"img:2","mounts":[{"volume":"vol_h","path":"/data"}]}}]`))
		default:
			t.Fatalf("unexpected Fly API request: %s %s", r.Method, r.URL.Path)
		}
	}))
	defer flyServer.Close()

	runner := &fakeRunner{
		handler: func(spec installer.CommandSpec, _ string) (string, string, error) {
			joined := strings.Join(spec.Args, " ")
			if strings.HasPrefix(joined, "tokens create deploy ") {
				return "FlyV1 fm2_rotated\n", "", nil
			}
			if strings.Contains(joined, "orca-ide auth status --json") {
				return `{"signedIn":true}`, "", nil
			}
			if strings.Contains(joined, "orca-ide pair --mobile --relay --json") {
				return `{"url":"orca://pair?code=relay-re-pair"}`, "", nil
			}
			return "", "", nil
		},
	}

	var outBuf bytes.Buffer
	_, err := installer.Run(context.Background(), installer.Dependencies{
		Fly: flyapi.NewClient(flyapi.Config{
			APIToken:   "org-secret",
			BaseURL:    flyServer.URL,
			HTTPClient: flyServer.Client(),
		}),
		Runner: runner,
		In:     strings.NewReader("\n"), // empty PAT prompt skips GitHub setup
		Out:    &outBuf,
	}, installer.Options{
		ControllerApp: "ctrl-existing",
		HostApp:       "host-existing",
		RepoRoot:      findRepoRoot(t),
	})
	if err != nil {
		t.Fatalf("re-setup Run error: %v", err)
	}

	for _, cmd := range runner.commands {
		joined := strings.Join(cmd.Args, " ")
		if strings.Contains(joined, "orca-ide auth login") {
			t.Fatalf("expected auth login to be skipped when already signed in")
		}
		if strings.Contains(joined, "gh auth setup-git") {
			t.Fatalf("expected GitHub PAT setup to be skipped when empty")
		}
	}
}

func TestRunRetriesOrcaPairingAfterHostRestart(t *testing.T) {
	t.Parallel()

	flyServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/platform/regions":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"Regions": []map[string]any{{"code": "sin", "name": "Singapore"}},
			})
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/volumes"):
			volName := "orca_data"
			if strings.Contains(r.URL.Path, "ctrl-") {
				volName = "controller_data"
			}
			_ = json.NewEncoder(w).Encode([]map[string]any{{
				"id":         "vol-1",
				"name":       volName,
				"region":     "sin",
				"state":      "created",
				"attached":   true,
				"size_gb":    5,
				"created_at": "2026-01-01T00:00:00Z",
			}})
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/machines"):
			_ = json.NewEncoder(w).Encode([]map[string]any{{
				"id":    "mach-host-1",
				"state": "started",
				"config": map[string]any{
					"image":  "registry.fly.io/host:v1",
					"mounts": []map[string]any{{"volume": "vol-1"}},
				},
			}})
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/restart"):
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/restart"):
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/v1/apps/"):
			name := strings.TrimPrefix(r.URL.Path, "/v1/apps/")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":   "app-" + name,
				"name": name,
			})
		default:
			t.Fatalf("unexpected Fly API request: %s %s", r.Method, r.URL.Path)
		}
	}))
	defer flyServer.Close()

	pairAttempts := 0
	runner := &fakeRunner{
		handler: func(spec installer.CommandSpec, _ string) (string, string, error) {
			joined := strings.Join(spec.Args, " ")
			if strings.HasPrefix(joined, "tokens create deploy ") {
				return "FlyV1 fm2_token\n", "", nil
			}
			if strings.Contains(joined, "orca-ide auth status --json") {
				return `{"signedIn":true}`, "", nil
			}
			if strings.Contains(joined, "orca-ide pair --mobile --relay --json") {
				pairAttempts++
				if pairAttempts < 3 {
					return "", "Connecting to fdaa::2...", errors.New("exit status 1")
				}
				return `{"url":"orca://pair?code=after-restart"}`, "", nil
			}
			return "", "", nil
		},
	}

	var outBuf bytes.Buffer
	res, err := installer.Run(context.Background(), installer.Dependencies{
		Fly: flyapi.NewClient(flyapi.Config{
			APIToken:   "org-secret",
			BaseURL:    flyServer.URL,
			HTTPClient: flyServer.Client(),
		}),
		Runner:        runner,
		In:            strings.NewReader(""),
		Out:           &outBuf,
		RetryInterval: time.Millisecond,
	}, installer.Options{
		ControllerApp: "ctrl-retry",
		HostApp:       "host-retry",
		RepoRoot:      findRepoRoot(t),
		GitHubPAT:     "github_pat_test",
	})
	if err != nil {
		t.Fatalf("Run failed: %v", err)
	}
	if pairAttempts != 3 {
		t.Fatalf("expected 3 pairing attempts after restart, got %d", pairAttempts)
	}
	if res.OrcaPairingURL != "orca://pair?code=after-restart" {
		t.Fatalf("unexpected pairing URL %q", res.OrcaPairingURL)
	}
}

func TestRunAppliesConfigurationWhenManifestProvided(t *testing.T) {
	t.Parallel()

	flyServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/platform/regions":
			_, _ = w.Write([]byte(`{"regions":[{"code":"sin","deprecated":false}]}`))
		case r.Method == http.MethodGet && r.URL.Path == "/v1/apps/ctrl-config":
			_, _ = w.Write([]byte(`{"name":"ctrl-config","hostname":"ctrl-config.fly.dev"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/v1/apps/host-config":
			_, _ = w.Write([]byte(`{"name":"host-config"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/v1/apps/ctrl-config/volumes":
			_, _ = w.Write([]byte(`[{"id":"vol_c","name":"controller_data","region":"sin","size_gb":1,"state":"created"}]`))
		case r.Method == http.MethodGet && r.URL.Path == "/v1/apps/host-config/volumes":
			_, _ = w.Write([]byte(`[{"id":"vol_h","name":"orca_data","region":"sin","size_gb":40,"state":"created"}]`))
		case r.Method == http.MethodGet && r.URL.Path == "/v1/apps/host-config/machines":
			_, _ = w.Write([]byte(`[{"id":"mach_h","region":"sin","state":"started","config":{"image":"img:1","mounts":[{"volume":"vol_h","path":"/data"}]}}]`))
		default:
			t.Fatalf("unexpected Fly API request: %s %s", r.Method, r.URL.Path)
		}
	}))
	defer flyServer.Close()

	runner := &fakeRunner{
		handler: func(spec installer.CommandSpec, _ string) (string, string, error) {
			joined := strings.Join(spec.Args, " ")
			if strings.HasPrefix(joined, "tokens create deploy ") {
				return "FlyV1 fm2_host\n", "", nil
			}
			return "", "", nil
		},
	}

	parsed, err := manifest.Parse([]byte(`version: "1"
configuration:
  git:
    name: "Sriram R"
    email: "sriram@example.invalid"
  dotfiles: "https://github.com/owner/dotfiles"
`))
	if err != nil {
		t.Fatalf("manifest.Parse error: %v", err)
	}

	var outBuf bytes.Buffer
	if _, err := installer.Run(context.Background(), installer.Dependencies{
		Fly: flyapi.NewClient(flyapi.Config{
			APIToken:   "org-secret",
			BaseURL:    flyServer.URL,
			HTTPClient: flyServer.Client(),
		}),
		Runner: runner,
		In:     strings.NewReader(""),
		Out:    &outBuf,
	}, installer.Options{
		ControllerApp:     "ctrl-config",
		HostApp:           "host-config",
		RepoRoot:          findRepoRoot(t),
		SkipHostBootstrap: true,
		Manifest:          &parsed,
	}); err != nil {
		t.Fatalf("installer.Run error: %v", err)
	}

	var appliedScript string
	for _, cmd := range runner.commands {
		joined := strings.Join(cmd.Args, " ")
		if strings.Contains(joined, "ssh console") && strings.Contains(joined, "-a host-config") {
			appliedScript = joined
		}
	}
	if appliedScript == "" {
		t.Fatalf("expected a fly ssh console command applying Configuration to the Orca Host")
	}
	for _, want := range []string{
		"git config --global user.name",
		"Sriram R",
		"git config --global user.email",
		"sriram@example.invalid",
		"git clone",
		"https://github.com/owner/dotfiles",
		"$HOME/.dotfiles",
	} {
		if !strings.Contains(appliedScript, want) {
			t.Fatalf("applied Configuration script missing %q:\n%s", want, appliedScript)
		}
	}
}

func TestRunSkipsConfigurationWhenManifestNil(t *testing.T) {
	t.Parallel()

	flyServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/platform/regions":
			_, _ = w.Write([]byte(`{"regions":[{"code":"sin","deprecated":false}]}`))
		case r.Method == http.MethodGet && r.URL.Path == "/v1/apps/ctrl-none":
			_, _ = w.Write([]byte(`{"name":"ctrl-none","hostname":"ctrl-none.fly.dev"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/v1/apps/host-none":
			_, _ = w.Write([]byte(`{"name":"host-none"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/v1/apps/ctrl-none/volumes":
			_, _ = w.Write([]byte(`[{"id":"vol_c","name":"controller_data","region":"sin","size_gb":1,"state":"created"}]`))
		case r.Method == http.MethodGet && r.URL.Path == "/v1/apps/host-none/volumes":
			_, _ = w.Write([]byte(`[{"id":"vol_h","name":"orca_data","region":"sin","size_gb":40,"state":"created"}]`))
		case r.Method == http.MethodGet && r.URL.Path == "/v1/apps/host-none/machines":
			_, _ = w.Write([]byte(`[{"id":"mach_h","region":"sin","state":"started","config":{"image":"img:1","mounts":[{"volume":"vol_h","path":"/data"}]}}]`))
		default:
			t.Fatalf("unexpected Fly API request: %s %s", r.Method, r.URL.Path)
		}
	}))
	defer flyServer.Close()

	runner := &fakeRunner{
		handler: func(spec installer.CommandSpec, _ string) (string, string, error) {
			joined := strings.Join(spec.Args, " ")
			if strings.HasPrefix(joined, "tokens create deploy ") {
				return "FlyV1 fm2_host\n", "", nil
			}
			return "", "", nil
		},
	}

	var outBuf bytes.Buffer
	if _, err := installer.Run(context.Background(), installer.Dependencies{
		Fly: flyapi.NewClient(flyapi.Config{
			APIToken:   "org-secret",
			BaseURL:    flyServer.URL,
			HTTPClient: flyServer.Client(),
		}),
		Runner: runner,
		In:     strings.NewReader(""),
		Out:    &outBuf,
	}, installer.Options{
		ControllerApp:     "ctrl-none",
		HostApp:           "host-none",
		RepoRoot:          findRepoRoot(t),
		SkipHostBootstrap: true,
	}); err != nil {
		t.Fatalf("installer.Run error: %v", err)
	}

	for _, cmd := range runner.commands {
		joined := strings.Join(cmd.Args, " ")
		if strings.Contains(joined, "git config --global") {
			t.Fatalf("expected no Configuration application without a manifest, got %q", joined)
		}
	}
}

func TestRunSyncsHostSecretsWithoutPromptingForGitHubPAT(t *testing.T) {
	t.Parallel()

	flyServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/platform/regions":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"Regions": []map[string]any{{"code": "sin", "name": "Singapore"}},
			})
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/volumes"):
			volName := "orca_data"
			if strings.Contains(r.URL.Path, "ctrl-") {
				volName = "controller_data"
			}
			_ = json.NewEncoder(w).Encode([]map[string]any{{
				"id":         "vol-1",
				"name":       volName,
				"region":     "sin",
				"state":      "created",
				"attached":   true,
				"size_gb":    5,
				"created_at": "2026-01-01T00:00:00Z",
			}})
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/machines"):
			_ = json.NewEncoder(w).Encode([]map[string]any{{
				"id":    "mach-host-1",
				"state": "started",
				"config": map[string]any{
					"image":  "registry.fly.io/host:v1",
					"mounts": []map[string]any{{"volume": "vol-1"}},
				},
			}})
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/restart"):
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/v1/apps/"):
			name := strings.TrimPrefix(r.URL.Path, "/v1/apps/")
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "app-" + name, "name": name})
		default:
			t.Fatalf("unexpected Fly API request: %s %s", r.Method, r.URL.Path)
		}
	}))
	defer flyServer.Close()

	runner := &fakeRunner{
		handler: func(spec installer.CommandSpec, _ string) (string, string, error) {
			joined := strings.Join(spec.Args, " ")
			if strings.HasPrefix(joined, "tokens create deploy ") {
				return "FlyV1 fm2_token\n", "", nil
			}
			if strings.Contains(joined, "orca-ide auth status --json") {
				return `{"signedIn":true}`, "", nil
			}
			if strings.Contains(joined, "orca-ide pair --mobile --relay --json") {
				return `{"url":"orca://pair?code=ok"}`, "", nil
			}
			return "", "", nil
		},
	}

	var outBuf bytes.Buffer
	_, err := installer.Run(context.Background(), installer.Dependencies{
		Fly: flyapi.NewClient(flyapi.Config{
			APIToken:   "org-secret",
			BaseURL:    flyServer.URL,
			HTTPClient: flyServer.Client(),
		}),
		Runner:        runner,
		In:            strings.NewReader(""),
		Out:           &outBuf,
		RetryInterval: time.Millisecond,
	}, installer.Options{
		ControllerApp: "ctrl-secrets",
		HostApp:       "host-secrets",
		RepoRoot:      findRepoRoot(t),
		HostSecrets: map[string]string{
			"ANTHROPIC_API_KEY": "sk-ant-test",
			"GH_TOKEN":          "github_pat_from_manifest",
		},
	})
	if err != nil {
		t.Fatalf("Run failed: %v", err)
	}

	if strings.Contains(outBuf.String(), "Enter fine-grained GitHub PAT") {
		t.Fatalf("expected no GitHub PAT prompt when GH_TOKEN is already in HostSecrets:\n%s", outBuf.String())
	}

	var sawLiveSecretsImport, sawHostStateEnv bool
	for _, cmd := range runner.commands {
		joined := strings.Join(cmd.Args, " ")
		if cmd.Name == "fly" && joined == "secrets import -a host-secrets" {
			sawLiveSecretsImport = true
			if !strings.Contains(cmd.Stdin, "ANTHROPIC_API_KEY=sk-ant-test") ||
				!strings.Contains(cmd.Stdin, "GH_TOKEN=github_pat_from_manifest") {
				t.Fatalf("unexpected live secrets stdin: %q", cmd.Stdin)
			}
		}
		if strings.Contains(joined, "gh auth setup-git") {
			sawHostStateEnv = true
			if !strings.Contains(cmd.Stdin, "export ANTHROPIC_API_KEY='sk-ant-test'") ||
				!strings.Contains(cmd.Stdin, "export GH_TOKEN='github_pat_from_manifest'") {
				t.Fatalf("unexpected Host State env stdin: %q", cmd.Stdin)
			}
		}
	}
	if !sawLiveSecretsImport {
		t.Fatal("expected fly secrets import -a host-secrets for existing host")
	}
	if !sawHostStateEnv {
		t.Fatal("expected secrets exported to /data/home/.config/orca-host/env")
	}
}

func TestRunParsesNestedOrcaPairingJSONWithoutDumpingRawQR(t *testing.T) {
	t.Parallel()

	flyServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/platform/regions":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"Regions": []map[string]any{{"code": "sin", "name": "Singapore"}},
			})
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/volumes"):
			volName := "orca_data"
			if strings.Contains(r.URL.Path, "ctrl-") {
				volName = "controller_data"
			}
			_ = json.NewEncoder(w).Encode([]map[string]any{{
				"id":         "vol-1",
				"name":       volName,
				"region":     "sin",
				"state":      "created",
				"attached":   true,
				"size_gb":    5,
				"created_at": "2026-01-01T00:00:00Z",
			}})
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/machines"):
			_ = json.NewEncoder(w).Encode([]map[string]any{{
				"id":    "mach-host-1",
				"state": "started",
				"config": map[string]any{
					"image":  "registry.fly.io/host:v1",
					"mounts": []map[string]any{{"volume": "vol-1"}},
				},
			}})
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/v1/apps/"):
			name := strings.TrimPrefix(r.URL.Path, "/v1/apps/")
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "app-" + name, "name": name})
		default:
			t.Fatalf("unexpected Fly API request: %s %s", r.Method, r.URL.Path)
		}
	}))
	defer flyServer.Close()

	runner := &fakeRunner{
		handler: func(spec installer.CommandSpec, _ string) (string, string, error) {
			joined := strings.Join(spec.Args, " ")
			if strings.HasPrefix(joined, "tokens create deploy ") {
				return "FlyV1 fm2_token\n", "", nil
			}
			if strings.Contains(joined, "orca-ide auth status --json") {
				return `{"signedIn":true}`, "", nil
			}
			if strings.Contains(joined, "orca-ide pair --mobile --relay --json") {
				return "notice: creating offer\n" + `{"ok":true,"result":{"available":true,"scope":"mobile","pairingUrl":"orca://pair?code=nested-relay","qr":"HUGE_ORCA_QR"}}`, "", nil
			}
			return "", "", nil
		},
	}

	var outBuf bytes.Buffer
	res, err := installer.Run(context.Background(), installer.Dependencies{
		Fly: flyapi.NewClient(flyapi.Config{
			APIToken:   "org-secret",
			BaseURL:    flyServer.URL,
			HTTPClient: flyServer.Client(),
		}),
		Runner: runner,
		In:     strings.NewReader("\n"),
		Out:    &outBuf,
	}, installer.Options{
		ControllerApp: "ctrl-nested",
		HostApp:       "host-nested",
		RepoRoot:      findRepoRoot(t),
	})
	if err != nil {
		t.Fatalf("Run failed: %v", err)
	}
	if res.OrcaPairingURL != "orca://pair?code=nested-relay" {
		t.Fatalf("OrcaPairingURL = %q, want %q", res.OrcaPairingURL, "orca://pair?code=nested-relay")
	}
	rendered := outBuf.String()
	if !strings.Contains(rendered, "Orca Pairing URL: orca://pair?code=nested-relay") {
		t.Fatalf("expected Orca Pairing URL in output:\n%s", rendered)
	}
	if strings.Contains(rendered, "HUGE_ORCA_QR") || strings.Contains(rendered, `"pairingUrl"`) {
		t.Fatalf("expected compact QR without raw JSON or orca qr dump:\n%s", rendered)
	}
}

func TestExecRunnerExecutesSubprocessWithStdin(t *testing.T) {
	t.Parallel()

	runner := installer.ExecRunner{}
	stdout, stderr, err := runner.Run(context.Background(), installer.CommandSpec{
		Name:  "sh",
		Args:  []string{"-c", "cat"},
		Stdin: strings.NewReader("hello-setup"),
	})
	if err != nil {
		t.Fatalf("ExecRunner.Run error: %v (stderr=%q)", err, stderr)
	}
	if stdout != "hello-setup" {
		t.Fatalf("expected stdout %q, got %q", "hello-setup", stdout)
	}
}

func TestRunSkipsGitHubPATPromptOnExistingHostAndSetsAutoSleep(t *testing.T) {
	t.Parallel()

	flyServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/platform/regions":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"Regions": []map[string]any{{"code": "sin", "name": "Singapore"}},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/v1/apps/ctrl-existing":
			_ = json.NewEncoder(w).Encode(map[string]any{"name": "ctrl-existing", "hostname": "ctrl-existing.fly.dev"})
		case r.Method == http.MethodGet && r.URL.Path == "/v1/apps/host-existing":
			_ = json.NewEncoder(w).Encode(map[string]any{"name": "host-existing"})
		case r.Method == http.MethodGet && r.URL.Path == "/v1/apps/ctrl-existing/volumes":
			_ = json.NewEncoder(w).Encode([]map[string]any{{"id": "vol_c", "name": "controller_data", "region": "sin", "size_gb": 1}})
		case r.Method == http.MethodGet && r.URL.Path == "/v1/apps/host-existing/volumes":
			_ = json.NewEncoder(w).Encode([]map[string]any{{"id": "vol_h", "name": "orca_data", "region": "sin", "size_gb": 5}})
		case r.Method == http.MethodGet && r.URL.Path == "/v1/apps/host-existing/machines":
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{"id": "mach_existing", "state": "started", "config": map[string]any{"mounts": []map[string]any{{"volume": "vol_h"}}}},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer flyServer.Close()

	runner := &fakeRunner{
		handler: func(spec installer.CommandSpec, _ string) (string, string, error) {
			joined := strings.Join(spec.Args, " ")
			if spec.Name == "fly" && strings.Contains(joined, "tokens create deploy") {
				return "FlyV1 tok", "", nil
			}
			if strings.Contains(joined, "orca-ide pair --mobile --relay --json") {
				return `{"url":"orca://pair?code=ok"}`, "", nil
			}
			return "", "", nil
		},
	}

	autoSleep := 25
	var outBuf bytes.Buffer
	_, err := installer.Run(context.Background(), installer.Dependencies{
		Fly: flyapi.NewClient(flyapi.Config{
			APIToken:   "org-secret",
			BaseURL:    flyServer.URL,
			HTTPClient: flyServer.Client(),
		}),
		Runner:        runner,
		In:            strings.NewReader(""),
		Out:           &outBuf,
		RetryInterval: time.Millisecond,
	}, installer.Options{
		ControllerApp: "ctrl-existing",
		HostApp:       "host-existing",
		RepoRoot:      findRepoRoot(t),
		Manifest: &manifest.Manifest{
			Version: "1",
			Configuration: &manifest.Configuration{
				Git:              &manifest.GitIdentity{Name: "Ada", Email: "ada@example.invalid"},
				AutoSleepMinutes: &autoSleep,
			},
		},
	})
	if err != nil {
		t.Fatalf("Run failed: %v", err)
	}

	if strings.Contains(outBuf.String(), "Enter fine-grained GitHub PAT") {
		t.Fatalf("expected no GitHub PAT prompt on existing host:\n%s", outBuf.String())
	}

	var sawAutoSleepSecret bool
	for _, cmd := range runner.commands {
		joined := strings.Join(cmd.Args, " ")
		if cmd.Name == "fly" && joined == "secrets import -a host-existing" {
			if strings.Contains(cmd.Stdin, "ORCA_AUTO_SLEEP_MINUTES=25") {
				sawAutoSleepSecret = true
			}
		}
		if strings.Contains(joined, "/data/home/.config/orca-host/env") && strings.Contains(joined, "cat >") {
			t.Fatalf("expected /data/home/.config/orca-host/env not to be overwritten when no credential secrets were passed")
		}
	}
	if !sawAutoSleepSecret {
		t.Fatal("expected ORCA_AUTO_SLEEP_MINUTES=25 in fly secrets import -a host-existing")
	}
}

func findRepoRoot(t *testing.T) string {
	t.Helper()
	return "../../"
}
