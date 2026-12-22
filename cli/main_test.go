package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hosted-orca/cli/config"
	"github.com/hosted-orca/cli/flyapi"
	"github.com/hosted-orca/cli/installer"
	"github.com/hosted-orca/cli/manifest"
	"github.com/hosted-orca/cli/userconfig"
)

type fakeRunner struct {
	calls []installer.CommandSpec
}

func (f *fakeRunner) Run(_ context.Context, spec installer.CommandSpec) (string, string, error) {
	f.calls = append(f.calls, spec)
	if spec.Name == "fly" && len(spec.Args) > 0 {
		switch spec.Args[0] {
		case "tokens":
			return "FlyV1 test-deploy-token", "", nil
		}
	}
	return "", "", nil
}

type fakeFly struct {
	machines []flyapi.Machine
	started  []string
	deploy   bool
}

func (f *fakeFly) ResolveRegion(_ context.Context, preferred string) (flyapi.RegionResolution, error) {
	if preferred == "" {
		preferred = "sin"
	}
	return flyapi.RegionResolution{Region: preferred}, nil
}

func (f *fakeFly) EnsureApp(_ context.Context, req flyapi.EnsureAppRequest) (flyapi.App, error) {
	return flyapi.App{
		Name:     req.Name,
		Hostname: req.Name + ".fly.dev",
		Created:  true,
	}, nil
}

func (f *fakeFly) EnsureVolume(_ context.Context, _ string, req flyapi.CreateVolumeRequest) (flyapi.Volume, error) {
	return flyapi.Volume{ID: "vol-" + req.Name}, nil
}

func (f *fakeFly) ListMachines(_ context.Context, appName string) ([]flyapi.Machine, error) {
	if f.deploy && strings.HasSuffix(appName, "-host") && len(f.machines) == 0 {
		// Before deploy, simulate no machine; after fly deploy runs, fakeRunner sees deploy.
		return nil, nil
	}
	if len(f.machines) == 0 {
		return nil, nil
	}
	return f.machines, nil
}

func (f *fakeFly) StartMachine(_ context.Context, _ string, machineID string) error {
	f.started = append(f.started, machineID)
	return nil
}

func (f *fakeFly) RestartMachine(_ context.Context, _, _ string) error {
	return nil
}

type deployFakeRunner struct {
	fakeRunner
	fly *fakeFly
}

func (d *deployFakeRunner) Run(ctx context.Context, spec installer.CommandSpec) (string, string, error) {
	out, errOut, err := d.fakeRunner.Run(ctx, spec)
	if spec.Name == "fly" && len(spec.Args) > 0 && spec.Args[0] == "deploy" && d.fly != nil {
		d.fly.machines = []flyapi.Machine{{
			ID:        "mach-deployed",
			State:     "started",
			Image:     "ghcr.io/sriramr98/hosted-orca-host:latest",
			VolumeIDs: []string{"vol-orca_data"},
		}}
	}
	return out, errOut, err
}

func TestInitCreatesStarterManifest(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	manifestPath := filepath.Join(tmp, "host.yaml")
	var out bytes.Buffer
	err := runCLI(context.Background(), []string{"init", "--manifest", manifestPath}, cliDeps{
		getenv: func(string) string { return "" },
		stdin:  strings.NewReader(""),
		stdout: &out,
		stderr: &out,
	})
	if err != nil {
		t.Fatalf("init failed: %v", err)
	}
	data, err := os.ReadFile(manifestPath)
	if err != nil {
		t.Fatalf("read starter manifest: %v", err)
	}
	if !strings.Contains(string(data), `version: "1"`) {
		t.Fatalf("unexpected starter manifest:\n%s", string(data))
	}
}

func TestDeployAutoGeneratesNameAndSavesConfig(t *testing.T) {
	t.Parallel()

	cfgPath := filepath.Join(t.TempDir(), "config.json")
	workDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(workDir, "host.yaml"), []byte("version: \"1\"\n"), 0o644); err != nil {
		t.Fatalf("write host.yaml: %v", err)
	}
	fly := &fakeFly{deploy: true}
	runner := &deployFakeRunner{fly: fly}

	var out bytes.Buffer
	deps := cliDeps{
		getenv:       func(k string) string { return map[string]string{"FLY_API_TOKEN": "tok"}[k] },
		stdin:        strings.NewReader(""),
		stdout:       &out,
		stderr:       &out,
		runner:       runner,
		newFlyClient: func(string) installer.FlyClient { return fly },
		configPath:   cfgPath,
		workDir:      workDir,
	}

	if err := runCLI(context.Background(), []string{"deploy", "--skip-host-bootstrap"}, deps); err != nil {
		t.Fatalf("deploy failed: %v", err)
	}

	cfg, err := userconfig.Load(cfgPath)
	if err != nil {
		t.Fatalf("load saved config: %v", err)
	}
	if !strings.HasPrefix(cfg.Current, "orca-") {
		t.Fatalf("expected auto-generated orca-* name, got %q", cfg.Current)
	}
	inst, err := cfg.Resolve("")
	if err != nil {
		t.Fatalf("resolve current installation: %v", err)
	}
	if inst.ControllerApp != cfg.Current+"-controller" || inst.HostApp != cfg.Current+"-host" {
		t.Fatalf("unexpected derived apps: %+v", inst)
	}
	if inst.ControllerURL != "https://"+inst.ControllerApp+".fly.dev" {
		t.Fatalf("unexpected controller URL: %q", inst.ControllerURL)
	}
}

