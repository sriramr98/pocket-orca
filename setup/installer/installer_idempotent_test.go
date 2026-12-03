package installer_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hosted-orca/setup/flyapi"
	"github.com/hosted-orca/setup/installer"
	"github.com/hosted-orca/setup/manifest"
)

// fakeFly is a minimal FlyClient fake for exercising the install orchestration
// seam without live Fly.io credentials.
type fakeFly struct {
	ctrlApp    flyapi.App
	hostApp    flyapi.App
	ctrlVol    flyapi.Volume
	hostVol    flyapi.Volume
	machinesFn func() []flyapi.Machine
	startedIDs []string
}

func (f *fakeFly) ResolveRegion(_ context.Context, _ string) (flyapi.RegionResolution, error) {
	return flyapi.RegionResolution{Region: "sin"}, nil
}

func (f *fakeFly) EnsureApp(_ context.Context, req flyapi.EnsureAppRequest) (flyapi.App, error) {
	switch req.Name {
	case f.ctrlApp.Name:
		return f.ctrlApp, nil
	case f.hostApp.Name:
		return f.hostApp, nil
	}
	return flyapi.App{Name: req.Name}, nil
}

func (f *fakeFly) EnsureVolume(_ context.Context, appName string, _ flyapi.CreateVolumeRequest) (flyapi.Volume, error) {
	if appName == f.ctrlApp.Name {
		return f.ctrlVol, nil
	}
	return f.hostVol, nil
}

func (f *fakeFly) ListMachines(_ context.Context, _ string) ([]flyapi.Machine, error) {
	if f.machinesFn != nil {
		return f.machinesFn(), nil
	}
	return nil, nil
}

func (f *fakeFly) StartMachine(_ context.Context, _, machineID string) error {
	f.startedIDs = append(f.startedIDs, machineID)
	return nil
}

func (f *fakeFly) RestartMachine(_ context.Context, _, _ string) error {
	return nil
}

func toolchainManifest(t *testing.T) manifest.Manifest {
	t.Helper()
	m, err := manifest.Parse([]byte(`version: "1"
toolchain:
  languages:
    go: "1.27.1"
configuration:
  git:
    name: "Sriram R"
    email: "sriram@example.invalid"
`))
	if err != nil {
		t.Fatalf("manifest.Parse error: %v", err)
	}
	return m
}

func existingMachine() flyapi.Machine {
	return flyapi.Machine{
		ID:        "mach_h",
		Region:    "sin",
		State:     "started",
		Image:     "registry.fly.io/host:1",
		VolumeIDs: []string{"vol_h"},
	}
}

func runWithManifest(t *testing.T, fly installer.FlyClient, runner installer.CommandRunner, m *manifest.Manifest) (string, []recordedCommand) {
	t.Helper()
	var out bytes.Buffer
	_, err := installer.Run(context.Background(), installer.Dependencies{
		Fly:    fly,
		Runner: runner,
		In:     strings.NewReader(""),
		Out:    &out,
	}, installer.Options{
		ControllerApp:     "ctrl-app",
		HostApp:           "host-app",
		RepoRoot:          findRepoRoot(t),
		SkipHostBootstrap: true,
		Manifest:          m,
	})
	if err != nil {
		t.Fatalf("installer.Run error: %v", err)
	}
	return out.String(), nil
}

func deployCommands(cmds []recordedCommand) []string {
	var out []string
	for _, c := range cmds {
		joined := strings.Join(c.Args, " ")
		if c.Name == "fly" && strings.HasPrefix(joined, "deploy ") {
			out = append(out, joined)
		}
	}
	return out
}

func TestRunBuildsHostAndPersistsFingerprintOnFirstToolchainRun(t *testing.T) {
	t.Parallel()

	m := toolchainManifest(t)

	hostDeployed := false
	fly := &fakeFly{
		ctrlApp: flyapi.App{Name: "ctrl-app", Hostname: "ctrl-app.fly.dev"},
		hostApp: flyapi.App{Name: "host-app"},
		ctrlVol: flyapi.Volume{ID: "vol_c", Name: "controller_data", Region: "sin", SizeGB: 1, State: "created"},
		hostVol: flyapi.Volume{ID: "vol_h", Name: "orca_data", Region: "sin", SizeGB: 40, State: "created"},
		machinesFn: func() []flyapi.Machine {
			if !hostDeployed {
				return nil // first run: no machine yet
			}
			return []flyapi.Machine{existingMachine()}
		},
	}

	runner := &fakeRunner{
		handler: func(spec installer.CommandSpec, _ string) (string, string, error) {
			joined := strings.Join(spec.Args, " ")
			if strings.HasPrefix(joined, "tokens create deploy ") {
				return "FlyV1 fm2_host\n", "", nil
			}
			if strings.HasPrefix(joined, "deploy ") && strings.Contains(joined, "--app host-app") {
				hostDeployed = true
			}
			return "", "", nil
		},
	}

	out, _ := runWithManifest(t, fly, runner, &m)

	if !hostDeployed {
		t.Fatalf("expected the Orca Host to be deployed on first toolchain run")
	}
	if !strings.Contains(out, "Built Orca Host image") {
		t.Fatalf("expected \"Built Orca Host image\" feedback, got:\n%s", out)
	}

	// The fingerprint must be persisted to Host State after the successful deploy.
	expectedFP := m.ToolchainFingerprint()
	var wroteFingerprint bool
	for _, c := range runner.commands {
		joined := strings.Join(c.Args, " ")
		if strings.Contains(joined, "toolchain-fingerprint") && strings.Contains(joined, expectedFP) {
			wroteFingerprint = true
		}
	}
	if !wroteFingerprint {
		t.Fatalf("expected the toolchain fingerprint %q to be persisted to Host State", expectedFP)
	}
}