func TestDeployReadsManifestSecretPathsAndUpdatesFlySecrets(t *testing.T) {
	t.Parallel()

	homeDir := t.TempDir()
	if err := userconfig.WriteSecretFile("~/.config/hosted-orca/secrets/anthropic-api-key", "sk-ant-from-file", homeDir); err != nil {
		t.Fatalf("WriteSecretFile anthropic: %v", err)
	}
	if err := userconfig.WriteSecretFile("~/.config/hosted-orca/secrets/gh-token", "github_pat_from_file", homeDir); err != nil {
		t.Fatalf("WriteSecretFile gh-token: %v", err)
	}

	manifestPath := filepath.Join(t.TempDir(), "host.yaml")
	manifestYAML := `version: "1"
credentials:
  - name: "ANTHROPIC_API_KEY"
    type: "api-key"
    path: "~/.config/hosted-orca/secrets/anthropic-api-key"
  - name: "GH_TOKEN"
    type: "pat"
    path: "~/.config/hosted-orca/secrets/gh-token"
`
	if err := os.WriteFile(manifestPath, []byte(manifestYAML), 0o644); err != nil {
		t.Fatalf("write manifest: %v", err)
	}

	cfgPath := filepath.Join(t.TempDir(), "config.json")
	fly := &fakeFly{deploy: true}
	runner := &deployFakeRunner{fly: fly}

	var out bytes.Buffer
	deps := cliDeps{
		getenv:       func(k string) string { return map[string]string{"FLY_API_TOKEN": "tok"}[k] },
		stdin:        strings.NewReader(""),
		stdout:       &out,
		stderr:       &out,
		runner:       runner,
		newFlyClient: func(string) installer.FlyClient { return fly },
		configPath:   cfgPath,
		homeDir:      homeDir,
		workDir:      t.TempDir(),
	}

	if err := runCLI(context.Background(), []string{"deploy", "--name", "sec", "--manifest", manifestPath, "--skip-host-bootstrap"}, deps); err != nil {
		t.Fatalf("deploy failed: %v", err)
	}

	var hostSecretsStdin string
	for _, call := range runner.calls {
		joined := strings.Join(call.Args, " ")
		if call.Name == "fly" && strings.Contains(joined, "secrets import --stage -a sec-host") {
			buf := new(bytes.Buffer)
			if call.Stdin != nil {
				_, _ = buf.ReadFrom(call.Stdin)
			}
			hostSecretsStdin = buf.String()
			break
		}
	}
	if !strings.Contains(hostSecretsStdin, "ANTHROPIC_API_KEY=sk-ant-from-file") ||
		!strings.Contains(hostSecretsStdin, "GH_TOKEN=github_pat_from_file") {
		t.Fatalf("expected manifest secrets staged on sec-host, got %q", hostSecretsStdin)
	}
}

func TestPairListUseStatusWakeStopSSHAndDestroy(t *testing.T) {
	t.Parallel()

	cfgPath := filepath.Join(t.TempDir(), "config.json")
	cfg := userconfig.Config{}
	cfg.Put(userconfig.Installation{
		Name:             "work",
		ControllerApp:    "work-controller",
		ControllerURL:    "https://work-controller.fly.dev",
		HostApp:          "work-host",
		OrgSlug:          "personal",
		Region:           "sin",
		HostVolumeSizeGB: 5,
	})
	cfg.Put(userconfig.Installation{
		Name:             "mydev",
		ControllerApp:    "mydev-controller",
		ControllerURL:    "https://mydev-controller.fly.dev",
		HostApp:          "mydev-host",
		OrgSlug:          "personal",
		Region:           "sin",
		HostVolumeSizeGB: 5,
	})
	if err := userconfig.Save(cfgPath, cfg); err != nil {
		t.Fatalf("Save: %v", err)
	}

	runner := &fakeRunner{}
	fly := &fakeFly{
		machines: []flyapi.Machine{{ID: "mach-1", State: "stopped"}},
	}

	var out bytes.Buffer
	deps := cliDeps{
		getenv:       func(k string) string { return map[string]string{"FLY_API_TOKEN": "tok"}[k] },
		stdin:        strings.NewReader(""),
		stdout:       &out,
		stderr:       &out,
		runner:       runner,
		newFlyClient: func(string) installer.FlyClient { return fly },
		configPath:   cfgPath,
		workDir:      t.TempDir(),
	}

	if err := runCLI(context.Background(), []string{"use", "work"}, deps); err != nil {
		t.Fatalf("use work failed: %v", err)
	}
	if err := runCLI(context.Background(), []string{"use", "missing"}, deps); err == nil {
		t.Fatal("expected error switching to unknown installation")
	}
	if err := runCLI(context.Background(), []string{"use", "mydev"}, deps); err != nil {
		t.Fatalf("use mydev failed: %v", err)
	}

	out.Reset()
	if err := runCLI(context.Background(), []string{"pair"}, deps); err != nil {
		t.Fatalf("pair failed: %v", err)
	}
	if !strings.Contains(out.String(), "orca-lifecycle://pair?") {
		t.Fatalf("expected deep link in pair output:\n%s", out.String())
	}

	out.Reset()
	if err := runCLI(context.Background(), []string{"status"}, deps); err != nil {
		t.Fatalf("status failed: %v", err)
	}
	if !strings.Contains(out.String(), "mydev-host") || !strings.Contains(out.String(), "mach-1") {
		t.Fatalf("unexpected status output:\n%s", out.String())
	}

	if err := runCLI(context.Background(), []string{"wake"}, deps); err != nil {
		t.Fatalf("wake failed: %v", err)
	}
	if len(fly.started) != 1 || fly.started[0] != "mach-1" {
		t.Fatalf("expected StartMachine mach-1, got %v", fly.started)
	}

	if err := runCLI(context.Background(), []string{"stop"}, deps); err != nil {
		t.Fatalf("stop failed: %v", err)
	}
	lastCall := runner.calls[len(runner.calls)-1]
	if lastCall.Name != "fly" || strings.Join(lastCall.Args, " ") != "machine stop mach-1 --app mydev-host" {
		t.Fatalf("unexpected stop command: %+v", lastCall)
	}

	if err := runCLI(context.Background(), []string{"ssh", "ls", "-la"}, deps); err != nil {
		t.Fatalf("ssh failed: %v", err)
	}
	sshCall := runner.calls[len(runner.calls)-1]
	if strings.Join(sshCall.Args, " ") != "ssh console --app mydev-host -C ls -la" {
		t.Fatalf("unexpected ssh command: %+v", sshCall)
	}

	out.Reset()
	if err := runCLI(context.Background(), []string{"list"}, deps); err != nil {
		t.Fatalf("list failed: %v", err)
	}
	if !strings.Contains(out.String(), "* mydev") {
		t.Fatalf("expected active marker in list output:\n%s", out.String())
	}

	if err := runCLI(context.Background(), []string{"destroy", "--yes"}, deps); err != nil {
		t.Fatalf("destroy failed: %v", err)
	}
	reloaded, err := userconfig.Load(cfgPath)
	if err != nil {
		t.Fatalf("reload config: %v", err)
	}
	if reloaded.Current != "work" || len(reloaded.Installations) != 1 {
		t.Fatalf("expected only work remaining after destroy, got %+v", reloaded)
	}
}

func TestCompletionAndDynamicInstallationNames(t *testing.T) {
	t.Parallel()

	cfgPath := filepath.Join(t.TempDir(), "config.json")
	cfg := userconfig.Config{}
	cfg.Put(userconfig.Installation{Name: "alpha", ControllerApp: "alpha-controller", HostApp: "alpha-host"})
	cfg.Put(userconfig.Installation{Name: "beta", ControllerApp: "beta-controller", HostApp: "beta-host"})
	if err := userconfig.Save(cfgPath, cfg); err != nil {
		t.Fatalf("Save: %v", err)
	}

	var out bytes.Buffer
	deps := cliDeps{
		getenv:     func(string) string { return "" },
		stdin:      strings.NewReader(""),
		stdout:     &out,
		stderr:     &out,
		configPath: cfgPath,
	}

	if err := runCLI(context.Background(), []string{"completion", "bash"}, deps); err != nil {
		t.Fatalf("completion bash failed: %v", err)
	}
	if !strings.Contains(out.String(), "__start_orca-host") {
		t.Fatalf("unexpected completion script:\n%s", out.String())
	}

	out.Reset()
	if err := runCLI(context.Background(), []string{"__complete", "use", ""}, deps); err != nil {
		t.Fatalf("__complete use failed: %v", err)
	}
	if !strings.Contains(out.String(), "alpha") || !strings.Contains(out.String(), "beta") {
		t.Fatalf("expected dynamic completion names alpha and beta, got:\n%s", out.String())
	}
}

func TestResolveImageSourcesDefaultsToLocalInDevCheckout(t *testing.T) {
	emptyEnv := func(string) string { return "" }

	ctrl, host, repo := resolveImageSources(false, "", "", "", emptyEnv)
	if repo == "" || ctrl != "" || host != "" {
		t.Fatalf("expected local repo build for dev checkout, got ctrl=%q host=%q repo=%q", ctrl, host, repo)
	}

	ctrl, host, repo = resolveImageSources(false, "", "", "ghcr.io/custom/host:v1", emptyEnv)
	if repo != "" || host != "ghcr.io/custom/host:v1" || ctrl != config.DefaultControllerImage {
		t.Fatalf("expected registry images with explicit host flag, got ctrl=%q host=%q repo=%q", ctrl, host, repo)
	}

	ctrl, host, repo = resolveImageSources(false, "", "", "", func(k string) string {
		if k == "ORCA_HOST_IMAGE" {
			return "ghcr.io/env/host:v2"
		}
		return ""
	})
	if repo != "" || host != "ghcr.io/env/host:v2" || ctrl != config.DefaultControllerImage {
		t.Fatalf("expected registry images with env override, got ctrl=%q host=%q repo=%q", ctrl, host, repo)
	}

	origVersion := version
	version = "v1.0.0"
	defer func() { version = origVersion }()

	ctrl, host, repo = resolveImageSources(false, "", "", "", emptyEnv)
	if repo != "" || ctrl != config.DefaultControllerImage || host != config.DefaultHostImage {
		t.Fatalf("expected default GHCR images for release build, got ctrl=%q host=%q repo=%q", ctrl, host, repo)
	}
}