func TestRunSkipsHostRebuildWhenToolchainUnchanged(t *testing.T) {
	t.Parallel()

	m := toolchainManifest(t)
	persisted := m.ToolchainFingerprint()

	fly := &fakeFly{
		ctrlApp: flyapi.App{Name: "ctrl-app", Hostname: "ctrl-app.fly.dev"},
		hostApp: flyapi.App{Name: "host-app"},
		ctrlVol: flyapi.Volume{ID: "vol_c", Name: "controller_data", Region: "sin", SizeGB: 1, State: "created"},
		hostVol: flyapi.Volume{ID: "vol_h", Name: "orca_data", Region: "sin", SizeGB: 40, State: "created"},
		machinesFn: func() []flyapi.Machine {
			return []flyapi.Machine{existingMachine()}
		},
	}

	runner := &fakeRunner{
		handler: func(spec installer.CommandSpec, _ string) (string, string, error) {
			joined := strings.Join(spec.Args, " ")
			if strings.HasPrefix(joined, "tokens create deploy ") {
				return "FlyV1 fm2_host\n", "", nil
			}
			if strings.Contains(joined, "cat /data/home/.config/orca-host/toolchain-fingerprint") {
				return persisted + "\n", "", nil // already applied
			}
			return "", "", nil
		},
	}

	out, _ := runWithManifest(t, fly, runner, &m)

	hostDeploys := deployCommands(runner.commands)
	for _, d := range hostDeploys {
		if strings.Contains(d, "--app host-app") {
			t.Fatalf("expected no Orca Host rebuild when toolchain is unchanged, got deploy %q", d)
		}
	}
	if !strings.Contains(out, "skipped rebuild") {
		t.Fatalf("expected \"skipped rebuild\" feedback, got:\n%s", out)
	}

	// Configuration is still re-injected over the SSH control path.
	var configApplied bool
	for _, c := range runner.commands {
		if strings.Contains(strings.Join(c.Args, " "), "git config --global user.name") {
			configApplied = true
		}
	}
	if !configApplied {
		t.Fatalf("expected Configuration to be re-injected even when the image is skipped")
	}
}

func TestRunSkipsHostRebuildWhenManifestHasNoToolchain(t *testing.T) {
	t.Parallel()

	m, err := manifest.Parse([]byte(`version: "1"
configuration:
  git:
    name: "Sriram R"
    email: "sriram@example.invalid"
`))
	if err != nil {
		t.Fatalf("manifest.Parse error: %v", err)
	}

	fly := &fakeFly{
		ctrlApp: flyapi.App{Name: "ctrl-app", Hostname: "ctrl-app.fly.dev"},
		hostApp: flyapi.App{Name: "host-app"},
		ctrlVol: flyapi.Volume{ID: "vol_c", Name: "controller_data", Region: "sin", SizeGB: 1, State: "created"},
		hostVol: flyapi.Volume{ID: "vol_h", Name: "orca_data", Region: "sin", SizeGB: 40, State: "created"},
		machinesFn: func() []flyapi.Machine {
			return []flyapi.Machine{existingMachine()}
		},
	}

	runner := &fakeRunner{
		handler: func(spec installer.CommandSpec, _ string) (string, string, error) {
			if strings.HasPrefix(strings.Join(spec.Args, " "), "tokens create deploy ") {
				return "FlyV1 fm2_host\n", "", nil
			}
			return "", "", nil
		},
	}

	out, _ := runWithManifest(t, fly, runner, &m)

	for _, d := range deployCommands(runner.commands) {
		if strings.Contains(d, "--app host-app") {
			t.Fatalf("expected no Orca Host rebuild when the manifest has no toolchain, got deploy %q", d)
		}
	}
	if !strings.Contains(out, "skipped rebuild") {
		t.Fatalf("expected \"skipped rebuild\" feedback, got:\n%s", out)
	}

	var configApplied bool
	for _, c := range runner.commands {
		if strings.Contains(strings.Join(c.Args, " "), "git config --global user.name") {
			configApplied = true
		}
	}
	if !configApplied {
		t.Fatalf("expected Configuration to be re-injected when the manifest has no toolchain")
	}
}