func TestFolderAwareResolutionForDeployAndLifecycleCommands(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	dirA := filepath.Join(tmp, "proj-a")
	dirB := filepath.Join(tmp, "proj-b")
	dirC := filepath.Join(tmp, "empty-dir")
	for _, d := range []string{dirA, dirB, dirC} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", d, err)
		}
	}
	manifestBody := []byte("version: \"1\"\n")
	if err := os.WriteFile(filepath.Join(dirA, "host.yaml"), manifestBody, 0o644); err != nil {
		t.Fatalf("write dirA/host.yaml: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dirB, "host.yaml"), manifestBody, 0o644); err != nil {
		t.Fatalf("write dirB/host.yaml: %v", err)
	}

	cfgPath := filepath.Join(tmp, "config.json")
	fly := &fakeFly{deploy: true}
	runner := &deployFakeRunner{fly: fly}
	var out bytes.Buffer

	depsFor := func(wd string) cliDeps {
		return cliDeps{
			getenv:       func(k string) string { return map[string]string{"FLY_API_TOKEN": "tok"}[k] },
			stdin:        strings.NewReader(""),
			stdout:       &out,
			stderr:       &out,
			runner:       runner,
			newFlyClient: func(string) installer.FlyClient { return fly },
			configPath:   cfgPath,
			workDir:      wd,
		}
	}

	// 1. Deploy from dirA creates Installation A.
	if err := runCLI(context.Background(), []string{"deploy", "--skip-host-bootstrap"}, depsFor(dirA)); err != nil {
		t.Fatalf("deploy dirA failed: %v", err)
	}
	cfg, err := userconfig.Load(cfgPath)
	if err != nil {
		t.Fatalf("load config after dirA: %v", err)
	}
	nameA := cfg.Current
	if nameA == "" || len(cfg.Installations) != 1 {
		t.Fatalf("expected 1 installation after dirA deploy, got %+v", cfg)
	}

	// 2. Deploy from dirB creates a second distinct Installation B instead of overwriting A.
	if err := runCLI(context.Background(), []string{"deploy", "--skip-host-bootstrap"}, depsFor(dirB)); err != nil {
		t.Fatalf("deploy dirB failed: %v", err)
	}
	cfg, err = userconfig.Load(cfgPath)
	if err != nil {
		t.Fatalf("load config after dirB: %v", err)
	}
	nameB := cfg.Current
	if nameB == "" || nameB == nameA || len(cfg.Installations) != 2 {
		t.Fatalf("expected distinct second installation B, got A=%q B=%q installations=%+v", nameA, nameB, cfg.Installations)
	}

	// 3. Re-deploying from dirA updates Installation A without creating a third Installation.
	if err := runCLI(context.Background(), []string{"deploy", "--skip-host-bootstrap"}, depsFor(dirA)); err != nil {
		t.Fatalf("re-deploy dirA failed: %v", err)
	}
	cfg, err = userconfig.Load(cfgPath)
	if err != nil {
		t.Fatalf("load config after re-deploy dirA: %v", err)
	}
	if len(cfg.Installations) != 2 || cfg.Current != nameA {
		t.Fatalf("expected re-deploy dirA to reuse %q (total 2), got current=%q len=%d", nameA, cfg.Current, len(cfg.Installations))
	}

	// Switch global current to B, then verify status in dirA still resolves A and dirB resolves B.
	if err := runCLI(context.Background(), []string{"use", nameB}, depsFor(dirC)); err != nil {
		t.Fatalf("use %s failed: %v", nameB, err)
	}

	out.Reset()
	if err := runCLI(context.Background(), []string{"status"}, depsFor(dirA)); err != nil {
		t.Fatalf("status dirA failed: %v", err)
	}
	if !strings.Contains(out.String(), nameA+"-host") {
		t.Fatalf("expected status in dirA to target %s-host, got:\n%s", nameA, out.String())
	}

	out.Reset()
	if err := runCLI(context.Background(), []string{"status"}, depsFor(dirB)); err != nil {
		t.Fatalf("status dirB failed: %v", err)
	}
	if !strings.Contains(out.String(), nameB+"-host") {
		t.Fatalf("expected status in dirB to target %s-host, got:\n%s", nameB, out.String())
	}

	// 5. Folder without host.yaml falls back to global current (B).
	out.Reset()
	if err := runCLI(context.Background(), []string{"status"}, depsFor(dirC)); err != nil {
		t.Fatalf("status dirC failed: %v", err)
	}
	if !strings.Contains(out.String(), nameB+"-host") {
		t.Fatalf("expected status in dirC to fall back to %s-host, got:\n%s", nameB, out.String())
	}

	// 6. Explicit --name A inside dirB overrides folder match.
	out.Reset()
	if err := runCLI(context.Background(), []string{"status", "--name", nameA}, depsFor(dirB)); err != nil {
		t.Fatalf("status --name %s in dirB failed: %v", nameA, err)
	}
	if !strings.Contains(out.String(), nameA+"-host") {
		t.Fatalf("expected explicit --name %s to override dirB, got:\n%s", nameA, out.String())
	}
}

func TestDeployPromptsSavesAndLinksUnlinkedCredentials(t *testing.T) {
	t.Parallel()

	homeDir := t.TempDir()
	workDir := t.TempDir()
	manifestPath := filepath.Join(workDir, "host.yaml")
	initialYAML := `# Keep this comment
version: "1"
credentials:
  - name: "OPENAI_API_KEY"
    type: "api-key"
`
	if err := os.WriteFile(manifestPath, []byte(initialYAML), 0o644); err != nil {
		t.Fatalf("write manifest: %v", err)
	}

	cfgPath := filepath.Join(t.TempDir(), "config.json")
	fly := &fakeFly{deploy: true}
	runner := &deployFakeRunner{fly: fly}

	var out bytes.Buffer
	err := runCLI(context.Background(), []string{"deploy", "--name", "linktest"}, cliDeps{
		getenv:       func(k string) string { return map[string]string{"FLY_API_TOKEN": "tok"}[k] },
		stdin:        strings.NewReader("sk-openai-123\ngithub_pat_456\n"),
		stdout:       &out,
		stderr:       &out,
		runner:       runner,
		newFlyClient: func(string) installer.FlyClient { return fly },
		configPath:   cfgPath,
		homeDir:      homeDir,
		workDir:      workDir,
	})
	if err != nil {
		t.Fatalf("first deploy failed: %v\noutput:\n%s", err, out.String())
	}

	openaiVal, err := userconfig.ReadSecretFile("~/.config/hosted-orca/secrets/openai-api-key", homeDir)
	if err != nil || openaiVal != "sk-openai-123" {
		t.Fatalf("openai secret = (%q, %v), want sk-openai-123", openaiVal, err)
	}
	ghVal, err := userconfig.ReadSecretFile("~/.config/hosted-orca/secrets/gh-token", homeDir)
	if err != nil || ghVal != "github_pat_456" {
		t.Fatalf("gh secret = (%q, %v), want github_pat_456", ghVal, err)
	}

	updatedRaw, err := os.ReadFile(manifestPath)
	if err != nil {
		t.Fatalf("read updated manifest: %v", err)
	}
	if !strings.Contains(string(updatedRaw), "# Keep this comment") {
		t.Fatalf("expected comment preserved in host.yaml:\n%s", string(updatedRaw))
	}
	parsed, err := manifest.Parse(updatedRaw)
	if err != nil {
		t.Fatalf("Parse updated manifest: %v", err)
	}
	if len(parsed.Credentials) != 2 ||
		parsed.Credentials[0].Path != "~/.config/hosted-orca/secrets/openai-api-key" ||
		parsed.Credentials[1].Path != "~/.config/hosted-orca/secrets/gh-token" {
		t.Fatalf("unexpected linked credentials: %+v", parsed.Credentials)
	}

	// Second deploy reads saved files without prompting.
	out.Reset()
	runner.calls = nil
	err = runCLI(context.Background(), []string{"deploy", "--name", "linktest"}, cliDeps{
		getenv:       func(k string) string { return map[string]string{"FLY_API_TOKEN": "tok"}[k] },
		stdin:        strings.NewReader(""),
		stdout:       &out,
		stderr:       &out,
		runner:       runner,
		newFlyClient: func(string) installer.FlyClient { return fly },
		configPath:   cfgPath,
		homeDir:      homeDir,
		workDir:      workDir,
	})
	if err != nil {
		t.Fatalf("second deploy failed: %v\noutput:\n%s", err, out.String())
	}
	if strings.Contains(out.String(), "Secret OPENAI_API_KEY") || strings.Contains(out.String(), "GitHub PAT (GH_TOKEN)") {
		t.Fatalf("expected no secret prompts on second deploy, got:\n%s", out.String())
	}
	var liveSecretsStdin string
	for _, call := range runner.calls {
		if call.Name == "fly" && strings.Join(call.Args, " ") == "secrets import -a linktest-host" {
			buf := new(bytes.Buffer)
			if call.Stdin != nil {
				_, _ = buf.ReadFrom(call.Stdin)
			}
			liveSecretsStdin = buf.String()
		}
	}
	if !strings.Contains(liveSecretsStdin, "OPENAI_API_KEY=sk-openai-123") || !strings.Contains(liveSecretsStdin, "GH_TOKEN=github_pat_456") {
		t.Fatalf("expected saved secrets synced on second deploy, got %q", liveSecretsStdin)
	}
}