func TestRunBakesToolchainIntoGeneratedDockerfile(t *testing.T) {
	t.Parallel()

	m := toolchainManifest(t)

	var generatedDockerfile string
	hostDeployed := false
	fly := &fakeFly{
		ctrlApp: flyapi.App{Name: "ctrl-app", Hostname: "ctrl-app.fly.dev"},
		hostApp: flyapi.App{Name: "host-app"},
		ctrlVol: flyapi.Volume{ID: "vol_c", Name: "controller_data", Region: "sin", SizeGB: 1, State: "created"},
		hostVol: flyapi.Volume{ID: "vol_h", Name: "orca_data", Region: "sin", SizeGB: 40, State: "created"},
		machinesFn: func() []flyapi.Machine {
			if !hostDeployed {
				return nil
			}
			return []flyapi.Machine{existingMachine()}
		},
	}

	runner := &fakeRunner{
		handler: func(spec installer.CommandSpec, _ string) (string, string, error) {
			joined := strings.Join(spec.Args, " ")
			if strings.HasPrefix(joined, "tokens create deploy ") {
				return "FlyV1 fm2_host\n", "", nil
			}
			if strings.HasPrefix(joined, "deploy ") && strings.Contains(joined, "--app host-app") {
				configPath := argAfter(spec.Args, "--config")
				if configPath == "" {
					return "", "", errors.New("host deploy missing --config")
				}
				rendered, err := os.ReadFile(configPath)
				if err != nil {
					return "", "", err
				}
				dockerfile := dockerfileNameInTOML(string(rendered))
				content, err := os.ReadFile(filepath.Join(filepath.Dir(configPath), dockerfile))
				if err != nil {
					return "", "", err
				}
				generatedDockerfile = string(content)
				hostDeployed = true
			}
			return "", "", nil
		},
	}

	runWithManifest(t, fly, runner, &m)

	if !hostDeployed {
		t.Fatalf("expected the Orca Host to be deployed on first toolchain run")
	}
	for _, want := range []string{
		"RUN curl -fsSL https://mise.run",
		"RUN mise install go@1.27.1",
	} {
		if !strings.Contains(generatedDockerfile, want) {
			t.Fatalf("generated Dockerfile missing %q:\n%s", want, generatedDockerfile)
		}
	}
	if !strings.Contains(generatedDockerfile, "COPY entrypoint.sh") {
		t.Fatalf("generated Dockerfile should still contain the base layers:\n%s", generatedDockerfile)
	}
}

func argAfter(args []string, flag string) string {
	for i := 0; i+1 < len(args); i++ {
		if args[i] == flag {
			return args[i+1]
		}
	}
	return ""
}

func dockerfileNameInTOML(rendered string) string {
	const marker = `dockerfile = "`
	idx := strings.Index(rendered, marker)
	if idx < 0 {
		return ""
	}
	rest := rendered[idx+len(marker):]
	end := strings.Index(rest, `"`)
	if end < 0 {
		return ""
	}
	return rest[:end]
}

func TestRunRebuildsHostWhenToolchainChanged(t *testing.T) {
	t.Parallel()

	m := toolchainManifest(t)
	persisted := "deadbeef" // different from m.ToolchainFingerprint()

	hostDeployed := false
	fly := &fakeFly{
		ctrlApp: flyapi.App{Name: "ctrl-app", Hostname: "ctrl-app.fly.dev"},
		hostApp: flyapi.App{Name: "host-app"},
		ctrlVol: flyapi.Volume{ID: "vol_c", Name: "controller_data", Region: "sin", SizeGB: 1, State: "created"},
		hostVol: flyapi.Volume{ID: "vol_h", Name: "orca_data", Region: "sin", SizeGB: 40, State: "created"},
		machinesFn: func() []flyapi.Machine {
			return []flyapi.Machine{existingMachine()}
		},
	}

	runner := &fakeRunner{
		handler: func(spec installer.CommandSpec, _ string) (string, string, error) {
			joined := strings.Join(spec.Args, " ")
			if strings.HasPrefix(joined, "tokens create deploy ") {
				return "FlyV1 fm2_host\n", "", nil
			}
			if strings.Contains(joined, "cat /data/home/.config/orca-host/toolchain-fingerprint") {
				return persisted + "\n", "", nil
			}
			if strings.HasPrefix(joined, "deploy ") && strings.Contains(joined, "--app host-app") {
				hostDeployed = true
			}
			return "", "", nil
		},
	}

	out, _ := runWithManifest(t, fly, runner, &m)

	if !hostDeployed {
		t.Fatalf("expected the Orca Host to be rebuilt when the toolchain changed")
	}
	if !strings.Contains(out, "Rebuilt Orca Host image") {
		t.Fatalf("expected \"Rebuilt Orca Host image\" feedback, got:\n%s", out)
	}

	expectedFP := m.ToolchainFingerprint()
	var wroteFingerprint bool
	for _, c := range runner.commands {
		if strings.Contains(strings.Join(c.Args, " "), expectedFP) {
			wroteFingerprint = true
		}
	}
	if !wroteFingerprint {
		t.Fatalf("expected the new toolchain fingerprint %q to be persisted after rebuild", expectedFP)
	}
}