func TestDeployWithManifestLinksEnteredGHTokenAndSkipsPromptOnReDeploy(t *testing.T) {
	t.Parallel()

	homeDir := t.TempDir()
	workDir := t.TempDir()
	generatedPath := filepath.Join(workDir, "host.yaml")
	if err := os.WriteFile(generatedPath, []byte("version: \"1\"\n"), 0o644); err != nil {
		t.Fatalf("write host.yaml: %v", err)
	}
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	fly := &fakeFly{deploy: true}
	runner := &deployFakeRunner{fly: fly}

	var out bytes.Buffer
	err := runCLI(context.Background(), []string{"deploy", "--name", "fresh"}, cliDeps{
		getenv:       func(k string) string { return map[string]string{"FLY_API_TOKEN": "tok"}[k] },
		stdin:        strings.NewReader("github_pat_fresh\n"),
		stdout:       &out,
		stderr:       &out,
		runner:       runner,
		newFlyClient: func(string) installer.FlyClient { return fly },
		configPath:   cfgPath,
		homeDir:      homeDir,
		workDir:      workDir,
	})
	if err != nil {
		t.Fatalf("first deploy failed: %v\noutput:\n%s", err, out.String())
	}

	data, err := os.ReadFile(generatedPath)
	if err != nil {
		t.Fatalf("expected updated host.yaml at %s: %v", generatedPath, err)
	}
	parsed, err := manifest.Parse(data)
	if err != nil {
		t.Fatalf("Parse created host.yaml: %v", err)
	}
	if len(parsed.Credentials) != 1 || parsed.Credentials[0].Name != "GH_TOKEN" || parsed.Credentials[0].Path != "~/.config/hosted-orca/secrets/gh-token" {
		t.Fatalf("unexpected created credentials: %+v", parsed.Credentials)
	}
	cfg, err := userconfig.Load(cfgPath)
	if err != nil {
		t.Fatalf("Load config: %v", err)
	}
	if cfg.Installations["fresh"].ManifestPath != generatedPath {
		t.Fatalf("ManifestPath = %q, want %q", cfg.Installations["fresh"].ManifestPath, generatedPath)
	}

	// Re-deploy on existing host without GH_TOKEN in host.yaml does not prompt for GH_TOKEN.
	if err := os.WriteFile(generatedPath, []byte("version: \"1\"\n"), 0o644); err != nil {
		t.Fatalf("reset host.yaml: %v", err)
	}
	out.Reset()
	err = runCLI(context.Background(), []string{"deploy", "--name", "fresh"}, cliDeps{
		getenv:       func(k string) string { return map[string]string{"FLY_API_TOKEN": "tok"}[k] },
		stdin:        strings.NewReader(""),
		stdout:       &out,
		stderr:       &out,
		runner:       runner,
		newFlyClient: func(string) installer.FlyClient { return fly },
		configPath:   cfgPath,
		homeDir:      homeDir,
		workDir:      workDir,
	})
	if err != nil {
		t.Fatalf("re-deploy failed: %v", err)
	}
	if strings.Contains(out.String(), "GitHub PAT (GH_TOKEN)") {
		t.Fatalf("expected no GH_TOKEN prompt on existing host:\n%s", out.String())
	}
}

func TestDeployMissingSecretFileRecoveryAndStrictSkipBootstrap(t *testing.T) {
	t.Parallel()

	homeDir := t.TempDir()
	workDir := t.TempDir()
	manifestPath := filepath.Join(workDir, "host.yaml")
	manifestYAML := `version: "1"
credentials:
  - name: "ANTHROPIC_API_KEY"
    type: "api-key"
    path: "~/.config/hosted-orca/secrets/anthropic-api-key"
`
	if err := os.WriteFile(manifestPath, []byte(manifestYAML), 0o644); err != nil {
		t.Fatalf("write manifest: %v", err)
	}

	cfgPath := filepath.Join(t.TempDir(), "config.json")
	fly := &fakeFly{deploy: true}
	runner := &deployFakeRunner{fly: fly}
	var out bytes.Buffer

	// --skip-host-bootstrap fails when linked file is missing.
	err := runCLI(context.Background(), []string{"deploy", "--name", "missingfile", "--skip-host-bootstrap"}, cliDeps{
		getenv:       func(k string) string { return map[string]string{"FLY_API_TOKEN": "tok"}[k] },
		stdin:        strings.NewReader(""),
		stdout:       &out,
		stderr:       &out,
		runner:       runner,
		newFlyClient: func(string) installer.FlyClient { return fly },
		configPath:   cfgPath,
		homeDir:      homeDir,
		workDir:      workDir,
	})
	if err == nil {
		t.Fatal("expected error with --skip-host-bootstrap when linked secret file is missing")
	}

	// Empty interactive input for missing linked file also fails.
	err = runCLI(context.Background(), []string{"deploy", "--name", "missingfile"}, cliDeps{
		getenv:       func(k string) string { return map[string]string{"FLY_API_TOKEN": "tok"}[k] },
		stdin:        strings.NewReader("\n"),
		stdout:       &out,
		stderr:       &out,
		runner:       runner,
		newFlyClient: func(string) installer.FlyClient { return fly },
		configPath:   cfgPath,
		homeDir:      homeDir,
		workDir:      workDir,
	})
	if err == nil {
		t.Fatal("expected error when linked secret file is missing and prompt input is empty")
	}

	// Interactive input recovers missing linked secret file and saves it to path.
	out.Reset()
	err = runCLI(context.Background(), []string{"deploy", "--name", "missingfile"}, cliDeps{
		getenv:       func(k string) string { return map[string]string{"FLY_API_TOKEN": "tok"}[k] },
		stdin:        strings.NewReader("sk-ant-recovered\n\n"),
		stdout:       &out,
		stderr:       &out,
		runner:       runner,
		newFlyClient: func(string) installer.FlyClient { return fly },
		configPath:   cfgPath,
		homeDir:      homeDir,
		workDir:      workDir,
	})
	if err != nil {
		t.Fatalf("interactive recovery deploy failed: %v\noutput:\n%s", err, out.String())
	}
	got, err := userconfig.ReadSecretFile("~/.config/hosted-orca/secrets/anthropic-api-key", homeDir)
	if err != nil || got != "sk-ant-recovered" {
		t.Fatalf("recovered secret = (%q, %v), want sk-ant-recovered", got, err)
	}
}

func TestDeployRequiresManifestForNewInstallation(t *testing.T) {
	t.Parallel()

	t.Run("no saved installations and no host.yaml", func(t *testing.T) {
		t.Parallel()

		cfgPath := filepath.Join(t.TempDir(), "config.json")
		workDir := t.TempDir()
		fly := &fakeFly{deploy: true}
		runner := &deployFakeRunner{fly: fly}
		var out bytes.Buffer

		err := runCLI(context.Background(), []string{"deploy"}, cliDeps{
			getenv:       func(k string) string { return map[string]string{"FLY_API_TOKEN": "tok"}[k] },
			stdin:        strings.NewReader(""),
			stdout:       &out,
			stderr:       &out,
			runner:       runner,
			newFlyClient: func(string) installer.FlyClient { return fly },
			configPath:   cfgPath,
			workDir:      workDir,
		})
		if err == nil {
			t.Fatal("expected error deploying new Installation without host.yaml")
		}
		if !strings.Contains(err.Error(), "orca-host init") || !strings.Contains(err.Error(), "--manifest") {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(runner.calls) != 0 {
			t.Fatalf("expected no fly commands to run, got %d", len(runner.calls))
		}
	})

	t.Run("unknown --name with saved installation and no host.yaml", func(t *testing.T) {
		t.Parallel()

		cfgPath := filepath.Join(t.TempDir(), "config.json")
		cfg := userconfig.Config{}
		cfg.Put(userconfig.Installation{
			Name:             "work",
			ControllerApp:    "work-controller",
			ControllerURL:    "https://work-controller.fly.dev",
			HostApp:          "work-host",
			OrgSlug:          "personal",
			Region:           "sin",
			HostVolumeSizeGB: 5,
		})
		if err := userconfig.Save(cfgPath, cfg); err != nil {
			t.Fatalf("Save config: %v", err)
		}

		fly := &fakeFly{deploy: true}
		runner := &deployFakeRunner{fly: fly}
		var out bytes.Buffer

		err := runCLI(context.Background(), []string{"deploy", "--name", "typo"}, cliDeps{
			getenv:       func(k string) string { return map[string]string{"FLY_API_TOKEN": "tok"}[k] },
			stdin:        strings.NewReader(""),
			stdout:       &out,
			stderr:       &out,
			runner:       runner,
			newFlyClient: func(string) installer.FlyClient { return fly },
			configPath:   cfgPath,
			workDir:      t.TempDir(),
		})
		if err == nil {
			t.Fatal("expected error deploying unknown --name without host.yaml")
		}
		for _, want := range []string{"typo", "orca-host init", "--name", "work"} {
			if !strings.Contains(err.Error(), want) {
				t.Fatalf("expected error %q to contain %q", err.Error(), want)
			}
		}
		if len(runner.calls) != 0 {
			t.Fatalf("expected no fly commands to run, got %d", len(runner.calls))
		}
	})

	t.Run("re-deploy existing current installation without host.yaml in workdir", func(t *testing.T) {
		t.Parallel()

		cfgPath := filepath.Join(t.TempDir(), "config.json")
		cfg := userconfig.Config{}
		cfg.Put(userconfig.Installation{
			Name:             "work",
			ControllerApp:    "work-controller",
			ControllerURL:    "https://work-controller.fly.dev",
			HostApp:          "work-host",
			OrgSlug:          "personal",
			Region:           "sin",
			HostVolumeSizeGB: 5,
		})
		if err := userconfig.Save(cfgPath, cfg); err != nil {
			t.Fatalf("Save config: %v", err)
		}

		fly := &fakeFly{
			machines: []flyapi.Machine{{ID: "mach-work", State: "started", VolumeIDs: []string{"vol-orca_data"}}},
		}
		runner := &deployFakeRunner{fly: fly}
		var out bytes.Buffer

		err := runCLI(context.Background(), []string{"deploy", "--skip-host-bootstrap"}, cliDeps{
			getenv:       func(k string) string { return map[string]string{"FLY_API_TOKEN": "tok"}[k] },
			stdin:        strings.NewReader(""),
			stdout:       &out,
			stderr:       &out,
			runner:       runner,
			newFlyClient: func(string) installer.FlyClient { return fly },
			configPath:   cfgPath,
			workDir:      t.TempDir(),
		})
		if err != nil {
			t.Fatalf("expected re-deploy of existing current installation to succeed, got %v", err)
		}
		if !strings.Contains(out.String(), "work-host") {
			t.Fatalf("expected output to target work-host, got:\n%s", out.String())
		}
	})
}

type interruptedAuthRunner struct {
	deployFakeRunner
}

func (r *interruptedAuthRunner) Run(ctx context.Context, spec installer.CommandSpec) (string, string, error) {
	out, errOut, err := r.deployFakeRunner.Run(ctx, spec)
	if err != nil {
		return out, errOut, err
	}
	joined := strings.Join(spec.Args, " ")
	if strings.Contains(joined, "orca-ide auth status --json") {
		return "", "not signed in", errors.New("exit status 1")
	}
	if strings.Contains(joined, "orca-ide auth login") {
		return "", "interrupt", errors.New("signal: interrupt")
	}
	return out, errOut, nil
}

func TestDeploySavesInstallationMetadataWhenAuthLoginIsInterrupted(t *testing.T) {
	t.Parallel()

	workDir := t.TempDir()
	manifestPath := filepath.Join(workDir, "host.yaml")
	if err := os.WriteFile(manifestPath, []byte("version: \"1\"\n"), 0o644); err != nil {
		t.Fatalf("write host.yaml: %v", err)
	}
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	fly := &fakeFly{deploy: true}
	runner := &interruptedAuthRunner{deployFakeRunner: deployFakeRunner{fly: fly}}

	var out bytes.Buffer
	err := runCLI(context.Background(), []string{"deploy"}, cliDeps{
		getenv:       func(k string) string { return map[string]string{"FLY_API_TOKEN": "tok"}[k] },
		stdin:        strings.NewReader("\n"),
		stdout:       &out,
		stderr:       &out,
		runner:       runner,
		newFlyClient: func(string) installer.FlyClient { return fly },
		configPath:   cfgPath,
		homeDir:      t.TempDir(),
		workDir:      workDir,
	})
	if err == nil || !strings.Contains(err.Error(), "orca-ide auth login") {
		t.Fatalf("expected error containing orca-ide auth login, got %v", err)
	}

	cfg, loadErr := userconfig.Load(cfgPath)
	if loadErr != nil {
		t.Fatalf("Load config after interrupted deploy: %v", loadErr)
	}
	if !strings.HasPrefix(cfg.Current, "orca-") {
		t.Fatalf("expected saved orca-* current Installation, got %q", cfg.Current)
	}
	inst, resErr := cfg.Resolve("")
	if resErr != nil {
		t.Fatalf("Resolve saved Installation: %v", resErr)
	}
	if inst.ControllerURL != "https://"+inst.ControllerApp+".fly.dev" {
		t.Fatalf("ControllerURL = %q, want %q", inst.ControllerURL, "https://"+inst.ControllerApp+".fly.dev")
	}
	if inst.ManifestPath != manifestPath {
		t.Fatalf("ManifestPath = %q, want %q", inst.ManifestPath, manifestPath)
	}

	out.Reset()
	if err := runCLI(context.Background(), []string{"list"}, cliDeps{
		getenv:     func(string) string { return "" },
		stdin:      strings.NewReader(""),
		stdout:     &out,
		stderr:     &out,
		configPath: cfgPath,
		workDir:    workDir,
	}); err != nil {
		t.Fatalf("list after interrupted deploy failed: %v", err)
	}
	if !strings.Contains(out.String(), inst.Name) {
		t.Fatalf("expected list to include %s, got:\n%s", inst.Name, out.String())
	}

	sshRunner := &fakeRunner{}
	out.Reset()
	if err := runCLI(context.Background(), []string{"ssh", "orca-ide auth login"}, cliDeps{
		getenv:     func(string) string { return "" },
		stdin:      strings.NewReader(""),
		stdout:     &out,
		stderr:     &out,
		runner:     sshRunner,
		configPath: cfgPath,
		workDir:    t.TempDir(),
	}); err != nil {
		t.Fatalf("ssh after interrupted deploy failed: %v", err)
	}
	if len(sshRunner.calls) != 1 {
		t.Fatalf("expected 1 ssh call, got %d", len(sshRunner.calls))
	}
	gotArgs := strings.Join(sshRunner.calls[0].Args, " ")
	wantArgs := fmt.Sprintf("ssh console --app %s -C orca-ide auth login", inst.HostApp)
	if sshRunner.calls[0].Name != "fly" || gotArgs != wantArgs {
		t.Fatalf("ssh call = (%s, %q), want (fly, %q)", sshRunner.calls[0].Name, gotArgs, wantArgs)
	}
}
